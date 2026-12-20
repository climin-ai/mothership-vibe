#!/usr/bin/env bash
# Build the Python automation sidecar with PyInstaller and stage it for Tauri's
# `externalBin` (apps/desktop/src-tauri/tauri.conf.json).
#
#   ./build.sh                 # build dist/vibe-automation + stage binaries/vibe-automation-<triple>
#   FORCE=1 ./build.sh         # rebuild even when the binary is up to date
#   SKIP_STAGE=1 ./build.sh    # build only
#
# The build is skipped when dist/vibe-automation is newer than every source file
# (so `pnpm dev` in apps/desktop can call this cheaply on every launch).
#
# Prerequisites: the package venv with the `build` extra:
#   uv venv .venv && uv pip install --python .venv/bin/python -e ".[dev,build]"
set -euo pipefail
cd "$(dirname "$0")"

PYTHON="${PYTHON:-.venv/bin/python}"
if [ ! -x "$PYTHON" ]; then
  echo "build.sh: $PYTHON not found — run: uv venv .venv && uv pip install --python .venv/bin/python -e '.[dev,build]'" >&2
  exit 1
fi

BINARY="dist/vibe-automation"
needs_build() {
  [ "${FORCE:-0}" = "1" ] && return 0
  [ -f "$BINARY" ] || return 0
  # Rebuild when any tracked source is newer than the built binary.
  if [ -n "$(find vibe_automation automation_entry.py pyproject.toml automation-py.spec -newer "$BINARY" -print -quit 2>/dev/null)" ]; then
    return 0
  fi
  return 1
}

if needs_build; then
  if ! "$PYTHON" -m PyInstaller --version >/dev/null 2>&1; then
    echo "build.sh: PyInstaller is not installed — run: uv pip install --python $PYTHON -e '.[build]'" >&2
    exit 1
  fi
  "$PYTHON" -m PyInstaller --clean --noconfirm automation-py.spec
  echo "built $BINARY"
else
  echo "up to date: $BINARY (FORCE=1 to rebuild)"
fi

if [ "${SKIP_STAGE:-0}" != "1" ]; then
  TRIPLE="$(rustc -vV | awk '/^host:/ {print $2}')"
  if [ -z "$TRIPLE" ]; then
    echo "build.sh: could not determine the Rust target triple (is rustc on PATH?)" >&2
    exit 1
  fi
  STAGE_DIR="../desktop/src-tauri/binaries"
  STAGED="$STAGE_DIR/vibe-automation-$TRIPLE"
  mkdir -p "$STAGE_DIR"
  if [ ! -f "$STAGED" ] || ! cmp -s "$BINARY" "$STAGED"; then
    cp -f "$BINARY" "$STAGED"
    echo "staged $STAGED"
  fi
fi
