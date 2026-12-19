"""Environment configuration for the Python automation sidecar.

Parsed with pydantic-settings from ``VIBE_AUTOMATION_*`` environment variables
at startup. Invalid values fail closed with a clear message
(ARCHITECTURE.md §3.6); the bearer token is never logged or echoed.
"""

from __future__ import annotations

from pydantic import Field, field_validator
from pydantic_settings import BaseSettings, SettingsConfigDict

#: Default loopback port for direct dev runs (the Rust shell passes a random one).
DEFAULT_PORT = 47614

#: Only loopback binds are accepted: the sidecar is internal to this machine.
LOOPBACK_HOSTS = frozenset({"127.0.0.1", "localhost", "::1"})

LOG_LEVELS = frozenset({"critical", "error", "warning", "info", "debug"})


class Settings(BaseSettings):
    """Validated ``VIBE_AUTOMATION_*`` environment settings."""

    model_config = SettingsConfigDict(
        env_prefix="VIBE_AUTOMATION_",
        extra="ignore",
        frozen=True,
    )

    host: str = "127.0.0.1"
    port: int = Field(default=DEFAULT_PORT, ge=1, le=65535)
    #: Per-launch bearer token shared with the Go sidecar (never logged).
    token: str = Field(default="", repr=False)
    log_level: str = "info"

    @field_validator("host")
    @classmethod
    def _loopback_only(cls, value: str) -> str:
        host = value.strip()
        if host not in LOOPBACK_HOSTS:
            raise ValueError(
                "VIBE_AUTOMATION_HOST must be a loopback address (127.0.0.1, localhost or ::1)"
            )
        return host

    @field_validator("token")
    @classmethod
    def _token_required(cls, value: str) -> str:
        token = value.strip()
        if not token:
            raise ValueError("VIBE_AUTOMATION_TOKEN is required (per-launch bearer token)")
        return token

    @field_validator("log_level")
    @classmethod
    def _valid_log_level(cls, value: str) -> str:
        level = value.strip().lower()
        if level not in LOG_LEVELS:
            raise ValueError(
                "VIBE_AUTOMATION_LOG_LEVEL must be critical, error, warning, info or debug"
            )
        return level
