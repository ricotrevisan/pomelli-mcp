# Pomelli Internal RPC Architecture Notes

Observed via redacted Chrome DevTools Protocol (`Network.enable`) traffic capture and inspection of Pomelli's public frontend Angular bundle (`2026-11-30`).

## 1. Core RPC Gateway (`LabsSageService`)

Pomelli's frontend communicates with an internal Google Labs gRPC-over-HTTP gateway:

- **Host:** `https://labssage-pa.clients6.google.com`
- **Service:** `google.internal.labs.sage.v1.LabsSageService`
- **URL pattern:** `POST /$rpc/google.internal.labs.sage.v1.LabsSageService/<Method>`
- **Wire format:** `Content-Type: application/json+protobuf` (Google JSPB — positional JSON arrays where protobuf field tag `N` maps to array index `N - 1`, and omitted fields are `null`).
- **Authentication:** Browser Google session cookies (`Cookie`), `Authorization: SAPISIDHASH ...`, `X-Goog-Api-Key`, `X-Goog-AuthUser`, plus `X-Goog-Encode-Response-If-Executable: base64`.

## 2. Real-Time Push Channel

Long-running creative/photoshoot/DNA jobs do not require client polling loops in the web UI — Pomelli subscribes to Google's Signaler push channel:

1. `POST https://signaler-pa.googleapis.com/punctual/v1/chooseServer`
2. `GET` / `POST https://signaler-pa.googleapis.com/punctual/multi-watch/channel`

When a server-side creative finishes rendering, Signaler notifies the Angular client, which then fetches the updated item via `LabsSageService/GetBusinessItems` and media metadata via `LabsSageService/GetResourceInfo`.

## 3. Data Model Summary (Live-Observed)

- **Account (`GetAccount`)**: Returns `[accountId, settingsTuple]` (including terms-acceptance timestamp and locale).
- **Business (`GetBusiness`)**: Returns `[businessId, accountId, statusEnum, createdMicros, updatedMicros, profileTuple]` containing brand name, overview, tagline, colors, fonts, values, aesthetic, and tone of voice.
- **BusinessItem (`ListBusinessItems` / `GetBusinessItems`)**: Unified entity table keyed by `(businessId, itemId)` with an `itemTypeEnum`:
  - Type `2`: Campaign (brief, child creative item IDs, typography/color layout specs)
  - Type `4`: Creative (headline, caption, image prompt, render timestamps, asset resource IDs)
- **Media (`GetResourceInfo`)**: Resolves 22-char resource IDs to MIME type (e.g. `image/png`) and storage flags.
- **Quotas (`GetLimitInfo`)**: Returns an array of integer limit/entitlement flags.

## 4. Complete RPC Surface (47 Methods)

See [pomelli-internal-openapi.yaml](./pomelli-internal-openapi.yaml) for the full OpenAPI 3.1.0 specification covering all 47 discovered methods across:
- Account & Quotas (7)
- Businesses & DNA (10)
- Business Items (5)
- Campaigns & Creatives (8)
- Photoshoot & Media (4)
- Brand Book (2)
- Agent (2)
- Integrations: Google Ads, GBP, Instagram, Composio (9)

## 5. Why `pomelli-mcp` Still Uses CDP (and Future Hybrid Option)

Because `labssage-pa.clients6.google.com` requires live Google session cookies, `SAPISIDHASH` signatures, and Web Application Attestation (`waa-pa.clients6.google.com/Waa/Create` + `Waa/Ping`), calling it from a standalone headless HTTP client without a real browser is fragile and breaks on session/attestation checks.

However, knowing the exact `LabsSageService` RPCs unlocks a clean **hybrid upgrade path** inside `pomelli-mcp`:
- Intercept `LabsSageService/GetBusiness`, `ListBusinessItems`, `GetBusinessItems`, and `GetLimitInfo` responses over CDP (or replay read-only calls inside the authenticated page context) to return **structured JSON** (exact hex colors, campaign IDs, creative captions, quota status, and Brand Book PDFs) without fragile DOM text scraping.

> **Disclaimer:** Unofficial research documentation for personal interoperability with your own authenticated session. Google Labs internal RPCs are unversioned and may change at any time.
