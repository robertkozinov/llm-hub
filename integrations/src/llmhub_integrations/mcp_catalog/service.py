import asyncio
import contextlib
import logging
from collections.abc import Awaitable, Callable

import httpx
from pydantic import TypeAdapter

from llmhub_integrations.core_client import CoreClient, CoreError
from llmhub_integrations.mcp_catalog.mapping import to_entries
from llmhub_integrations.mcp_catalog.recommended import RECOMMENDED
from llmhub_integrations.mcp_catalog.registry import Registry, RegistryError, Sleep
from llmhub_integrations.models import CatalogEntry
from llmhub_integrations.settings import Settings

log = logging.getLogger(__name__)

_ENTRIES = TypeAdapter(list[CatalogEntry])


class CatalogService:
    def __init__(
        self,
        settings: Settings,
        http: httpx.AsyncClient,
        core: CoreClient,
        *,
        retry_delays_s: tuple[float, ...] = (1, 4, 16),
        failure_retry_s: float = 600,
        # The core takes a body of up to 32 MB; the warning comes before that limit.
        body_warn_bytes: int = 28 * 1024 * 1024,
        recommended: frozenset[str] = RECOMMENDED,
        recommended_concurrency: int = 8,
        sleep: Sleep = asyncio.sleep,
    ) -> None:
        self._recommended = recommended
        self._recommended_concurrency = recommended_concurrency
        self._registry = Registry(http, settings.registry_url, retry_delays_s, sleep)
        self._core = core
        self._interval_s = settings.catalog_refresh_interval_s
        self._failure_retry_s = failure_retry_s
        self._body_warn_bytes = body_warn_bytes
        self._schedule: asyncio.Task[None] | None = None
        self._load: asyncio.Task[bool] | None = None

    async def start(self) -> None:
        """Load the registry now and then every catalog_refresh_interval_s, in the background."""
        self._schedule = asyncio.create_task(self._on_schedule())

    def request_refresh(self) -> None:
        """Start a load without waiting for it; one already running is not started twice."""
        self._start_load()

    async def aclose(self) -> None:
        for task in (self._schedule, self._load):
            if task is not None:
                task.cancel()
                with contextlib.suppress(asyncio.CancelledError):
                    await task

    def _start_load(self, *, recommended_first: bool = False) -> asyncio.Task[bool]:
        if self._load is None or self._load.done():
            self._load = asyncio.create_task(self._load_catalog(recommended_first))
        return self._load

    # After a failure the next try comes sooner than a day later, then ever later,
    # so a registry that is down for long is not asked every few minutes.
    async def _on_schedule(self) -> None:
        retry_s = self._failure_retry_s
        recommended_first = True
        while True:
            loaded = await self._start_load(recommended_first=recommended_first)
            recommended_first = False
            if loaded:
                retry_s = self._failure_retry_s
                await asyncio.sleep(self._interval_s)
            else:
                await asyncio.sleep(min(retry_s, self._interval_s))
                retry_s *= 2

    # Reading the whole registry takes minutes, so on the first start, when the core has
    # no catalog yet, the recommended servers, asked for by name, go to the core first:
    # the GUI shows them by default, and they stay there if the full load fails. A
    # catalog the core kept from an earlier run is not replaced by them: should this
    # run's full load not end, the core would be left with the recommended alone. Later
    # loads skip the step too: it would hide the other servers from search for minutes.
    async def _load_catalog(self, recommended_first: bool) -> bool:
        if recommended_first and await self._core_has_no_catalog():
            await self._send("recommended MCP servers", self._send_recommended)
        return await self._send("MCP catalog", self._send_all)

    async def _core_has_no_catalog(self) -> bool:
        try:
            return not await self._core.has_recommended_catalog()
        except CoreError as e:
            # Not knowing, the step is skipped: it must not replace a catalog.
            log.warning("recommended MCP servers not sent first: %s", e)
            return False

    async def _send_recommended(self) -> int:
        items = await self._registry.latest(self._recommended, self._recommended_concurrency)
        entries = to_entries(items, self._recommended)
        if entries:
            await self._core.put_catalog(entries)
        else:
            # An empty PUT would wipe the core's catalog.
            log.warning("no recommended MCP server found, nothing sent")
        return len(entries)

    # A failed full load sends nothing: half a registry would drop servers from the core.
    async def _send_all(self) -> int:
        items = [item async for item in self._registry.servers()]
        entries = to_entries(items, self._recommended)
        self._warn_if_large(entries)
        await self._core.put_catalog(entries)
        return len(entries)

    async def _send(self, what: str, send: Callable[[], Awaitable[int]]) -> bool:
        try:
            count = await send()
        except (RegistryError, CoreError) as e:
            log.warning("%s not updated: %s", what, e)
        except Exception:
            # Nobody else sees this task's error, so it goes to the log here.
            log.exception("%s not updated", what)
        else:
            log.info("%s updated: %d servers", what, count)
            return True
        return False

    def _warn_if_large(self, entries: list[CatalogEntry]) -> None:
        size = len(_ENTRIES.dump_json(entries))
        if size > self._body_warn_bytes:
            log.warning(
                "MCP catalog body is %d bytes for %d servers, close to the core's 32 MB limit",
                size,
                len(entries),
            )
