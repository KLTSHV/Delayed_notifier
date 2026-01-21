package main

import (
	"context"
	"encoding/json"
	"log"
	"net/http"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"syscall"
	"time"

	"delayed_notifier/internal/db"
)

type createReq struct {
	RecipientEmail string `json:"recipient_email"`
	Message        string `json:"message"`
	SendAt         string `json:"send_at"`
}

type createResp struct {
	ID int64 `json:"id"`
}

type notificationResp struct {
	ID            int64     `json:"id"`
	Recipient     string    `json:"recipient_email"`
	Message       string    `json:"message"`
	SendAt        time.Time `json:"send_at"`
	Status        string    `json:"status"`
	Attempt       int       `json:"attempt"`
	NextAttemptAt time.Time `json:"next_attempt_at"`
	CreatedAt     time.Time `json:"created_at"`
}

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

	mux := http.NewServeMux()

	mux.HandleFunc("/health", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("ok"))
	})

	mux.HandleFunc("/notify", func(w http.ResponseWriter, r *http.Request) {
		applyCORS(w, r)
		if r.Method == http.MethodOptions {
			w.WriteHeader(http.StatusNoContent)
			return
		}

		switch r.Method {
		case http.MethodPost:
			var req createReq
			if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
				http.Error(w, "bad json", http.StatusBadRequest)
				return
			}
			req.RecipientEmail = strings.TrimSpace(req.RecipientEmail)
			req.Message = strings.TrimSpace(req.Message)
			req.SendAt = strings.TrimSpace(req.SendAt)

			if req.RecipientEmail == "" || req.Message == "" || req.SendAt == "" {
				http.Error(w, "recipient_email, message, send_at are required", http.StatusBadRequest)
				return
			}
			sendAt, err := time.Parse(time.RFC3339, req.SendAt)
			if err != nil {
				http.Error(w, "send_at must be RFC3339", http.StatusBadRequest)
				return
			}

			id, err := repo.Create(ctx, req.RecipientEmail, req.Message, sendAt)
			if err != nil {
				http.Error(w, "db error", http.StatusInternalServerError)
				return
			}
			writeJSON(w, http.StatusCreated, createResp{ID: id})

		case http.MethodGet:
			limit := 50
			if v := r.URL.Query().Get("limit"); v != "" {
				if x, err := strconv.Atoi(v); err == nil {
					limit = x
				}
			}
			items, err := repo.List(ctx, limit)
			if err != nil {
				http.Error(w, "db error", http.StatusInternalServerError)
				return
			}
			out := make([]notificationResp, 0, len(items))
			for _, n := range items {
				out = append(out, notificationResp{
					ID:            n.ID,
					Recipient:     n.Recipient,
					Message:       n.Message,
					SendAt:        n.SendAt,
					Status:        n.Status,
					Attempt:       n.Attempt,
					NextAttemptAt: n.NextAttemptAt,
					CreatedAt:     n.CreatedAt,
				})
			}
			writeJSON(w, http.StatusOK, out)

		default:
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		}
	})

	mux.HandleFunc("/notify/", func(w http.ResponseWriter, r *http.Request) {
		applyCORS(w, r)
		if r.Method == http.MethodOptions {
			w.WriteHeader(http.StatusNoContent)
			return
		}

		idStr := strings.TrimPrefix(r.URL.Path, "/notify/")
		id, err := strconv.ParseInt(idStr, 10, 64)
		if err != nil || id <= 0 {
			http.Error(w, "invalid id", http.StatusBadRequest)
			return
		}

		switch r.Method {
		case http.MethodGet:
			n, err := repo.Get(ctx, id)
			if err != nil {
				if err == db.ErrNotFound {
					http.Error(w, "not found", http.StatusNotFound)
					return
				}
				http.Error(w, "db error", http.StatusInternalServerError)
				return
			}
			writeJSON(w, http.StatusOK, notificationResp{
				ID:            n.ID,
				Recipient:     n.Recipient,
				Message:       n.Message,
				SendAt:        n.SendAt,
				Status:        n.Status,
				Attempt:       n.Attempt,
				NextAttemptAt: n.NextAttemptAt,
				CreatedAt:     n.CreatedAt,
			})

		case http.MethodDelete:
			ok, err := repo.Cancel(ctx, id)
			if err != nil {
				http.Error(w, "db error", http.StatusInternalServerError)
				return
			}
			if !ok {
				http.Error(w, "cannot cancel (not found or already final)", http.StatusConflict)
				return
			}
			w.WriteHeader(http.StatusNoContent)

		default:
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		}
	})

	srv := &http.Server{
		Addr:              ":8081",
		Handler:           mux,
		ReadHeaderTimeout: 5 * time.Second,
	}

	go func() {
		<-ctx.Done()
		shCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = srv.Shutdown(shCtx)
	}()

	log.Println("api started on :8081")
	if err := srv.ListenAndServe(); err != nil && err != http.ErrServerClosed {
		log.Fatal(err)
	}
}

func applyCORS(w http.ResponseWriter, r *http.Request) {
	origin := r.Header.Get("Origin")
	if origin == "http://localhost:3000" {
		w.Header().Set("Access-Control-Allow-Origin", origin)
		w.Header().Set("Vary", "Origin")
		w.Header().Set("Access-Control-Allow-Methods", "GET,POST,DELETE,OPTIONS")
		w.Header().Set("Access-Control-Allow-Headers", "Content-Type")
	}
}

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}

func mustEnv(key string) string {
	v := os.Getenv(key)
	if v == "" {
		log.Fatalf("env %s is required", key)
	}
	return v
}
