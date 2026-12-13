import sys
from collections.abc import Mapping
from dataclasses import dataclass, field
from pathlib import Path
from typing import Self


class SettingsError(Exception):
    pass


@dataclass(frozen=True)
class Settings:
    core_url: str
    core_token: str = field(repr=False)
    data_dir: Path
    host: str = "127.0.0.1"
    port: int = 4100
    registry_url: str = "https://registry.modelcontextprotocol.io"
    hf_endpoint: str = "https://huggingface.co"
    ollama_url: str = "http://127.0.0.1:11434"
    # Under the core's 2-minute timeout for connect, so the service answers with its
    # own error and kills the process instead of the core giving up first.
    connect_timeout_s: float = 110
    catalog_refresh_interval_s: float = 86400
    status_min_interval_s: float = 1.0
    # The service stops once the core refuses this many connections in a row, checked
    # this often (core_watch.py).
    core_watch_interval_s: float = 5.0
    core_watch_misses: int = 3

    @classmethod
    def from_env(cls, env: Mapping[str, str], *, platform: str = sys.platform) -> Self:
        missing = [name for name in ("LLMHUB_URL", "LLMHUB_TOKEN") if not env.get(name)]
        if missing:
            raise SettingsError(
                f"{', '.join(missing)} not set: the service is started by `llmhub serve`"
            )
        return cls(
            core_url=env["LLMHUB_URL"],
            core_token=env["LLMHUB_TOKEN"],
            data_dir=_data_dir(env, platform),
        )


# The core does not pass its data dir to the service, so the service keeps its files
# under the core's default one (api.md section 1): os.UserConfigDir of Go, which takes
# XDG_CONFIG_HOME everywhere but macOS, and only an absolute one.
def _data_dir(env: Mapping[str, str], platform: str) -> Path:
    home = Path(env["HOME"]) if env.get("HOME") else Path.home()
    if platform == "darwin":
        return home / "Library" / "Application Support" / "LLM Hub" / "integrations"
    xdg = Path(env.get("XDG_CONFIG_HOME", ""))
    config = xdg if xdg.is_absolute() else home / ".config"
    return config / "llmhub" / "integrations"
