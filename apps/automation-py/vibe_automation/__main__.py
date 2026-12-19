"""Entry point: ``python -m vibe_automation`` (or the ``vibe-automation`` script).

Reads ``VIBE_AUTOMATION_PORT`` / ``VIBE_AUTOMATION_TOKEN`` (and the optional
``VIBE_AUTOMATION_HOST`` / ``VIBE_AUTOMATION_LOG_LEVEL``) through
:class:`vibe_automation.config.Settings`, fails closed on invalid configuration,
then serves the FastAPI app with uvicorn on loopback only.
"""

from __future__ import annotations

import sys

import uvicorn
from pydantic import ValidationError

from .app import create_app
from .config import Settings


def format_validation_error(exc: ValidationError) -> str:
    """Render a pydantic validation error without echoing secret values."""
    lines: list[str] = []
    for error in exc.errors():
        location = ".".join(str(part) for part in error["loc"]) or "settings"
        message = str(error["msg"]).removeprefix("Value error, ")
        lines.append(f"[vibe-automation] invalid configuration ({location}): {message}")
    return "\n".join(lines)


def main() -> int:
    """Validate env config and serve the sidecar. Returns a process exit code."""
    try:
        settings = Settings()
    except ValidationError as exc:
        print(format_validation_error(exc), file=sys.stderr)
        return 2

    app = create_app(settings)
    print(
        f"[vibe-automation] listening on http://{settings.host}:{settings.port}",
        file=sys.stderr,
        flush=True,
    )
    uvicorn.run(
        app,
        host=settings.host,
        port=settings.port,
        log_level=settings.log_level,
        access_log=False,
    )
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
