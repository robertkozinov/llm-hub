import logging
import os
import sys

import uvicorn
from fastapi import FastAPI

from llmhub_integrations.app import build_deps, create_app
from llmhub_integrations.settings import Settings, SettingsError

log = logging.getLogger(__name__)


def main() -> None:
    configure_logging()
    try:
        settings = Settings.from_env(os.environ)
    except SettingsError as e:
        log.error("%s", e)
        sys.exit(2)
    # uvicorn stops on SIGTERM itself and runs the lifespan shutdown.
    uvicorn.Server(server_config(create_app(build_deps(settings)), settings)).run()


def configure_logging() -> None:
    # stderr goes line by line into the serve log (api.md section 7).
    logging.basicConfig(level=logging.INFO, format="%(levelname)s %(name)s: %(message)s")
    # httpx logs every request URL at INFO: the Hugging Face search query is the user's
    # text (ADR 6), and download URLs carry signatures. Its warnings still get through.
    for name in ("httpx", "httpcore"):
        logging.getLogger(name).setLevel(logging.WARNING)


def server_config(app: FastAPI, settings: Settings) -> uvicorn.Config:
    return uvicorn.Config(
        app,
        host=settings.host,
        port=settings.port,
        # The core sends SIGKILL 5 s after SIGTERM. Without a limit uvicorn waits for
        # running requests (connect and tools/call take up to 2 minutes) before the
        # lifespan shutdown, so the MCP processes would never be stopped.
        timeout_graceful_shutdown=1,
        # No access log: the query of /local/search is the user's text (ADR 6).
        access_log=False,
        log_config=None,
    )
