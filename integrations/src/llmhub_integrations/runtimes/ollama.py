"""The official Ollama build for macOS: the `ollama` binary with its libraries."""

from pathlib import Path

import httpx

from llmhub_integrations.runtimes.download import (
    DOWNLOAD_TIMEOUT,
    checksum_of,
    fetch_text,
    install_archive,
    unavailable,
)

RELEASES_URL = "https://github.com/ollama/ollama/releases"
ARCHIVE = "ollama-darwin.tgz"


async def install(http: httpx.AsyncClient, dest: Path) -> Path:
    """Install into `dest`; returns the binary."""
    # The checksums and the archive come from one tag: two "latest/download" URLs
    # could straddle a new release and never match.
    base = f"{RELEASES_URL}/download/{await _latest_tag(http)}"
    sha256 = checksum_of(await fetch_text(http, f"{base}/sha256sum.txt"), ARCHIVE)
    await install_archive(http, f"{base}/{ARCHIVE}", sha256, dest, strip_top_dir=False)
    return dest / "ollama"


# github.com answers ".../releases/latest" with a redirect to ".../releases/tag/<tag>".
async def _latest_tag(http: httpx.AsyncClient) -> str:
    url = f"{RELEASES_URL}/latest"
    try:
        response = await http.get(url, follow_redirects=False, timeout=DOWNLOAD_TIMEOUT)
    except httpx.HTTPError as e:
        raise unavailable(f"cannot find the latest Ollama release: {type(e).__name__}") from e
    location: str = response.headers.get("location", "")
    head, _, tag = location.rpartition("/tag/")
    if not response.is_redirect or not head or not tag or "/" in tag:
        raise unavailable(f"cannot find the latest Ollama release: HTTP {response.status_code}")
    return tag
