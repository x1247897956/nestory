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
    TAURI_BIN=""
    if [[ -n "${TAURI_CLI:-}" && -x "${TAURI_CLI}" ]]; then
      TAURI_BIN="${TAURI_CLI}"
    elif [[ -x "$HOME/.local/share/tauri-cli-npm/node_modules/.bin/tauri" ]]; then
      TAURI_BIN="$HOME/.local/share/tauri-cli-npm/node_modules/.bin/tauri"
    fi
    if [[ -n "$TAURI_BIN" ]]; then
      (
        cd "$ROOT_DIR/desktop/src-tauri"
        "$TAURI_BIN" build --config "$BUNDLE_CONFIG"
      )
    else
      echo "Error: tauri CLI not found. Install with 'cargo install tauri-cli --version ^2', or via npm: 'npm install -g @tauri-apps/cli' (or set TAURI_CLI to the tauri executable)." >&2
      exit 1
    fi
  fi
fi

if [[ "$BUILD_BUNDLE" -eq 1 && "$(uname -s)" == "Darwin" ]]; then
  APP_BUNDLE="$ROOT_DIR/desktop/src-tauri/target/release/bundle/macos/Nestory.app"
  DMG_DIR="$ROOT_DIR/desktop/src-tauri/target/release/bundle/dmg"
  if [[ -d "$APP_BUNDLE" ]]; then
    echo "==> Ad-hoc signing nested code in Nestory.app..."
    # Sign nested executables (sidecar, dylibs, nested bundles) individually first,
    # then sign the app bundle itself without relying on --deep, which does not
    # seal nested code correctly.
    for nested in "$APP_BUNDLE/Contents/MacOS/"*; do
      [[ -f "$nested" ]] || continue
      codesign --force --sign - "$nested"
    done
    while IFS= read -r -d '' nested; do
      codesign --force --sign - "$nested"
    done < <(find "$APP_BUNDLE/Contents/Frameworks" "$APP_BUNDLE/Contents/Resources" \
      \( -name '*.dylib' -o -name '*.framework' -o -name '*.app' \) -print0 2>/dev/null)

    echo "==> Ad-hoc signing Nestory.app..."
    codesign --force --sign - "$APP_BUNDLE"

    echo "==> Verifying Nestory.app code signature..."
    if ! codesign --verify --deep --strict "$APP_BUNDLE"; then
      echo "Error: codesign verification failed for $APP_BUNDLE" >&2
      exit 1
    fi

    # tauri build packs the .app into the dmg before we sign it, so rebuild the
    # dmg from the signed bundle.
    APP_BUNDLE_VERSION="$(/usr/libexec/PlistBuddy -c 'Print :CFBundleShortVersionString' "$APP_BUNDLE/Contents/Info.plist")"
    DMG_ARCH="$(uname -m)"
    if [[ "$DMG_ARCH" == "arm64" ]]; then
      DMG_ARCH="aarch64"
    fi
    DMG_PATH="$DMG_DIR/Nestory_${APP_BUNDLE_VERSION}_${DMG_ARCH}.dmg"
    STAGE_DIR="$(mktemp -d)"
    echo "==> Rebuilding dmg with signed Nestory.app..."
    ditto "$APP_BUNDLE" "$STAGE_DIR/Nestory.app"
    ln -s /Applications "$STAGE_DIR/Applications"
    rm -f "$DMG_PATH"
    hdiutil create -volname "Nestory" -srcfolder "$STAGE_DIR" -ov -format UDZO "$DMG_PATH"
    rm -rf "$STAGE_DIR"
    echo "    Dmg: $DMG_PATH"
  else
    echo "Warning: Nestory.app not found at $APP_BUNDLE; skipping ad-hoc signing." >&2
  fi
fi

echo "==> Done."
echo "    Sidecar: $SIDECAR_TRIPLE_BIN"
if [[ -f "$RES_DIR/index.html" ]]; then
  echo "    WebDist: $RES_DIR"
fi
