"""The official Node.js LTS build from nodejs.org, for `npx` MCP servers."""

import json
from pathlib import Path

import httpx

from llmhub_integrations.runtimes.download import (
    checksum_of,
    fetch_text,
    install_archive,
    unavailable,
)

DIST_URL = "https://nodejs.org/dist"
_OS = {"darwin": "darwin", "linux": "linux"}
_ARCH = {"arm64": "arm64", "aarch64": "arm64", "x86_64": "x64", "amd64": "x64"}


async def install(http: httpx.AsyncClient, dest: Path, *, platform: str, machine: str) -> Path:
    """Install the newest LTS into `dest`; returns its bin directory (node, npm, npx)."""
    os_name, arch = _OS.get(platform), _ARCH.get(machine.lower())
    if os_name is None or arch is None:
        raise unavailable(f"no Node.js build for {platform}/{machine}")
    version = _newest_lts(await fetch_text(http, f"{DIST_URL}/index.json"))
    tarball = f"node-{version}-{os_name}-{arch}.tar.gz"
    sums = await fetch_text(http, f"{DIST_URL}/{version}/SHASUMS256.txt")
    sha256 = checksum_of(sums, tarball)
    await install_archive(http, f"{DIST_URL}/{version}/{tarball}", sha256, dest, strip_top_dir=True)
    return dest / "bin"


# index.json lists releases newest first; "lts" is false or the LTS codename.
def _newest_lts(index: str) -> str:
    try:
        releases = json.loads(index)
        return next(str(r["version"]) for r in releases if r.get("lts"))
    except (ValueError, TypeError, KeyError, AttributeError, StopIteration) as e:
        raise unavailable("cannot find the Node.js LTS release on nodejs.org") from e
