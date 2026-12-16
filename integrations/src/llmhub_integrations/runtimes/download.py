"""Installing a runtime from its official archive, checked against the published SHA-256."""

import hashlib
import shutil
import tarfile
import tempfile
from pathlib import Path

import anyio
import httpx

from llmhub_integrations.errors import ApiError

# Read timeout per chunk, not for the whole file: the archives are hundreds of MB.
DOWNLOAD_TIMEOUT = httpx.Timeout(30.0, read=120.0)


def unavailable(message: str) -> ApiError:
    return ApiError(502, message, code="runtime_unavailable")


async def fetch_text(http: httpx.AsyncClient, url: str) -> str:
    try:
        response = await http.get(url, follow_redirects=True, timeout=DOWNLOAD_TIMEOUT)
    except httpx.HTTPError as e:
        raise unavailable(f"cannot download {url}: {type(e).__name__}") from e
    _check(response, url)
    return response.text


# The checksum guards the archive, but not a checksum file itself fetched over a
# redirect downgraded to plain http.
def _check(response: httpx.Response, url: str) -> None:
    if response.url.scheme != "https":
        raise unavailable(f"cannot download {url}: redirected to a non-https address")
    if not response.is_success:
        raise unavailable(f"cannot download {url}: HTTP {response.status_code}")


def checksum_of(sums: str, filename: str) -> str:
    """The SHA-256 of `filename` in a `sha256sum` file (Ollama writes `./name`, Node `name`)."""
    for line in sums.splitlines():
        parts = line.split()
        if len(parts) == 2 and parts[1].removeprefix("./") == filename:
            return parts[0].lower()
    raise unavailable(f"no checksum for {filename} in the release")


async def install_archive(
    http: httpx.AsyncClient, url: str, sha256: str, dest: Path, *, strip_top_dir: bool
) -> None:
    """Download, verify and unpack into `dest`.

    Everything happens in a temporary directory next to `dest` and ends with a rename, so
    `dest` either holds a complete install or does not exist: an interrupted install is
    not mistaken for a ready one on the next start.
    """
    try:
        dest.parent.mkdir(parents=True, exist_ok=True)
        # Left by an install the service was killed in the middle of.
        for leftover in dest.parent.glob(f".{dest.name}-*"):
            shutil.rmtree(leftover, ignore_errors=True)
        with tempfile.TemporaryDirectory(dir=dest.parent, prefix=f".{dest.name}-") as tmp:
            archive = Path(tmp) / "archive"
            if await _download(http, url, archive) != sha256:
                raise unavailable(f"checksum mismatch for {url}")
            unpacked = Path(tmp) / "unpacked"
            await anyio.to_thread.run_sync(_extract, archive, unpacked)
            root = _only_dir(unpacked) if strip_top_dir else unpacked
            shutil.rmtree(dest, ignore_errors=True)
            root.rename(dest)
    except OSError as e:
        raise unavailable(f"cannot install into {dest}: {e.strerror or e}") from e


async def _download(http: httpx.AsyncClient, url: str, path: Path) -> str:
    digest = hashlib.sha256()
    try:
        async with http.stream(
            "GET", url, follow_redirects=True, timeout=DOWNLOAD_TIMEOUT
        ) as response:
            _check(response, url)
            async with await anyio.open_file(path, "wb") as f:
                async for chunk in response.aiter_bytes():
                    digest.update(chunk)
                    await f.write(chunk)
    except httpx.HTTPError as e:
        raise unavailable(f"cannot download {url}: {type(e).__name__}") from e
    return digest.hexdigest()


def _extract(archive: Path, dest: Path) -> None:
    try:
        with tarfile.open(archive) as tar:
            # "data" refuses absolute paths and links out of dest.
            tar.extractall(dest, filter="data")
    except (tarfile.TarError, OSError) as e:
        raise unavailable(f"cannot unpack the archive: {e}") from e


def _only_dir(path: Path) -> Path:
    entries = list(path.iterdir())
    if len(entries) != 1 or not entries[0].is_dir():
        raise unavailable("unexpected archive layout")
    return entries[0]
