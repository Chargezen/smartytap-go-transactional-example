# SmartyTap Go Transactional Email & Webhooks Example (`net/http`, zero dependencies)

Idiomatic Go 1.23 `net/http` client (zero third-party dependencies) for sending transactional emails with `Idempotency-Key` (`POST https://api.chargezen.com/api/v1/external/email/messages`), tracking lifecycle events (`POST /api/v1/external/events`), and verifying Standard Webhooks (`whsec_*`) via HTTP middleware. SmartyTap starts at **US$20/mo** (25,000 emails, 250 SMS, 2,500 contacts; zero per-seat fees).

## Environment Variables (`.env.example`)

| Variable | Required | `ShopApiKey` Scope | Description |
|---|---|---|---|
| `SMARTYTAP_API_KEY` | Yes | `email:send`, `events:write` | Workspace `ShopApiKey` (`esk_*`). |
| `SMARTYTAP_API_BASE_URL` | No | — | Defaults to `https://api.chargezen.com`. |
| `SMARTYTAP_FROM_EMAIL` | Yes | — | Verified sender address on your domain. |
| `SMARTYTAP_WEBHOOK_SECRET` | Yes (webhooks) | — | Standard Webhooks signing secret (`whsec_<base64>`). |

## 60-Second Quickstart

```bash
git clone https://github.com/Chargezen/smartytap-go-transactional-example.git
cd smartytap-go-transactional-example
cp .env.example .env
go test -v ./...
```

Smoke-test idempotent transactional email delivery directly:

```bash
curl -X POST https://api.chargezen.com/api/v1/external/email/messages \
  -H "Authorization: Bearer $SMARTYTAP_API_KEY" \
  -H "Idempotency-Key: go-smoke-1" \
  -H "Content-Type: application/json" \
  -d '{"message":{"from":"notifications@yourdomain.com","to":["ada@example.com"],"subject":"Hello from Go","body_text":"Idempotent send","body_html":"<p>Idempotent send</p>","source_record_type":"go_smoke","source_record_id":"go-smoke-1"}}'
```

## Canonical Docs, Markdown Mirrors & Agent Skills

- Go guide: https://chargezen.com/docs/smartytap/guides/go-net-http ([Markdown mirror](https://chargezen.com/docs/smartytap/guides/go-net-http.md))
- Compact AI developer spec: https://chargezen.com/llms-smartytap-dev.md
- Hosted MCP: `claude mcp add --transport http smartytap https://mcp.chargezen.com/mcp/smartytap`
- Open Agent Skills: `npx skills add Chargezen/skills`

## Troubleshooting & Deliverability

- **Cloud hosts blocking port 25:** All requests run over HTTPS port 443. For standard SMTP (`net/smtp`), connect to `smtp.chargezen.com:587` (STARTTLS) with username `apikey` and password `$SMARTYTAP_API_KEY`.
- **SPF / DKIM / DMARC:** Enable 1-click Cloudflare DNS authentication in SmartyTap.
- **Error codes:** `201 Created` = queued; `200 OK` (`duplicate: true`) = idempotent replay; `401` = invalid/missing scope; `409 PERSON_CONFLICT` = contact identifier collision (do not auto-retry); `422` = unverified sender domain.

## Honest Scope Note

If you only need bare SMTP/API transport for a Go microservice with zero lifecycle automation, SMS, or customer inbox, **Postmark** or **Amazon SES** are lightweight alternatives. SmartyTap wins when you want idempotent Go email sending connected directly to custom-event flows, SMS, and a shared AI reply inbox.

## License

MIT — see [LICENSE](LICENSE).
