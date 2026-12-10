package smartytap

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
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
	body := []byte(`{"type":"email.delivered","data":{"message_id":"msg_1"}}`)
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
