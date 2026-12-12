from pathlib import Path

import pytest

from llmhub_integrations.settings import Settings, SettingsError

ENV = {"LLMHUB_URL": "http://127.0.0.1:4000", "LLMHUB_TOKEN": "t0ken", "HOME": "/Users/me"}


@pytest.mark.parametrize(
    ("platform", "data_dir"),
    [
        ("darwin", "/Users/me/Library/Application Support/LLM Hub/integrations"),
        ("linux", "/Users/me/.config/llmhub/integrations"),
    ],
)
def test_from_env(platform: str, data_dir: str) -> None:
    settings = Settings.from_env(ENV, platform=platform)

    assert (settings.core_url, settings.core_token, settings.data_dir) == (
        "http://127.0.0.1:4000",
        "t0ken",
        Path(data_dir),
    )
    assert (settings.host, settings.port) == ("127.0.0.1", 4100)


@pytest.mark.parametrize("missing", ["LLMHUB_URL", "LLMHUB_TOKEN"])
def test_core_address_and_password_are_required(missing: str) -> None:
    env = ENV | {missing: ""}

    with pytest.raises(SettingsError, match=missing):
        Settings.from_env(env)


def test_token_is_not_in_repr() -> None:
    assert "t0ken" not in repr(Settings.from_env(ENV))
