#!/usr/bin/env bash
set -euo pipefail

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
ROOT_DIR="$(cd "$SCRIPT_DIR/.." && pwd)"

APP_VERSION="${APP_VERSION:-development}"
BUILD_BUNDLE=0
SKIP_WEB=0

for arg in "$@"; do
  case "$arg" in
    --bundle)
      BUILD_BUNDLE=1
      ;;
    --skip-web)
      SKIP_WEB=1
      ;;
    -h|--help)
      cat <<'EOF'
Usage: scripts/build-desktop.sh [--bundle] [--skip-web]

Options:
  --bundle    Run `cargo tauri build` after staging frontend & Go sidecar.
  --skip-web  Skip `npm run build --prefix web` (reuse existing web/dist).
EOF
      exit 0
      ;;
    *)
      echo "Unknown option: $arg" >&2
      exit 2
      ;;
  esac
done

TARGET_TRIPLE="${TAURI_TARGET_TRIPLE:-$(rustc -vV | awk '/^host:/ {print $2}')}"
if [[ -z "$TARGET_TRIPLE" ]]; then
  echo "Failed to determine Rust host target triple via rustc -vV" >&2
  exit 1
fi

EXE_EXT=""
if [[ "$TARGET_TRIPLE" == *windows* ]]; then
  EXE_EXT=".exe"
fi

if [[ "$SKIP_WEB" -eq 0 ]]; then
  echo "==> Building frontend (web/dist)..."
  npm run build --prefix "$ROOT_DIR/web"
fi

BIN_DIR="$ROOT_DIR/desktop/src-tauri/binaries"
RES_DIR="$ROOT_DIR/desktop/src-tauri/resources/web-dist"
mkdir -p "$BIN_DIR"

SIDECAR_TRIPLE_BIN="$BIN_DIR/noteapp-desktop-${TARGET_TRIPLE}${EXE_EXT}"
SIDECAR_PLAIN_BIN="$BIN_DIR/noteapp-desktop${EXE_EXT}"

echo "==> Building Go sidecar (cmd/noteapp-desktop) for ${TARGET_TRIPLE}..."
(
  cd "$ROOT_DIR"
  CGO_ENABLED=0 go build \
    -trimpath \
    -ldflags="-s -w -X noteapp/internal/platform/buildinfo.Version=${APP_VERSION}" \
    -o "$SIDECAR_TRIPLE_BIN" \
    ./cmd/noteapp-desktop
)
cp "$SIDECAR_TRIPLE_BIN" "$SIDECAR_PLAIN_BIN"
chmod +x "$SIDECAR_TRIPLE_BIN" "$SIDECAR_PLAIN_BIN"

if [[ -f "$ROOT_DIR/web/dist/index.html" ]]; then
  echo "==> Staging web/dist into desktop/src-tauri/resources/web-dist..."
  rm -rf "$RES_DIR"
  mkdir -p "$RES_DIR"
  cp -R "$ROOT_DIR/web/dist/." "$RES_DIR/"
else
  echo "Warning: web/dist/index.html not found; skipping web-dist staging." >&2
fi

echo "==> Checking Tauri Rust crate..."
cargo check --manifest-path "$ROOT_DIR/desktop/src-tauri/Cargo.toml"

if [[ "$BUILD_BUNDLE" -eq 1 ]]; then
  if [[ ! -f "$RES_DIR/index.html" ]]; then
    echo "Cannot bundle without staged web/dist/index.html" >&2
    exit 1
  fi
  BUNDLE_CONFIG='{"bundle":{"externalBin":["binaries/noteapp-desktop"],"resources":{"resources/web-dist":"web-dist"}}}'
  echo "==> Building Tauri desktop bundle..."
  if cargo tauri --version >/dev/null 2>&1; then
    (
      cd "$ROOT_DIR/desktop/src-tauri"
      cargo tauri build --config "$BUNDLE_CONFIG"
    )
  elif command -v tauri >/dev/null 2>&1; then
    (
      cd "$ROOT_DIR/desktop/src-tauri"
      tauri build --config "$BUNDLE_CONFIG"
    )
  else
    echo "Error: tauri CLI not found. Install with 'cargo install tauri-cli --version ^2'." >&2
    exit 1
  fi
fi

echo "==> Done."
echo "    Sidecar: $SIDECAR_TRIPLE_BIN"
if [[ -f "$RES_DIR/index.html" ]]; then
  echo "    WebDist: $RES_DIR"
fi
