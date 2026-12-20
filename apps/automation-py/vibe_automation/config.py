"""Environment configuration for the Python automation sidecar.

Parsed with pydantic-settings from ``VIBE_AUTOMATION_*`` environment variables
at startup. Invalid values fail closed with a clear message
(ARCHITECTURE.md §3.6); the bearer token is never logged or echoed.
"""

from __future__ import annotations

from urllib.parse import urlsplit

from pydantic import Field, field_validator, model_validator
from pydantic_settings import BaseSettings, SettingsConfigDict

#: Default loopback port for direct dev runs (the Rust shell passes a random one).
DEFAULT_PORT = 47614

#: Only loopback binds are accepted: the sidecar is internal to this machine.
LOOPBACK_HOSTS = frozenset({"127.0.0.1", "localhost", "::1"})

LOG_LEVELS = frozenset({"critical", "error", "warning", "info", "debug"})


def normalize_loopback_url(value: str, *, name: str) -> str:
    """Validate an ``http(s)`` loopback base URL; ``""`` stays empty.

    The automation sidecar only ever talks to the Go sidecar on this machine
    (languages.md §6.3), so non-loopback URLs fail closed.
    """
    url = value.strip().rstrip("/")
    if not url:
        return ""
    parsed = urlsplit(url)
    if parsed.scheme not in {"http", "https"} or parsed.hostname not in LOOPBACK_HOSTS:
        raise ValueError(f"{name} must be a loopback http(s) URL (127.0.0.1, localhost or ::1)")
    if parsed.username or parsed.password or parsed.query or parsed.fragment:
        raise ValueError(f"{name} must not include credentials, a query or a fragment")
    return url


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
    #: Optional Go sidecar callback base URL for workflow primitives (P4.6).
    go_url: str = ""
    #: Bearer token for the Go callback endpoint (never logged).
    go_token: str = Field(default="", repr=False)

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

    @field_validator("go_url")
    @classmethod
    def _go_url_loopback(cls, value: str) -> str:
        return normalize_loopback_url(value, name="VIBE_AUTOMATION_GO_URL")

    @field_validator("go_token")
    @classmethod
    def _go_token_stripped(cls, value: str) -> str:
        return value.strip()

    @model_validator(mode="after")
    def _go_callback_paired(self) -> Settings:
        if self.go_url and not self.go_token:
            raise ValueError(
                "VIBE_AUTOMATION_GO_TOKEN is required when VIBE_AUTOMATION_GO_URL is set"
            )
        if self.go_token and not self.go_url:
            raise ValueError(
                "VIBE_AUTOMATION_GO_URL is required when VIBE_AUTOMATION_GO_TOKEN is set"
            )
        return self

    @field_validator("log_level")
    @classmethod
    def _valid_log_level(cls, value: str) -> str:
        level = value.strip().lower()
        if level not in LOG_LEVELS:
            raise ValueError(
                "VIBE_AUTOMATION_LOG_LEVEL must be critical, error, warning, info or debug"
            )
        return level
