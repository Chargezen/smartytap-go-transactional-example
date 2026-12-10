# SmartyTap Go Transactional Email & Webhooks Example (`net/http`, zero dependencies)

Idiomatic Go 1.23 `net/http` client (no third-party dependencies) for sending transactional email with an idempotency key (`POST https://api.chargezen.com/v1/email/messages`), recording lifecycle events (`POST https://api.chargezen.com/v1/events`), and verifying Standard Webhooks (`whsec_*`) signatures in HTTP middleware. A runnable server in `cmd/example` uses all three. SmartyTap Starter is **US$20/mo** with 25,000 emails a month and unlimited contacts (see https://chargezen.com/pricing).

## Environment Variables (`.env.example`)

Create an API key in Chargezen under **Settings > API keys**. Its **key ID** (`ekid_...`) and **secret** (`esk_...`) are shown once; every request sends both.

| Variable | Required | API key scope | Description |
|---|---|---|---|
| `SMARTYTAP_KEY_ID` | Yes | — | The API key's key ID (`ekid_...`), sent as `X-Chargezen-Key-Id`. |
| `SMARTYTAP_API_KEY` | Yes | `email:send`, `events:write` | The API key's secret (`esk_...`), sent as `Authorization: Bearer`. |
| `SMARTYTAP_API_BASE_URL` | No | — | Defaults to `https://api.chargezen.com/v1`. |
| `SMARTYTAP_FROM_EMAIL` | Yes | — | Sender address on a domain the key is allowed to send from. |
| `SMARTYTAP_WEBHOOK_SECRET` | Yes (webhooks) | — | Standard Webhooks signing secret (`whsec_<base64>`), shown once when you add the endpoint under Settings > API keys > Webhooks. |
| `PORT` | No | — | Port for `cmd/example` (default `8080`). |

## 60-Second Quickstart

```bash
git clone https://github.com/Chargezen/smartytap-go-transactional-example.git
cd smartytap-go-transactional-example
cp .env.example .env
# Edit .env: SMARTYTAP_KEY_ID, SMARTYTAP_API_KEY and SMARTYTAP_FROM_EMAIL

go test ./...                                  # no API key needed: uses httptest servers
set -a; . ./.env; set +a                       # load .env into the environment
go run ./cmd/example                           # serves on :$PORT
```

Send a welcome email and record the `User signed up` event through the example server:

```bash
curl -X POST http://localhost:8080/signup \
  -H "Content-Type: application/json" \
  -d '{"user_id":"usr_42","email":"ada@example.com","name":"Ada"}'
```

The same email straight to the Chargezen API:

```bash
curl -X POST https://api.chargezen.com/v1/email/messages \
  -H "X-Chargezen-Key-Id: $SMARTYTAP_KEY_ID" \
  -H "Authorization: Bearer $SMARTYTAP_API_KEY" \
  -H "Content-Type: application/json" \
  -d '{"message":{"lane_type":"application_service","from":"notifications@yourdomain.com","to":["ada@example.com"],"subject":"Hello from Go","body_text":"Idempotent send","source_record_type":"go_smoke","source_record_id":"go-smoke-1","idempotency_key":"go-smoke-1"}}'
```

Using the package in your own service:

```go
client := smartytap.NewClient(os.Getenv("SMARTYTAP_KEY_ID"), os.Getenv("SMARTYTAP_API_KEY"))
res, err := client.SendEmail(ctx, smartytap.EmailMessage{
	From:           "notifications@yourdomain.com",
	To:             []string{"ada@example.com"},
	Subject:        "Welcome",
	BodyText:       "Your account is ready.",
	IdempotencyKey: "welcome-usr_42",
})
var apiErr *smartytap.APIError
if errors.As(err, &apiErr) {
	log.Printf("refused: HTTP %d %s %s", apiErr.StatusCode, apiErr.Code, apiErr.Message)
}
```

To receive webhooks, add an endpoint pointing at `https://<your-app>/webhooks/smartytap` under Settings > API keys > Webhooks, choose the `email.*` events you want, and put its secret in `SMARTYTAP_WEBHOOK_SECRET`. Each delivery is `{"id", "type", "timestamp", "data"}`; email events carry `data.email.{id, message_id, idempotency_key, from, to}`, and `email.bounced` adds `data.bounce.{type, reason}`. A retry carries the same `webhook-id`, so drop ids you already handled (the example keeps them in memory; use your database or Redis in production).

## Canonical Docs, Markdown Mirrors & Agent Skills

- Go guide: https://chargezen.com/docs/smartytap/guides/go-net-http ([Markdown mirror](https://chargezen.com/docs/smartytap/guides/go-net-http.md))
- Compact AI developer spec: https://chargezen.com/llms-smartytap-dev.md
- Hosted MCP: `claude mcp add --transport http smartytap https://mcp.chargezen.com/mcp/smartytap`
- Open Agent Skills: `npx skills add Chargezen/skills`

## Troubleshooting & Deliverability

- **`404 Not Found`:** the base URL must end in `/v1` (`https://api.chargezen.com/v1/email/messages`).
- **SMTP instead of HTTPS (`net/smtp`):** each workspace sends over SMTP through its own host, `smtp.<your-sending-domain>`, shown under Settings > API keys > "Use this key over SMTP" once the domain's `smtp` DNS record passes. Copy the host and port from that screen (port 465 uses TLS from the first byte, so dial with `tls.Dial`; 587 or 2525 with STARTTLS are listed there when offered). Username `apikey`, password = the key's secret.
- **SPF / DKIM / DMARC:** connect and authenticate your sending domain in Chargezen before high-volume sends.
- **Email responses (`/email/messages`):** `201` = queued; `200` = already sent with this `idempotency_key` (`duplicate: true`); `202` = held for approval; `422` = refused (for example a sender domain the key can't use or a `lane_type` it doesn't allow), body `{"error": "message"}`.
- **Event responses (`/events`):** `202` with `created_count` and `duplicate_count`; refusals are `{"error": {"code", "message", "failure"}}`, which `APIError` exposes as `Code`, `Message` and `Failure`.
- **`401`:** the key ID or secret is missing (`API_KEY_REQUIRED`) or wrong, revoked or expired (`API_KEY_INVALID`). Send both headers.
- **`403`:** the key lacks the scope (`API_KEY_SCOPE_REQUIRED`); give it `email:send` and `events:write` in Settings > API keys.
- **`409 PERSON_CONFLICT`:** only from `POST /v1/people` (not used here), when the email or phone belongs to another person. Don't retry automatically.

## Honest Scope Note

If you only need bare SMTP/API transport for a Go microservice with no lifecycle automation, SMS or customer inbox, **Postmark** or **Amazon SES** are lightweight alternatives. SmartyTap fits when you want idempotent email sending connected to custom-event flows, SMS and a shared reply inbox.

## License

MIT — see [LICENSE](LICENSE).
