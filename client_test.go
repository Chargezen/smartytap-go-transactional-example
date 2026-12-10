package smartytap

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func signForTest(secret, id, ts string, body []byte) string {
	key, _ := base64.StdEncoding.DecodeString(strings.TrimPrefix(secret, "whsec_"))
	mac := hmac.New(sha256.New, key)
	mac.Write([]byte(id + "." + ts + "."))
	mac.Write(body)
	return "v1," + base64.StdEncoding.EncodeToString(mac.Sum(nil))
}

func TestVerifyWebhookSignature(t *testing.T) {
	secret := "whsec_" + base64.StdEncoding.EncodeToString([]byte("0123456789abcdef0123456789abcdef"))
	now := time.Unix(1765300010, 0)
	ts := "1765300000"
	body := []byte(`{"id":"email_event_1","type":"email.delivered","timestamp":"2025-12-09T17:06:40Z","data":{"email":{"id":1,"message_id":"<m1@example.com>","idempotency_key":"welcome-usr_42","from":"notifications@yourdomain.com","to":"ada@example.com"}}}`)
	sig := signForTest(secret, "evt_1", ts, body)

	if !VerifyWebhookSignature(body, "evt_1", ts, sig, secret, now) {
		t.Fatal("expected valid Standard Webhooks signature to pass")
	}
	if VerifyWebhookSignature([]byte(`{"type":"tampered"}`), "evt_1", ts, sig, secret, now) {
		t.Fatal("expected tampered body to fail")
	}
	if VerifyWebhookSignature(body, "evt_1", ts, sig, secret, time.Unix(1765300999, 0)) {
		t.Fatal("expected expired timestamp to fail")
	}
}

func TestWebhookMiddlewareRejectsUnsigned(t *testing.T) {
	secret := "whsec_" + base64.StdEncoding.EncodeToString([]byte("0123456789abcdef0123456789abcdef"))
	h := WebhookMiddleware(secret, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	req := httptest.NewRequest(http.MethodPost, "/webhooks/smartytap", strings.NewReader(`{}`))
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)

	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401, got %d", rec.Code)
	}
}

func TestSendEmailSendsKeyIDAndSecretToV1(t *testing.T) {
	var gotPath, gotKeyID, gotAuth string
	var gotBody map[string]map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.Path
		gotKeyID = r.Header.Get("X-Chargezen-Key-Id")
		gotAuth = r.Header.Get("Authorization")
		_ = json.NewDecoder(r.Body).Decode(&gotBody)
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusCreated)
		_, _ = w.Write([]byte(`{"created":true,"duplicate":false,"dispatched":true,"approval_required":false}`))
	}))
	defer srv.Close()

	c := NewClient("ekid_test", "esk_test")
	c.BaseURL = srv.URL + "/v1"
	res, err := c.SendEmail(context.Background(), EmailMessage{
		From:           "notifications@yourdomain.com",
		To:             []string{"ada@example.com"},
		Subject:        "Hi",
		BodyText:       "Hi",
		IdempotencyKey: "welcome-usr_42",
	})
	if err != nil {
		t.Fatal(err)
	}
	if gotPath != "/v1/email/messages" || gotKeyID != "ekid_test" || gotAuth != "Bearer esk_test" {
		t.Fatalf("unexpected request: path=%q key_id=%q auth=%q", gotPath, gotKeyID, gotAuth)
	}
	if gotBody["message"]["lane_type"] != "application_service" || gotBody["message"]["idempotency_key"] != "welcome-usr_42" {
		t.Fatalf("unexpected message: %v", gotBody["message"])
	}
	if res.Status != http.StatusCreated || !res.Created {
		t.Fatalf("unexpected result: %+v", res)
	}
}

func TestTrackEventReadsStructuredError(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/events" || r.Header.Get("Idempotency-Key") != "evt-1" {
			t.Errorf("unexpected request: %s idempotency=%q", r.URL.Path, r.Header.Get("Idempotency-Key"))
		}
		w.WriteHeader(http.StatusForbidden)
		_, _ = w.Write([]byte(`{"error":{"code":"API_KEY_SCOPE_REQUIRED","message":"No events:write","failure":"permanent"}}`))
	}))
	defer srv.Close()

	c := NewClient("ekid_test", "esk_test")
	c.BaseURL = srv.URL + "/v1"
	_, err := c.TrackEvent(context.Background(), "evt-1", LifecycleEvent{Name: "User signed up", UserID: "usr_42"})
	var apiErr *APIError
	if !errors.As(err, &apiErr) || apiErr.StatusCode != http.StatusForbidden || apiErr.Code != "API_KEY_SCOPE_REQUIRED" || apiErr.Failure != "permanent" {
		t.Fatalf("expected structured 403, got %v", err)
	}
}

func TestParseAPIErrorReadsEmailShape(t *testing.T) {
	apiErr := parseAPIError(http.StatusUnprocessableEntity, []byte(`{"error":"lane_type marketing is not allowed for this API key"}`))
	if apiErr.Code != "" || apiErr.Message != "lane_type marketing is not allowed for this API key" {
		t.Fatalf("unexpected: %+v", apiErr)
	}
}
