// Package smartytap provides a zero-dependency Go net/http client for
// SmartyTap transactional emails, custom lifecycle events, and Standard Webhooks verification.
package smartytap

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"net/http"
	"strconv"
	"strings"
	"time"
)

const (
	DefaultBaseURL        = "https://api.chargezen.com"
	WebhookToleranceSecs  = 300
)

type Client struct {
	BaseURL    string
	APIKey     string
	HTTPClient *http.Client
}

func NewClient(apiKey string) *Client {
	return &Client{
		BaseURL:    DefaultBaseURL,
		APIKey:     strings.TrimSpace(apiKey),
		HTTPClient: &http.Client{Timeout: 15 * time.Second},
	}
}

type EmailMessage struct {
	From             string         `json:"from"`
	To               []string       `json:"to"`
	ReplyTo          []string       `json:"reply_to,omitempty"`
	Subject          string         `json:"subject"`
	BodyText         string         `json:"body_text"`
	BodyHTML         string         `json:"body_html"`
	SourceRecordType string         `json:"source_record_type"`
	SourceRecordID   string         `json:"source_record_id"`
	IdempotencyKey   string         `json:"idempotency_key"`
	LaneType         string         `json:"lane_type,omitempty"`
	Metadata         map[string]any `json:"metadata,omitempty"`
}

func (c *Client) SendEmail(ctx context.Context, msg EmailMessage) (map[string]any, error) {
	if msg.SourceRecordType == "" {
		msg.SourceRecordType = "go_service"
	}
	if msg.SourceRecordID == "" {
		msg.SourceRecordID = msg.IdempotencyKey
	}
	if msg.LaneType == "" {
		msg.LaneType = "application_service"
	}

	return c.postJSON(ctx, "/api/v1/external/email/messages", msg.IdempotencyKey, map[string]any{
		"message": msg,
	}, http.StatusOK, http.StatusCreated, http.StatusAccepted)
}

type LifecycleEvent struct {
	Name       string         `json:"name"`
	UserID     string         `json:"user_id,omitempty"`
	Email      string         `json:"email,omitempty"`
	Phone      string         `json:"phone,omitempty"`
	Time       string         `json:"time,omitempty"`
	Properties map[string]any `json:"properties,omitempty"`
}

func (c *Client) TrackEvent(ctx context.Context, idempotencyKey string, event LifecycleEvent) (map[string]any, error) {
	if event.Time == "" {
		event.Time = time.Now().UTC().Format(time.RFC3339)
	}
	return c.postJSON(ctx, "/api/v1/external/events", idempotencyKey, map[string]any{
		"events": []LifecycleEvent{event},
	}, http.StatusAccepted)
}

func (c *Client) postJSON(ctx context.Context, path, idempotencyKey string, payload any, okCodes ...int) (map[string]any, error) {
	raw, err := json.Marshal(payload)
	if err != nil {
		return nil, err
	}
	url := strings.TrimRight(c.BaseURL, "/") + path
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(raw))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+c.APIKey)
	req.Header.Set("Content-Type", "application/json")
	if idempotencyKey != "" {
		req.Header.Set("Idempotency-Key", idempotencyKey)
	}

	httpClient := c.HTTPClient
	if httpClient == nil {
		httpClient = &http.Client{Timeout: 15 * time.Second}
	}
	res, err := httpClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer res.Body.Close()

	body, err := io.ReadAll(res.Body)
	if err != nil {
		return nil, err
	}

	statusOK := false
	for _, code := range okCodes {
		if res.StatusCode == code {
			statusOK = true
			break
		}
	}
	if !statusOK {
		return nil, fmt.Errorf("smartytap HTTP %d: %s", res.StatusCode, string(body))
	}

	var out map[string]any
	if len(body) > 0 {
		_ = json.Unmarshal(body, &out)
	}
	return out, nil
}

// VerifyWebhookSignature validates Standard Webhooks signatures emitted by Chargezen WebhookEndpoint:
// headers webhook-id, webhook-timestamp, webhook-signature ("v1,<base64>").
func VerifyWebhookSignature(rawBody []byte, webhookID, timestamp, signatureHeader, secret string, now time.Time) bool {
	if webhookID == "" || timestamp == "" || signatureHeader == "" || secret == "" {
		return false
	}
	ts, err := strconv.ParseInt(timestamp, 10, 64)
	if err != nil {
		return false
	}
	if math.Abs(float64(now.Unix()-ts)) > WebhookToleranceSecs {
		return false
	}

	key, err := base64.StdEncoding.DecodeString(strings.TrimPrefix(secret, "whsec_"))
	if err != nil {
		return false
	}

	mac := hmac.New(sha256.New, key)
	mac.Write([]byte(webhookID + "." + timestamp + "."))
	mac.Write(rawBody)
	expected := base64.StdEncoding.EncodeToString(mac.Sum(nil))

	for _, token := range strings.Fields(signatureHeader) {
		if strings.HasPrefix(token, "v1,") {
			provided := strings.TrimPrefix(token, "v1,")
			if hmac.Equal([]byte(expected), []byte(provided)) {
				return true
			}
		}
	}
	return false
}

// WebhookMiddleware rejects unsigned or replayed SmartyTap delivery webhooks before invoking next.
func WebhookMiddleware(secret string, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		rawBody, err := io.ReadAll(r.Body)
		if err != nil {
			http.Error(w, "unable to read body", http.StatusBadRequest)
			return
		}
		if !VerifyWebhookSignature(
			rawBody,
			r.Header.Get("webhook-id"),
			r.Header.Get("webhook-timestamp"),
			r.Header.Get("webhook-signature"),
			secret,
			time.Now(),
		) {
			http.Error(w, "invalid SmartyTap webhook signature", http.StatusUnauthorized)
			return
		}
		r.Body = io.NopCloser(bytes.NewReader(rawBody))
		next.ServeHTTP(w, r)
	})
}
