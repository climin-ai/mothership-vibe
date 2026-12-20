"""PyInstaller entry point for the automation sidecar binary (`automation-py.spec`).

`vibe_automation.__main__` uses package-relative imports, so the one-file build
starts from this tiny script instead of running the package module directly.
"""

from vibe_automation.__main__ import main

if __name__ == "__main__":
    raise SystemExit(main())
