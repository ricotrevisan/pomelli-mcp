---
name: pomelli
description: >-
  Generate on-brand marketing campaigns, product photoshoots, Brand Books, and
  Business DNA profiles via the `pomelli` MCP server (Google Labs Pomelli).
  Use when asked for brand-consistent social creatives, ad concepts, product
  photography, or brand guidelines.
---

# Pomelli MCP Skill

Use the **`pomelli` MCP server** (`pomelli_*` tools) whenever you need on-brand marketing assets generated from the client's Business Profile in Google Labs Pomelli.

## When to use Pomelli

- **Social & ad campaigns** (multi-creative sets with copy + visuals): `pomelli_create_campaign`
- **Product photography or on-brand editorial imagery**: `pomelli_photoshoot`
- **Shareable Brand Book / brand guidelines**: `pomelli_brand_book`
- **Initial brand onboarding from a website URL**: `pomelli_extract_dna`

Prefer `pomelli_*` MCP tools over manual browser automation for all Pomelli workflows.

## Multi-Account Selection

When Chrome is signed into multiple Google accounts, Pomelli hosts each account at `/pomelli` (account `0`) or `/u/N/pomelli` (account `N > 0`):

- Server default: set `POMELLI_ACCOUNT=<N>` (defaults to `0`).
- Per-call override: pass `account: N` to **any** `pomelli_*` tool (`pomelli_status`, `pomelli_goto`, `pomelli_create_campaign`, `pomelli_photoshoot`, `pomelli_brand_book`, `pomelli_extract_dna`, etc.).
- Tab selection is account-aware — acting on `account: 1` never drives `account: 0`'s tab. Always check `account` and `account_email` returned by `pomelli_status` to confirm you are on the intended Google account (account indexes reflect Chrome's sign-in order).

## Standard Workflow

1. **Check session readiness first:**
   - Call `pomelli_status` (passing `account: N` if targeting a non-default Google account).
   - Verify `account`, `account_email`, `profile_state` (`exists`, `onboarding`, or `unknown`), `has_business_profile`, and `in_onboarding`.
   - If `ready` is `false` (`needs_login: true` or `geo_blocked: true`), **stop and notify the user** — never attempt to handle Google credentials or bypass sign-in/CAPTCHA prompts.
2. **Ensure Business Profile exists (one-time per brand):**
   - If `in_onboarding` is `true` (and `has_business_profile` is `false`), run `pomelli_extract_dna(business_url, account=...)` with the client's website URL and wait for completion.
   - If `has_business_profile` is `true`, `pomelli_extract_dna` will refuse with a `profile exists; reset required` error. **Never click "Reset Business Profile"** — ask the user before making any profile reset manually.
3. **Generate assets:**
   - **Campaign:** Call `pomelli_create_campaign(brief, aspect_ratio, account=...)` where `aspect_ratio` is `"story"` (9:16), `"square"` (1:1), or `"feed"` (4:5).
     - Specify target language inside `brief` if non-English copy is needed (e.g. `"Write all copy in Dutch."`).
     - If `failed_detected` is `true` ("high demand"), retry once or inform the user.
     - When `idle` is `true`, **do not** run a redundant `pomelli_wait_done`. Only call `pomelli_wait_done(timeout_s=300, account=...)` if `idle` is `false`.
   - **Inspect structured campaign state & copy:** Call `pomelli_get_campaign(campaign_url=..., account=...)` to get `state` (`ready`/`generating`/`failed`) and per-creative `headline`, `caption`, `cta`, `card_url`, and dimensions without clicking individual cards.
   - **Photoshoot:** Call `pomelli_photoshoot`:
     - Real product photo (best fidelity): pass `image_path` (absolute path to local product photo) or `asset_index`, plus `aspect_ratio`, `out_dir`, and optional `account`.
     - Prompt-based render (no product photo needed): pass `prompt`, `aspect_ratio`, `out_dir`, and optional `account`.
   - **Brand Book:** Call `pomelli_brand_book(cover_index=0, account=...)` to retrieve or generate the Brand Book.
4. **Download generated images (Campaign Packet):**
   - Call `pomelli_download_assets(out_dir, campaign_url=..., account=...)`. On campaign pages it strictly filters out unrelated brand-profile/sidebar images, saves deterministic `creative-NN-<id>-<sha8>.<ext>` files, and writes `<out_dir>/manifest.json` pairing every file with its `headline`, `caption`, `cta`, pixel dimensions, `aspect_ratio`, `card_url`, `business_name`, and `account_email`.
   - Always visually QA downloaded images before sharing with clients, and share approved PNGs as clean full-size attachments.

## Guardrails

- **Never click "Reset Business Profile" or delete campaigns.** Destructive account/profile resets must only be done manually by the user. `pomelli_click` blocks top-bar global/destructive menus and refuses ambiguous multi-match clicks — if it reports multiple candidates, pass the explicit `index` or prefer `pomelli_get_campaign` instead of clicking card menus.
- **Never click upload buttons with `pomelli_click`.** Always use `pomelli_upload(click_target, file_path)` (or `pomelli_photoshoot(image_path=...)`) so Chrome intercepts the file chooser without opening a blocking native OS dialog.
- **Respect monthly beta quota (~300 image generations/month per Google account).** Draft clear, complete briefs before generating rather than running speculative loops.
- **Human review required before publishing.** AI creatives can invent product details or mangle prices — always flag outputs for human review before external posting.
- **UI drift fallback:** If a high-level flow fails due to a Pomelli UI update, call `pomelli_snapshot` and `pomelli_read_page` to inspect visible controls, then step through with `pomelli_click` / `pomelli_fill` / `pomelli_press`.
