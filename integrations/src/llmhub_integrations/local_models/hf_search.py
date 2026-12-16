"""GGUF repositories on Hugging Face, through its REST API.

The service's own http client is used rather than huggingface_hub: that library
configures its HTTP session globally, and this service keeps no mutable globals.
"""

import asyncio
import re
from pathlib import PurePosixPath
from urllib.parse import quote

import anyio
import httpx
from pydantic import BaseModel, ValidationError

from llmhub_integrations.errors import ApiError
from llmhub_integrations.models import SearchHit

LIMIT = 20
_SEARCH_TIMEOUT = httpx.Timeout(15.0)
_METADATA_TIMEOUT = httpx.Timeout(10.0)

# The quantization in a GGUF file name, as Ollama's hf.co/<repo>:<tag> takes it:
# "Model-Q4_K_M.gguf", "model.q8_0.gguf", "Model.i1-IQ3_M-00001-of-00002.gguf".
_QUANT = re.compile(r"(?<![a-z0-9])(i?q\d+(?:_[a-z0-9]+)*|bf16|f16|f32)(?=[-._])", re.IGNORECASE)

_SPLIT_PART = re.compile(r"-\d{5}-of-\d{5}(?=\.gguf$)", re.IGNORECASE)

# The ones people pick most often go first: the GUI offers the first one by default.
_POPULAR = (
    *("Q4_K_M", "Q8_0", "Q5_K_M", "Q6_K", "Q4_K_S", "Q5_K_S", "Q3_K_M", "Q4_0"),
    *("IQ4_XS", "Q3_K_L", "Q3_K_S", "Q2_K", "F16", "BF16"),
)


class _Sibling(BaseModel):
    rfilename: str


class _Model(BaseModel):
    id: str
    downloads: int | None = None
    siblings: list[_Sibling] = []


class _Models(BaseModel):
    models: list[_Model]


async def search(
    http: httpx.AsyncClient, endpoint: str, query: str, *, size_timeout_s: float
) -> list[SearchHit]:
    """Search, then sizes within `size_timeout_s`; sizes not known by then are None.

    Both steps fit in the core's 30 s for the call, so a slow CDN costs sizes, not the
    whole answer.
    """
    models = await _list_models(http, endpoint, query)
    files = [_gguf_files(m) for m in models]
    quants = [_quantizations(f) for f in files]
    sizes: list[int | None] = [None] * len(models)

    async def size(i: int) -> None:
        sizes[i] = await _model_size(
            http, endpoint, models[i].id, _model_files(files[i], quants[i])
        )

    with anyio.move_on_after(size_timeout_s):
        async with anyio.create_task_group() as tg:
            for i in range(len(models)):
                tg.start_soon(size, i)
    return [
        SearchHit(hf_repo=m.id, quantizations=q, size_bytes=size, downloads=m.downloads)
        for m, q, size in zip(models, quants, sizes, strict=True)
    ]


async def _list_models(http: httpx.AsyncClient, endpoint: str, query: str) -> list[_Model]:
    params: dict[str, str | list[str]] = {
        "search": query,
        "filter": "gguf",
        "sort": "downloads",
        "direction": "-1",
        "limit": str(LIMIT),
        "expand[]": ["downloads", "siblings"],
    }
    try:
        response = await http.get(f"{endpoint}/api/models", params=params, timeout=_SEARCH_TIMEOUT)
    except httpx.HTTPError as e:
        raise _hf_error(f"Hugging Face did not answer: {type(e).__name__}") from e
    if not response.is_success:
        raise _hf_error(f"Hugging Face search failed: HTTP {response.status_code}")
    try:
        return _Models.model_validate({"models": response.json()}).models
    except (ValueError, ValidationError) as e:
        raise _hf_error("Hugging Face sent an unexpected search answer") from e


def _hf_error(message: str) -> ApiError:
    return ApiError(502, message, code="hf_unavailable")


# A vision projector is a .gguf too, but not a model Ollama can pull by tag.
def _gguf_files(model: _Model) -> list[str]:
    return [
        s.rfilename
        for s in model.siblings
        if s.rfilename.lower().endswith(".gguf")
        and "mmproj" not in PurePosixPath(s.rfilename).name.lower()
    ]


def _quant_of(path: str) -> str | None:
    found = _QUANT.findall(PurePosixPath(path).name)
    return found[-1].upper() if found else None


def _quantizations(files: list[str]) -> list[str]:
    found = list(dict.fromkeys(q for f in files if (q := _quant_of(f)) is not None))
    return sorted(found, key=lambda q: _POPULAR.index(q) if q in _POPULAR else len(_POPULAR))


def _model_files(files: list[str], quants: list[str]) -> list[str]:
    """The files of the first quantization, or of the first model when names carry none.

    One file, or all parts of a model split as "<name>-00001-of-00003.gguf".
    """
    if quants:
        first = next(f for f in files if _quant_of(f) == quants[0])
    elif files:
        first = files[0]
    else:
        return []
    whole = _SPLIT_PART.sub("", first)
    return [f for f in files if _SPLIT_PART.sub("", f) == whole]


async def _model_size(
    http: httpx.AsyncClient, endpoint: str, repo: str, files: list[str]
) -> int | None:
    sizes = await asyncio.gather(*(_file_size(http, endpoint, repo, f) for f in files))
    if not sizes or None in sizes:
        return None
    return sum(size for size in sizes if size is not None)


# HEAD on the download URL, as huggingface_hub does for file metadata: the size of an
# LFS file is in X-Linked-Size of the redirect to the CDN, which is not followed.
async def _file_size(http: httpx.AsyncClient, endpoint: str, repo: str, path: str) -> int | None:
    url = f"{endpoint}/{repo}/resolve/main/{quote(path)}"
    try:
        response = await http.head(url, follow_redirects=False, timeout=_METADATA_TIMEOUT)
        if response.status_code >= 400:
            return None
        size = response.headers.get("x-linked-size")
        if size is None and response.status_code == 200:
            size = response.headers.get("content-length")
        return int(size) if size is not None else None
    except (httpx.HTTPError, ValueError):
        return None
