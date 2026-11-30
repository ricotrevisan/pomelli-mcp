#!/usr/bin/env bash
set -euo pipefail

# install-node.sh — Install pomelli-mcp from GitHub Releases and optionally wire
# OpenClaw, Hermes, Pi, Claude Code, or Antigravity + an isolated Chrome CDP service.
#
# Examples:
#   # Install binary + wire OpenClaw (Fred / Cherry / James nodes):
#   curl -fsSL https://raw.githubusercontent.com/ricotrevisan/pomelli-mcp/rewrite/go/scripts/install-node.sh \
#     | bash -s -- --wire openclaw --install-cdp-service
#
#   # Preview actions without changing anything:
#   bash scripts/install-node.sh --wire openclaw --install-cdp-service --dry-run

REPO="${POMELLI_REPO:-ricotrevisan/pomelli-mcp}"
VERSION="${POMELLI_VERSION:-v0.3.0-go}"
INSTALL_DIR="${POMELLI_INSTALL_DIR:-$HOME/bin}"
CDP_URL="${POMELLI_CDP_URL:-http://127.0.0.1:9222}"
DEBUG_DIR="${POMELLI_DEBUG_DIR:-/tmp/pomelli-mcp-debug}"
WIRE=""
INSTALL_CDP_SERVICE=0
RESTART=0
DRY_RUN=0

usage() {
  cat <<'EOF'
Usage: install-node.sh [options]

Options:
  --version <tag>        Release tag to install (default: v0.3.0-go)
  --install-dir <dir>    Binary install directory (default: ~/bin)
  --cdp-url <url>        POMELLI_CDP_URL for MCP env (default: http://127.0.0.1:9222)
  --debug-dir <dir>      POMELLI_DEBUG_DIR for screenshots (default: /tmp/pomelli-mcp-debug)
  --wire <harness>       Wire MCP into: openclaw | hermes | pi | claude | antigravity | none
                         (default: auto-detect openclaw if ~/.openclaw/openclaw.json exists)
  --install-cdp-service  Write isolated systemd (Linux) or launchd (macOS) Chrome CDP unit
  --restart              Restart OpenClaw/Hermes gateway after wiring MCP
  --dry-run              Print planned actions without writing files or running downloads
  -h, --help             Show this help
EOF
}

while [[ $# -gt 0 ]]; do
  case "$1" in
    --version) VERSION="$2"; shift 2 ;;
    --install-dir) INSTALL_DIR="$2"; shift 2 ;;
    --cdp-url) CDP_URL="$2"; shift 2 ;;
    --debug-dir) DEBUG_DIR="$2"; shift 2 ;;
    --wire) WIRE="$2"; shift 2 ;;
    --install-cdp-service) INSTALL_CDP_SERVICE=1; shift ;;
    --restart) RESTART=1; shift ;;
    --dry-run) DRY_RUN=1; shift ;;
    -h|--help) usage; exit 0 ;;
    *) echo "Unknown option: $1" >&2; usage >&2; exit 2 ;;
  esac
done

OS="$(uname -s | tr '[:upper:]' '[:lower:]')"
ARCH_RAW="$(uname -m)"
case "$OS" in
  darwin|linux) ;;
  *) echo "Unsupported OS: $OS" >&2; exit 1 ;;
esac
case "$ARCH_RAW" in
  x86_64|amd64) ARCH="amd64" ;;
  arm64|aarch64) ARCH="arm64" ;;
  *) echo "Unsupported architecture: $ARCH_RAW" >&2; exit 1 ;;
esac

if [[ -z "$WIRE" ]]; then
  if [[ -f "$HOME/.openclaw/openclaw.json" ]]; then
    WIRE="openclaw"
  elif [[ -f "$HOME/.hermes/config.yaml" ]]; then
    WIRE="hermes"
  else
    WIRE="none"
  fi
fi

ASSET="pomelli-mcp_${VERSION}_${OS}_${ARCH}.tar.gz"
BASE_URL="https://github.com/${REPO}/releases/download/${VERSION}"
BIN_PATH="${INSTALL_DIR}/pomelli-mcp"

echo "==> Target: ${OS}/${ARCH} | Release: ${REPO}@${VERSION}"
echo "==> Binary: ${BIN_PATH}"
echo "==> Harness: ${WIRE} | CDP: ${CDP_URL}"

if [[ "$DRY_RUN" -eq 1 ]]; then
  echo "[dry-run] Would download ${BASE_URL}/${ASSET} and verify against checksums.txt"
  echo "[dry-run] Would install binary to ${BIN_PATH}"
else
  TMPDIR="$(mktemp -d)"
  trap 'rm -rf "$TMPDIR"' EXIT

  echo "==> Downloading ${ASSET}..."
  curl -fsSL "${BASE_URL}/${ASSET}" -o "${TMPDIR}/${ASSET}"
  curl -fsSL "${BASE_URL}/checksums.txt" -o "${TMPDIR}/checksums.txt"

  EXPECTED="$(grep "  ${ASSET}\$" "${TMPDIR}/checksums.txt" | awk '{print $1}')"
  if [[ -z "$EXPECTED" ]]; then
    echo "ERROR: ${ASSET} not found in checksums.txt" >&2
    exit 1
  fi
  if command -v sha256sum >/dev/null 2>&1; then
    ACTUAL="$(sha256sum "${TMPDIR}/${ASSET}" | awk '{print $1}')"
  else
    ACTUAL="$(shasum -a 256 "${TMPDIR}/${ASSET}" | awk '{print $1}')"
  fi
  if [[ "$EXPECTED" != "$ACTUAL" ]]; then
    echo "ERROR: SHA-256 mismatch for ${ASSET} (expected ${EXPECTED}, got ${ACTUAL})" >&2
    exit 1
  fi
  echo "==> Checksum verified (${ACTUAL:0:12}...)"

  mkdir -p "$INSTALL_DIR"
  tar -xzf "${TMPDIR}/${ASSET}" -C "$TMPDIR"
  install -m 0755 "${TMPDIR}/pomelli-mcp" "$BIN_PATH"
  echo "==> Installed $("${BIN_PATH}" --version) to ${BIN_PATH}"
fi

wire_json_mcp() {
  local cfg_path="$1"
  local mode="$2" # openclaw | mcpServers
  local ts
  ts="$(date -u +%Y%m%dT%H%M%SZ)"
  if [[ "$DRY_RUN" -eq 1 ]]; then
    echo "[dry-run] Would back up ${cfg_path} (if present) and register pomelli (${mode})"
    return
  fi
  mkdir -p "$(dirname "$cfg_path")"
  if [[ -f "$cfg_path" ]]; then
    cp -a "$cfg_path" "${cfg_path}.bak-pre-pomelli-${ts}"
  fi
  python3 - "$cfg_path" "$mode" "$BIN_PATH" "$CDP_URL" "$DEBUG_DIR" <<'PY'
import json, os, sys

cfg_path, mode, bin_path, cdp_url, debug_dir = sys.argv[1:6]
doc = {}
if os.path.exists(cfg_path):
    with open(cfg_path, "r", encoding="utf-8") as f:
        doc = json.load(f)

entry = {
    "command": bin_path,
    "args": [],
    "env": {
        "POMELLI_CDP_URL": cdp_url,
        "POMELLI_DEBUG_DIR": debug_dir,
    },
}

if mode == "openclaw":
    doc.setdefault("mcp", {}).setdefault("servers", {})["pomelli"] = entry
else:
    doc.setdefault("mcpServers", {})["pomelli"] = entry

with open(cfg_path, "w", encoding="utf-8") as f:
    json.dump(doc, f, indent=2)
    f.write("\n")
PY
  echo "==> Updated ${cfg_path} (backup created if pre-existing)"
}

case "$WIRE" in
  openclaw)
    wire_json_mcp "$HOME/.openclaw/openclaw.json" "openclaw"
    if [[ "$RESTART" -eq 1 && "$DRY_RUN" -eq 0 ]]; then
      if command -v openclaw >/dev/null 2>&1; then
        openclaw gateway restart
        openclaw mcp list || true
      fi
    else
      echo "Next (OpenClaw): openclaw gateway restart && openclaw mcp list"
    fi
    ;;
  hermes)
    if [[ "$DRY_RUN" -eq 1 ]]; then
      echo "[dry-run] Would back up ~/.hermes/config.yaml and run: hermes mcp add pomelli --command ${BIN_PATH} --env POMELLI_CDP_URL=${CDP_URL} POMELLI_DEBUG_DIR=${DEBUG_DIR}"
    else
      if [[ -f "$HOME/.hermes/config.yaml" ]]; then
        cp -a "$HOME/.hermes/config.yaml" "$HOME/.hermes/config.yaml.bak-pre-pomelli-$(date -u +%Y%m%dT%H%M%SZ)"
      fi
      HERMES_BIN="$(command -v hermes || echo "$HOME/.local/bin/hermes")"
      "$HERMES_BIN" mcp add pomelli --command "$BIN_PATH" --env "POMELLI_CDP_URL=${CDP_URL}" "POMELLI_DEBUG_DIR=${DEBUG_DIR}"
      "$HERMES_BIN" mcp test pomelli
      if [[ "$RESTART" -eq 1 ]]; then
        systemctl --user restart hermes-gateway.service hermes-serve.service
      fi
    fi
    ;;
  pi)
    wire_json_mcp "$HOME/.pi/agent/mcp.json" "mcpServers"
    ;;
  antigravity)
    wire_json_mcp "$HOME/.gemini/config/mcp_config.json" "mcpServers"
    ;;
  claude)
    if [[ "$DRY_RUN" -eq 1 ]]; then
      echo "[dry-run] Would run: claude mcp add -s user pomelli -- ${BIN_PATH}"
    else
      claude mcp add -s user pomelli -- "$BIN_PATH"
    fi
    ;;
  none)
    echo "==> Skipping harness wiring (--wire none)"
    ;;
  *)
    echo "Unknown --wire harness: ${WIRE}" >&2
    exit 2
    ;;
esac

if [[ "$INSTALL_CDP_SERVICE" -eq 1 ]]; then
  PROFILE_DIR="$HOME/.pomelli-chrome-profile"
  if [[ "$OS" == "linux" ]]; then
    CHROME_BIN=""
    for cand in /opt/agent-browser/chrome/chrome "$(command -v google-chrome 2>/dev/null || true)" "$(command -v chromium 2>/dev/null || true)" "$(command -v chromium-browser 2>/dev/null || true)" "$(command -v brave-browser 2>/dev/null || true)"; do
      if [[ -n "$cand" && -x "$cand" ]]; then
        CHROME_BIN="$cand"
        break
      fi
    done
    CHROME_BIN="${CHROME_BIN:-/usr/bin/google-chrome}"
    UNIT_PATH="$HOME/.config/systemd/user/pomelli-chrome-cdp.service"
    if [[ "$DRY_RUN" -eq 1 ]]; then
      echo "[dry-run] Would write ${UNIT_PATH} using ${CHROME_BIN} (profile: ${PROFILE_DIR})"
    else
      mkdir -p "$(dirname "$UNIT_PATH")"
      cat > "$UNIT_PATH" <<EOF
[Unit]
Description=Isolated Chrome CDP browser for Pomelli MCP (127.0.0.1:9222)
After=network-online.target

[Service]
Environment=DISPLAY=${DISPLAY:-:99}
ExecStart=${CHROME_BIN} --remote-debugging-address=127.0.0.1 --remote-debugging-port=9222 --user-data-dir=${PROFILE_DIR} --no-first-run --no-default-browser-check https://labs.google.com/pomelli
Restart=on-failure
RestartSec=5

[Install]
WantedBy=default.target
EOF
      echo "==> Wrote ${UNIT_PATH}"
      echo "Enable & start: systemctl --user daemon-reload && systemctl --user enable --now pomelli-chrome-cdp.service"
    fi
  else
    CHROME_BIN="/Applications/Google Chrome.app/Contents/MacOS/Google Chrome"
    if [[ ! -x "$CHROME_BIN" && -x "/Applications/Brave Browser.app/Contents/MacOS/Brave Browser" ]]; then
      CHROME_BIN="/Applications/Brave Browser.app/Contents/MacOS/Brave Browser"
    fi
    PLIST_PATH="$HOME/Library/LaunchAgents/com.pomelli.chrome-cdp.plist"
    if [[ "$DRY_RUN" -eq 1 ]]; then
      echo "[dry-run] Would write ${PLIST_PATH} using ${CHROME_BIN} (profile: ${PROFILE_DIR})"
    else
      mkdir -p "$(dirname "$PLIST_PATH")"
      cat > "$PLIST_PATH" <<EOF
<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
  <key>Label</key>
  <string>com.pomelli.chrome-cdp</string>
  <key>ProgramArguments</key>
  <array>
    <string>${CHROME_BIN}</string>
    <string>--remote-debugging-address=127.0.0.1</string>
    <string>--remote-debugging-port=9222</string>
    <string>--user-data-dir=${PROFILE_DIR}</string>
    <string>--no-first-run</string>
    <string>--no-default-browser-check</string>
    <string>https://labs.google.com/pomelli</string>
  </array>
  <key>RunAtLoad</key>
  <true/>
  <key>KeepAlive</key>
  <true/>
</dict>
</plist>
EOF
      echo "==> Wrote ${PLIST_PATH}"
      echo "Load & start: launchctl load -w ${PLIST_PATH}"
    fi
  fi
  echo "==> One-time human step: open VNC/Screen Sharing on this node and sign into https://labs.google.com/pomelli with this client's Google account."
fi

echo "==> Done! Verify with: ${BIN_PATH} status"
