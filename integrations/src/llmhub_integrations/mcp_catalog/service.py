import asyncio
import contextlib
import logging

import httpx
from pydantic import TypeAdapter

from llmhub_integrations.core_client import CoreClient, CoreError
from llmhub_integrations.mcp_catalog.mapping import to_entries
from llmhub_integrations.mcp_catalog.recommended import RECOMMENDED
from llmhub_integrations.mcp_catalog.registry import Registry, RegistryError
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
    ) -> None:
        self._registry = Registry(http, settings.registry_url, retry_delays_s)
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

    def _start_load(self) -> asyncio.Task[bool]:
        if self._load is None or self._load.done():
            self._load = asyncio.create_task(self._load_catalog())
        return self._load

    # After a failure the next try comes sooner than a day later, then ever later,
    # so a registry that is down for long is not asked every few minutes.
    async def _on_schedule(self) -> None:
        retry_s = self._failure_retry_s
        while True:
            if await self._start_load():
                retry_s = self._failure_retry_s
                await asyncio.sleep(self._interval_s)
            else:
                await asyncio.sleep(min(retry_s, self._interval_s))
                retry_s *= 2

    # A failed load leaves the core's catalog as it was: half a registry would drop
    # servers from it.
    async def _load_catalog(self) -> bool:
        try:
            entries = to_entries([item async for item in self._registry.servers()], RECOMMENDED)
            self._warn_if_large(entries)
            await self._core.put_catalog(entries)
        except (RegistryError, CoreError) as e:
            log.warning("MCP catalog not updated: %s", e)
        except Exception:
            # Nobody else sees this task's error, so it goes to the log here.
            log.exception("MCP catalog not updated")
        else:
            log.info("MCP catalog updated: %d servers", len(entries))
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
