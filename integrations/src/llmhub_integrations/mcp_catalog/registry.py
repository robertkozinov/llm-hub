"""Client of the MCP Registry API v0 (registry.modelcontextprotocol.io).

Only the fields the catalog uses are modelled; the rest of an answer is ignored.
"""

import asyncio
import logging
import random
from collections.abc import AsyncIterator, Awaitable, Callable, Iterable, Sequence
from typing import Any
from urllib.parse import quote

import httpx
from pydantic import BaseModel, ConfigDict, Field, ValidationError
from pydantic.alias_generators import to_camel

log = logging.getLogger(__name__)

PAGE_SIZE = 100


class RegistryError(Exception):
    pass


class _Model(BaseModel):
    model_config = ConfigDict(alias_generator=to_camel, populate_by_name=True)


class Named(_Model):
    name: str = ""
    is_required: bool = False


class Transport(_Model):
    type: str


class Package(_Model):
    registry_type: str
    identifier: str
    version: str = ""
    transport: Transport | None = None
    environment_variables: list[Named] = Field(default_factory=list)
    package_arguments: list[Named] = Field(default_factory=list)
    runtime_arguments: list[Named] = Field(default_factory=list)


class Server(_Model):
    name: str
    description: str = ""
    version: str = ""
    packages: list[Package] = Field(default_factory=list)


class _Official(_Model):
    status: str = "active"
    # A registry that does not mark versions leaves the choice to the order of records.
    is_latest: bool = True


class _ItemMeta(BaseModel):
    official: _Official | None = Field(None, alias="io.modelcontextprotocol.registry/official")


class Item(BaseModel):
    server: Server
    meta: _ItemMeta = Field(default_factory=_ItemMeta, alias="_meta")

    @property
    def official(self) -> _Official:
        return self.meta.official or _Official()


class _Metadata(_Model):
    next_cursor: str | None = None


class _Page(BaseModel):
    # Items are checked one by one: one record a publisher got wrong must not cost
    # the other hundred on its page.
    servers: list[dict[str, Any]]
    metadata: _Metadata = Field(default_factory=_Metadata)


Sleep = Callable[[float], Awaitable[None]]

# A pause the registry asks for with Retry-After is kept up to this long.
MAX_RETRY_AFTER_S = 60.0
# Pauses are stretched by up to this share, so clients told the same pause do not all
# come back at once.
JITTER = 0.25


class Registry:
    def __init__(
        self,
        http: httpx.AsyncClient,
        base_url: str,
        retry_delays_s: Sequence[float],
        sleep: Sleep = asyncio.sleep,
    ) -> None:
        self._http = http
        self._url = base_url.rstrip("/") + "/v0/servers"
        self._retry_delays_s = retry_delays_s
        self._sleep = sleep

    async def servers(self) -> AsyncIterator[Item]:
        """Every valid server record, page by page; RegistryError if a page cannot be had."""
        # version=latest halves the download; the caller still checks isLatest, since a
        # version published while the pages are read may show up twice.
        params = {"limit": str(PAGE_SIZE), "version": "latest"}
        while True:
            page = await self._page(params)
            for item in _valid_items(page.servers, f"cursor {params.get('cursor')!r}"):
                yield item
            if not page.metadata.next_cursor:
                return
            params["cursor"] = page.metadata.next_cursor

    async def latest(self, names: Iterable[str], concurrency: int) -> list[Item]:
        """The latest record of each named server, at most `concurrency` asked for at once.

        A name the registry has not got, or refuses (4xx), or answers with an invalid
        record, is skipped. A network error, 5xx or 429 stops the whole lot with
        RegistryError and no retry: the next request would likely fail the same way.
        """
        limit = asyncio.Semaphore(concurrency)
        failed = False

        async def one(name: str) -> Item | None:
            nonlocal failed
            async with limit:
                # The task group cancels the rest only after this failure is out of the
                # semaphore, so the next waiter would still go ask.
                if failed:
                    return None
                try:
                    return await self._latest(name)
                except RegistryError:
                    failed = True
                    raise

        try:
            async with asyncio.TaskGroup() as group:
                tasks = [group.create_task(one(name)) for name in sorted(names)]
        except* RegistryError as e:
            raise RegistryError(f"stopped asking by name: {e.exceptions[0]}") from None
        return [item for task in tasks if (item := task.result()) is not None]

    async def _latest(self, name: str) -> Item | None:
        url = f"{self._url}/{quote(name, safe='')}/versions/latest"
        try:
            response = await self._http.get(url)
        except httpx.TransportError as e:
            raise RegistryError(f"GET {url} failed: {e!r}") from None
        if response.status_code >= 500 or response.status_code == 429:
            raise RegistryError(f"GET {url} answered {response.status_code}")
        if response.status_code == 404:
            log.warning("registry: %s not found", name)
            return None
        if not response.is_success:
            log.warning("registry: %s skipped: answered %d", name, response.status_code)
            return None
        try:
            return Item.model_validate_json(response.content)
        except ValidationError as e:
            log.warning("registry: %s skipped: invalid record: %s", name, _first_error(e))
            return None

    # Reading the whole registry takes minutes: one hiccup on the way must not throw
    # the pages already read away, so a page is asked for again before giving up.
    async def _page(self, params: dict[str, str]) -> _Page:
        delays = iter(self._retry_delays_s)
        while True:
            retry_after: float | None = None
            try:
                response = await self._http.get(self._url, params=params)
            except httpx.TransportError as e:
                error = f"GET {self._url} failed: {e!r}"
            else:
                if response.is_success:
                    return _parse(response, params)
                error = f"GET {self._url} answered {response.status_code}"
                if response.status_code < 500 and response.status_code != 429:
                    raise RegistryError(error)
                retry_after = _retry_after_s(response)
            delay = next(delays, None)
            if delay is None:
                raise RegistryError(error)
            if retry_after is not None:
                delay = max(delay, retry_after)
            delay = min(delay * random.uniform(1, 1 + JITTER), MAX_RETRY_AFTER_S)
            log.info("%s, retrying in %.1f s", error, delay)
            await self._sleep(delay)


def _retry_after_s(response: httpx.Response) -> float | None:
    """Retry-After of a 429 in seconds; the HTTP-date form is not worth parsing here."""
    if response.status_code != 429:
        return None
    try:
        return max(0.0, float(response.headers.get("Retry-After", "")))
    except ValueError:
        return None


def _parse(response: httpx.Response, params: dict[str, str]) -> _Page:
    try:
        return _Page.model_validate_json(response.content)
    except ValidationError as e:
        raise RegistryError(
            f"page at cursor {params.get('cursor')!r} is not a registry page: {_first_error(e)}"
        ) from None


def _valid_items(servers: list[dict[str, Any]], where: str) -> list[Item]:
    items: list[Item] = []
    first: ValidationError | None = None
    for raw in servers:
        try:
            items.append(Item.model_validate(raw))
        except ValidationError as e:
            first = first or e
    if first is not None:
        log.warning(
            "registry page at %s: skipped %d invalid servers, first: %s",
            where,
            len(servers) - len(items),
            _first_error(first),
        )
    return items


# A ValidationError's repr carries the whole input, which for a page is ~100 records.
def _first_error(e: ValidationError) -> str:
    err = e.errors(include_input=False, include_url=False)[0]
    where = ".".join(map(str, err["loc"]))
    return f"{e.error_count()} errors, first at {where}: {err['msg']}"
