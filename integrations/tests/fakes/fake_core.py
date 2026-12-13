"""The core's /internal/* routes (api.md section 6), for tests of the service.

Bodies are checked against their own models copied from the Go handlers
(core/internal/server/api_internal.go, api_local_models.go), not against the service's
models: a typo in a field name the service sends fails here as it fails in the core.
"""

import hmac
from typing import Any, Literal

from fastapi import FastAPI, Request
from fastapi.exceptions import RequestValidationError
from fastapi.responses import JSONResponse, Response
from pydantic import BaseModel, ConfigDict


class _Body(BaseModel):
    model_config = ConfigDict(extra="forbid")


class _CatalogEntry(_Body):
    registry_name: str
    version: str = ""
    description: str = ""
    package_type: Literal["", "npm", "pypi", "remote"] = ""
    run_config: Any = None
    is_recommended: bool = False


class _Catalog(_Body):
    entries: list[_CatalogEntry]


class _Tool(_Body):
    name: str
    description: str = ""
    input_schema: Any = None


class _Tools(_Body):
    tools: list[_Tool]


class _ServerStatus(_Body):
    status: Literal["running", "stopped", "error"]
    last_error: str | None = None


class _ModelStatus(_Body):
    hf_repo: str
    quantization: str | None = None
    ollama_name: str
    status: Literal["downloading", "ready", "error"]
    progress: float | None = None
    size_bytes: int | None = None
    error: str | None = None


def _error(status: int, code: str, message: str) -> JSONResponse:
    return JSONResponse(
        {
            "error": {
                "message": message,
                "type": "api_error" if status >= 500 else "invalid_request_error",
                "code": code,
            }
        },
        status,
    )


class FakeCore:
    def __init__(self, token: str) -> None:
        self.token = token
        self.calls: list[tuple[str, str, dict[str, Any]]] = []
        # ollama_name of models the user has deleted: their status reports get 404.
        self.deleted_models: set[str] = set()
        # Names of MCP servers the user has deleted: put_tools and patch_server get 404.
        self.deleted_servers: set[str] = set()
        # Every call fails with this status, as a broken core would.
        self.fail_with: int | None = None
        # The core's MCP catalog: what the last PUT /internal/mcp/catalog sent, or what a
        # test puts here as left by an earlier run. GET /api/mcp/catalog reads it.
        self.catalog: list[dict[str, Any]] = []
        # GET /api/mcp/catalog fails with this status.
        self.catalog_read_fails_with: int | None = None
        self.app = self._build_app()

    def _build_app(self) -> FastAPI:
        app = FastAPI()

        @app.middleware("http")
        async def check_token(request: Request, call_next: Any) -> Response:
            sent = request.headers.get("Authorization", "")
            if not hmac.compare_digest(sent.encode(), f"Bearer {self.token}".encode()):
                return _error(401, "invalid_api_key", "invalid service password")
            if self.fail_with is not None:
                return _error(self.fail_with, "internal_error", "the core failed on purpose")
            response: Response = await call_next(request)
            return response

        @app.exception_handler(RequestValidationError)
        async def invalid_body(_: Request, exc: RequestValidationError) -> JSONResponse:
            return _error(400, "invalid_json", f"invalid JSON body: {exc.errors()[0]['msg']}")

        async def record(request: Request) -> None:
            self.calls.append((request.method, request.url.path, await request.json()))

        @app.put("/internal/mcp/catalog", status_code=204)
        async def put_catalog(request: Request, body: _Catalog) -> None:
            await record(request)
            self.catalog = [e.model_dump() for e in body.entries]

        # Reads are not recorded in calls: those are what the service reported.
        @app.get("/api/mcp/catalog", response_model=None)
        async def list_catalog(recommended: bool = False) -> JSONResponse:
            if self.catalog_read_fails_with is not None:
                return _error(
                    self.catalog_read_fails_with, "internal_error", "the core failed on purpose"
                )
            data = [
                {k: e[k] for k in ("registry_name", "version", "description", "package_type")}
                | {"is_recommended": e["is_recommended"]}
                for e in self.catalog
                if e["is_recommended"] or not recommended
            ]
            return JSONResponse({"data": data})

        async def record_server(request: Request, name: str) -> JSONResponse | None:
            await record(request)
            if name in self.deleted_servers:
                return _error(404, "mcp_server_not_found", f"no MCP server {name}")
            return None

        @app.put("/internal/mcp/servers/{name}/tools", status_code=204, response_model=None)
        async def put_tools(request: Request, name: str, _: _Tools) -> JSONResponse | None:
            return await record_server(request, name)

        @app.patch("/internal/mcp/servers/{name}", status_code=204, response_model=None)
        async def patch_server(
            request: Request, name: str, _: _ServerStatus
        ) -> JSONResponse | None:
            return await record_server(request, name)

        @app.post("/internal/local-models/status", status_code=204, response_model=None)
        async def model_status(request: Request, body: _ModelStatus) -> JSONResponse | None:
            await record(request)
            if body.ollama_name in self.deleted_models:
                return _error(
                    404, "local_model_not_found", f"no local model {body.hf_repo}: it was deleted"
                )
            return None

        return app
