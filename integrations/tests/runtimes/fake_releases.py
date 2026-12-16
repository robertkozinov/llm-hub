import hashlib
import io
import re
import tarfile
from pathlib import Path

import httpx

FIXTURES = Path(__file__).parent.parent / "fixtures"
RUNTIME_FIXTURES = Path(__file__).parent / "fixtures"

OLLAMA_RELEASES = "https://github.com/ollama/ollama/releases"
OLLAMA_TAG = "v0.40.22"  # the release fixtures/ollama/sha256sum.txt comes from
NODE_DIST = "https://nodejs.org/dist"
NODE_VERSION = "v26.15.0"  # the newest LTS in fixtures/node_index.json
NODE_TARBALL = f"node-{NODE_VERSION}-darwin-arm64.tar.gz"
# GitHub sends release assets from another host; a client that does not follow
# the redirect gets an empty body.
ASSET_HOST = "https://release-assets.githubusercontent.test"


def _tar_gz(files: dict[str, bytes]) -> bytes:
    buf = io.BytesIO()
    with tarfile.open(fileobj=buf, mode="w:gz") as tar:
        for name, data in files.items():
            info = tarfile.TarInfo(name)
            info.size = len(data)
            info.mode = 0o755
            tar.addfile(info, io.BytesIO(data))
    return buf.getvalue()


def _with_sum(sums: str, filename: str, data: bytes) -> str:
    """The real checksum file, with the line of `filename` matching the fake archive."""
    digest = hashlib.sha256(data).hexdigest()
    pattern = re.compile(rf"^[0-9a-f]{{64}}(\s+\.?/?{re.escape(filename)})$", re.MULTILINE)
    replaced, n = pattern.subn(rf"{digest}\1", sums)
    assert n == 1, filename
    return replaced


class FakeReleases:
    """The Ollama GitHub release and nodejs.org/dist, serving small fake archives.

    With `corrupt` set the archives come with bytes that do not match their checksums,
    as a broken mirror or a cut download would.
    """

    def __init__(self) -> None:
        self.ollama_tgz = _tar_gz({"ollama": b"#!/bin/sh\n"})
        top = f"node-{NODE_VERSION}-darwin-arm64"
        self.node_tgz = _tar_gz({f"{top}/bin/node": b"node", f"{top}/bin/npx": b"npx"})
        self.ollama_sums = _with_sum(
            (FIXTURES / "ollama" / "sha256sum.txt").read_text(),
            "ollama-darwin.tgz",
            self.ollama_tgz,
        )
        self.node_sums = _with_sum(
            (RUNTIME_FIXTURES / "node_shasums256.txt").read_text(), NODE_TARBALL, self.node_tgz
        )
        self.node_index = (RUNTIME_FIXTURES / "node_index.json").read_bytes()
        self.corrupt = False
        # Where GitHub redirects asset downloads; an http:// one is a downgrade to refuse.
        self.asset_host = ASSET_HOST
        self.requested: list[str] = []

    def handle(self, request: httpx.Request) -> httpx.Response:
        url = str(request.url)
        self.requested.append(url)
        # As github.com answers: "latest" redirects to the page of the release tag,
        # an asset of a tag redirects to the storage host.
        if url == f"{OLLAMA_RELEASES}/latest":
            tag_page = f"{OLLAMA_RELEASES}/tag/{OLLAMA_TAG}"
            return httpx.Response(302, headers={"Location": tag_page})
        if url.startswith(f"{OLLAMA_RELEASES}/download/{OLLAMA_TAG}/"):
            asset = url.rsplit("/", 1)[1]
            return httpx.Response(302, headers={"Location": f"{self.asset_host}/{asset}"})
        assets = {
            f"{self.asset_host}/ollama-darwin.tgz": self._archive(self.ollama_tgz),
            f"{self.asset_host}/sha256sum.txt": self.ollama_sums.encode(),
            f"{NODE_DIST}/index.json": self.node_index,
            f"{NODE_DIST}/{NODE_VERSION}/SHASUMS256.txt": self.node_sums.encode(),
            f"{NODE_DIST}/{NODE_VERSION}/{NODE_TARBALL}": self._archive(self.node_tgz),
        }
        if url in assets:
            return httpx.Response(200, content=assets[url])
        return httpx.Response(404, text="Not Found")

    def _archive(self, data: bytes) -> bytes:
        return data + b"garbage" if self.corrupt else data
