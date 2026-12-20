"""Environment config: defaults, validation, fail-closed startup."""

from __future__ import annotations

import pytest
from pydantic import ValidationError

from vibe_automation import __main__ as entrypoint
from vibe_automation.config import DEFAULT_PORT, Settings

TOKEN = "unit-test-token-0123456789abcdef"


def test_defaults_with_token_only(monkeypatch: pytest.MonkeyPatch) -> None:
    monkeypatch.setenv("VIBE_AUTOMATION_TOKEN", TOKEN)
    for name in (
        "VIBE_AUTOMATION_PORT",
        "VIBE_AUTOMATION_HOST",
        "VIBE_AUTOMATION_LOG_LEVEL",
        "VIBE_AUTOMATION_GO_URL",
        "VIBE_AUTOMATION_GO_TOKEN",
    ):
        monkeypatch.delenv(name, raising=False)
    settings = Settings()
    assert settings.host == "127.0.0.1"
    assert settings.port == DEFAULT_PORT == 47614
    assert settings.token == TOKEN
    assert settings.log_level == "info"
    assert settings.go_url == ""
    assert settings.go_token == ""


def test_reads_port_token_and_log_level_from_env(monkeypatch: pytest.MonkeyPatch) -> None:
    monkeypatch.setenv("VIBE_AUTOMATION_PORT", "49001")
    monkeypatch.setenv("VIBE_AUTOMATION_TOKEN", "  padded-token-value  ")
    monkeypatch.setenv("VIBE_AUTOMATION_LOG_LEVEL", "DEBUG")
    settings = Settings()
    assert settings.port == 49001
    assert settings.token == "padded-token-value"
    assert settings.log_level == "debug"


def test_token_is_required(monkeypatch: pytest.MonkeyPatch) -> None:
    monkeypatch.delenv("VIBE_AUTOMATION_TOKEN", raising=False)
    with pytest.raises(ValidationError) as excinfo:
        Settings()
    assert "VIBE_AUTOMATION_TOKEN is required" in str(excinfo.value)


def test_blank_token_is_rejected(monkeypatch: pytest.MonkeyPatch) -> None:
    monkeypatch.setenv("VIBE_AUTOMATION_TOKEN", "   ")
    with pytest.raises(ValidationError) as excinfo:
        Settings()
    assert "VIBE_AUTOMATION_TOKEN is required" in str(excinfo.value)


@pytest.mark.parametrize("host", ["0.0.0.0", "192.168.1.10", "example.com", "::"])
def test_non_loopback_host_is_rejected(monkeypatch: pytest.MonkeyPatch, host: str) -> None:
    monkeypatch.setenv("VIBE_AUTOMATION_TOKEN", TOKEN)
    monkeypatch.setenv("VIBE_AUTOMATION_HOST", host)
    with pytest.raises(ValidationError) as excinfo:
        Settings()
    assert "loopback" in str(excinfo.value)


@pytest.mark.parametrize("host", ["127.0.0.1", "localhost", "::1"])
def test_loopback_hosts_are_accepted(monkeypatch: pytest.MonkeyPatch, host: str) -> None:
    monkeypatch.setenv("VIBE_AUTOMATION_TOKEN", TOKEN)
    monkeypatch.setenv("VIBE_AUTOMATION_HOST", host)
    assert Settings().host == host


@pytest.mark.parametrize("port", ["0", "65536", "-1", "abc"])
def test_invalid_port_is_rejected(monkeypatch: pytest.MonkeyPatch, port: str) -> None:
    monkeypatch.setenv("VIBE_AUTOMATION_TOKEN", TOKEN)
    monkeypatch.setenv("VIBE_AUTOMATION_PORT", port)
    with pytest.raises(ValidationError):
        Settings()


def test_invalid_log_level_is_rejected(monkeypatch: pytest.MonkeyPatch) -> None:
    monkeypatch.setenv("VIBE_AUTOMATION_TOKEN", TOKEN)
    monkeypatch.setenv("VIBE_AUTOMATION_LOG_LEVEL", "verbose")
    with pytest.raises(ValidationError):
        Settings()


def test_token_is_hidden_from_repr(monkeypatch: pytest.MonkeyPatch) -> None:
    monkeypatch.setenv("VIBE_AUTOMATION_TOKEN", TOKEN)
    settings = Settings()
    assert TOKEN not in repr(settings)
    assert TOKEN not in str(settings)


def test_main_fails_closed_without_token(monkeypatch: pytest.MonkeyPatch, capsys) -> None:
    monkeypatch.delenv("VIBE_AUTOMATION_TOKEN", raising=False)
    assert entrypoint.main() == 2
    err = capsys.readouterr().err
    assert "VIBE_AUTOMATION_TOKEN is required" in err
    assert "listening" not in err


def test_main_fails_closed_on_non_loopback_host(monkeypatch: pytest.MonkeyPatch, capsys) -> None:
    monkeypatch.setenv("VIBE_AUTOMATION_TOKEN", TOKEN)
    monkeypatch.setenv("VIBE_AUTOMATION_HOST", "0.0.0.0")
    assert entrypoint.main() == 2
    assert "loopback" in capsys.readouterr().err


def test_main_serves_loopback_on_configured_port(monkeypatch: pytest.MonkeyPatch, capsys) -> None:
    monkeypatch.setenv("VIBE_AUTOMATION_TOKEN", TOKEN)
    monkeypatch.setenv("VIBE_AUTOMATION_PORT", "49123")
    calls: list[dict[str, object]] = []

    def fake_run(app, **kwargs):  # noqa: ANN001, ANN003 - captured uvicorn args
        calls.append({"app": app, **kwargs})

    monkeypatch.setattr(entrypoint.uvicorn, "run", fake_run)
    assert entrypoint.main() == 0
    assert len(calls) == 1
    call = calls[0]
    assert call["host"] == "127.0.0.1"
    assert call["port"] == 49123
    assert call["log_level"] == "info"
    assert call["access_log"] is False
    # The token is only inside the app state — never passed to uvicorn or printed.
    assert TOKEN not in repr(call)
    assert TOKEN not in capsys.readouterr().err


def test_go_callback_url_and_token_from_env(monkeypatch: pytest.MonkeyPatch) -> None:
    monkeypatch.setenv("VIBE_AUTOMATION_TOKEN", TOKEN)
    monkeypatch.setenv("VIBE_AUTOMATION_GO_URL", "  http://127.0.0.1:47613/  ")
    monkeypatch.setenv("VIBE_AUTOMATION_GO_TOKEN", "  go-token-value  ")
    settings = Settings()
    assert settings.go_url == "http://127.0.0.1:47613"
    assert settings.go_token == "go-token-value"
    assert "go-token-value" not in repr(settings)


@pytest.mark.parametrize(
    "url",
    [
        "http://example.com:47613",
        "http://192.168.1.10:47613",
        "ftp://127.0.0.1:47613",
        "http://user:pass@127.0.0.1:47613",
        "http://127.0.0.1:47613/?token=1",
        "not a url",
    ],
)
def test_non_loopback_go_url_is_rejected(monkeypatch: pytest.MonkeyPatch, url: str) -> None:
    monkeypatch.setenv("VIBE_AUTOMATION_TOKEN", TOKEN)
    monkeypatch.setenv("VIBE_AUTOMATION_GO_URL", url)
    monkeypatch.setenv("VIBE_AUTOMATION_GO_TOKEN", "go-token-value")
    with pytest.raises(ValidationError) as excinfo:
        Settings()
    assert "VIBE_AUTOMATION_GO_URL" in str(excinfo.value)


def test_go_url_and_token_must_be_paired(monkeypatch: pytest.MonkeyPatch) -> None:
    monkeypatch.setenv("VIBE_AUTOMATION_TOKEN", TOKEN)
    monkeypatch.setenv("VIBE_AUTOMATION_GO_URL", "http://127.0.0.1:47613")
    monkeypatch.delenv("VIBE_AUTOMATION_GO_TOKEN", raising=False)
    with pytest.raises(ValidationError) as excinfo:
        Settings()
    assert "VIBE_AUTOMATION_GO_TOKEN is required" in str(excinfo.value)

    monkeypatch.delenv("VIBE_AUTOMATION_GO_URL", raising=False)
    monkeypatch.setenv("VIBE_AUTOMATION_GO_TOKEN", "go-token-value")
    with pytest.raises(ValidationError) as excinfo:
        Settings()
    assert "VIBE_AUTOMATION_GO_URL is required" in str(excinfo.value)


def test_stdin_token_bootstrap(monkeypatch: pytest.MonkeyPatch) -> None:
    """MV-013: the supervisor delivers the bearer token over stdin, not env."""
    from io import StringIO

    monkeypatch.delenv("VIBE_AUTOMATION_TOKEN", raising=False)
    assert entrypoint.read_stdin_token(StringIO('{"token": "  stdin-token  "}\n')) == "stdin-token"
    assert entrypoint.read_stdin_token(StringIO("")) == ""
    assert entrypoint.read_stdin_token(StringIO("not json\n")) == ""
    assert entrypoint.read_stdin_token(StringIO('{"token": 42}\n')) == ""

    monkeypatch.setattr(entrypoint.sys, "stdin", StringIO('{"token": "stdin-secret-token"}\n'))
    settings = entrypoint.load_settings()
    assert settings.token == "stdin-secret-token"
    assert "stdin-secret-token" not in repr(settings)
