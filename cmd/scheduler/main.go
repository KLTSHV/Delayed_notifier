package main

import (
	"context"
	"log"
	"os"
	"os/signal"
	"syscall"
	"time"

	"delayed_notifier/internal/db"
	"delayed_notifier/internal/mq"
)

const sendQueue = "send_notifications"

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

	ticker := time.NewTicker(1 * time.Second)
	defer ticker.Stop()

	log.Println("scheduler started")
	for {
		select {
		case <-ctx.Done():
			log.Println("scheduler stopped")
			return
		case <-ticker.C:
			items, err := repo.ClaimDue(ctx, 100)
			if err != nil {
				log.Printf("claim due error: %v", err)
				continue
			}
			for _, n := range items {
				pubCtx, cancelPub := context.WithTimeout(ctx, 3*time.Second)
				err := mqc.PublishJSON(pubCtx, sendQueue, mq.SendJob{ID: n.ID})
				cancelPub()
				if err != nil {
					log.Printf("publish error id=%d: %v", n.ID, err)
				}
			}
		}
	}
}

func mustEnv(key string) string {
	v := os.Getenv(key)
	if v == "" {
		log.Fatalf("env %s is required", key)
	}
	return v
}
