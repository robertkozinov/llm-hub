"""Client of the core's /internal/* routes (api.md section 6)."""

from typing import Any, Literal
from urllib.parse import quote

import httpx

from llmhub_integrations.models import CatalogEntry, ModelStatus, ToolInfo

ServerStatus = Literal["running", "stopped", "error"]


class CoreError(Exception):
    """The core refused a report (status and code set) or did not answer (both None).

    Its text has the route, the status and the code, never the core's own message: that
    could quote what was sent, and callers log this error as is.
    """

    def __init__(
        self,
        route: str,
        *,
        status: int | None = None,
        code: str | None = None,
        cause: str | None = None,
    ) -> None:
        self.route = route
        self.status = status
        self.code = code
        if status is None:
            text = f"{route}: the core did not answer ({cause})"
        else:
            text = f"{route}: status {status}, code {code}"
        super().__init__(text)


class CoreClient:
    def __init__(self, http: httpx.AsyncClient, base_url: str, token: str) -> None:
        self._http = http
        self._base_url = base_url.rstrip("/")
        self._headers = {"Authorization": f"Bearer {token}"}

    async def put_catalog(self, entries: list[CatalogEntry]) -> None:
        await self._send("PUT", "/internal/mcp/catalog", {"entries": _dump(entries)})

    async def put_tools(self, server: str, tools: list[ToolInfo]) -> None:
        path = f"/internal/mcp/servers/{quote(server, safe='')}/tools"
        await self._send("PUT", path, {"tools": _dump(tools)})

    async def patch_server(self, server: str, status: ServerStatus, last_error: str | None) -> None:
        body: dict[str, Any] = {"status": status}
        if last_error is not None:
            body["last_error"] = last_error
        await self._send("PATCH", f"/internal/mcp/servers/{quote(server, safe='')}", body)

    async def post_model_status(self, s: ModelStatus) -> bool:
        """False when the core no longer has the model: the user deleted it mid-pull."""
        try:
            await self._send("POST", "/internal/local-models/status", s.model_dump(mode="json"))
        except CoreError as e:
            if e.code == "local_model_not_found":
                return False
            raise
        return True

    async def _send(self, method: str, path: str, body: dict[str, Any]) -> None:
        try:
            response = await self._http.request(
                method, self._base_url + path, json=body, headers=self._headers
            )
        except httpx.HTTPError as e:
            raise CoreError(f"{method} {path}", cause=type(e).__name__) from e
        if response.is_success:
            return
        raise CoreError(f"{method} {path}", status=response.status_code, code=_error_code(response))


def _dump(items: list[CatalogEntry] | list[ToolInfo]) -> list[dict[str, Any]]:
    return [item.model_dump(mode="json") for item in items]


def _error_code(response: httpx.Response) -> str | None:
    try:
        code = response.json()["error"]["code"]
    except (ValueError, KeyError, TypeError):
        return None
    return code if isinstance(code, str) else None
