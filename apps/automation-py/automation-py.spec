# -*- mode: python ; coding: utf-8 -*-
"""PyInstaller spec for the automation sidecar — one-file binary `vibe-automation`.

Build with `./build.sh` (runs `python -m PyInstaller --clean --noconfirm
automation-py.spec`). The binary is staged for Tauri's `externalBin` as
`apps/desktop/src-tauri/binaries/vibe-automation-<target-triple>`.

The spec mirrors `[project] dependencies` in pyproject.toml (fastapi, uvicorn,
pydantic, pydantic-settings). uvicorn loads its loop, HTTP protocol and lifespan
implementations dynamically, so those submodules are collected explicitly.
"""

from PyInstaller.utils.hooks import collect_submodules

hiddenimports = collect_submodules("uvicorn") + [
    "uvicorn.logging",
    "uvicorn.loops.auto",
    "uvicorn.protocols.http.auto",
    "uvicorn.protocols.websockets.auto",
    "uvicorn.lifespan.on",
]

a = Analysis(
    ["automation_entry.py"],
    pathex=["."],
    binaries=[],
    datas=[],
    hiddenimports=hiddenimports,
    hookspath=[],
    hooksconfig={},
    runtime_hooks=[],
    excludes=[],
    noarchive=False,
)
pyz = PYZ(a.pure)

exe = EXE(
    pyz,
    a.scripts,
    a.binaries,
    a.datas,
    [],
    name="vibe-automation",
    debug=False,
    bootloader_ignore_signals=False,
    strip=False,
    upx=False,
    upx_exclude=[],
    runtime_tmpdir=None,
    console=True,
    disable_windowed_traceback=False,
    argv_emulation=False,
    target_arch=None,
    codesign_identity=None,
    entitlements_file=None,
)
