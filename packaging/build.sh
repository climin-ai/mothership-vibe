#!/usr/bin/env bash
# Build the three native Linux packages (P6.3) from source with nfpm.
#
#   packaging/build.sh                # build everything + package (version from package.json)
#   VERSION=0.1.0-rc.1 packaging/build.sh --skip-build   # override / package existing artifacts
#   OUT_DIR=dist/packages packaging/build.sh
#
# Artifacts produced in $OUT_DIR (same names as the release workflow):
#   mothership-vibe_<VERSION>_amd64.deb
#   mothership-vibe-<VERSION>-1.x86_64.rpm
#   mothership-vibe-<VERSION>-1-x86_64.pkg.tar.zst
#   SHA256SUMS
#
# What it builds:
#   1. web SPA        pnpm build:web → copied into apps/desktop/dist (embedded)
#   2. Go sidecar     static CGO_ENABLED=0 build → target/release/vibe-server
#   3. automation     apps/automation-py/build.sh → target/release/vibe-automation
#   4. Tauri shell    cargo build --release --locked --features tauri/custom-protocol
#   5. packages       nfpm pkg (deb, rpm, archlinux) from packaging/nfpm.yaml
set -euo pipefail

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
cd "$ROOT"

# Default to the version in apps/web/package.json (all manifests must match it).
DEFAULT_VERSION="$(node -e 'const fs=require("node:fs");process.stdout.write(String(JSON.parse(fs.readFileSync("apps/web/package.json","utf8")).version??""))')"
VERSION="${VERSION:-$DEFAULT_VERSION}"
OUT_DIR="${OUT_DIR:-$ROOT/dist/packages}"
SKIP_BUILD=0
for arg in "$@"; do
  case "$arg" in
    --skip-build) SKIP_BUILD=1 ;;
    -h|--help)
      sed -n '2,20p' "$0" | sed 's/^# \{0,1\}//'
      exit 0
      ;;
    *)
      echo "packaging/build.sh: unknown argument: $arg" >&2
      exit 2
      ;;
  esac
done

log() { printf '[packages] %s\n' "$*"; }
fail() { printf '[packages] ERROR: %s\n' "$*" >&2; exit 1; }

json_version() {
  node -e 'const fs=require("node:fs");process.stdout.write(String(JSON.parse(fs.readFileSync(process.argv[1],"utf8")).version??""))' "$1"
}

# --- Version parity (P6.3): every manifest must carry $VERSION ---------------
declare -A MANIFEST_VERSIONS=(
  [apps/web/package.json]="$(json_version apps/web/package.json)"
  [packages/shared/package.json]="$(json_version packages/shared/package.json)"
  [apps/desktop/package.json]="$(json_version apps/desktop/package.json)"
  [apps/desktop/src-tauri/tauri.conf.json]="$(json_version apps/desktop/src-tauri/tauri.conf.json)"
  [apps/desktop/src-tauri/Cargo.toml]="$(sed -n 's/^version = "\(.*\)"$/\1/p' apps/desktop/src-tauri/Cargo.toml | head -n 1)"
)
mismatch=0
for manifest in "${!MANIFEST_VERSIONS[@]}"; do
  if [ "${MANIFEST_VERSIONS[$manifest]}" != "$VERSION" ]; then
    log "version mismatch: $manifest = ${MANIFEST_VERSIONS[$manifest]:-<missing>} (expected $VERSION)"
    mismatch=1
  fi
done
[ "$mismatch" -eq 0 ] || fail "manifest versions do not match VERSION=$VERSION"
log "version parity ok: $VERSION"

# --- Build -------------------------------------------------------------------
if [ "$SKIP_BUILD" != "1" ]; then
  log "building web SPA"
  pnpm build:web
  rm -rf apps/desktop/dist && mkdir -p apps/desktop/dist
  cp -a apps/web/dist/. apps/desktop/dist/

  log "building Go API sidecar (static)"
  mkdir -p target/release
  (cd apps/server-go && CGO_ENABLED=0 go build -trimpath -ldflags "-s -w" -o ../../target/release/vibe-server ./cmd/vibe-server)

  log "building Python automation sidecar (PyInstaller)"
  bash apps/automation-py/build.sh
  cp -f apps/automation-py/dist/vibe-automation target/release/vibe-automation

  log "building Tauri shell (release, embedded SPA)"
  cargo build --release --locked --manifest-path apps/desktop/src-tauri/Cargo.toml --features tauri/custom-protocol
fi

TAURI_BIN="apps/desktop/src-tauri/target/release/mothership-vibe"
for artifact in "$TAURI_BIN" target/release/vibe-server target/release/vibe-automation; do
  [ -f "$artifact" ] || fail "missing build artifact: $artifact"
done

# --- Verify the release binary reports the expected version ------------------
got="$("$TAURI_BIN" --version)"
want="mothership-vibe $VERSION"
[ "$got" = "$want" ] || fail "$TAURI_BIN --version printed '$got', expected '$want'"
log "binary version ok: $got"

# --- Package with nfpm -------------------------------------------------------
command -v nfpm >/dev/null 2>&1 || fail "nfpm is not installed (https://nfpm.goreleaser.com)"
mkdir -p "$OUT_DIR"
DEB_FILE="$OUT_DIR/mothership-vibe_${VERSION}_amd64.deb"
RPM_FILE="$OUT_DIR/mothership-vibe-${VERSION}-1.x86_64.rpm"
ARCH_FILE="$OUT_DIR/mothership-vibe-${VERSION}-1-x86_64.pkg.tar.zst"

log "packaging .deb"
VERSION="$VERSION" nfpm pkg --config packaging/nfpm.yaml --packager deb --target "$DEB_FILE"
log "packaging .rpm"
VERSION="$VERSION" nfpm pkg --config packaging/nfpm.yaml --packager rpm --target "$RPM_FILE"
log "packaging .pkg.tar.zst"
VERSION="$VERSION" nfpm pkg --config packaging/nfpm.yaml --packager archlinux --target "$ARCH_FILE"

(cd "$OUT_DIR" && sha256sum "$(basename "$DEB_FILE")" "$(basename "$RPM_FILE")" "$(basename "$ARCH_FILE")" > SHA256SUMS)

log "done — packages in $OUT_DIR"
ls -lh "$DEB_FILE" "$RPM_FILE" "$ARCH_FILE" "$OUT_DIR/SHA256SUMS"
