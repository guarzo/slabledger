# SlabLedger API Reference

Base URL: `http://localhost:8081`

## Authentication

All auth middleware accepts either a session cookie (`session_id`) set by the OAuth flow, or an `Authorization: Bearer <LOCAL_API_TOKEN>` header when `LOCAL_API_TOKEN` is configured.

**Auth levels used in this document:**

| Level | Requirement |
|---|---|
| None | No authentication required |
| RequireAuth | Valid session cookie or Bearer token |
| RequireAdmin | RequireAuth + `is_admin` flag on user |
| RequireAPIKey | `Authorization: Bearer <PRICING_API_KEY>` header |

Rate limits: auth endpoints are limited to 10 req/s. The pricing API v1 is limited to 60 req/min.

---

## Authentication

### `GET /auth/google/login`

Auth: None

Initiates Google OAuth flow. Generates a CSRF state token, sets `oauth_state` cookie, and redirects to Google.

**Response:** `302 Found` → Google authorization URL

---

### `GET /auth/google/callback`

Auth: None (public OAuth redirect target)

Handles Google OAuth callback. Validates state, exchanges code for tokens, creates/retrieves user, sets `session_id` cookie.

**Query params:** `code` (string), `state` (string)

**Response:** `302 Found` → `/` on success, `/login?error=not_authorized` if not on allowlist

**Errors:** `400` invalid state / missing code; `302` → `/?error=oauth_failed` on provider errors

---

### `POST /api/auth/logout`

Auth: None (clears session)

Deletes the server-side session and clears the `session_id` cookie.

**Response:** `200 OK`
```json
{ "message": "Logged out successfully" }
```

---

### `GET /api/auth/user`

Auth: RequireAuth

Returns the currently authenticated user.

**Response:** `200 OK`
```json
{
  "id": 1,
  "username": "Jane Doe",
  "email": "jane@example.com",
  "avatar_url": "https://...",
  "is_admin": false,
  "last_login_at": "2025-01-01T00:00:00Z"
}
```

---

## Health & Status

### `GET /api/health`

Auth: None

Returns overall system health.

**Response:** `200 OK` (healthy) or `503 Service Unavailable` (degraded)
```json
{
  "status": "healthy",
  "timestamp": "2025-01-01T00:00:00Z",
  "providers": { "prices": true },
  "database": "healthy"
}
```

`database` is `"healthy"`, `"unhealthy: <reason>"`, or `"not configured"` when no
health checker is wired. Anything other than `"healthy"` — except `"not
configured"` — makes `status` `"degraded"` and the code `503`.

**Errors:** `405` method other than GET or HEAD

---

### `GET /api/v1/health`

Auth: None (Pricing API)

Returns pricing API status.

**Response:** `200 OK`
```json
{ "status": "ok", "version": "1.0.0" }
```

---

### `GET /api/admin/api-usage`

Auth: RequireAdmin

Returns API call statistics for all pricing providers.

**Response:** `200 OK`
```json
{
  "providers": [
    {
      "name": "doubleholo",
      "today": {
        "calls": 50,
        "limit": 1000,
        "remaining": 950,
        "successRate": 98.0,
        "avgLatencyMs": 220.5,
        "rateLimitHits": 0
      },
      "blocked": false,
      "lastCallAt": "2025-01-01T00:00:00Z"
    }
  ],
  "timestamp": "2025-01-01T00:00:00Z"
}
```

---

## Card Catalog

### `GET /api/cards/catalog`

Auth: RequireAuth

Searches the Card Ladder card catalog by query string.

**Query params:**
- `q` (string, required) — search query (card name, set, player, etc.)
- `limit` (int, optional, default 20, max 100) — results per page
- `page` (int, optional, default 0) — zero-based page index
- `condition` (string, optional) — filter by condition
- `set` (string, optional) — filter by set name
- `gradingCompany` (string, optional) — filter by grading company (e.g. `PSA`)
- `category` (string, optional) — filter by card category

**Response:** `200 OK`
```json
{
  "hits": [
    {
      "id": "cl-id-123",
      "gemRateId": "gem-123",
      "psaSpecId": 45678,
      "label": "Charizard",
      "player": "",
      "playerIndexId": "",
      "set": "Base Set",
      "year": "1999",
      "number": "4",
      "variation": "",
      "category": "Pokemon",
      "condition": "10",
      "gradingCompany": "PSA",
      "currentValue": 1200.00,
      "marketValue": 1195.00,
      "pop": 1420,
      "numSales": 12,
      "marketCap": 1704000.00,
      "score": 0.95,
      "weeklyPercentChange": 0.4,
      "monthlyPercentChange": -1.2,
      "quarterlyPercentChange": 3.8,
      "annualPercentChange": 11.5,
      "priceMovement": 5.0,
      "lastSoldDate": "2025-04-10",
      "slug": "1999-base-set-4-charizard",
      "keyCard": true,
      "image": "https://...",
      "ebayQuery": "1999 Pokemon Base Set Charizard PSA 10"
    }
  ],
  "totalHits": 1
}
```

**Errors:** `400` missing `q`; `500` search failed

`pop` and `marketCap` are nullable. `currentValue`, `marketValue`, and
`marketCap` are Card Ladder values in **dollars**, not cents — this endpoint
proxies the CL catalog rather than SlabLedger's own inventory.

---

## Price Hints

### `GET /api/price-hints`

Auth: RequireAdmin

Lists all saved price hints (manual provider ID overrides).

**Response:** `200 OK` — Array of `priceHintResponse`
```json
[
  {
    "cardName": "Charizard",
    "setName": "Base Set",
    "cardNumber": "4",
    "provider": "doubleholo",
    "externalId": "12345"
  }
]
```

---

### `POST /api/price-hints`

Auth: RequireAdmin

Saves a price hint (upserts).

**Body:**
```json
{
  "cardName": "Charizard",
  "setName": "Base Set",
  "cardNumber": "4",
  "provider": "doubleholo",
  "externalId": "12345"
}
```
`provider` must be `"doubleholo"`.

**Response:** `200 OK` — `{ "status": "ok" }`

**Errors:** `400` missing fields or invalid provider

---

### `DELETE /api/price-hints`

Auth: RequireAdmin

Deletes a price hint.

**Body:** Same as POST (minus `externalId`). All of `cardName`, `setName`, `cardNumber`, `provider` required.

**Response:** `200 OK` — `{ "status": "ok" }`

---

## Admin

### `GET /api/admin/allowlist`

Auth: RequireAdmin

Lists all email addresses in the access allowlist.

**Response:** `200 OK` — Array of `auth.AllowedEmail`

---

### `POST /api/admin/allowlist`

Auth: RequireAdmin

Adds an email address to the access allowlist.

**Body:**
```json
{ "email": "user@example.com", "notes": "Authorized by admin" }
```

**Response:** `201 Created` — `{ "status": "ok" }`

**Errors:** `400` invalid email format

---

### `DELETE /api/admin/allowlist/{email}`

Auth: RequireAdmin

Removes an email address from the allowlist.

**Path params:** `email` (URL-encoded email address)

**Response:** `200 OK` — `{ "status": "ok" }`

---

### `GET /api/admin/users`

Auth: RequireAdmin

Lists all registered users.

**Response:** `200 OK` — Array of user objects
```json
[
  {
    "id": 1,
    "username": "Jane Doe",
    "email": "jane@example.com",
    "avatar_url": "https://...",
    "is_admin": true,
    "last_login_at": "2025-01-01T00:00:00Z"
  }
]
```

---

### `GET /api/admin/backup`

Auth: RequireAdmin

Retained for compatibility; no longer produces a backup. Backups are managed by Supabase
(daily snapshots, PITR on Pro) — download a dump from the Supabase dashboard under
Database → Backups.

**Response:** `410 Gone` with a JSON error pointing at the Supabase dashboard.

---

### `GET /api/admin/metrics`

Auth: RequireAdmin

Returns timing metrics for tracked endpoints (sell-sheet, insights, capital-timeline, etc.).

**Response:** `200 OK` — timing store data

---

### `GET /api/admin/dh-tombstones/count`

Auth: RequireAdmin

Returns how many DH card tombstones are recorded. A tombstone marks a cert DH could not resolve to a card, suppressing repeat lookups.

**Response:** `200 OK`
```json
{ "count": 128 }
```

**Errors:** `503` DH tombstones not configured; `500` count failed

---

### `POST /api/admin/dh-tombstones/clear`

Auth: RequireAdmin

Clears every DH card tombstone so suppressed certs are retried on the next lookup.

**Body:** (empty)

**Response:** `200 OK`
```json
{ "cleared": 128 }
```

**Errors:** `503` DH tombstones not configured; `500` clear failed

---

### `GET /api/admin/pricing-diagnostics`

Auth: RequireAdmin

Returns pricing data quality diagnostics (coverage rates, match quality distribution, etc.).

**Response:** `200 OK` — `pricing.PricingDiagnostics` object

---

### `GET /api/admin/price-override-stats`

Auth: RequireAdmin

Returns aggregate statistics about price overrides and pending AI suggestions.

**Response:** `200 OK` — `PriceOverrideStats`
```json
{
  "totalUnsold": 120,
  "overrideCount": 15,
  "manualCount": 8,
  "costMarkupCount": 4,
  "aiAcceptedCount": 3,
  "pendingSuggestions": 7,
  "overrideTotalUsd": 4500.00,
  "suggestionTotalUsd": 2100.00
}
```

---

## Campaign CRUD

### `GET /api/campaigns`

Auth: RequireAuth

Lists campaigns.

**Query params:** `activeOnly=true` (optional, filters to pending/active only)

**Response:** `200 OK` — Array of `Campaign`
```json
[
  {
    "id": "uuid",
    "name": "Pokemon Base 2025 Q1",
    "sport": "pokemon",
    "yearRange": "1999-2000",
    "gradeRange": "9-10",
    "priceRange": "50-500",
    "clConfidence": "2.5-4",
    "buyTermsCLPct": 0.7,
    "dailySpendCapCents": 1000000,
    "inclusionList": "",
    "exclusionMode": false,
    "targetLanguages": ["english"],
    "subjectFilterMode": "Target",
    "subjects": [{ "id": 22210, "name": "Machamp" }],
    "deniedSpecs": [],
    "phase": "active",
    "psaSourcingFeeCents": 300,
    "ebayFeePct": 0.1235,
    "expectedFillRate": 80.0,
    "psaCampaignRequestId": "psa-req-1",
    "createdAt": "2025-01-01T00:00:00Z",
    "updatedAt": "2025-01-01T00:00:00Z",
    "kind": "standard"
  }
]
```

`kind` is derived at the HTTP layer (`"standard"` or `"external"`) and is not
persisted. `psaCampaignRequestId` is omitted when the campaign has no linked PSA
portal campaign. `targetLanguages` empty means an open net — the campaign buys
any language; the only accepted tokens are `"english"` and `"japanese"`.
`inclusionList` and `exclusionMode` are a **legacy write-only mirror** derived
from `subjects`/`subjectFilterMode` on every write and read by nothing; do not
build against them (`core_types.go:202-213`).

---

### `POST /api/campaigns`

Auth: RequireAuth

Creates a new campaign.

**Body:** `Campaign` object (id, createdAt, updatedAt are server-assigned)

**Response:** `201 Created` — `Campaign` object

**Errors:** `400` invalid data

---

### `GET /api/campaigns/{id}`

Auth: RequireAuth

Returns a single campaign.

**Path params:** `id` (string UUID)

**Response:** `200 OK` — `Campaign` object

**Errors:** `404` not found

---

### `PUT /api/campaigns/{id}`

Auth: RequireAuth

Updates a campaign. Full replacement.

**Path params:** `id` (string UUID)

**Query params:** `ifUnmodifiedSince` (optional, RFC3339) — the `updatedAt` of the
row this payload was built from. Supplying it makes the write conditional: the
row is written only if its stored `updated_at` still matches, so a
read-modify-write caller cannot overwrite a change it never saw. Omitting it
keeps the unconditional overwrite.

**Body:** `Campaign` object

**Response:** `200 OK` — updated `Campaign`

**Errors:** `400` invalid data or unparseable `ifUnmodifiedSince`; `404` not
found; `409` the row changed since `ifUnmodifiedSince` (nothing was written —
re-read and retry)

---

### `DELETE /api/campaigns/{id}`

Auth: RequireAuth

Deletes a campaign.

**Path params:** `id` (string UUID)

**Response:** `204 No Content`

**Errors:** `404` not found

---

## Campaign Purchases

### `GET /api/campaigns/{id}/purchases`

Auth: RequireAuth

Lists purchases for a campaign (paginated).

**Path params:** `id` (campaign UUID)

**Query params:** `limit` (int, default 100), `offset` (int, default 0)

**Response:** `200 OK` — Array of `Purchase`
```json
[
  {
    "id": "uuid",
    "campaignId": "uuid",
    "cardName": "Charizard",
    "certNumber": "12345678",
    "cardNumber": "4",
    "setName": "Base Set",
    "grader": "PSA",
    "gradeValue": 10,
    "clValueCents": 120000,
    "buyCostCents": 84000,
    "psaSourcingFeeCents": 300,
    "population": 150,
    "purchaseDate": "2025-01-01",
    "snapshotStatus": "pending",
    "overridePriceCents": 0,
    "aiSuggestedPriceCents": 0,
    "dhUnlistedDetectedAt": null,
    "createdAt": "2025-01-01T00:00:00Z",
    "updatedAt": "2025-01-01T00:00:00Z"
  }
]
```

`dhUnlistedDetectedAt` is set by the DH reconciler when an item appears deleted on DH (drives the "unlisted on DH" inventory badge); cleared automatically on successful re-list.

---

### `POST /api/campaigns/{id}/purchases`

Auth: RequireAuth

Creates a new purchase manually.

**Path params:** `id` (campaign UUID)

**Body:** `Purchase` object (id, campaignId, createdAt, updatedAt server-assigned)

**Response:** `201 Created` — `Purchase` object

**Errors:** `400` invalid data; `409` cert number already exists

---

### `POST /api/campaigns/{id}/purchases/quick-add`

Auth: RequireAuth

Creates a purchase by cert number lookup (fetches card metadata automatically).

**Path params:** `id` (campaign UUID)

**Body:**
```json
{
  "certNumber": "12345678",
  "buyCostCents": 84000,
  "clValueCents": 120000,
  "purchaseDate": "2025-01-15"
}
```
`clValueCents` and `purchaseDate` are optional.

**Response:** `201 Created` — `Purchase` object

**Errors:** `400` quick-add failed; `404` campaign not found; `409` cert number already exists

---

### `DELETE /api/campaigns/{id}/purchases/{purchaseId}`

Auth: RequireAuth

Deletes local purchase tracking and associated sales. Verifies the purchase belongs to the campaign; does not delist or call DH.

If only retryable failed existing-target listing PATCH attempts for this exact purchase block deletion, returns `409 failed_listing_delete_confirmation_required`. After displaying the failed-listing warning, send `?confirmFailedListing=true` to acknowledge possible remaining DH exposure. The server rechecks **every** matching open attempt under purchase/cert ownership, marks eligible attempts `abandoned` (original outcome unknown), clears retry permission and deletes locally in one transaction. Other attempt kinds, receipts and financial/return obligations cannot use this exception. No acknowledgement is needed for an ordinary unblocked delete.

**Path params:** `id` (campaign UUID), `purchaseId` (purchase UUID)

**Response:** `204 No Content`

**Errors:** `403` purchase belongs to different campaign; `404` not found; `409` listing warning needs acknowledgement or another mutation/financial obligation remains unresolved

---

### `POST /api/admin/purchases/{purchaseId}/dh-recovery/{action}`

Auth: RequireAdmin. Body: `{"confirm":true}`; additional fields are rejected.

Local-only recovery of two retained inventory shapes:
- `relink-returned`: an unlinked row adopts the target of its latest same-cert/grader, detached, completed and listing-authorized return, as `listed` / `matched`. The caller cannot supply a target; historical return evidence is unchanged.
- `release-void`: an in-stock linked row with an exact stranded unkeyed void abandons that attempt as **original provider outcome unknown**, clears its sale-conflict flag/timestamp and becomes `in_stock` / `matched`, preserving its target.

Both require received inventory and no local sale, unresolved return, foreign target owner or other open mutation. Receipt-bearing financial attempts and unsupported shapes remain blocked. Recovery, admin-identity audit event and settlement watermark share one transaction. No DH call, listing, sale or deletion is performed. A confirmed recovery is not proof that an earlier provider operation succeeded.

**Response:** `204 No Content`. **Errors:** `400` invalid confirmation/body; `401` unauthenticated; `403` non-admin; `404` missing purchase; `409` unsupported/unsafe shape (`dh_recovery_blocked` or another retained-guard conflict code); `503` not configured; `500` database failure (rolled back).

---

## Campaign Sales

### `GET /api/campaigns/{id}/sales`

Auth: RequireAuth

Lists sales for a campaign (paginated).

**Path params:** `id` (campaign UUID)

**Query params:** `limit` (int, default 100), `offset` (int, default 0)

**Response:** `200 OK` — Array of `Sale`
```json
[
  {
    "id": "uuid",
    "purchaseId": "uuid",
    "saleChannel": "ebay",
    "salePriceCents": 130000,
    "saleFeeCents": 16055,
    "saleDate": "2025-02-01",
    "daysToSell": 31,
    "netProfitCents": 29645,
    "orderId": "dh-order-1",
    "originalListPriceCents": 145000,
    "priceReductions": 2,
    "daysListed": 28,
    "soldAtAskingPrice": false,
    "wasCracked": false,
    "forcedLiquidation": false,
    "saleReason": "discretionary",
    "clValueAtSaleCents": 128000,
    "channelFeePctAtSale": 0.1235,
    "lastSoldCents": 131000,
    "lowestListCents": 139900,
    "conservativeCents": 120000,
    "medianCents": 129500,
    "midPriceCents": 133000,
    "lastSoldDate": "2025-01-28",
    "activeListings": 14,
    "salesLast30d": 6,
    "trend30d": -0.03,
    "snapshotDate": "2025-02-01",
    "createdAt": "2025-02-01T00:00:00Z",
    "updatedAt": "2025-02-01T00:00:00Z"
  }
]
```

Only `id`, `purchaseId`, `saleChannel`, `salePriceCents`, `saleFeeCents`,
`saleDate`, `daysToSell`, `netProfitCents`, `forcedLiquidation`, `createdAt`,
and `updatedAt` are always present; every other field is `omitempty` and absent
at its zero value. `saleReason` is one of `discretionary`, `invoice_pressure`,
`aging_policy`, `bulk_lot`, `show_clearout` — frozen at sale-creation time.

`lastSoldCents` through `snapshotDate` are the embedded `MarketSnapshotData`
market snapshot at sale time (best-effort, may be entirely absent). Its
`snapshotJSON`, `confidence`, `sourceCountRaw`, and `marketDataObserved` fields
are `json:"-"` and never appear on the wire (`core_types.go:117-136`).

`clValueAtSaleCents` and `channelFeePctAtSale` freeze the values in effect at
sale time and use **different unknown encodings**, mirroring the columns:
`cl_value_at_sale_cents` is non-null, so a recorded `0` is ambiguous for sales
predating migration 000022 (genuinely zero vs never recorded);
`channel_fee_pct_at_sale` is nullable, so its absence is unambiguous
(`core_types.go:496-507`).

---

### `POST /api/campaigns/{id}/sales`

Auth: RequireAuth

Records a sale for a purchase within this campaign. Computes `netProfitCents`, `daysToSell`, and `saleFeeCents` automatically.

**Path params:** `id` (campaign UUID)

**Body:** `Sale` object — required: `purchaseId`, `saleChannel`, `salePriceCents`, `saleDate`

Valid `saleChannel` values: `ebay`, `website`, `inperson`, `tcgplayer`, `local`, `other`, `gamestop`, `cardshow`, `doubleholo`

Optional `saleReason` (one of `discretionary`, `invoice_pressure`, `aging_policy`, `bulk_lot`, `show_clearout`); omit to let the server derive a default (from `forced_liquidation`/channel heuristics). Sending `saleReason: ""` is equivalent to omitting it.

**Response:** `201 Created` — `Sale` object (may include `warnings` array)

**Errors:** `400` invalid data or purchase belongs to different campaign; `404` purchase or campaign not found; `409` sale already exists for this purchase

---

### `PATCH /api/campaigns/{id}/sales/{saleID}`

Auth: RequireAuth

Updates the `saleReason` on an existing sale record (e.g. correcting a
misclassified reason after the fact).

**Path params:** `id` (campaign UUID), `saleID` (sale UUID)

**Body:**
```json
{ "saleReason": "aging_policy" }
```

`saleReason` must be one of `discretionary`, `invoice_pressure`, `aging_policy`, `bulk_lot`, `show_clearout` (or `""`).

**Response:** `204 No Content`

**Errors:** `400` invalid `saleReason` value; `404` sale not found

---

### `DELETE /api/campaigns/{id}/purchases/{purchaseId}/sale`

Auth: RequireAuth

Deletes the sale recorded against a purchase, returning the purchase to unsold. The purchase must belong to the named campaign.

**Path params:** `id` (campaign UUID), `purchaseId` (purchase UUID)

**Query params:** `expectedSaleId` (optional). When set, the un-sell succeeds only if the purchase's current sale has this id; otherwise it returns `409` `sale_precondition_failed` and deletes nothing.

**Response:** `204 No Content`

**Errors:** `400` missing path param; `403` purchase does not belong to this campaign; `404` purchase not found, or no sale recorded for this purchase; `409` unresolved return/DH mutation prevents deletion, or the current sale is not `expectedSaleId`; `500` internal error

This remains the ordinary local/off-platform un-sell path. It does not authorize
reversing a DH/eBay external sale. Cert Intake uses the confirmed-return endpoint
below. An uncertain remote void may leave a durable DH fence even when local
un-sell succeeds.

---

### `GET /api/purchases/{purchaseId}/confirmed-return`

Auth: authenticated user required. Missing authentication middleware fails closed
with `503`; a missing user receives `401`.

Reads durable recovery state without returning or listing inventory. The JSON
projection contains:

- `operation`: nullable server episode with `id`, captured purchase/target/cert,
  nullable captured `expectedSaleId`, `state` (`pending`, `conflicted`,
  `completed`), returned order identity, timestamps and optional `lastError`
  (`code`, `message`, `phase`) / observed receipt.
- `expectedSaleId`: current local sale ID, or explicit `null`.
- `awaitingListing`: returned stock still requires an explicit authenticated List.
- `failedListingDeleteAllowed` (optional bool): only failed listing attempts block local Delete; show the DH-exposure warning before acknowledging. Advisory only; DELETE rechecks current state.
- `precedingAttempt`: nullable unresolved DH mutation with safe ID/kind/phase. Optional
  `retryable: true` permits an explicit retry of the same approved listing PATCH;
  it does not permit price changes or replay of other mutations.
- `purchase` and `sale`: current objects; sale idempotency keys are omitted.
- `outcome`: optional result classification.

Server idempotency keys and private request identities are never exposed.

### `GET /api/purchases/{purchaseId}/dh-sale-check`

Auth: same fail-closed requirements as the confirmed-return state endpoint.
This on-demand, read-only check uses the **stored** purchase inventory ID, cert and
grader; query parameters and request bodies are rejected with `400` instead
of accepting a client-selected target. It reads durable sale,
return-episode and open-attempt state, checks the exact inventory ID and cert at
DH across all pages, then re-reads durable state. It never returns inventory,
settles an attempt, or lists a slab.

**Response:** `200 OK` — `{ "status": "sold", "resolvable": true,
"reason": "", "target": { "dhInventoryId": 147840,
"certNumber": "160944741", "grader": "PSA" } }`. Status is `sold`,
`in_stock` or `listed` when safely observed; it is empty when no provider read
was possible or durable state changed. `resolvable` is false for a recorded
local sale, an unlinked/incomplete target, an open attempt, any retained return
episode (including a completed episode whose null-sale POST would replay), a
non-sold status or a change during the check. `reason` is a stable diagnostic:
`local_sale_present`, `target_unavailable`, `mutation_pending`,
`return_episode_exists`, `not_sold` or `state_changed`. The `target` contains
only the purchase identity, never sale details, keys or return receipts.

**Errors:** `400` query parameters/body; `401` missing user; `404` purchase absent; `409` unknown provider
status; `502` provider/read uncertainty; `503` unconfigured authentication,
coordination or DH capability. Error JSON follows the confirmed-return format.
A `sold` observation is not proof of sale attribution and is **not** authority
to skip POST's captured-target, return-episode, mutation and listing guards.

### `POST /api/purchases/{purchaseId}/confirm-return`

Auth: same fail-closed requirements as the state endpoint.

Confirms the exact slab is physically received and its refund/return is resolved.
The server selects the current source and exact DH target. Unlinked local sales
use local un-sell; supported off-platform sales use the guarded legacy void path;
external sales use DH return-to-stock. This endpoint does **not** list inventory.

**Body:**
```json
{
  "returnConfirmed": true,
  "expectedSaleId": null,
  "expectedTarget": { "dhInventoryId": 147840, "certNumber": "160944741", "grader": "PSA" }
}
```

`expectedSaleId` is mandatory, including explicit `null` for already-unsold
recovery. Use the sale ID from the initial durable read otherwise. A new external
return requires `expectedTarget` from that same read; the server compares it inside
mutation ownership before preparing any DH operation. Do not replace the captured
sale or target with a changed value from the pre-POST fresh read: rescan instead.
Optional `operationId` identifies a server episode obtained from state; retry its
captured sale and target unchanged. Older clients without `expectedTarget` fail
closed for new external returns with a reload/update response; established operation
retries and local/off-platform un-sell retain their existing contracts. Client-selected
keys, unknown fields and nonliteral confirmation are rejected. Request bodies are
limited to 4096 bytes.

**Response:** `200 OK` — the state projection above. Outcomes include `local`,
`legacy_void`, `no_return_required`, `completed`, and `completed_replay`.
Completed duplicate requests are historical no-ops, not a new return of a later
sale. A new episode requires a different persisted local sale. Successful external
return retains an awaiting-explicit-listing hold and historical order suppression.

**Errors:** `400` invalid body; `401` missing user; `404` purchase absent; `409`
sale/target precondition, permanent return conflict or preceding unresolved
mutation; `502` uncertain failure; `503` unavailable coordination/authentication or
provider availability. Definitive upstream rejections preserve their status and
bounded code/message. Error JSON is `{ "error": "message", "code": "code" }`.
Read state after an uncertain response; do not infer completion from a timeout or
an inventory GET alone.

### `POST /api/purchases/{purchaseId}/list-on-dh`

Uses the existing committed-price listing controls. For returned stock, an
explicit authenticated request must validate received status, positive committed
price, current sale and pause settings before releasing the exact retained hold.
Automatic scans, price sync and schedulers cannot release it. Listing never
implicitly returns a sold item.

---

### `POST /api/campaigns/{id}/sales/bulk`

Auth: RequireAuth

Creates multiple sales in one request.

**Path params:** `id` (campaign UUID)

**Body:**
```json
{
  "saleChannel": "ebay",
  "saleDate": "2025-02-01",
  "items": [
    { "purchaseId": "uuid", "salePriceCents": 130000, "saleReason": "bulk_lot" }
  ]
}
```

Per-item optional fields (all in `items[]`, mirroring the single-sale endpoint): `originalListPriceCents`, `priceReductions`, `daysListed`, `saleReason`. `saleReason` follows the same omit-when-default rule as the single-sale endpoint.

**Response:** `201 Created` — `BulkSaleResult`
```json
{
  "created": 5,
  "failed": 0,
  "errors": []
}
```

---

### `GET /api/portfolio/analysis`

Auth: RequireAuth

Returns cross-campaign portfolio analysis. **Query params:** `since` (optional, `YYYY-MM-DD`).

**Response:** `200 OK` — `portfolio.AnalysisResponse`. Each `campaigns[]` entry (`CampaignAnalysis`) includes, in addition to the existing `bpclAtBuy`/`weeklyFill`/`inScopeByGrade`:

- `pnlByConfidenceBuy` — array of cohort rows aggregating P&L and provenance
  averages by `(CL confidence at purchase) × (buy cost as % of CL at
  purchase)`, using the frozen `*_at_purchase` snapshot columns (migration
  000022). Sorted by confidence bucket then buy-terms bucket, `"unknown"`
  last.
- `pnl.byReason` — map keyed by `saleReason` (`discretionary`,
  `invoice_pressure`, `aging_policy`, `bulk_lot`, `show_clearout`) to a
  `PNLBlock` (`soldCount`, `revenueCents`, `netProfitCents`, `roiPct`). All
  five keys are always present, even with zero sales. Sales with an empty/
  legacy `saleReason` are excluded from this map but still counted in the
  existing `pnl.discretionary`/`pnl.forced` split.

Imported historical purchases/sales that predate migration 000022 (or were
imported without a market-data source) will have `null`/absent
`*_at_purchase` and `*_at_sale` fields; these values are **record-time
proxies** captured at import/purchase/sale time, not live market data — treat
them as directional signal, not authoritative pricing.

---


## Campaign Analytics

### `GET /api/campaigns/{id}/pnl`

Auth: RequireAuth

Returns overall P&L summary for a campaign.

**Response:** `200 OK` — `CampaignPNL`
```json
{
  "campaignId": "uuid",
  "totalSpendCents": 840000,
  "totalRevenueCents": 1300000,
  "totalFeesCents": 160550,
  "netProfitCents": 296450,
  "roi": 0.352,
  "avgDaysToSell": 28.5,
  "totalPurchases": 10,
  "totalSold": 7,
  "totalUnsold": 3,
  "sellThroughPct": 0.7
}
```

---

### `GET /api/campaigns/{id}/pnl-by-channel`

Auth: RequireAuth

Returns P&L broken down by sale channel.

**Response:** `200 OK` — Array of `ChannelPNL`
```json
[
  {
    "channel": "ebay",
    "saleCount": 5,
    "revenueCents": 900000,
    "feesCents": 111150,
    "netProfitCents": 200000,
    "avgDaysToSell": 22.0
  }
]
```

---

### `GET /api/campaigns/{id}/fill-rate`

Auth: RequireAuth

Returns daily spend vs daily cap over a window.

**Query params:** `days` (int, default 30, max 365)

**Response:** `200 OK` — Array of daily spend rows. Monetary values are USD, not cents.
```json
[
  {
    "date": "2025-01-15",
    "spendUSD": 840.00,
    "capUSD": 10000.00,
    "fillRatePct": 0.084,
    "purchaseCount": 1
  }
]
```

`capUSD` reflects the campaign's current daily cap, applied to every day in the window; no per-day historical cap is stored.

---

### `GET /api/campaigns/{id}/days-to-sell`

Auth: RequireAuth

Returns a histogram of days-to-sell for sold cards.

**Response:** `200 OK` — Array of `DaysToSellBucket`
```json
[
  { "label": "0-7", "min": 0, "max": 7, "count": 2 },
  { "label": "8-14", "min": 8, "max": 14, "count": 3 }
]
```

---

### `GET /api/campaigns/{id}/inventory`

Auth: RequireAuth

Returns unsold inventory with aging data and market signals.

**Response:** `200 OK` — Array of `AgingItem`
```json
[
  {
    "purchase": { ...Purchase... },
    "daysHeld": 45,
    "campaignName": "Pokemon Base 2025 Q1",
    "signal": {
      "cardName": "Charizard",
      "certNumber": "12345678",
      "grade": 10,
      "clValueCents": 120000,
      "lastSoldCents": 135000,
      "deltaPct": 0.125,
      "direction": "rising",
      "recommendation": "List on eBay"
    }
  }
]
```

---

### `GET /api/campaigns/{id}/tuning`

Auth: RequireAuth

Returns parameter tuning recommendations for a campaign (buy terms, fee rates, etc.).

**Response:** `200 OK` — campaign tuning data object

**Errors:** `404` campaign not found

---

### `GET /api/campaigns/{id}/expected-values`

Auth: RequireAuth

Returns expected value calculations for unsold inventory.

**Response:** `200 OK` — expected value portfolio object

---

### `POST /api/campaigns/{id}/evaluate-purchase`

Auth: RequireAuth

Evaluates a hypothetical purchase decision.

**Body:**
```json
{
  "cardName": "Charizard",
  "grade": 10,
  "buyCostCents": 84000
}
```

**Response:** `200 OK` — evaluation result with EV, margin, recommendation

**Errors:** `400` missing/invalid fields; `404` campaign not found

---

### `GET /api/campaigns/{id}/activation-checklist`

Auth: RequireAuth

Returns a pre-activation checklist for a campaign (configuration completeness, fee settings, etc.).

**Response:** `200 OK` — `ActivationChecklist`
```json
{
  "campaignId": "uuid",
  "campaignName": "Pokemon Base 2025 Q1",
  "allPassed": true,
  "checks": [
    { "name": "Buy Terms Set", "passed": true, "message": "buyTermsCLPct = 0.70" }
  ],
  "warnings": []
}
```

**Errors:** `404` campaign not found

---

### `GET /api/campaigns/{id}/projections`

Auth: RequireAuth

Runs a Monte Carlo projection for campaign outcomes.

**Response:** `200 OK` — projection result with percentile scenarios

**Errors:** `404` campaign not found

---

## Global Purchases

### `POST /api/purchases/import-psa`

Auth: RequireAuth

Imports purchases from a PSA communication spreadsheet CSV.

**Body:** `multipart/form-data` — `file` field (CSV, max 10MB)

Required columns (auto-detected in first 6 rows): `cert number`, `listing title`, `grade`

Optional columns: `price paid`, `date` (M/D/YYYY), `invoice date`, `was refunded?`, `front image url`, `back image url`

**Response:** `200 OK` — `PSAImportResult`
```json
{
  "allocated": 8,
  "updated": 2,
  "refunded": 0,
  "unmatched": 1,
  "certEnrichmentPending": 3,
  "results": [...]
}
```

---

### `POST /api/purchases/import-external`

Auth: RequireAuth

Imports purchases from a Shopify product export CSV.

**Body:** `multipart/form-data` — `file` field (CSV, max 10MB)

Required CSV columns: `handle`, `title`. PSA cert extracted from `cert number`, `cert`, or `sku` (PSA-XXXXX pattern).

**Response:** `200 OK` — `ExternalImportResult`
```json
{
  "imported": 12,
  "skipped": 3,
  "updated": 2,
  "failed": 0,
  "errors": [{ "row": 7, "error": "missing title" }],
  "results": [
    { "certNumber": "12345678", "status": "imported", "cardName": "Charizard" }
  ]
}
```

`errors` and `results` are both `omitempty`. `errors` carries one
`{row, error}` entry per rejected CSV row. `row` is 1-based over the **data
rows**, excluding the header line — so `row: 7` is the 7th data row, the 8th
line of the file (`csvimport/service_import_external.go:73`).

---

### `POST /api/purchases/import-certs`

Auth: RequireAuth

Imports purchases by cert number list (fetches card metadata via PSA API).
Receipt enrolls new cards for the DH push scheduler, but import does not
publish DH listings. Listing follows an operator-reviewed price.

**Body:**
```json
{ "certNumbers": ["12345678", "87654321"] }
```

**Response:** `200 OK` — `CertImportResult`
```json
{
  "imported": 2,
  "alreadyExisted": 0,
  "soldExisting": 1,
  "failed": 0,
  "errors": [],
  "soldItems": [
    { "certNumber": "12345678", "purchaseId": "abc", "cardName": "Charizard", "campaignId": "xyz" }
  ]
}
```

---

### `GET /api/sales/by-cert/{certNumber}`

Auth: RequireAuth

Read-only lookup of a PSA purchase by cert number, with its sale if one exists. Lets the UI find a sold card to un-sell it. Money is in cents.

Response `200`:

```json
{
  "purchase": { "id": "abc", "campaignId": "xyz", "cardName": "Charizard", "certNumber": "12345678", "setName": "Base Set", "gradeValue": 9 },
  "sale": { "id": "s1", "saleChannel": "local", "saleDate": "2026-08-09", "salePriceCents": 8500 }
}
```

`sale` is `null` when the card is unsold. `404` when no PSA purchase has that cert; `400` on an empty cert.

---

### `POST /api/sales/import-certs`

Auth: RequireAuth

Accepts a batch of `(certNumber, theirCompCents)` pairs captured at a card show (see the itemized-sales skill), applies the batch's negotiated percentage, matches each cert against unsold inventory, and returns categorized results for review before confirmation. Preview only — no sale records are created. Unlike `POST /api/purchases/import-certs` above, this endpoint does not create purchases; it previews **sales** against purchases that already exist.

**Body:**
```json
{
  "saleDate": "2026-08-09",
  "saleChannel": "local",
  "negotiatedPct": 0.85,
  "totalReceivedCents": 850000,
  "items": [
    { "certNumber": "12345678", "theirCompCents": 100000 }
  ]
}
```

**Response:** `200 OK` — `CertSaleImportResult`
```json
{
  "matched": [
    {
      "certNumber": "12345678",
      "purchaseId": "uuid",
      "campaignId": "uuid",
      "cardName": "Charizard",
      "theirCompCents": 100000,
      "salePriceCents": 85000,
      "saleFeeCents": 0,
      "clValueCents": 90000,
      "buyCostCents": 60000,
      "netProfitCents": 25000
    }
  ],
  "alreadySold": [],
  "notFound": [],
  "computedTotalCents": 85000,
  "reconcileDeltaCents": 0,
  "nearDuplicateCerts": []
}
```

**Errors:** `400` no items provided or invalid JSON; `503` import service not configured

---

### `POST /api/sales/import-certs/confirm`

Auth: RequireAuth

Accepts confirmed matches from the itemized cert-sale preview and creates sale records via the same `ConfirmOrdersSales` path used by `POST /api/purchases/import-orders/confirm`. Kept as a separate route because this batch never touched a CSV, so "import-orders" is the wrong noun for it.

**Body:** Array of `OrdersConfirmItem`
```json
[
  {
    "purchaseId": "uuid",
    "saleChannel": "local",
    "saleDate": "2026-08-09",
    "salePriceCents": 85000,
    "theirCompCents": 100000,
    "priceSource": "itemized"
  }
]
```

**Response:** `200 OK` — `BulkSaleResult`
```json
{
  "created": 1,
  "failed": 0,
  "errors": []
}
```

**Errors:** `400` no items provided or invalid JSON; `503` import service not configured

---

### `PATCH /api/purchases/{purchaseId}/campaign`

Auth: RequireAuth

Reassigns a purchase to a different campaign.

**Path params:** `purchaseId` (purchase UUID)

**Body:**
```json
{ "campaignId": "uuid" }
```

**Response:** `204 No Content`

**Errors:** `400` missing campaignId; `404` purchase or campaign not found

---

## Price Override & AI Suggestions

### `PATCH /api/purchases/{purchaseId}/price-override`

Auth: RequireAuth

Sets a manual price override for a purchase.

**Path params:** `purchaseId` (purchase UUID)

**Body:**
```json
{ "priceCents": 130000, "source": "manual" }
```
Valid `source` values: `manual`, `cost_markup`

> Note: `ai_accepted` is only set internally via the accept-AI-suggestion endpoint and cannot be used directly.

**Response:** `204 No Content`

**Errors:** `400` validation error; `404` not found

---

### `DELETE /api/purchases/{purchaseId}/price-override`

Auth: RequireAuth

Clears the price override for a purchase.

**Path params:** `purchaseId` (purchase UUID)

**Response:** `204 No Content`

**Errors:** `404` not found

---

### `POST /api/purchases/{purchaseId}/accept-ai-suggestion`

Auth: RequireAuth

Accepts the pending AI price suggestion, converting it to a price override (source `ai_accepted`).

**Path params:** `purchaseId` (purchase UUID)

**Response:** `204 No Content`

**Errors:** `404` not found; `409` AI suggestion no longer available; `400` validation error

---

### `DELETE /api/purchases/{purchaseId}/ai-suggestion`

Auth: RequireAuth

Dismisses (clears) the pending AI price suggestion without accepting it.

**Path params:** `purchaseId` (purchase UUID)

**Response:** `204 No Content`

**Errors:** `404` not found

---

## Price Review & Flags

### `PATCH /api/purchases/{purchaseId}/review-price`

Auth: RequireAuth

Commits a reviewed price for a purchase. On success, invalidates inventory and
show-preparation assessments in the UI. Configured DH price sync and auto-list
services run asynchronously: a local save does not confirm remote completion.
Eligible received/PSA-shipped inventory can become listed; an already-listed,
price/channel-synced item is a no-op for listing. Ineligible items are skipped.
The price sync and listing operations are not an atomic transaction with the save.
Cert Intake and combined set-and-list views send `"manualList": true` when
they will immediately make an explicit List request. This skips both background
DH price sync and auto-list for that price save, avoiding competing DH writes.
For eligible `in_stock` purchases, the explicit List request applies the reviewed
price and syncs channels on DH. A standalone **Set Price** action sends
`"priceOnly": true`: it saves the price without starting a listing. Unlisted
prices stay local: no price PATCH or DH attempt is created. Listing sends the
latest committed price; it does not depend on an earlier inventory-price sync.
For already-listed cards, asynchronous repricing requires the explicit
`DH_LIVE_PRICE_ENABLED=true` deployment gate (default `false`). When disabled,
neither inline nor scheduled repricing is constructed; there is no legacy price
PATCH fallback. Normal listing is independent of this gate.
The scheduled drift scan selects listed candidates using reviewed/override prices
and resolves their timestamp precedence under ownership. Existing unresolved DH
attempts and sale/return guards are not cleared or bypassed by saving a price.
Omit both flags for ordinary price review to retain automatic listing behavior.
`manualList` and `priceOnly` cannot both be true (`400`).

Enabled repricing uses `POST /api/v1/enterprise/inventory/:id/live-price` with
only `listing_price_cents`. The operation key, target, and cents are committed in
the existing journal before dispatch. An open keyed `price/live_price` operation
is replayed with identical input before a newer price is prepared, including
when the current price is overridden or the card is no longer listed. Pending
operations are discovered separately from ordinary price drift. A successful
historical receipt settles the journal; it is not proof of the current DH price
or eBay/Shopify completion, and cannot restore status or overwrite reviewed prices.

Transport uncertainty and 5xx leave the operation open for the next scheduler
tick. A 429 stores its `Retry-After` deadline in `retry_not_before`; both inline
and scheduled calls honor that timestamp across restarts. Missing/malformed
`Retry-After` conservatively defers for 15 minutes. Exact receipt validation and
local completion share the owning transaction; persistence/COMMIT errors require
a fresh durable read and same-key replay, never a fresh replacement key.
Structured post-key-lock refusals can settle a rejected live-price operation;
authentication, conflicting-key, unknown/malformed response, and generic 404
failures remain fenced for investigation. No stale-link reset is inferred from
an error. Historical unkeyed `price/patch` operations are not replayed, rekeyed,
or cleared. Do not enable this gate until DH's live-price migration and API
deployment are confirmed; client installation alone does not repair incidents.

**Path params:** `purchaseId` (purchase UUID)

**Body:**
```json
{ "priceCents": 130000, "source": "manual", "manualList": true }
```

**Response:** `200 OK`
```json
{ "success": true, "reviewedAt": "2025-01-01T00:00:00Z" }
```

**Errors:** `400` validation error; `404` purchase not found

---

### `POST /api/purchases/{purchaseId}/flag`

Auth: RequireAuth

Creates a price flag for data quality review.

**Path params:** `purchaseId` (purchase UUID)

**Body:**
```json
{ "reason": "wrong_match" }
```
Valid `reason` values: `wrong_match`, `stale_data`, `wrong_grade`, `source_disagreement`, `other`

**Response:** `201 Created`
```json
{ "id": 1, "flaggedAt": "2025-01-01T00:00:00Z" }
```

**Errors:** `400` validation error; `404` purchase not found

---

## Credit & Invoices

### `GET /api/credit/summary`

Auth: RequireAuth

Returns current capital exposure summary with recovery velocity.

**Response:** `200 OK` — `CapitalSummary`
```json
{
  "outstandingCents": 840000,
  "recoveryRate30dCents": 320000,
  "recoveryRate30dPriorCents": 280000,
  "weeksToCover": 11.3,
  "recoveryTrend": "improving",
  "alertLevel": "warning",
  "refundedCents": 0,
  "paidCents": 500000,
  "unpaidInvoiceCount": 1,
  "nextInvoiceDate": "2025-02-15",
  "nextInvoiceDueDate": "2025-03-01",
  "nextInvoiceAmountCents": 340000,
  "daysUntilInvoiceDue": 14,
  "nextInvoicePendingReceiptCents": 60000,
  "nextInvoiceSellThrough": {
    "totalPurchaseCount": 40,
    "soldCount": 18,
    "totalCostCents": 340000,
    "saleRevenueCents": 210000
  }
}
```

The `nextInvoice*` fields are invoice-cycle actuals for the earliest unpaid
invoice, populated by the finance service (`finance/invoice_projection.go`).
`nextInvoiceDate` and `nextInvoiceDueDate` are `omitempty` and absent when
there is no unpaid invoice. `daysUntilInvoiceDue` counts from now to the due
date and goes **negative when overdue**. `nextInvoiceAmountCents` is the amount
still owed (`totalCents - paidCents`), not the invoice's original total.
`nextInvoiceSellThrough` covers only returned, non-refunded purchases for that
invoice date. `weeksToCover` is `99` when there is no recovery data
(`WeeksToCoverNoData`).

---

### `GET /api/credit/config`

Auth: RequireAuth

Returns the current cashflow configuration.

**Response:** `200 OK` — `CashflowConfig`
```json
{
  "capitalBudgetCents": 2000000,
  "cashBufferCents": 200000,
  "updatedAt": "2025-01-01T00:00:00Z"
}
```

---

### `PUT /api/credit/config`

Auth: RequireAuth

Replaces the cashflow configuration. Both fields are required — this is a full replace, not a patch.

**Body:**
```json
{
  "capitalBudgetCents": 2000000,
  "cashBufferCents": 200000
}
```

**Response:** `200 OK` — the saved `CashflowConfig`

**Errors:** `400` invalid configuration; `503` finance service not available; `500` internal error

---

### `GET /api/credit/invoices`

Auth: RequireAuth

Lists all PSA invoices.

**Response:** `200 OK` — Array of `Invoice`
```json
[
  {
    "id": "uuid",
    "invoiceDate": "2025-01-15",
    "totalCents": 840000,
    "paidCents": 0,
    "pendingReceiptCents": 60000,
    "dueDate": "2025-01-30",
    "paidDate": "2025-01-28",
    "status": "unpaid",
    "createdAt": "2025-01-15T00:00:00Z",
    "updatedAt": "2025-01-15T00:00:00Z"
  }
]
```

`status` is `"unpaid"`, `"partial"`, or `"paid"`. `dueDate` and `paidDate` are
`omitempty`; `paidDate` is absent until the invoice is settled.
`pendingReceiptCents` is the cost of cards on this invoice still at PSA.
From the 2026-10-01 invoice onward, `totalCents` sums non-refunded purchase
prices without the separately tracked PSA sourcing fee. Purchases made on the
1st or 15th from 2026-10-01 onward belong to the **next** invoice cycle.
Pre-October invoice totals remain as recorded, and earlier purchase assignments
are unchanged.

---

### `PUT /api/credit/invoices`

Auth: RequireAuth

Updates an invoice (e.g. mark as paid, record payment).

**Body:** `Invoice` object with the `id` field set.

**Response:** `200 OK` — updated `Invoice`

**Errors:** `404` invoice not found

---

## Portfolio

### `GET /api/portfolio/snapshot`

Auth: RequireAuth

Composite endpoint returning health, insights, weekly-review, weekly-history (8 weeks), channel-velocity, suggestions, credit summary, and invoices in a single response. Loads shared data once server-side, avoiding redundant DB queries.

**Response:**

```json
{
  "health": { /* same as GET /api/portfolio/health */ },
  "insights": { /* same as GET /api/portfolio/insights */ },
  "weeklyReview": { /* same as GET /api/portfolio/weekly-review */ },
  "weeklyHistory": [ /* same as GET /api/portfolio/weekly-history?weeks=8 */ ],
  "channelVelocity": [ /* same as GET /api/portfolio/channel-velocity */ ],
  "suggestions": { /* same as GET /api/portfolio/suggestions */ },
  "creditSummary": { /* same as GET /api/credit/summary */ },
  "invoices": [ /* same as GET /api/credit/invoices */ ]
}
```

Individual endpoints below remain available unchanged.

### `GET /api/portfolio/health`

Auth: RequireAuth

Returns cross-campaign health assessment.

**Response:** `200 OK` — `PortfolioHealth`
```json
{
  "campaigns": [
    {
      "campaignId": "uuid",
      "campaignName": "Q1",
      "phase": "active",
      "roi": 0.35,
      "sellThroughPct": 0.7,
      "avgDaysToSell": 28.5,
      "totalPurchases": 10,
      "totalUnsold": 3,
      "capitalAtRiskCents": 252000,
      "healthStatus": "healthy",
      "healthReason": "ROI above target"
    }
  ],
  "totalDeployedCents": 840000,
  "totalRecoveredCents": 1300000,
  "totalAtRiskCents": 252000,
  "overallROI": 0.35,
  "realizedROI": 0.18,
  "realizedROISince": "2026-08-01"
}
```

`realizedROI` is net profit over per-card cost basis for sales dated on or after
`realizedROISince` (inclusive). Earlier sales are excluded.

---

### `GET /api/portfolio/channel-velocity`

Auth: RequireAuth

Returns sales velocity statistics per channel across all campaigns.

**Response:** `200 OK` — Array of `ChannelVelocity`
```json
[
  {
    "channel": "ebay",
    "saleCount": 25,
    "avgDaysToSell": 22.0,
    "revenueCents": 3250000
  }
]
```

---

### `GET /api/portfolio/insights`

Auth: RequireAuth

Returns portfolio-level insights and recommendations.

**Response:** `200 OK` — insights object with action items and performance flags

---

### `GET /api/portfolio/suggestions`

Auth: RequireAuth

Returns campaign-level parameter suggestions.

**Response:** `200 OK` — suggestions object

---

### `GET /api/portfolio/revocations`

Auth: RequireAuth

Lists all PSA revocation flags.

**Response:** `200 OK` — Array of `RevocationFlag`
```json
[
  {
    "id": "uuid",
    "segmentLabel": "Charizard Base PSA 9",
    "segmentDimension": "card_grade",
    "reason": "Market declined below buy basis",
    "status": "pending",
    "emailText": "",
    "createdAt": "2025-01-01T00:00:00Z",
    "sentAt": "2025-01-02T00:00:00Z"
  }
]
```

`status` is `"pending"` or `"sent"`. `sentAt` is omitted while the flag is
still `"pending"`.

---

### `POST /api/portfolio/revocations`

Auth: RequireAuth

Creates a new PSA revocation flag.

**Body:**
```json
{
  "segmentLabel": "Charizard Base PSA 9",
  "segmentDimension": "card_grade",
  "reason": "Market declined below buy basis"
}
```

**Response:** `201 Created` — `RevocationFlag` object

**Errors:** `409` flagged too recently (cooldown period)

---

### `GET /api/portfolio/revocations/{flagId}/email`

Auth: RequireAuth

Generates the revocation email text for a flag.

**Path params:** `flagId` (UUID)

**Response:** `200 OK`
```json
{ "emailText": "Dear PSA Partner..." }
```

---

### `GET /api/portfolio/capital-timeline`

Auth: RequireAuth

Returns daily capital deployment and recovery timeline with invoice markers.

**Response:** `200 OK` — `CapitalTimeline`
```json
{
  "dataPoints": [
    {
      "date": "2025-01-01",
      "cumulativeSpendCents": 84000,
      "cumulativeRecoveryCents": 0,
      "outstandingCents": 84000
    }
  ],
  "invoiceDates": ["2025-01-15"]
}
```

---

### `GET /api/portfolio/weekly-review`

Auth: RequireAuth

Returns the Monday weekly review summary (WoW spend, revenue, sales comparisons).

**Response:** `200 OK` — `WeeklyReviewSummary`
```json
{
  "weekStart": "2025-01-13",
  "weekEnd": "2025-01-19",
  "purchasesThisWeek": 5,
  "purchasesLastWeek": 3,
  "spendThisWeekCents": 420000,
  "spendLastWeekCents": 252000,
  "salesThisWeek": 7,
  "salesLastWeek": 4,
  "revenueThisWeekCents": 910000,
  "revenueLastWeekCents": 520000,
  "profitThisWeekCents": 175000,
  "profitLastWeekCents": 85000,
  "byChannel": [...],
  "weeksToCover": 3.5,
  "daysIntoWeek": 1,
  "topPerformers": [...],
  "bottomPerformers": [...]
}
```

`daysIntoWeek` is `0`=Sunday … `6`=Saturday, letting a client tell a partial
week from a complete one before comparing the WoW figures.

---

### `GET /api/portfolio/weekly-history`

Auth: RequireAuth

Returns the N most recent weekly review summaries in reverse chronological order.

**Query params:** `weeks` (optional, default 8, minimum 1, maximum 52)

**Response:** `200 OK` — Array of `WeeklyReviewSummary` (same shape as `GET /api/portfolio/weekly-review`)

**Errors:** `400` `weeks` is not a positive integer or exceeds 52; `500` internal error

---

## Utilities

### `GET /api/certs/{certNumber}`

Auth: RequireAuth

Looks up a PSA cert number and returns card info plus current market snapshot.

**Path params:** `certNumber` (digits)

**Response:** `200 OK`
```json
{
  "cert": { ...PSA cert info... },
  "market": { ...MarketSnapshot... }
}
```

**Errors:** `404` cert lookup failed

---

## Pricing API v1

The Pricing API is a separate public API authenticated by a static bearer token (`PRICING_API_KEY`). It provides read-only price lookups based on internal inventory data.

All requests require: `Authorization: Bearer <PRICING_API_KEY>`

Rate limit: 60 req/min per IP.

Error format:
```json
{ "error": "error_code", "message": "Human readable message" }
```

### `GET /api/v1/prices/{certNumber}`

Auth: RequireAPIKey

Returns pricing data for a single PSA cert number.

**Path params:** `certNumber` (string)

**Response:** `200 OK`
```json
{
  "certNumber": "12345678",
  "suggestedPrice": 1300.00,
  "computedPrice": 1200.00,
  "overridePrice": 1300.00,
  "aiSuggestedPrice": 0,
  "priceSource": "override",
  "currency": "USD"
}
```

`priceSource` values: `cl_value` (CL market value), `override` (manual/AI-accepted override)

**Errors:** `400` missing cert; `404` no pricing data; `500` lookup error

---

### `POST /api/v1/prices/batch`

Auth: RequireAPIKey

Returns pricing data for up to 100 cert numbers in one request. Deduplicates input automatically.

**Body:**
```json
{ "certNumbers": ["12345678", "87654321"] }
```
Max 100 items; no empty strings.

**Response:** `200 OK`
```json
{
  "results": [
    {
      "certNumber": "12345678",
      "suggestedPrice": 1300.00,
      "computedPrice": 1200.00,
      "priceSource": "override",
      "currency": "USD"
    }
  ],
  "notFound": ["87654321"],
  "totalRequested": 2,
  "totalFound": 1
}
```

**Errors:** `400` missing/empty array or >100 items; `500` lookup error

---

## Global Inventory & Sell Sheet

### `GET /api/inventory`

Auth: RequireAuth

Returns unsold inventory aging data across all campaigns.

**Response:** `200 OK` — Array of `AgingItem` (same as `/api/campaigns/{id}/inventory` but cross-campaign, includes `campaignName` on each item)

---

### `GET /api/sell-sheet`

Auth: RequireAuth

Generates a global sell sheet across all active campaigns.

**Response:** `200 OK` — `SellSheet`
```json
{
  "generatedAt": "2025-01-01T00:00:00Z",
  "campaignName": "Pokemon Base 2025 Q1",
  "items": [
    {
      "certNumber": "12345678",
      "cardName": "Charizard",
      "grade": 10,
      "buyCostCents": 84000,
      "costBasisCents": 84300,
      "clValueCents": 120000,
      "recommendation": "List on eBay",
      "targetSellPriceCents": 130000,
      "minimumAcceptPriceCents": 90000,
      "recommendedChannel": "ebay"
    }
  ],
  "totals": {
    "totalCostBasisCents": 84300,
    "totalExpectedRevenueCents": 130000,
    "totalProjectedProfitCents": 29645,
    "itemCount": 1,
    "skippedItems": 0
  }
}
```
`campaignName` is set per item rather than at the top level when the sheet spans campaigns.

---

## Show Preparation

Show preparation evaluates recent sale evidence against canonical SlabLedger asking
and stores named packing lists. These operations do not reprice, delist,
reserve, or sell purchases. All endpoints require authentication. Money remains in
integer cents, matching the inventory API.

### Worker coverage and administration

| Method and route | Authorization | Response |
|---|---|---|
| `GET /api/show-prep/coverage` | Authenticated | Safe fleet status/counts below; no source work or wake |
| `GET /api/admin/show-prep/worker` | Admin | Worker status/counts below |
| `POST /api/admin/show-prep/worker/run` | Admin | `202 { "status": "accepted" }` after durable normal intent |
| `POST /api/admin/show-prep/worker/retry` | Admin | `202 { "status": "accepted" }` after durable explicit retry intent |

POSTs accept no selected-card cohort. They coalesce a bounded wake of the existing
application-owned worker, never run acquisition in the request. Missing auth returns
401 and authenticated non-admin admin requests return 403. An intent-persistence
error returns a safe 503 with **acceptance unknown**: the write may have committed
before its acknowledgement failed. Check worker status before explicitly retrying;
do not automatically replay the request. Accepted does not mean completed or fully
covered. The enabled gate still applies; disabled requests remain durable for a
later enabled startup.

Status JSON fields:

```json
{
  "enabled": true, "configured": true, "state": "failed",
  "eligibleIdentities": 5, "currentIdentities": 2,
  "missingIdentities": 1, "staleIdentities": 1, "failedIdentities": 1,
  "eligibleCards": 8, "currentCards": 3, "unresolvedCards": 1,
  "lastSweepAt": "2026-09-15T12:00:00Z", "retryAt": "2026-09-15T12:15:00Z",
  "error": "CardLadder evidence collection failed"
}
```

Eligible identities are resolved normalized profile/grader/grade combinations;
current + missing + stale + failed partitions that identity denominator. Eligible
cards include unresolved inventory; current cards sum copies of current identities.
No IDs, credentials, hashes, source URLs or raw errors are exposed. Timestamps are
UTC RFC3339Nano, empty when inapplicable. `retryAt` is the earliest future retry/window
boundary, not permission to ignore a hold. A last sweep timestamp does not certify
fleet coverage. Complete current zero-sale windows count as current.

States: `disabled`, `unconfigured`, `idle`, `running`, `failed`, `auth_hold`.
The UI labels `failed` as completed with errors and distinguishes idle/incomplete
from current fleet coverage. Normal Run now respects auth hold, backoff and limits.
Retry failed clears the hold and advances ownership for one bounded retry sweep,
including when failed identity coverage is zero. Explicit successful CL credential
save updates the shared client, advances ownership and wakes normal due work;
ordinary token rotation does not clear a hold or reset retry budgets.

`POST /api/admin/cardladder/config` still reports `connected` on success. If credentials
were saved but client activation/worker notification failed, HTTP 200 instead returns
`{"status":"saved","workerNotification":"failed","warning":"..."}`. Inspect worker
status and use Retry failed after repair; do not mistake this response for a failed save.

### Evidence operations

| Method and route | Body | Response |
|---|---|---|
| `POST /api/show-prep/evaluate` | `{ "purchaseIds": ["uuid"] }`, 1–200 IDs | `{ "evaluations": [...] }` |
| `GET /api/show-prep/evidence/{purchaseID}` | None | `{ "evaluation": {...}, "sales": [...] }` |
| `POST /api/show-prep/preview` | `{ "purchaseId": "canonical-uuid", "priceCents": 240000 }` | Read-only `PricePreview` below |
| `POST /api/show-prep/refresh` | Ignored (retired route) | Authenticated JSON `410`: `{ "error": "Comp collection is server-managed; reload the application" }` |

Evaluate, evidence, preview and list reads use stored data; none initiates source acquisition.
Refresh is retired without provider or store access, including for malformed stale
clients; authentication still runs first. The handler-facing service has cached
read/list capabilities and production wiring supplies no source. Browser selection
and filters never trigger a request or acquisition. Server-owned evidence population
runs through the independent worker described below, not these endpoints.
Legacy 90-day comps are not certified show evidence, so an upgraded database can
legitimately be `not_checked`. Failed/partial collection is represented independently
by `evidenceNeedsReview` and `evidenceReason`, not successful empty windows.

Older verified evidence rows may use padded profile/grader keys. An existing exact
canonical row is authoritative, including failed, running, NULL or unreadable
payloads; more attractive alias evidence never replaces that lineage. With no
canonical row, exactly one Go-normalized profile/grader/exact-grade match supplies
cached evidence and inherited retry state. The first canonical attempt copies that
one row's raw JSONB and attempt/retry metadata transactionally, leaving the original
row intact. Multiple aliases instead report `Ambiguous legacy evidence identity`
without choosing or merging evidence, and cannot start acquisition even through
explicit retry. Unrelated identities continue; physical add/pack permissions still
follow availability, not evidence strength. Raw-key completions remain isolated to
their original rows. This is conservative compatibility, not universal historical
payload recovery or a rekey/backfill operation.

Each evaluation identifies the purchase, card/cert/grader/grade, `status`, `reason`,
`evidenceNeedsReview` (boolean), `evidenceReason` (string), `availability`, `canAdd`,
`canPack`, `listedPriceCents`, `localPriceCents`,
`priceMismatch`, `priceAssociationUnclear`, `listingSyncedAt`, `medianCents`,
`compCount`, `latestSaleDate`, `windowStart`, `windowEnd`, `refreshedAt`,
`evidenceVersion`, `policyVersion`, `recent`, and `version`. `version` identifies the evaluated input state
as display metadata and for internal legacy version checks. It is not a fresh
token merely because the evaluation was read again, nor a public approval token:
Add/Pack/Acknowledge routes return `410`. Physical scan consent uses the captured
withdrawal generation and current server-committed asking/status instead.

| `status` | Meaning |
|---|---|
| `supported` | At least two recent sales; median is at least 90% of asking and no newest-day sale is more than 20% below asking. |
| `thin_evidence` | Exactly one recent sale, regardless of its amount. UI: Limited evidence; show the amount/gap. |
| `below_target` | Recent median is strictly below 90% of asking. UI: Asking above comps. |
| `mixed_evidence` | Median clears the threshold, but at least one newest-day sale is strictly more than 20% below asking. |
| `no_recent_comps` | Healthy complete evidence has no sales within seven UTC dates. UI: Limited evidence; older history is context. |
| `needs_review` | Evidence identity, freshness, or coverage is unresolved. UI: Evidence unavailable; normal compact badges explain lifecycle. |
| `no_listed_price` | No positive canonical local asking. Legacy wire name retained; UI: No asking price. |

`policyVersion` is `recent-sales-v1`. `localPriceCents` is canonical asking from
`inventory.ResolveListingPriceCents`: latest operator-committed reviewed/override
price according to existing timestamp precedence. Never substitute CL or DH.
`listedPriceCents` remains the stored DH diagnostic; ambiguity/mismatch does not
suppress a healthy asking assessment. Evidence health is independent: missing,
failed/running, partial, stale, invalid or mismatched evidence retains inspectable
facts but clears `recent.gapPct`. With no asking, status stays `no_listed_price`
and gap is null even if evidence is also unhealthy. No migration/backfill occurs.

The evidence snapshot still covers 30 UTC dates including today and must be no
older than 24 hours. Qualification selects the newest five eligible matching sales
within **today and the preceding six UTC dates**, including **every sale tied on
the fifth sale's date**. IDs sort by date descending then ID, not claimed intraday
order. Lower sales cannot be cherry-picked away. Recent median failure takes
precedence over newest-day contradiction. Equality at 90% median or 20% newest-day
drop passes; comparisons preserve half-cent precision and use overflow-safe integer
arithmetic. Rounded display medians never determine qualification. The wider
`medianCents`, `compCount`, `latestSaleDate`, and window remain 30-day context and
cannot override recent contradiction.

`recent` contains `windowStart`, `windowEnd`, ordered `saleIds`, `count`, rounded
`medianCents`, `latestSaleDate`, `latestSaleCount`, `latestSaleMinCents`,
`latestSaleMaxCents`, and nullable `gapPct` (positive means reference below asking).
Policy/recent facts enter the business fingerprint; readiness remains outside it. Each sale has `id`, `date`,
`priceCents`, `platform`, `url`, and `listingType`. Missing source links remain
empty rather than being fabricated. Coverage also requires verified paging:
identical sale IDs within one page are deduplicated, but overlap between pages
makes coverage uncertain even with stable `totalHits` and matching dates.
Inspectable partial records are retained; overlapping pages never certify a
complete window. Contradictory duplicate records are rejected.

### Trial-price preview

`POST /api/show-prep/preview` requires authentication, a canonical UUID and an
integer `priceCents` in `1..9007199254740991`. Unknown fields and trailing JSON are
rejected. The service reads one purchase and its stored snapshot, evaluates a
value-copy with the trial asking, and returns:

```json
{
  "purchaseId": "11111111-1111-4111-8111-111111111111",
  "currentPriceCents": 320000,
  "trialPriceCents": 240000,
  "status": "supported",
  "reason": "Recent matching sales support the asking price",
  "evidenceNeedsReview": false,
  "evidenceReason": "",
  "evidenceVersion": "opaque-evidence-fingerprint",
  "policyVersion": "recent-sales-v1",
  "recent": {
    "windowStart": "2026-09-10", "windowEnd": "2026-09-16",
    "saleIds": ["a", "b", "c", "d", "e", "f", "g", "h"],
    "count": 8, "medianCents": 232000,
    "latestSaleDate": "2026-09-16", "latestSaleCount": 2,
    "latestSaleMinCents": 202500, "latestSaleMaxCents": 231500,
    "gapPct": 3.3333333333333335
  }
}
```

Preview does not call a source, observe/write association holds, or write any
purchase/sale/list row. It returns **no** list authorization version, `canAdd`, or
`canPack`; never publish hypothetical facts as the saved aggregate. Errors:
`400` invalid input, `401` unauthenticated, `404` missing purchase, `503` missing
composition, sanitized `500` storage failure. Saving is the separate reviewed-price
PATCH above; preview itself grants no save/list authorization.

### Readiness metadata and client policy

Every evaluation response (evaluate, evidence and list detail) additionally
contains optional `readiness`. This is scheduling metadata, not another support
status. It is attached after the business `version` fingerprint is computed, so a
read or running-to-interrupted transition alone does not invalidate selection.
A real window, evidence generation, price or availability change still can.

```json
{
  "readiness": {
    "state": "current",
    "refreshEligibility": "not_needed",
    "identityKey": "<normalized identity fingerprint>",
    "expiresAt": "2026-09-16T00:00:00Z",
    "retryAt": ""
  }
}
```

| `state` | `refreshEligibility` | Meaning |
|---|---|---|
| `not_checked` | `needed` | Valid identity, no verified snapshot. Not a zero-sale lookup. |
| `current` | `not_needed` | Complete, current-window evidence, including zero sales. |
| `stale` | `needed` | Previously verified evidence needs the current window or age renewal. |
| `running` | `wait` | Valid persisted attempt younger than 120 seconds. |
| `interrupted` | `retry_only` | Persisted running attempt reached its 120-second observation bound. |
| `failed` | `retry_only` | Failed/partial attempt or incomplete coverage; retained sales remain inspectable. |
| `invalid` | `retry_only` | Invalid provenance, records, coverage or attempt timestamps. |
| `unavailable` | `unavailable` | Unresolved identity or unreadable required data. |

`identityKey` coalesces normalized profile/grader/grade, not purchase IDs. It can be
empty only when identity is unavailable. Applicable timestamps are UTC RFC3339Nano;
inapplicable fields are empty strings. `expiresAt` is the earlier of verified
refresh + 24 hours and midnight after the snapshot's UTC window end. The existing
age rule allows exactly 24 hours; expired/equal timestamps require a bounded reread,
not a tight timer loop. `retryAt` is attempt start + 120 seconds and remains present
for interrupted attempts. Missing/future attempt starts fail closed. Reads neither
change persisted attempt state nor infer provider configuration health.

Old responses without valid optional readiness remain displayable and manually
usable. Readiness is display metadata, not browser acquisition authority. Inventory
rereads on visibility/focus, UTC rollover and applicable expiry/attempt boundaries;
unresolved early observations have a 30-second follow-up cooldown. Hidden tabs do
not replay missed timers. Saved packing lists do not mount this observer: they use
explicit **Update list status** and invalidation after actions, not these timers.
Server evaluations, not browser time, authorize support.
The feature-local evaluate transport keeps its 30-second per-attempt timeout and
cancellation through success/error bodies. Retryable network/429/5xx reads retain
three attempts with 1s/2s backoff; cancellation, timeout, and invalid success JSON
are not replayed. Failed reads expose explicit read retry and cannot publish late
Supported results. An open disclosure uses the latest readiness observation for
the same business version without refetching detailed sales or changing intent.

The QueryClient remains scoped to one verified authenticated identity across SPA
routes; identity changes clear the old cache. Route authentication and ordinary
fresh-on-entry reads remain. There is no browser acquisition runner, quota, source
retry or source-only financial write lock.

Inventory selection membership/order stays stable against background evidence
updates; explicit view changes still apply. Evaluation versions are read metadata
and internal legacy state, not permission to add or pack publicly: those routes
return `410`. A physical scan captures withdrawal generation at Enter and approves
current server-committed asking/support only on its first successful transaction;
recovery never advances that generation or amends original consent. Sale, price and
DH forms retain their own pending states and error handling, independently of
show confirmation.

### Saved lists

| Method and route | Body | Response |
|---|---|---|
| `GET /api/show-prep/lists` | None | `{ "lists": [...] }` |
| `POST /api/show-prep/lists` | `{ "id": "caller-generated-uuid", "name": "Atlanta show" }` | List metadata |
| `GET /api/show-prep/lists/{listID}` | None | List detail |
| `PUT /api/show-prep/lists/{listID}` | `{ "name": "New name" }` | List metadata |
| `POST /api/show-prep/lists/{listID}/scan-confirm` | Scan command below | `200 ScanResult`, including committed terminal rejections |
| `DELETE /api/show-prep/lists/{listID}` | `{ "commandId": "canonical-uuid", "expectedState": "stateFingerprint-from-detail" }` | `{ "listId": "uuid", "deleted": true, "replay": false }` |
| `POST /api/show-prep/lists/{listID}/items` | Ignored (retired Add route) | Authenticated JSON `410` with scan-confirm guidance; no service/store/provider calls |
| `PUT /api/show-prep/lists/{listID}/items/{itemID}` | Ignored (retired Pack/Acknowledge route) | Authenticated JSON `410` with scan-confirm guidance; no service/store/provider calls |
| `DELETE /api/show-prep/lists/{listID}/items/{itemID}` | None | `{ "removed": true }` |

All saved-list routes require authentication. Legacy Add, Pack and Acknowledge
requests return `410` even with malformed bodies/IDs; they cannot approve cards.
This is a coordinated schema/API/frontend compatibility change: an old client must
reload after the rollout, and the API retirement must not deploy independently.
There is no HTTP bulk-confirm-existing or transition endpoint; that operation is
domain/CLI-only. Browser recovery is tab/session/auth-scoped and explicit: reload
must retain the submitted destination and immutable payload, not silently replay
or generate a new approval. Logout attempts, accepted authentication loss (`401`),
and confirmed account changes clear local recovery. Transient network/timeout/server
auth errors pause authenticated actions but preserve same-user explicit recovery.

List metadata contains `id`, `name`, `createdAt`, `updatedAt`, and
`withdrawalGeneration` (integer `0..9007199254740991`). Names are trimmed, non-empty,
and at most 120 Unicode characters. Repeating list creation with the same
caller-generated ID/name returns the existing list; reusing the ID with a different
name conflicts. A retired list UUID cannot be recreated (`410`). Each successful
member removal increments the withdrawal generation atomically; deleting an
already absent member does not increment it. Reads, scans and rechecks do not
increment it.

List detail contains `list`, `items`, `summary`, and `stateFingerprint`. The
fingerprint reflects stored show/member identities, versions, confirmation and
baselines, not fluctuating evidence or availability. Each item includes its stable
membership `id`, original `purchaseId`, saved card identity, `addedAt`, `packedAt`
(empty for an unconfirmed legacy member), integer `version`,
`acknowledgedPriceCents`, `acknowledgedStatus`, current `evaluation`, `priceChanged`,
`supportChanged`, and `identityChanged`. Identity drift compares the saved cert,
grader (trimmed and case-insensitive), and grade with current known inventory;
unknown or removed inventory cannot establish identity drift. Saved identity and
confirmation history are retained.

Whole-list DELETE requires a canonical command UUID and the exact nonempty,
unpadded fingerprint from detail. Stale stored state returns `409` without deleting
anything. Successful retirement atomically deletes the list and persists a UUID
tombstone. An exact retry returns `200` with `replay:true` without consulting live
state; changed payload with the same deletion command returns `409`, another
command targeting the retired show returns `410`. Delayed create retries cannot
resurrect it.

The summary retains `totalCount`, `packedCount`, `notReceivedCount`,
`unavailableCount`, `knownValueCents`, `missingPriceCount`, and
`ambiguousPriceCount` with their legacy semantics. `confirmedReadyCount` counts
only ready members with nonempty `packedAt` and matching saved/current identity;
`confirmedKnownValueCents` sums their positive current canonical asking in integer
cents. Legacy known value includes
all ready members with positive asking, even unconfirmed ones. `missingPriceCount`
counts missing local asking; `ambiguousPriceCount` independently counts DH
association warnings. Confirmation history remains even when a member becomes
unavailable.

Legacy acknowledged amounts/statuses and packing timestamps remain verbatim.
Historical status copy is policy-neutral: the old `no_listed_price` did not establish
absence of a local asking. A new physical scan records current canonical
asking/status; reads and receipt replays never reinterpret or backfill history.

Availability values are `ready`, `not_received`, `sold`, `refunded`,
`campaign_closed`, `removed`, and `unknown`. Unavailable cards cannot be newly
confirmed. Pending campaigns remain eligible. Missing asking or comps and weak
comp support do not prohibit otherwise eligible physical confirmation.

### Physical scan confirmation

`POST /api/show-prep/lists/{listID}/scan-confirm` accepts exactly:

```json
{
  "commandId": "22222222-2222-4222-8222-222222222222",
  "certNumber": "00123AB",
  "withdrawalGeneration": 0
}
```

List, member and command IDs are canonical lowercase hyphenated UUIDs. Purchase
IDs are nonempty inventory TEXT identities, not necessarily UUIDs; a successful
current evaluation must match the original purchase ID. Certs are
trimmed once before immutable payload hashing, nonempty, and at most 128 UTF-8
bytes; leading zeros, case and supported alphanumeric conventions are preserved.
Generation is required (not null), an integer in `0..9007199254740991`, captured
at Enter and never rebased on retry. Command bodies are bounded to 128 KiB;
unknown fields and trailing JSON are rejected.

A new command approves the current committed asking/status at its first successful
transaction. Unchanged physical rescans return `already_confirmed` without
advancing confirmation time; a fresh scan after drift returns `rechecked`, updates
the baseline and preserves the first confirmation time. Asking is signed integer
cents, including zero/negative recorded values; only positive asking contributes
to known-value summaries. A scan never records receipt or approves a DH push.

A committed success or terminal per-scan rejection returns `200 ScanResult`:

```json
{
  "original": {
    "commandId": "22222222-2222-4222-8222-222222222222",
    "listId": "11111111-1111-4111-8111-111111111111",
    "certNumber": "00123AB",
    "outcome": "confirmed",
    "code": "",
    "itemId": "44444444-4444-4444-8444-444444444444",
    "purchaseId": "33333333-3333-4333-8333-333333333333",
    "cardName": "Card",
    "confirmedAt": "2026-10-09T12:00:00Z",
    "acknowledgedPriceCents": 30000,
    "acknowledgedStatus": "needs_review"
  },
  "replay": false,
  "current": { "state": "present", "evaluation": {} }
}
```

`current.evaluation`, when present, is the full Evaluation shape above (the empty
object in this example is abbreviated). `original.outcome` is `confirmed`,
`already_confirmed`, `rechecked`, or `rejected`. Rejections have a stable `code`:
`contents_changed`, `no_match`, `ambiguous_cert`, `identity_changed`, `not_received`,
`sold`, `refunded`, `campaign_closed`, `removed`, or `unknown_availability`;
identity/confirmation fields remain empty/zero. These are finalized receipts, not
transport errors. Any intervening removal invalidates older unfinalized commands
with `contents_changed`.

Retry with the same command ID, trimmed cert and captured generation.
`replay:true` returns the original outcome and baseline verbatim before checking
current generation/readiness, without mutating membership or consent. `current`
is a separate projection: `present`, `removed`, `unavailable`, or `unknown`;
`evaluation` is optional. Failed replay reads yield `unknown` without losing the
original result. Removing/re-adding the same purchase does not confirm its new
membership through an old receipt.

**Errors:** `400` malformed input; `401` unauthenticated; `404` never-created/missing
show; `410` retired show or retired legacy route; `409` changed command payload or
stale deletion fingerprint; `500` internal storage failure. Transient scan
contention returns `503 { "error": "Scan temporarily contended; retry the same
command", "code": "scan_contended", "retryable": true }` with no receipt;
whole-list deletion contention uses `code:"show_contended", retryable:true`.
Do not turn those retries into new intents. Other storage/transport failures do not
establish whether a command committed: retain the immutable command for recovery.
Do not interpret a transport error as a finalized business rejection.

Authenticated requests with the service disabled/uncomposed return JSON `503`;
they still require authentication. Without auth configuration, the prefix returns
JSON `401` and cannot expose ledger data. Shared auth middleware can return
plain-text `401 Unauthorized`. Unknown paths under `/api/show-prep/` require auth
and return JSON `404` when configured, never an HTML SPA fallback. After stale
state/payload conflicts, fetch current state and seek new physical consent rather
than silently acknowledging changed prices/evidence.

---

## Global Purchase Operations

### `POST /api/purchases/sync-psa-sheets`

Auth: RequireAuth

Pulls the PSA portal's order rows directly (no file upload) and imports them the same way the CSV path does. The portal fetch is bounded by a 2-minute timeout.

**Body:** (empty)

**Response:** `200 OK` — `PSAImportResult` (same shape as `POST /api/purchases/import-psa`)

**Errors:** `400` portal returned no rows; `502` failed to fetch PSA portal data; `503` PSA portal sync not configured; `500` internal error

---

### `POST /api/purchases/import-orders`

Auth: RequireAuth

Imports an orders export CSV, matches PSA cert numbers against unsold inventory, and returns categorized results for review before confirmation.

**Body:** `multipart/form-data` — `file` field (CSV, max 10MB)

**Response:** `200 OK` — `OrdersImportResult`
```json
{
  "matched": [
    {
      "certNumber": "12345678",
      "productTitle": "PSA 10 Charizard",
      "saleChannel": "ebay",
      "saleDate": "2025-02-01",
      "salePriceCents": 130000,
      "saleFeeCents": 16055,
      "purchaseId": "uuid",
      "campaignId": "uuid",
      "cardName": "Charizard",
      "buyCostCents": 84000,
      "netProfitCents": 29645
    }
  ],
  "alreadySold": [
    { "certNumber": "87654321", "productTitle": "...", "reason": "already_sold" }
  ],
  "notFound": [],
  "skipped": []
}
```

Each matched row may also carry `campaignLookupFailed: true`
(`csvimport/import_types.go:199`, `omitempty` so absent in the normal case). It means the
row's campaign could not be loaded, so `saleFeeCents` was computed against a
zero-fee campaign and both it and `netProfitCents` are **optimistic estimates**
rather than the values the confirm step will persist
(`csvimport/service_import_orders.go:67-96`). `reason` on the `alreadySold` / `notFound` /
`skipped` entries is one of `already_sold`, `not_found`, `duplicate`, `not_psa`,
`unknown_channel`.

---

### `POST /api/purchases/import-orders/confirm`

Auth: RequireAuth

Accepts confirmed matches from order import and creates sale records.

**Body:** Array of `OrdersConfirmItem`
```json
[
  {
    "purchaseId": "uuid",
    "saleChannel": "ebay",
    "saleDate": "2025-02-01",
    "salePriceCents": 130000,
    "orderId": "ORD-123"
  }
]
```

**Response:** `200 OK` — `BulkSaleResult`
```json
{
  "created": 5,
  "failed": 0,
  "errors": []
}
```

**Errors:** `400` no items provided or invalid JSON

---

### `POST /api/purchases/scan-cert`

Auth: RequireAuth

Scans a cert number to determine if it exists in inventory, has been sold, or is new.
An existing unsold card may be marked received and enrolled for DH push, but a
scan does not publish a listing — the operator must review its price first.

**Body:**
```json
{ "certNumber": "12345678" }
```

**Response:** `200 OK` — `ScanCertResult`
```json
{
  "status": "existing",
  "cardName": "Charizard",
  "purchaseId": "uuid",
  "campaignId": "uuid",
  "buyCostCents": 100000,
  "market": { "gradePriceCents": 150000, "clValueCents": 140000 },
  "frontImageUrl": "https://…/cert-front.jpg",
  "setName": "Base Set",
  "cardNumber": "4",
  "cardYear": "1999",
  "gradeValue": 10,
  "population": 1234,
  "dhSearchQuery": "1999 base set charizard 4 psa 10",
  "dhCardId": 98765,
  "dhInventoryId": 12345,
  "dhPushStatus": "matched",
  "dhStatus": "in_stock",
  "dhListingPriceCents": 145000,
  "receivedAt": "2025-02-01T00:00:00Z"
}
```
`status` values: `existing` (unsold in inventory), `sold` (has a sale record), `new` (not in system).

Every field except `status` is `omitempty` (`cert_import_types.go:43-76`), so a
`new` cert returns `{"status":"new"}` and nothing else. The card metadata block
(`frontImageUrl` … `population`) and `dhSearchQuery` are populated only for
`existing` and `sold`, from the matched `Purchase` record. `dhSearchQuery` is
built with the same `cardutil` normalization the backend uses for DH card
matching, so the operator's "Search on DH" link lands on the candidates DH's own
matcher would consider. `receivedAt` being non-empty is the in-hand signal;
`dhListingPriceCents` is the card's current DH listing price.

`dhPushStatus` values (existing/sold only): `pending`, `matched`, `unmatched` (push gave up — intake should surface Fix DH Match), `manual`, `held`, `dismissed`. `dhInventoryId > 0` is the canonical "ready to list on DH" signal; the intake screen gates its price-and-list UI on this rather than on snapshot data.

---

### `POST /api/purchases/scan-certs`

Auth: RequireAuth

Batch variant of `scan-cert`. Used by the cert-intake polling loop so N rows
awaiting sync produce one request per tick instead of N. Polling refreshes state
but never starts a listing, even when an existing card is already matched.

**Body:**
```json
{ "certNumbers": ["12345678", "99999999"] }
```

**Response:** `200 OK` — `ScanCertsResult`
```json
{
  "results": {
    "12345678": { "status": "existing", "cardName": "Charizard", "purchaseId": "uuid" },
    "99999999": { "status": "new" }
  },
  "errors": []
}
```

Each requested cert appears in either `results` or `errors`. Duplicate and
empty entries in the request are coalesced/dropped.

---

### `POST /api/purchases/resolve-cert`

Auth: RequireAuth

Resolves a PSA cert number to card metadata via external lookup.

**Body:**
```json
{ "certNumber": "12345678" }
```

**Response:** `200 OK` — `ResolveCertResult`
```json
{
  "certNumber": "12345678",
  "cardName": "Charizard",
  "grade": 10,
  "year": "1999",
  "category": "Pokemon",
  "subject": "Charizard"
}
```

**Errors:** `400` missing certNumber; `404` cert not found

---

### `PATCH /api/purchases/{purchaseId}/buy-cost`

Auth: RequireAuth

Updates the buy cost of a purchase.

**Path params:** `purchaseId` (purchase UUID)

**Body:**
```json
{ "buyCostCents": 84000 }
```

**Response:** `204 No Content`

**Errors:** `400` validation error; `404` purchase not found

---

### `POST /api/purchases/{purchaseId}/list-on-dh`

Auth: RequireAuth

Lists a single received purchase on DH. When the item has no DH inventory ID yet but is push-eligible, the listing service performs an inline match + push first, then lists.

Preconditions: the purchase must be received, not already listed, and carry a human-committed price (a "Set Price" override or a price-review value — CardLadder values alone do not qualify). Items with a DH inventory ID must be `in_stock`.

**Path params:** `purchaseId` (purchase UUID)

**Body:** (empty)

**Response:** `200 OK` — `DHListingResult`
```json
{
  "listed": 1,
  "synced": 1,
  "skipped": 0,
  "total": 1,
  "paused": false
}
```
`paused` is always `false` on a `200` — the pause case is reported as a `409`. The
struct's two `error`-typed fields are `json:"-"`: the handler turns them into the
status codes below before writing a success body.

**Errors:** `400` missing `purchaseId`; `404` purchase not found; `409` not received / already listed / not `in_stock` / push held, unmatched, or dismissed / price not reviewed / DH listings globally paused / preceding DH attempt unresolved / approved listing request changed (`listing_request_changed`); `502` PSA authentication temporarily unavailable or listing result uncertain; `503` DH listing service not configured; `500` internal error. Cert Intake and the API client do not automatically retry this unkeyed POST. After `502` or a dropped connection, inspect `GET /api/purchases/{purchaseId}/confirmed-return` for an open `precedingAttempt` before any further write — a remote DH effect may already have occurred. If that attempt has `retryable: true`, an operator can retry this endpoint directly using the same card and approved price; Cert Intake offers **Retry listing** without another price save. The server checks the entire captured request and consumes permission before dispatch. Changed request inputs must be restored before replay. Background listing never consumes this permission. Uncertain inline import/channel sync and historical unknown-stage attempts remain blocked; missing inventory IDs need rematching rather than retrying the stale target.

---

## Liquidation

### `POST /api/liquidation/preview`

Auth: RequireAuth

Computes suggested liquidation prices for unsold inventory, discounting against recent sale comps where available and falling back to a no-comps discount otherwise. Read-only — nothing is written.

**Body:** optional; an empty body uses the configured defaults.
```json
{
  "discountWithCompsPct": 0.10,
  "discountNoCompsPct": 0.25
}
```

**Response:** `200 OK` — `PreviewResponse`
```json
{
  "items": [
    {
      "purchaseId": "uuid",
      "certNumber": "12345678",
      "cardName": "Charizard",
      "setName": "Base Set",
      "cardNumber": "4",
      "grade": 10,
      "buyCostCents": 84000,
      "clValueCents": 120000,
      "compPriceCents": 118000,
      "compCount": 6,
      "mostRecentCompDate": "2025-01-01",
      "confidenceLevel": "high",
      "gapPct": -0.02,
      "currentReviewedPriceCents": 130000,
      "suggestedPriceCents": 106200,
      "belowCost": false
    }
  ],
  "summary": {
    "totalCards": 42,
    "withComps": 30,
    "withoutComps": 8,
    "noData": 4,
    "totalCurrentValueCents": 5400000,
    "totalSuggestedValueCents": 4860000,
    "belowCostCount": 3
  }
}
```

**Errors:** `400` invalid request body; `500` preview failed

---

### `POST /api/liquidation/apply`

Auth: RequireAuth

Applies the chosen prices from a preview. Partial success is reported rather than rolled back — check `failed` and `errors`.

**Body:**
```json
{
  "items": [
    { "purchaseId": "uuid", "newPriceCents": 106200 }
  ]
}
```
At least one item is required.

**Response:** `200 OK` — `ApplyResult`
```json
{
  "applied": 40,
  "failed": 2,
  "errors": ["purchase uuid: not found"]
}
```

**Errors:** `400` invalid request body or empty `items`; `500` apply failed

---

## DH Integration

### `GET /api/dh/pending`

Auth: RequireAuth

Lists received, unsold purchases with `dhPushStatus = "pending"` — the queue the DH push pipeline drains. Each item carries a recommended price and a data-freshness confidence signal.

**Response:** `200 OK`
```json
{
  "items": [
    {
      "purchaseId": "uuid",
      "cardName": "Charizard",
      "setName": "Base Set",
      "grade": 10,
      "recommendedPriceCents": 130000,
      "daysQueued": 3,
      "dhConfidence": "high"
    }
  ],
  "count": 1
}
```
`dhConfidence` is `"high"` (synced <24h ago), `"medium"` (<7d), or `"low"` (>7d or never synced).

**Errors:** `503` DH pending lister not available; `500` internal error

---

### `POST /api/dh/dismiss`

Auth: RequireAuth

Marks a purchase as `dismissed` so the DH listing pipeline skips it. Valid from any non-terminal push state (`pending`, `unmatched`, `matched`, `manual`, `held`).

**Body:**
```json
{ "purchaseId": "uuid" }
```

**Response:** `200 OK`
```json
{ "status": "dismissed" }
```

**Errors:** `400` missing `purchaseId` or invalid body; `404` purchase not found; `409` purchase cannot be dismissed from its current state (includes already-dismissed); `500` internal error

---

### `POST /api/dh/undismiss`

Auth: RequireAuth

Restores a dismissed purchase so it can be re-attempted. Received items go back to `pending` for the scheduler to pick up; unreceived items have their push status cleared entirely and wait for intake to re-enroll them.

**Body:**
```json
{ "purchaseId": "uuid" }
```

**Response:** `200 OK` — the new push status, empty string for unreceived items
```json
{ "status": "pending" }
```

**Errors:** `400` missing `purchaseId` or invalid body; `404` purchase not found; `409` purchase is not in dismissed state; `500` internal error

---

### `POST /api/dh/reconcile`

Auth: RequireAdmin

Runs DH reconciliation synchronously: scans our listed inventory against DH and resets rows that no longer exist upstream. Guarded by a mutex so concurrent clicks cannot double-reset the same rows.

**Body:** (empty)

**Response:** `200 OK`
```json
{
  "scanned": 240,
  "missingOnDH": 3,
  "reset": 3,
  "errors": [],
  "resetIds": ["uuid1", "uuid2", "uuid3"]
}
```
`errors` and `resetIds` are omitted when empty.

**Errors:** `409` a reconcile is already running — `{ "status": "already_running" }`; `503` DH reconciliation not configured; `502`/`500` upstream or internal failure

---

### `POST /api/dh/match`

Auth: RequireAuth

Kicks off an async bulk match of unmatched inventory cards against the DH catalog. Returns immediately; progress is visible via `GET /api/dh/status`.

**Body:** (empty)

**Response:** `202 Accepted`
```json
{ "status": "started" }
```

**Errors:** `409` bulk match already running

---

### `GET /api/dh/unmatched`

Auth: RequireAuth

Returns inventory cards that do not yet have a DH mapping (push status = unmatched).

**Response:** `200 OK`
```json
{
  "unmatched": [
    {
      "purchase_id": "uuid",
      "card_name": "Charizard",
      "set_name": "Base Set",
      "card_number": "4",
      "cert_number": "12345678",
      "grade": 10,
      "cl_value_cents": 120000,
      "candidates": [
        { "dh_card_id": 123, "card_name": "Charizard", "set_name": "Base Set" }
      ]
    }
  ],
  "count": 1
}
```
`candidates` is present only for ambiguous matches.

---

### `GET /api/dh/intelligence`

Auth: RequireAuth

Returns market intelligence data for a specific card.

**Query params:** `card_name` (required), `set_name` (required), `card_number` (optional)

**Response:** `200 OK` — market intelligence object

**Errors:** `400` missing card_name or set_name; `404` no intelligence data found

---

### `GET /api/dh/suggestions`

Auth: RequireAuth

Returns the latest DH buy/sell suggestions.

**Response:** `200 OK`
```json
{
  "suggestions": [
    {
      "suggestionDate": "2025-01-15",
      "type": "cards",
      "category": "hottest_cards",
      "rank": 1,
      "isManual": false,
      "dhCardId": "12345",
      "cardName": "Charizard",
      "setName": "Base Set",
      "cardNumber": "4",
      "imageUrl": "https://...",
      "currentPriceCents": 120000,
      "confidenceScore": 0.95,
      "reasoning": "Strong demand...",
      "structuredReasoning": "{...}",
      "metrics": "{...}",
      "sentimentScore": 0.4,
      "sentimentTrend": 0.1,
      "sentimentMentions": 12,
      "fetchedAt": "2025-01-15T10:00:00Z"
    }
  ],
  "count": 10
}
```

`structuredReasoning` and `metrics` hold pre-encoded JSON and are strings on the
wire, not objects.

---

### `GET /api/dh/suggestions/inventory-alerts`

Auth: RequireAuth

Cross-references latest DH suggestions against current inventory. Returns only suggestions that match cards in your unsold inventory.

**Response:** `200 OK`
```json
{
  "alerts": [
    { ...Suggestion... }
  ],
  "count": 3
}
```

---

### `GET /api/dh/status`

Auth: RequireAuth

Returns aggregate stats for the DH integration including match counts, API health, and remote inventory/order counts.

**Response:** `200 OK`
```json
{
  "intelligence_count": 500,
  "intelligence_last_fetch": "2025-01-15T10:00:00Z",
  "suggestions_count": 20,
  "suggestions_last_fetch": "2025-01-15T10:00:00Z",
  "unmatched_count": 5,
  "dismissed_count": 2,
  "pending_count": 3,
  "mapped_count": 120,
  "bulk_match_running": false,
  "bulk_match_last_matched": 118,
  "bulk_match_last_failed": 2,
  "api_health": {
    "totalCalls": 100,
    "successRate": 98.5,
    "avgLatencyMs": 220
  },
  "dh_inventory_count": 130,
  "dh_listings_count": 80,
  "dh_orders_count": 45,
  "last_orders_poll_at": "2025-01-15T10:00:00Z",
  "orders_matched_count_24h": 12,
  "orders_orphan_count_24h": 1,
  "orders_already_sold_count_24h": 0,
  "pending_received_count": 2,
  "unenrolled_received_count": 0,
  "psa_quota": {
    "day": "2025-01-15",
    "total": 14,
    "by_caller": {
      "dh_push dh:psa_import key1": 11,
      "cert_enrich psa:cert_lookup key1": 2,
      "cert_enrich psa:image_fetch key1": 1
    },
    "spent_keys": [1]
  }
}
```

`psa_quota` counts today's (UTC) calls that spend PSA API quota (100 per key
per day), whether the app calls PSA directly (`psa:` routes) or DH calls PSA
with a key we forward (`dh:` routes). Each `by_caller` key is
`<caller> <route> key<N>`, where N is the key's position in `PSA_ACCESS_TOKEN`,
never the key itself. `spent_keys` lists the positions PSA or DH reported spent;
no caller sends those keys again until UTC midnight. Counts are rows in
`api_calls` with `provider = 'psa'`, so they survive restarts. The field is
absent when the DH client is not configured.

This is the only endpoint in the API that uses `snake_case` keys throughout
(`dh_status_handler.go:168-199`) — it mirrors DH's own naming rather than the
camelCase used everywhere else. Do not "fix" a client that reads these keys.

`bulk_match_error` is `omitempty` and therefore **absent** when the last bulk
match succeeded; it carries the error string otherwise. `api_health`,
`dh_inventory_count`, `dh_listings_count`, `dh_orders_count`,
`last_orders_poll_at` and the three `orders_*_24h` counters are likewise
`omitempty`. The remaining keys are always present.

The `orders_*_24h` counters count recorded events, not rows fetched by the scheduled
poll. Its seven-day lookback emits orphan/already-sold events only for orders whose
`sold_at` is strictly newer than the stored cursor; replayed skips appear only in
poll summary logs. A late orphan at or before that cursor does not raise the admin
orphan alarm. Newly created sales still emit matched events regardless of age.

Two of the counts are deliberately different views of "pending", and the gap
between them is the diagnostic:

- `pending_count` — every row with `dh_push_status='pending'`.
- `pending_received_count` — what `GET /api/dh/pending` actually drains
  (`dh_push_status='pending'` **and** `received_at IS NOT NULL`). It lags
  `pending_count` when a CardLadder refresh has enrolled rows that have not been
  received yet; the difference points at the receipt gap.
- `unenrolled_received_count` — received, unsold rows carrying no push-pipeline
  state at all. Non-zero means Cert Intake is creating rows the DH sync cannot
  see; it should normally be `0`.

---

### `GET /api/dh/events`

Auth: RequireAuth

Returns the recorded DH pipeline state-transition trail for a single purchase or cert,
newest first. `/api/dh/status` answers "is the pipeline healthy"; this answers "why is
this one item stuck".

**Query parameters:**

| Param | Required | Description |
|-------|----------|-------------|
| `purchaseId` | one of | Purchase UUID. Mutually exclusive with `cert`. |
| `cert` | one of | PSA cert number. Reaches orphan events that carry no purchase id. |
| `limit` | no | Max rows (default 100, capped at 500). |

Exactly one of `purchaseId` or `cert` must be supplied — an unfiltered listing is
deliberately not offered.

**Response:** `200 OK`
```json
{
  "events": [
    {
      "id": 4821,
      "event_at": "2025-01-15T10:00:00Z",
      "purchase_id": "uuid",
      "cert_number": "12345678",
      "type": "pushed",
      "source": "dh_push",
      "prev_push_status": "pending",
      "new_push_status": "pushed",
      "dh_inventory_id": 67890,
      "dh_card_id": 12345,
      "sale_price_cents": 4500,
      "notes": ""
    }
  ],
  "count": 1,
  "limit": 100
}
```

Monetary values keep the explicit `_cents` suffix rather than converting to USD: this is
a diagnostic view of what was written to `dh_state_events`, and a reader comparing it
against the row wants the stored value. Empty fields are omitted.

**Errors:** `400` neither or both subjects supplied, or a non-positive/non-numeric
`limit`; `500` lookup failed; `503` DH event history not configured

Rows are pruned by the DH event cleanup scheduler (`DH_EVENT_RETENTION_DAYS`, default 90
days) — see [SCHEDULERS.md](SCHEDULERS.md).

---

### `POST /api/dh/fix-match`

Auth: RequireAuth

Manually resolves an unmatched card by pasting a DH URL. Parses the DH card ID, saves the mapping, pushes to DH inventory, and marks the purchase as manually matched.

**Body:**
```json
{
  "purchaseId": "uuid",
  "dhUrl": "https://doubleholo.com/card/12345/..."
}
```

**Response:** `200 OK`
```json
{
  "status": "ok",
  "dhCardId": 12345,
  "dhInventoryId": 67890
}
```

**Errors:** `400` missing fields, invalid URL, or no market value; `404` purchase not found; `502` DH API error

---

### `POST /api/dh/select-match`

Auth: RequireAuth

Selects one of the stored ambiguous candidates for a purchase. Validates the choice against stored candidates, pushes to DH inventory, and persists the match.

**Body:**
```json
{
  "purchaseId": "uuid",
  "dhCardId": 12345
}
```

**Response:** `200 OK`
```json
{
  "status": "ok",
  "dhCardId": 12345,
  "dhInventoryId": 67890
}
```

**Errors:** `400` invalid fields, card ID not among candidates, or no market value; `404` purchase not found; `502` DH API error

---

### `POST /api/dh/unmatch`

Auth: RequireAuth

Resets a matched purchase back to unmatched status, clearing the DH card ID, inventory ID, and stored candidates. Use this to manually correct a bad match before retrying.

**Body:**
```json
{ "purchaseId": "uuid" }
```

**Response:** `200 OK`
```json
{ "status": "ok" }
```

**Errors:** `400` missing purchaseId; `404` purchase not found; `500` DB error

---

### `POST /api/dh/retry-match`

Auth: RequireAuth

Re-runs the full DH match pipeline for an unmatched purchase. First attempts standard cert resolution; if not found or ambiguous with no candidates, falls back to PSA import. The purchase must be in `unmatched` status (call `/api/dh/unmatch` first if needed).

**Body:**
```json
{ "purchaseId": "uuid" }
```

**Response:** `200 OK`
```json
{
  "status": "ok",
  "dhCardId": 12345,
  "dhInventoryId": 67890
}
```

**Errors:** `400` missing purchaseId or purchase not in unmatched status; `404` purchase not found; `422` ambiguous match (candidates updated — use Select) or PSA import unavailable; `502` DH API error

---

### `POST /api/dh/approve/{purchaseId}`

Auth: RequireAuth

Approves a held DH push item. Clears the hold and re-queues the purchase for DH push.

**Path params:** `purchaseId` (purchase UUID)

**Response:** `200 OK`
```json
{ "status": "approved" }
```

**Errors:** `400` validation error; `404` purchase not found; `503` DH approve service not configured

---

### `GET /api/admin/dh-push-config`

Auth: RequireAdmin

Returns the current DH push safety configuration (thresholds for price swing, disagreement, etc.).

**Response:** `200 OK` — `DHPushConfig`
```json
{
  "swingPctThreshold": 20,
  "swingMinCents": 5000,
  "disagreementPctThreshold": 25,
  "unreviewedChangePctThreshold": 15,
  "unreviewedChangeMinCents": 3000,
  "initialPushValueFloorPct": 50,
  "listingsPaused": false,
  "updatedAt": "2025-01-01T00:00:00Z"
}
```

`listingsPaused: true` short-circuits `ListPurchases` before the inline
`psa_import` push: nothing is sent to DoubleHolo and the `in_stock` → `listed`
flip is skipped, so items stay unlisted on DH. It exists for card-show
liquidation windows where local sales should not be undercut by live DH
listings (`dh_types.go:13-18`).

**Errors:** `503` DH approve service not configured

---

### `PUT /api/admin/dh-push-config`

Auth: RequireAdmin

Saves the DH push safety configuration.

**Body:** `DHPushConfig` object (same shape as GET response)

**Response:** `200 OK` — updated `DHPushConfig`

**Errors:** `400` validation error; `503` DH approve service not configured

---

### `POST /api/admin/dh-reconcile/trigger`

Auth: RequireAdmin

Runs the DH inventory reconciler synchronously, scanning for purchases that were
deleted on DH and resetting their push state so the push pipeline can re-enrol
them. Mirrors the hourly scheduler's work on demand.

**Body:** (empty)

**Response:** `200 OK` — `ReconcileResult`
```json
{
  "scanned": 42,
  "missingOnDH": 3,
  "reset": 3,
  "errors": [],
  "resetIds": ["p-123", "p-456", "p-789"]
}
```

**Errors:** `502` reconcile run failed; `503` DH reconciler not configured

---

## Admin Price Flags

### `GET /api/admin/price-flags`

Auth: RequireAdmin

Lists price flags for admin review.

**Query params:** `status` (optional: `open`, `resolved`, `all`; defaults to `open`)

**Response:** `200 OK`
```json
{
  "flags": [
    {
      "id": 1,
      "purchaseId": "uuid",
      "flaggedBy": 1,
      "flaggedAt": "2025-01-01T00:00:00Z",
      "reason": "wrong_match",
      "cardName": "Charizard",
      "setName": "Base Set",
      "cardNumber": "4",
      "grade": 10,
      "certNumber": "12345678",
      "flaggedByEmail": "user@example.com",
      "marketPriceCents": 120000,
      "clValueCents": 115000,
      "reviewedPriceCents": 0,
      "sourcePrices": []
    }
  ],
  "total": 1
}
```

Each element is a `PriceFlagWithContext`, which embeds `PriceFlag` — so `id`,
`purchaseId`, `flaggedBy`, `flaggedAt`, `reason`, `resolvedAt` and `resolvedBy`
are promoted from the embedded type (`price_flags.go:43-51`). `resolvedAt` and
`resolvedBy` are `omitempty` pointers: they are **absent** for open flags, and
populated only in the `status=resolved` and `status=all` responses. `setName`,
`cardNumber` and `sourcePrices` are also `omitempty`.

**Errors:** `400` invalid status value

---

### `PATCH /api/admin/price-flags/{flagId}/resolve`

Auth: RequireAdmin

Resolves a price flag.

**Path params:** `flagId` (int64)

**Response:** `204 No Content`

**Errors:** `400` invalid flag ID; `404` flag not found or already resolved

---

## Admin — CardLadder

### `POST /api/admin/cardladder/config`

Auth: RequireAdmin

Authenticates with Card Ladder via Firebase and stores the refresh token.

**Body:**
```json
{
  "email": "user@example.com",
  "password": "secret",
  "collectionId": "collection-uuid",
  "firebaseApiKey": "AIza..."
}
```

**Response:** `200 OK`
```json
{ "status": "connected" }
```

**Errors:** `400` missing required fields; `401` Firebase authentication failed

---

### `GET /api/admin/cardladder/status`

Auth: RequireAdmin

Returns the current Card Ladder connection status including mapped card count and last refresh run stats.

**Response:** `200 OK`
```json
{
  "configured": true,
  "email": "user@example.com",
  "collectionId": "collection-uuid",
  "cardsMapped": 120,
  "priceStats": {
    "unsoldTotal": 200,
    "withCLValue": 180,
    "syncedCount": 175,
    "oldestUpdate": "2025-01-01T00:00:00Z",
    "newestUpdate": "2025-01-15T10:00:00Z",
    "staleCount": 12
  },
  "lastRun": {
    "lastRunAt": "2025-01-15T10:00:00Z",
    "durationMs": 150000,
    "totalPurchases": 200,
    "updated": 15,
    "resolved": 3,
    "noCert": 1,
    "certResolveFailed": 0,
    "estimateFailed": 0,
    "noValue": 2,
    "quotaExhausted": false,
    "skippedQuota": 0,
    "cardsPushed": 4,
    "cardsRemoved": 1
  }
}
```

`email` and `collectionId` are present only when `configured` is `true`.
`cardsMapped`, `priceStats`, and `lastRun` are each omitted if their underlying
lookup fails or, for `lastRun`, if no run has been recorded — the handler logs
and continues rather than failing the whole response.

---

### `POST /api/admin/cardladder/refresh`

Auth: RequireAdmin

Triggers a manual Card Ladder value sync.

**Response:** `200 OK`
```json
{ "status": "refresh complete" }
```

**Errors:** `503` Card Ladder refresh scheduler not available

---

### `POST /api/admin/cardladder/add-card`

Auth: RequireAdmin

Adds a single card to the Card Ladder collection by cert number.

**Body:**
```json
{
  "certNumber": "12345678",
  "grader": "psa",
  "investment": 840.00,
  "datePurchased": "2025-01-15"
}
```
`grader` defaults to `"psa"`. `datePurchased` is optional.

**Response:** `200 OK`
```json
{
  "certNumber": "12345678",
  "player": "Charizard",
  "set": "Base Set",
  "condition": "PSA 10",
  "estimatedValue": 1200.00,
  "status": "synced"
}
```

`status` is `"synced"`, `"skipped"`, or `"error"`; an `error` string field is
present only when `status` is `"error"`. `investment` (request) and
`estimatedValue` (response) are in **dollars**, not cents — this endpoint
speaks Card Ladder's units rather than SlabLedger's.

**Errors:** `400` missing certNumber; `412` Card Ladder not configured; `503` client not configured

---

### `POST /api/admin/cardladder/sync-to-cl`

Auth: RequireAdmin

Pushes all unsold purchases with cert numbers to the Card Ladder collection. Cards already present are skipped.

**Response:** `200 OK` — `CLSyncResult`
```json
{
  "synced": 10,
  "skipped": 5,
  "failed": 0,
  "total": 15,
  "results": [
    {
      "certNumber": "12345678",
      "player": "Charizard",
      "set": "Base Set",
      "condition": "PSA 10",
      "estimatedValue": 1200.00,
      "status": "synced"
    }
  ]
}
```

Each entry in `results` is the same shape as the `add-card` response: `status`
is `"synced"`, `"skipped"`, or `"error"`, with an `error` string present only
in the `"error"` case, and `estimatedValue` in **dollars**.

**Errors:** `412` Card Ladder not configured; `503` client or purchase lister not available

---

### `GET /api/admin/cardladder/failures`

Auth: RequireAdmin

Returns a breakdown of per-purchase Card Ladder mapping/sync failures for the admin UI. Query param `limit` (default 50, max 200) controls the sample list size.

**Response:** `200 OK` — `IntegrationFailuresReport`
```json
{
  "byReason": {
    "card_not_found": 3,
    "token_expired": 1
  },
  "samples": [
    {
      "purchaseId": "uuid",
      "certNumber": "12345678",
      "cardName": "Charizard",
      "reason": "card_not_found",
      "errorAt": "2026-04-13T10:00:00Z"
    }
  ]
}
```

**Errors:** `500` internal error

### `GET /api/admin/cardladder/coverage`

Auth: RequireAdmin

Reports CardLadder value coverage by purchase month and intake cohort.

Unlike `/status`, which summarizes freshness over live unsold inventory, this covers **all** purchases including sold ones and rows in closed campaigns.

Coverage is measured on `cl_value_updated_at`, not `cl_value_cents` — the latter is also written by the Shopify external import without ever calling CardLadder.

Buckets, evaluated in order:

| Bucket | Meaning |
|---|---|
| `resolved` | CardLadder returned a positive value at least once |
| `unresolved` | CardLadder was asked and failed (today: always `no_value`) |
| `pending` | Skipped at the quota wall, or not yet swept and still sweep-eligible |
| `stranded` | Created after CardLadder went live, never priced, and no longer reachable by the sweep (sold, or campaign closed). Non-zero is a data-quality alarm |
| `preCL` | Created before CardLadder existed (before `eraStart`); will never be swept |

`pct` is `resolved / (resolved + unresolved)`. `pending`, `stranded` and `preCL` are excluded from the denominator, so `rows` is a full total and does not equal it. `pct` is `null`, not `0`, when the denominator is empty.

`reassigned` counts rows whose `purchase_source` is set but whose `campaign_id` is `external` — the two possible cohort definitions disagreeing. It is reported so drift is visible.

**Response:** `200 OK` — `CLCoverageReport`
```json
{
  "eraStart": "2026-04-13T04:00:13Z",
  "months": [
    {
      "month": "2026-07",
      "reassigned": 0,
      "campaign": {"rows": 20, "resolved": 20, "unresolved": 0, "pending": 0, "stranded": 0, "preCL": 0, "pct": 100.0},
      "external": {"rows": 71, "resolved": 56, "unresolved": 15, "pending": 0, "stranded": 0, "preCL": 0, "pct": 78.9},
      "unresolvedByReason": {"no_value": 15}
    }
  ]
}
```

**Errors:** `500` internal error

The same query is available offline as `scripts/cl-coverage.sql`.

---

## Admin — PSA Sync

### `GET /api/admin/psa-sync/status`

Auth: RequireAdmin

Returns PSA sync configuration and last-run stats.

**Response:** `200 OK`
```json
{
  "configured": true,
  "interval": "24h",
  "pendingCount": 3,
  "snapshotFetchedAt": "2026-07-12T09:00:00Z",  // when the harvester last stored portal rows (omitted before first harvest)
  "lastRun": {
    "lastRunAt": "2025-01-15T10:00:00Z",
    "durationMs": 4500,
    "lastError": "",
    "allocated": 8,
    "updated": 2,
    "refunded": 0,
    "unmatched": 1,
    "ambiguous": 1,
    "skipped": 0,
    "failed": 0,
    "totalRows": 12
  }
}
```

`lastError` is omitted when the run succeeded. `pendingCount` and `lastRun` are
omitted when their lookup fails or no run has been recorded; `configured` reports
whether the portal sync is wired at all, which is separate from whether the daily
run is enabled via `PSA_SYNC_ENABLED`.

---

### `POST /api/admin/psa-sync/refresh`

Auth: RequireAdmin

Triggers a manual PSA sync cycle (fetches from Google Sheet and runs import pipeline).

**Body:** (empty)

**Response:** `200 OK`
```json
{ "status": "sync complete" }
```

**Errors:** `503` PSA sync scheduler not available; `500` sync failed

---

### `GET /api/admin/psa-sync/pending`

Auth: RequireAdmin

Lists all pending PSA import items awaiting manual resolution (ambiguous or unmatched).

**Response:** `200 OK`
```json
{
  "items": [
    {
      "id": "uuid",
      "certNumber": "12345678",
      "cardName": "Charizard",
      "setName": "Base Set",
      "cardNumber": "4",
      "grade": 10,
      "buyCostCents": 84000,
      "purchaseDate": "2025-01-15",
      "status": "ambiguous",
      "candidates": ["Campaign A", "Campaign B"],
      "source": "scheduler",
      "createdAt": "2025-01-15T10:00:00Z"
    }
  ]
}
```

`status` is `"ambiguous"` or `"unmatched"`; `source` is `"scheduler"` or
`"manual"`. `PendingItem` also carries `resolvedAt` and `resolvedCampaignId`,
but this endpoint queries `WHERE resolved_at IS NULL`
(`postgres/pending_items.go:94`), so both are always absent here.

---

### `POST /api/admin/psa-sync/pending/{id}/assign`

Auth: RequireAdmin

Assigns a pending item to a campaign by creating a purchase and resolving the pending item.

**Path params:** `id` (pending item UUID)

**Body:**
```json
{ "campaignId": "uuid" }
```

**Response:** `200 OK` — `Purchase` object

**Errors:** `400` missing campaignId; `404` pending item not found; `409` cert number already exists; `503` purchase creation not available

---

### `DELETE /api/admin/psa-sync/pending/{id}`

Auth: RequireAdmin

Dismisses a pending item without creating a purchase.

**Path params:** `id` (pending item UUID)

**Response:** `204 No Content`

**Errors:** `404` pending item not found

---

## PSA Campaign Sync

See [docs/psa-harvester.md](psa-harvester.md#campaign-sync) for the harvester-side flow
(snapshot fetch, push-queue drain, `updateCampaign`). The endpoints below are the app's
read + human-approval surface; the app never contacts psacard.com directly.

### `POST /api/campaigns/{id}/psa-propose-create`

Auth: RequireAuth

Builds the full PSA portal `formData` for an internal campaign that is not yet linked to a portal campaign, and enqueues it as a pending `create` for human approval. The app does not contact psacard.com — the harvester drains the queue.

Rejected if the campaign is already linked, or if a create for it is already queued. A previously pushed-but-unlinked create is also rejected: the portal campaign already exists, so it should be linked manually (`psa-link`) rather than created twice.

**Path params:** `id` (campaign UUID)

**Body:** (empty)

**Response:** `200 OK`
```json
{
  "pushId": "uuid",
  "formData": { }
}
```
`formData` is the translated portal payload (`CampaignFormData`).

**Errors:** `400` campaign already linked to a PSA portal campaign, or the campaign could not be translated; `404` campaign not found; `409` a create is already queued, or one was already pushed but not linked; `503` PSA campaign sync not enabled, PSA catalog not enabled, or the catalog is stale — run `cmd/psa-harvest`; `500` internal error

---

### `GET /api/psa-campaigns`

Auth: RequireAuth

Returns the most recent PSA portal campaign snapshot (written by the harvester).

**Response:** `200 OK`
```json
{
  "campaigns": [
    {
      "campaignRequestId": "12345",
      "name": "Pokemon Vintage",
      "type": "CATEGORY",
      "status": "PAUSED",
      "category": "POKEMON",
      "buyPercentClv": 78,
      "buyBox": {
        "gradeMin": "8",
        "gradeMax": "10",
        "yearMin": 1998,
        "yearMax": 2003,
        "priceMinCents": 5000,
        "priceMaxCents": 50000,
        "clvConfidenceMin": 60,
        "buyerFlatFeeCents": 300
      },
      "dailyBudgetCents": 100000,
      "dailySpecLimit": 20,
      "subjectFilter": { "type": "Target", "subjects": [{ "id": 1, "name": "Charizard" }] },
      "publisherFilter": { "type": "Target", "subjects": [] },
      "createdAt": "2025-01-15T10:00:00Z",
      "updatedAt": "2025-01-15T10:00:00Z"
    }
  ],
  "fetchedAt": "2025-01-15T10:00:00Z"
}
```

**Errors:** `503` PSA campaign sync not enabled; `500` internal error

---

### `GET /api/psa/subjects`

Auth: RequireAuth

Returns the persisted PSA subject catalog (Pokemon category) harvested by
`cmd/psa-harvest`, for the campaign form's subject-name typeahead. Served
entirely from the database — the main server never contacts psacard.com.

**Response:** `200 OK`
```json
{
  "subjects": [{ "id": 22210, "name": "Machamp" }],
  "fetchedAt": "2026-08-06T10:00:00Z"
}
```

**Errors:** `503` PSA campaign sync not enabled; `500` internal error

---

### `POST /api/campaigns/{id}/psa-link`

Auth: RequireAuth

Links an internal campaign to a PSA portal campaign by request ID.

**Path params:** `id` (internal campaign UUID)

**Body:**
```json
{ "psaCampaignRequestId": "12345" }
```

**Response:** `200 OK` — full `Campaign` object (with `psaCampaignRequestId` set)

**Errors:** `404` campaign not found; `400` invalid campaign data; `500` internal error

---

### `POST /api/campaigns/{id}/psa-propose`

Auth: RequireAuth

Computes the diff between an internal campaign and its linked PSA portal campaign (from
the latest snapshot) and enqueues it as a `pending` row in the push queue for human
approval. If there are no changes, no row is enqueued.

**Path params:** `id` (internal campaign UUID)

**Body:** (empty)

**Response:** `200 OK`
```json
{
  "pushId": "uuid",
  "diff": {
    "changes": [
      { "field": "bidPercentage", "old": "75", "new": "78" }
    ]
  }
}
```
`pushId` is omitted when `diff.changes` is empty (nothing was enqueued).

**Errors:** `503` PSA campaign sync not enabled; `400` campaign not linked to a PSA
portal campaign; `404` campaign not found or linked PSA campaign not found in snapshot;
`500` internal error

---

### `POST /api/campaigns/{id}/psa-publish`

Auth: RequireAuth

Approves a pending push-queue row. This does not contact PSA directly — the row is
marked `approved` and the next harvester run drains it via `updateCampaign`.

**Path params:** `id` (internal campaign UUID)

**Body:**
```json
{ "pushId": "uuid", "approvedBy": "username" }
```

**Response:** `200 OK`
```json
{ "pushId": "uuid", "status": "approved" }
```

**Errors:** `503` PSA campaign sync not enabled; `409` push row is not pending; `500`
internal error

---

### `GET /api/psa-pushes`

Auth: RequireAuth

Returns the most recent push-queue row per internal campaign (any status), for the
UI's pending/in-flight/failed indicators and the publish modal. Creates echo the full
proposed `formData`; updates echo the field `diff`.

**Response:** `200 OK`
```json
{
  "pushes": [
    {
      "campaignId": "uuid",
      "pushId": "uuid",
      "operation": "create",
      "status": "pending",
      "formData": { "campaignName": "…", "bidPercentage": 72 },
      "requestedBy": "user@example.com",
      "updatedAt": "2026-07-14T12:00:00Z"
    },
    {
      "campaignId": "uuid",
      "pushId": "uuid",
      "operation": "update",
      "status": "failed",
      "error": "portal 500",
      "diff": { "changes": [ { "field": "bidPercentage", "old": "70", "new": "72" } ] },
      "requestedBy": "user@example.com",
      "approvedBy": "user@example.com",
      "updatedAt": "2026-07-14T13:00:00Z"
    }
  ]
}
```

**Errors:** `503` PSA campaign sync not enabled; `500` internal error

---

## Opportunities

### `GET /api/opportunities/acquisition`

Auth: RequireAuth

Returns raw-to-graded arbitrage opportunities across all campaigns.

**Response:** `200 OK` — Array of `AcquisitionOpportunity`
```json
[
  {
    "cardName": "Charizard",
    "setName": "Base Set",
    "cardNumber": "4",
    "certNumber": "12345678",
    "rawNMCents": 50000,
    "gradedEstimates": { "10": 120000, "9": 80000 },
    "bestGrade": "10",
    "bestGradedCents": 120000,
    "profitCents": 55000,
    "profitROI": 1.1,
    "source": "doubleholo"
  }
]
```

---

## Intelligence

### `GET /api/intelligence/niches`

Auth: RequireAuth

Returns ranked acquisition-niche opportunities: `(character, era, grade)` buckets where consumer demand is strong relative to our current campaign coverage. Backed by cached DoubleHolo analytics data refreshed daily by the DH analytics scheduler.

**Query parameters** (all optional):

| Param | Values | Default | Notes |
|---|---|---|---|
| `window` | `7d`, `30d` | `30d` | Demand/analytics aggregation window |
| `limit` | 1..200 | 50 | Clamped to 200 |
| `sort` | `opportunity_score`, `demand_score`, `velocity_change_pct`, `low_coverage` | `opportunity_score` | |
| `min_data_quality` | `""`, `proxy`, `full` | `""` | When `full`, excludes proxy-only rows — use post-launch-gate |
| `era` | DH era enum (e.g. `sword_shield`) | — | Optional filter |
| `grade` | 7..10 | — | Optional filter; 0 or missing = all grades |

**Response:** `200 OK`
```json
{
  "opportunities": [
    {
      "character": "Umbreon",
      "era": "sword_shield",
      "grade": 10,
      "demand": {
        "score": 0.82,
        "views": 843,
        "wishlist_adds": 47,
        "data_quality": "proxy",
        "computed_at": "2026-04-15T02:00:00Z"
      },
      "market": {
        "median_days_to_sell": 9.8,
        "velocity_change_pct": 15.2,
        "active_listing_count": 42,
        "sample_size": 312,
        "analytics_not_computed": false,
        "computed_at": "2026-04-15T03:15:00Z"
      },
      "coverage": {
        "our_unsold_count": 2,
        "active_campaign_ids": [],
        "covered": false
      },
      "opportunity_score": 0.64
    }
  ],
  "meta": {
    "window": "30d",
    "limit": 50,
    "sort": "opportunity_score",
    "total_count": 387
  }
}
```

`demand` is `null` when no demand data is cached for the bucket. `market` is `null` when analytics returned `404 analytics_not_computed` (normal during DH's initial pipeline warmup). `market.median_days_to_sell` and `market.velocity_change_pct` are `null` when the underlying JSON lacked those fields.

**Errors:** `400` invalid `window`, `sort`, or out-of-range `grade`; `500` internal


---

### `GET /api/intelligence/campaign-signals`

Auth: RequireAuth

Returns per-campaign demand-velocity signals derived from the cached DH analytics rows: for each campaign, how many of its tracked characters are accelerating vs decelerating, and the strongest movers in each direction.

**Response:** `200 OK`
```json
{
  "computed_at": "2025-01-01T00:00:00Z",
  "data_quality": "ok",
  "signals": [
    {
      "campaign_id": "uuid",
      "campaign_name": "Pokemon Base 2025 Q1",
      "tracked_characters": 12,
      "accelerating_count": 5,
      "decelerating_count": 3,
      "median_velocity_change_pct": 0.08,
      "data_quality": "ok",
      "computed_at": "2025-01-01T00:00:00Z",
      "top_accelerating": [
        {
          "character": "Charizard",
          "velocity_change_pct": 0.34,
          "median_days_to_sell": 11.5,
          "sample_size": 42
        }
      ],
      "top_decelerating": []
    }
  ]
}
```
`computed_at` (top level and per signal) is `null` when no cached analytics rows carried a timestamp. `median_days_to_sell` is `null` when the cached row lacked the field. Unparseable cache rows are skipped and logged rather than failing the request.

**Errors:** `500` internal error
