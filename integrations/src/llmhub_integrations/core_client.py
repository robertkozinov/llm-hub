"""Client of the core's /internal/* routes (api.md section 6)."""

from typing import Any, Literal
from urllib.parse import quote

import httpx

from llmhub_integrations.models import CatalogEntry, ModelStatus, ToolInfo

ServerStatus = Literal["running", "stopped", "error"]


class CoreError(Exception):
    """The core refused a report or did not answer; status is None for the latter."""

    def __init__(self, message: str, *, status: int | None = None, code: str | None = None):
        super().__init__(message)
        self.status = status
        self.code = code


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
            raise CoreError(f"{method} {path}: the core did not answer: {e!r}") from e
        if response.is_success:
            return
        error = _error_of(response)
        raise CoreError(
            f"{method} {path}: the core answered {response.status_code}: "
            f"{error.get('message', '')}",
            status=response.status_code,
            code=error.get("code"),
        )


def _dump(items: list[CatalogEntry] | list[ToolInfo]) -> list[dict[str, Any]]:
    return [item.model_dump(mode="json") for item in items]


def _error_of(response: httpx.Response) -> dict[str, Any]:
    try:
        error = response.json()["error"]
    except (ValueError, KeyError, TypeError):
        return {}
    return error if isinstance(error, dict) else {}
