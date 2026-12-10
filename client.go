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
	"net/http"
	"strconv"
	"strings"
	"time"
)

// DefaultBaseURL is the Chargezen public API. Request paths are relative to it.
const DefaultBaseURL = "https://api.chargezen.com/v1"

// WebhookToleranceSecs is how far webhook-timestamp may be from now, in seconds.
const WebhookToleranceSecs = 300

// MaxWebhookBodyBytes caps the body WebhookMiddleware reads.
const MaxWebhookBodyBytes = 1 << 20

// Client calls the Chargezen API with a workspace API key. Every request sends
// both parts of the key: KeyID (ekid_...) as X-Chargezen-Key-Id and Secret
// (esk_...) as Authorization: Bearer.
type Client struct {
	BaseURL    string
	KeyID      string
	Secret     string
	HTTPClient *http.Client
}

// NewClient returns a Client for the API key with this key ID and secret,
// both shown once in Chargezen Settings > API keys.
func NewClient(keyID, secret string) *Client {
	return &Client{
		BaseURL:    DefaultBaseURL,
		KeyID:      strings.TrimSpace(keyID),
		Secret:     strings.TrimSpace(secret),
		HTTPClient: &http.Client{Timeout: 15 * time.Second},
	}
}

// APIError is a refusal from the Chargezen API. Email refusals carry only a
// Message ({"error": "message"}); events and people refusals also carry a Code
// and Failure ({"error": {"code", "message", "failure"}}). Failure "permanent"
// means retrying the same request won't help.
type APIError struct {
	StatusCode int
	Code       string
	Message    string
	Failure    string
}

func (e *APIError) Error() string {
	if e.Code != "" {
		return fmt.Sprintf("chargezen HTTP %d %s: %s", e.StatusCode, e.Code, e.Message)
	}
	return fmt.Sprintf("chargezen HTTP %d: %s", e.StatusCode, e.Message)
}

func parseAPIError(status int, body []byte) *APIError {
	apiErr := &APIError{StatusCode: status, Message: strings.TrimSpace(string(body))}
	var envelope struct {
		Error json.RawMessage `json:"error"`
	}
	if json.Unmarshal(body, &envelope) != nil || len(envelope.Error) == 0 {
		return apiErr
	}
	var message string
	if json.Unmarshal(envelope.Error, &message) == nil {
		apiErr.Message = message
		return apiErr
	}
	var detail struct {
		Code    string `json:"code"`
		Message string `json:"message"`
		Failure string `json:"failure"`
	}
	if json.Unmarshal(envelope.Error, &detail) == nil {
		apiErr.Code, apiErr.Message, apiErr.Failure = detail.Code, detail.Message, detail.Failure
	}
	return apiErr
}

// EmailMessage is the message object of POST /email/messages.
type EmailMessage struct {
	LaneType         string         `json:"lane_type"`
	From             string         `json:"from,omitempty"`
	To               []string       `json:"to"`
	ReplyTo          []string       `json:"reply_to,omitempty"`
	Subject          string         `json:"subject"`
	BodyText         string         `json:"body_text,omitempty"`
	BodyHTML         string         `json:"body_html,omitempty"`
	SourceRecordType string         `json:"source_record_type"`
	SourceRecordID   string         `json:"source_record_id"`
	IdempotencyKey   string         `json:"idempotency_key,omitempty"`
	Metadata         map[string]any `json:"metadata,omitempty"`
}

// EmailResult is the body of a successful send. Status is the HTTP status:
// 201 queued, 200 already sent with this IdempotencyKey (Duplicate is true),
// 202 held for approval (ApprovalRequired is true).
type EmailResult struct {
	Status           int  `json:"-"`
	Created          bool `json:"created"`
	Duplicate        bool `json:"duplicate"`
	Dispatched       bool `json:"dispatched"`
	ApprovalRequired bool `json:"approval_required"`
}

// SendEmail sends one email. Resending with the same IdempotencyKey is safe:
// it returns the first send instead of sending again.
func (c *Client) SendEmail(ctx context.Context, msg EmailMessage) (*EmailResult, error) {
	if msg.LaneType == "" {
		msg.LaneType = "application_service"
	}
	if msg.SourceRecordType == "" {
		msg.SourceRecordType = "go_service"
	}
	if msg.SourceRecordID == "" {
		msg.SourceRecordID = msg.IdempotencyKey
	}

	var out EmailResult
	status, err := c.postJSON(ctx, "/email/messages", "", map[string]any{"message": msg}, &out,
		http.StatusOK, http.StatusCreated, http.StatusAccepted)
	if err != nil {
		return nil, err
	}
	out.Status = status
	return &out, nil
}

// LifecycleEvent is one event of POST /events. Name the person by UserID
// (your product's id for them), Email or Phone.
type LifecycleEvent struct {
	Name       string         `json:"name"`
	UserID     string         `json:"user_id,omitempty"`
	Email      string         `json:"email,omitempty"`
	Phone      string         `json:"phone,omitempty"`
	Time       string         `json:"time,omitempty"`
	Properties map[string]any `json:"properties,omitempty"`
}

// EventsResult is the body of a 202 from POST /events.
type EventsResult struct {
	CreatedCount   int `json:"created_count"`
	DuplicateCount int `json:"duplicate_count"`
}

// TrackEvent records one event. Flows that start on "Custom event" with this
// name run for the person. Repeating a request with the same idempotencyKey
// counts its events once.
func (c *Client) TrackEvent(ctx context.Context, idempotencyKey string, event LifecycleEvent) (*EventsResult, error) {
	if event.Time == "" {
		event.Time = time.Now().UTC().Format(time.RFC3339)
	}
	var out EventsResult
	if _, err := c.postJSON(ctx, "/events", idempotencyKey, map[string]any{
		"events": []LifecycleEvent{event},
	}, &out, http.StatusAccepted); err != nil {
		return nil, err
	}
	return &out, nil
}

func (c *Client) postJSON(ctx context.Context, path, idempotencyKey string, payload, out any, okCodes ...int) (int, error) {
	if c.KeyID == "" || c.Secret == "" {
		return 0, fmt.Errorf("smartytap: set both the key ID (ekid_...) and the secret (esk_...)")
	}
	raw, err := json.Marshal(payload)
	if err != nil {
		return 0, err
	}
	baseURL := c.BaseURL
	if baseURL == "" {
		baseURL = DefaultBaseURL
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, strings.TrimRight(baseURL, "/")+path, bytes.NewReader(raw))
	if err != nil {
		return 0, err
	}
	req.Header.Set("X-Chargezen-Key-Id", c.KeyID)
	req.Header.Set("Authorization", "Bearer "+c.Secret)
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
		return 0, err
	}
	defer res.Body.Close()

	body, err := io.ReadAll(res.Body)
	if err != nil {
		return res.StatusCode, err
	}

	for _, code := range okCodes {
		if res.StatusCode == code {
			if out != nil && len(body) > 0 {
				if err := json.Unmarshal(body, out); err != nil {
					return res.StatusCode, fmt.Errorf("smartytap: decoding HTTP %d response: %w", res.StatusCode, err)
				}
			}
			return res.StatusCode, nil
		}
	}
	return res.StatusCode, parseAPIError(res.StatusCode, body)
}

// VerifyWebhookSignature validates the Standard Webhooks signature of a Chargezen webhook delivery:
// headers webhook-id, webhook-timestamp, webhook-signature ("v1,<base64>").
func VerifyWebhookSignature(rawBody []byte, webhookID, timestamp, signatureHeader, secret string, now time.Time) bool {
	if webhookID == "" || timestamp == "" || signatureHeader == "" || secret == "" {
		return false
	}
	ts, err := strconv.ParseInt(timestamp, 10, 64)
	if err != nil {
		return false
	}
	age := now.Unix() - ts
	if age > WebhookToleranceSecs || age < -WebhookToleranceSecs {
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

// WebhookMiddleware rejects unsigned, tampered or stale webhook deliveries
// before invoking next. It does not drop repeats: a retry carries the same
// webhook-id, so record the ids you handled and skip ones you have seen.
func WebhookMiddleware(secret string, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		rawBody, err := io.ReadAll(http.MaxBytesReader(w, r.Body, MaxWebhookBodyBytes))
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
