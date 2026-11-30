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

## Standard Workflow

1. **Check session readiness first:**
   - Call `pomelli_status`.
   - If `ready` is `false` (`needs_login: true` or `geo_blocked: true`), **stop and notify the user** — never attempt to handle Google credentials or bypass sign-in/CAPTCHA prompts.
2. **Ensure Business Profile exists (one-time per brand):**
   - If `url` is `/pomelli/onboarding`, run `pomelli_extract_dna(business_url)` with the client's website URL and wait for completion.
3. **Generate assets:**
   - **Campaign:** Call `pomelli_create_campaign(brief, aspect_ratio)` where `aspect_ratio` is `"story"` (9:16), `"square"` (1:1), or `"feed"` (4:5).
     - Specify target language inside `brief` if non-English copy is needed (e.g. `"Write all copy in Dutch."`).
     - If `failed_detected` is `true` ("high demand"), retry once or inform the user.
     - If `idle` is `false`, call `pomelli_wait_done(timeout_s=300)` **before** downloading.
   - **Photoshoot:** Call `pomelli_photoshoot`:
     - Real product photo (best fidelity): pass `image_path` (absolute path to local product photo) or `asset_index`, plus `aspect_ratio` and `out_dir`.
     - Prompt-based render (no product photo needed): pass `prompt`, `aspect_ratio`, and `out_dir`.
   - **Brand Book:** Call `pomelli_brand_book(cover_index=0)` to retrieve or generate the Brand Book.
4. **Download generated images:**
   - Always ensure generation has settled (`pomelli_wait_done`) before calling `pomelli_download_assets(out_dir)` — downloading early captures stale or partial images.
   - Inspect downloaded file paths and share/attach them cleanly.

## Guardrails

- **Never click upload buttons with `pomelli_click`.** Always use `pomelli_upload(click_target, file_path)` (or `pomelli_photoshoot(image_path=...)`) so Chrome intercepts the file chooser without opening a blocking native OS dialog.
- **Respect monthly beta quota (~300 image generations/month per Google account).** Draft clear, complete briefs before generating rather than running speculative loops.
- **Human review required before publishing.** AI creatives can invent product details or mangle prices — always flag outputs for human review before external posting.
- **UI drift fallback:** If a high-level flow fails due to a Pomelli UI update, call `pomelli_snapshot` and `pomelli_read_page` to inspect visible controls, then step through with `pomelli_click` / `pomelli_fill` / `pomelli_press`.
