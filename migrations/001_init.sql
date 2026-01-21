DROP TABLE IF EXISTS notifications;

CREATE TABLE IF NOT EXISTS notifications (
    id BIGSERIAL PRIMARY KEY,

    recipient_email TEXT NOT NULL,
    message TEXT NOT NULL,

    send_at TIMESTAMPTZ NOT NULL,
    status TEXT NOT NULL DEFAULT 'scheduled',

    attempt INTEGER NOT NULL DEFAULT 0,
    next_attempt_at TIMESTAMPTZ NOT NULL,

    created_at TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE INDEX IF NOT EXISTS idx_notifications_due
    ON notifications(status, next_attempt_at);

CREATE INDEX IF NOT EXISTS idx_notifications_send_at
    ON notifications(send_at);

DO $$
BEGIN
    IF NOT EXISTS (
        SELECT 1 FROM pg_constraint WHERE conname = 'notifications_status_check'
    ) THEN
        ALTER TABLE notifications
            ADD CONSTRAINT notifications_status_check
            CHECK (status IN (
                'scheduled','queued','sending','sent','failed','canceled','retry_wait'
            ));
    END IF;
END $$;