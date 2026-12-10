// Command example runs a small HTTP server on PORT that uses the smartytap package:
//
//	POST /signup            sends a welcome email and records a "User signed up" event
//	POST /webhooks/smartytap receives Chargezen webhooks, verified with WebhookMiddleware
//	GET  /health            answers {"status":"ok"}
//
// It reads its settings from the environment (see .env.example).
package main

import (
	"encoding/json"
	"log"
	"net/http"
	"os"
	"sync"
	"time"

	smartytap "github.com/Chargezen/smartytap-go-transactional-example"
)

type signupRequest struct {
	UserID string `json:"user_id"`
	Email  string `json:"email"`
	Name   string `json:"name"`
}

func main() {
	client := smartytap.NewClient(os.Getenv("SMARTYTAP_KEY_ID"), os.Getenv("SMARTYTAP_API_KEY"))
	if baseURL := os.Getenv("SMARTYTAP_API_BASE_URL"); baseURL != "" {
		client.BaseURL = baseURL
	}
	if client.KeyID == "" || client.Secret == "" {
		log.Fatal("set SMARTYTAP_KEY_ID and SMARTYTAP_API_KEY (both shown once in Chargezen Settings > API keys)")
	}
	from := os.Getenv("SMARTYTAP_FROM_EMAIL")
	webhookSecret := os.Getenv("SMARTYTAP_WEBHOOK_SECRET")
	port := os.Getenv("PORT")
	if port == "" {
		port = "8080"
	}

	mux := http.NewServeMux()
	mux.HandleFunc("GET /health", func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
	})
	mux.HandleFunc("POST /signup", func(w http.ResponseWriter, r *http.Request) {
		var in signupRequest
		if err := json.NewDecoder(r.Body).Decode(&in); err != nil || in.UserID == "" || in.Email == "" {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "send user_id and email"})
			return
		}
		if in.Name == "" {
			in.Name = "there"
		}
		key := "welcome-" + in.UserID
		sent, err := client.SendEmail(r.Context(), smartytap.EmailMessage{
			From:             from,
			To:               []string{in.Email},
			Subject:          "Welcome, " + in.Name,
			BodyText:         "Hi " + in.Name + ",\n\nYour account is ready.\n",
			SourceRecordType: "user_signup",
			SourceRecordID:   in.UserID,
			IdempotencyKey:   key,
		})
		if err != nil {
			writeJSON(w, http.StatusBadGateway, map[string]string{"error": err.Error()})
			return
		}
		event := smartytap.LifecycleEvent{Name: "User signed up", UserID: in.UserID, Email: in.Email}
		tracked, err := client.TrackEvent(r.Context(), "evt-"+key, event)
		if err != nil {
			writeJSON(w, http.StatusBadGateway, map[string]any{"email": sent, "event_error": err.Error()})
			return
		}
		writeJSON(w, http.StatusCreated, map[string]any{"email": sent, "events": tracked, "idempotency_key": key})
	})

	// Demo only: handled webhook ids live in memory, grow without bound and are lost on restart.
	// In production, keep them in your database or Redis for a few days.
	var mu sync.Mutex
	seen := map[string]bool{}
	webhook := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		id := r.Header.Get("webhook-id")
		mu.Lock()
		duplicate := seen[id]
		mu.Unlock()
		if duplicate {
			writeJSON(w, http.StatusOK, map[string]any{"received": true, "duplicate": true})
			return
		}
		// {"id", "type", "timestamp", "data"}; email events carry data.email.{id, message_id,
		// idempotency_key, from, to}, and email.bounced adds data.bounce.{type, reason}.
		var event struct {
			Type string `json:"type"`
			Data struct {
				Email struct {
					IdempotencyKey string `json:"idempotency_key"`
					To             string `json:"to"`
				} `json:"email"`
			} `json:"data"`
		}
		if err := json.NewDecoder(r.Body).Decode(&event); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid JSON"})
			return
		}
		mu.Lock()
		seen[id] = true
		mu.Unlock()
		log.Printf("webhook %s: %s to=%s idempotency_key=%s", id, event.Type, event.Data.Email.To, event.Data.Email.IdempotencyKey)
		writeJSON(w, http.StatusOK, map[string]any{"received": true, "type": event.Type})
	})
	mux.Handle("POST /webhooks/smartytap", smartytap.WebhookMiddleware(webhookSecret, webhook))

	server := &http.Server{Addr: ":" + port, Handler: mux, ReadHeaderTimeout: 10 * time.Second}
	log.Printf("listening on :%s", port)
	log.Fatal(server.ListenAndServe())
}

func writeJSON(w http.ResponseWriter, status int, body any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(body)
}
