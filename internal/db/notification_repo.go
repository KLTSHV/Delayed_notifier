package db

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
)

var ErrNotFound = errors.New("not found")

type Notification struct {
	ID            int64
	Recipient     string
	Message       string
	SendAt        time.Time
	Status        string
	Attempt       int
	NextAttemptAt time.Time
	CreatedAt     time.Time
}

type NotificationRepo struct {
	db *DB
}

func NewNotificationRepo(db *DB) *NotificationRepo {
	return &NotificationRepo{db: db}
}

func (r *NotificationRepo) Create(ctx context.Context, recipientEmail, msg string, sendAt time.Time) (int64, error) {
	q := `
		INSERT INTO notifications (recipient_email, message, send_at, status, attempt, next_attempt_at)
		VALUES ($1, $2, $3, 'scheduled', 0, $3)
		RETURNING id
	`
	var id int64
	if err := r.db.Pool.QueryRow(ctx, q, recipientEmail, msg, sendAt.UTC()).Scan(&id); err != nil {
		return 0, fmt.Errorf("insert notification: %w", err)
	}
	return id, nil
}

func (r *NotificationRepo) Get(ctx context.Context, id int64) (Notification, error) {
	q := `
		SELECT id, recipient_email, message, send_at, status, attempt, next_attempt_at, created_at
		FROM notifications
		WHERE id=$1
	`
	var n Notification
	err := r.db.Pool.QueryRow(ctx, q, id).Scan(
		&n.ID, &n.Recipient, &n.Message, &n.SendAt, &n.Status, &n.Attempt, &n.NextAttemptAt, &n.CreatedAt,
	)
	if err != nil {
		if err == pgx.ErrNoRows {
			return Notification{}, ErrNotFound
		}
		return Notification{}, fmt.Errorf("get notification: %w", err)
	}
	return n, nil
}

func (r *NotificationRepo) List(ctx context.Context, limit int) ([]Notification, error) {
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	q := `
		SELECT id, recipient_email, message, send_at, status, attempt, next_attempt_at, created_at
		FROM notifications
		ORDER BY id DESC
		LIMIT $1
	`
	rows, err := r.db.Pool.Query(ctx, q, limit)
	if err != nil {
		return nil, fmt.Errorf("list notifications: %w", err)
	}
	defer rows.Close()

	var out []Notification
	for rows.Next() {
		var n Notification
		if err := rows.Scan(
			&n.ID, &n.Recipient, &n.Message, &n.SendAt, &n.Status, &n.Attempt, &n.NextAttemptAt, &n.CreatedAt,
		); err != nil {
			return nil, fmt.Errorf("scan list: %w", err)
		}
		out = append(out, n)
	}
	if rows.Err() != nil {
		return nil, fmt.Errorf("rows err: %w", rows.Err())
	}
	return out, nil
}

func (r *NotificationRepo) Cancel(ctx context.Context, id int64) (bool, error) {
	q := `
		UPDATE notifications
		SET status='canceled'
		WHERE id=$1 AND status IN ('scheduled','retry_wait','queued')
	`
	ct, err := r.db.Pool.Exec(ctx, q, id)
	if err != nil {
		return false, fmt.Errorf("cancel notification: %w", err)
	}
	return ct.RowsAffected() == 1, nil
}

func (r *NotificationRepo) ClaimDue(ctx context.Context, limit int) ([]Notification, error) {
	tx, err := r.db.Pool.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return nil, fmt.Errorf("begin tx: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	qSelect := `
		SELECT id, recipient_email, message, send_at, status, attempt, next_attempt_at, created_at
		FROM notifications
		WHERE status IN ('scheduled','retry_wait')
		  AND next_attempt_at <= now()
		  AND send_at <= now()
		ORDER BY next_attempt_at
		LIMIT $1
		FOR UPDATE SKIP LOCKED
	`
	rows, err := tx.Query(ctx, qSelect, limit)
	if err != nil {
		return nil, fmt.Errorf("select due: %w", err)
	}
	defer rows.Close()

	var items []Notification
	for rows.Next() {
		var n Notification
		if err := rows.Scan(
			&n.ID, &n.Recipient, &n.Message, &n.SendAt, &n.Status, &n.Attempt, &n.NextAttemptAt, &n.CreatedAt,
		); err != nil {
			return nil, fmt.Errorf("scan due: %w", err)
		}
		items = append(items, n)
	}
	if rows.Err() != nil {
		return nil, fmt.Errorf("rows err: %w", rows.Err())
	}

	if len(items) == 0 {
		if err := tx.Commit(ctx); err != nil {
			return nil, fmt.Errorf("commit empty: %w", err)
		}
		return nil, nil
	}

	qUpdate := `
		UPDATE notifications
		SET status='queued'
		WHERE id = ANY($1)
	`
	ids := make([]int64, 0, len(items))
	for _, it := range items {
		ids = append(ids, it.ID)
	}
	if _, err := tx.Exec(ctx, qUpdate, ids); err != nil {
		return nil, fmt.Errorf("update queued: %w", err)
	}

	if err := tx.Commit(ctx); err != nil {
		return nil, fmt.Errorf("commit: %w", err)
	}
	return items, nil
}

func (r *NotificationRepo) MarkSending(ctx context.Context, id int64) (bool, error) {
	q := `
		UPDATE notifications
		SET status='sending'
		WHERE id=$1 AND status='queued'
	`
	ct, err := r.db.Pool.Exec(ctx, q, id)
	if err != nil {
		return false, fmt.Errorf("mark sending: %w", err)
	}
	return ct.RowsAffected() == 1, nil
}

func (r *NotificationRepo) MarkSent(ctx context.Context, id int64) error {
	q := `
		UPDATE notifications
		SET status='sent'
		WHERE id=$1 AND status='sending'
	`
	if _, err := r.db.Pool.Exec(ctx, q, id); err != nil {
		return fmt.Errorf("mark sent: %w", err)
	}
	return nil
}

func (r *NotificationRepo) MarkRetry(ctx context.Context, id int64, attempt int, next time.Time) error {
	q := `
		UPDATE notifications
		SET status='retry_wait', attempt=$2, next_attempt_at=$3
		WHERE id=$1 AND status='sending'
	`
	if _, err := r.db.Pool.Exec(ctx, q, id, attempt, next.UTC()); err != nil {
		return fmt.Errorf("mark retry: %w", err)
	}
	return nil
}

func (r *NotificationRepo) MarkFailed(ctx context.Context, id int64) error {
	q := `
		UPDATE notifications
		SET status='failed'
		WHERE id=$1 AND status='sending'
	`
	if _, err := r.db.Pool.Exec(ctx, q, id); err != nil {
		return fmt.Errorf("mark failed: %w", err)
	}
	return nil
}
