package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"math"
	"net/smtp"
	"os"
	"os/signal"
	"syscall"
	"time"

	amqp "github.com/rabbitmq/amqp091-go"

	"delayed_notifier/internal/db"
	"delayed_notifier/internal/mq"
)

const (
	sendQueue   = "send_notifications"
	maxAttempts = 10
	baseDelay   = 5 * time.Second
	maxDelay    = 10 * time.Minute
)

func main() {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	sigCh := make(chan os.Signal, 1)
	signal.Notify(sigCh, syscall.SIGINT, syscall.SIGTERM)
	go func() { <-sigCh; cancel() }()

	pg, err := db.New(ctx, mustEnv("DATABASE_URL"))
	if err != nil {
		log.Fatal(err)
	}
	defer pg.Close()

	repo := db.NewNotificationRepo(pg)

	mqc := mq.New(mustEnv("AMQP_URL"))
	if err := mqc.Connect(); err != nil {
		log.Fatal(err)
	}
	defer mqc.Close()

	if err := mqc.DeclareQueue(sendQueue); err != nil {
		log.Fatal(err)
	}

	deliveries, err := mqc.Consume(sendQueue, "worker-1", 20)
	if err != nil {
		log.Fatal(err)
	}

	smtpAddr := mustEnv("SMTP_ADDR")
	from := mustEnv("SMTP_FROM")

	log.Println("worker started")
	for {
		select {
		case <-ctx.Done():
			log.Println("worker stopped")
			return
		case d, ok := <-deliveries:
			if !ok {
				log.Println("deliveries channel closed")
				return
			}
			if err := handle(ctx, repo, smtpAddr, from, d); err != nil {
				log.Printf("handle error: %v", err)
			}
		}
	}
}

func handle(ctx context.Context, repo *db.NotificationRepo, smtpAddr, from string, d amqp.Delivery) error {
	var job mq.SendJob
	if err := json.Unmarshal(d.Body, &job); err != nil {
		_ = d.Ack(false)
		return err
	}

	ok, err := repo.MarkSending(ctx, job.ID)
	if err != nil {
		_ = d.Nack(false, true)
		return err
	}
	if !ok {
		_ = d.Ack(false)
		return nil
	}

	n, err := repo.Get(ctx, job.ID)
	if err != nil {
		_ = d.Nack(false, true)
		return err
	}

	if err := sendEmail(smtpAddr, from, n.Recipient, n.ID, n.Message); err != nil {
		attempt := n.Attempt + 1
		if attempt >= maxAttempts {
			_ = repo.MarkFailed(ctx, n.ID)
			_ = d.Ack(false)
			return nil
		}
		next := time.Now().UTC().Add(backoffDelay(attempt))
		_ = repo.MarkRetry(ctx, n.ID, attempt, next)
		_ = d.Ack(false)
		return nil
	}

	if err := repo.MarkSent(ctx, n.ID); err != nil {
		_ = d.Ack(false)
		return err
	}

	_ = d.Ack(false)
	return nil
}

func sendEmail(smtpAddr, from, to string, id int64, body string) error {
	if smtpAddr == "" || from == "" || to == "" {
		return errors.New("smtp config invalid")
	}

	subject := "Notification #" + itoa(id)
	msg := ""
	msg += "From: " + from + "\r\n"
	msg += "To: " + to + "\r\n"
	msg += "Subject: " + subject + "\r\n"
	msg += "MIME-Version: 1.0\r\n"
	msg += "Content-Type: text/plain; charset=UTF-8\r\n"
	msg += "\r\n"
	msg += body + "\r\n"

	return smtp.SendMail(smtpAddr, nil, from, []string{to}, []byte(msg))
}

func backoffDelay(attempt int) time.Duration {
	mult := math.Pow(2, float64(attempt-1))
	delay := time.Duration(float64(baseDelay) * mult)
	if delay > maxDelay {
		return maxDelay
	}
	return delay
}

func itoa(v int64) string {
	return fmt.Sprintf("%d", v)
}

func mustEnv(key string) string {
	v := os.Getenv(key)
	if v == "" {
		log.Fatalf("env %s is required", key)
	}
	return v
}
