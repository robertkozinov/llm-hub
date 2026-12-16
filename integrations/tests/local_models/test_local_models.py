import json
import logging
from collections.abc import Callable
from pathlib import Path
from typing import Any
from urllib.parse import quote

import anyio
import httpx
import pytest

from llmhub_integrations.app import Deps
from llmhub_integrations.main import configure_logging
from llmhub_integrations.settings import Settings
from tests.fakes.fake_core import FakeCore
from tests.local_models.fake_outside import FakeOutside, fixture_lines, progress_line
from tests.runtimes.fake_system import FakeSystem

HF_REPO = "bartowski/SmolLM2-135M-Instruct-GGUF"
NAME = f"hf.co/{HF_REPO}:Q4_K_M"
PULL = {"hf_repo": HF_REPO, "quantization": "Q4_K_M", "ollama_name": NAME}
# The core sends the name as one path segment (Go's url.PathEscape keeps ":").
DELETE_PATH = "/local/models/" + quote(NAME, safe=":")
MANIFEST_ERROR = "pull model manifest: file does not exist"

EXPECTED_HITS: list[dict[str, Any]] = [
    {
        "hf_repo": "bartowski/SmolLM2-135M-Instruct-GGUF",
        "quantizations": [
            *("Q4_K_M", "Q8_0", "Q5_K_M", "Q6_K", "Q4_K_S", "Q5_K_S", "Q3_K_M", "Q4_0"),
            *("IQ4_XS", "Q3_K_L", "Q3_K_S", "Q2_K", "F16", "IQ3_M", "IQ3_XS", "Q2_K_L"),
            *("Q3_K_XL", "Q4_0_4_4", "Q4_0_4_8", "Q4_0_8_8", "Q4_K_L", "Q5_K_L", "Q6_K_L"),
        ],
        "size_bytes": 105454432,
        "downloads": 188456,
    },
    # No quantization in the file name: Ollama pulls the repo's default file.
    {
        "hf_repo": "dcostenco/smollm2-360m-aac-watch",
        "quantizations": [],
        "size_bytes": 218674240,
        "downloads": 65744,
    },
    {
        "hf_repo": "HuggingFaceTB/SmolLM2-1.7B-Instruct-GGUF",
        "quantizations": ["Q4_K_M"],
        "size_bytes": 1055609536,
        "downloads": 17389,
    },
    {
        "hf_repo": "QuantFactory/SmolLM2-135M-GGUF",
        "quantizations": [
            *("Q4_K_M", "Q8_0", "Q5_K_M", "Q6_K", "Q4_K_S", "Q5_K_S", "Q3_K_M", "Q4_0"),
            *("Q3_K_L", "Q3_K_S", "Q2_K", "Q4_1", "Q5_0", "Q5_1"),
        ],
        "size_bytes": 105453536,
        "downloads": 16304,
    },
]


def statuses(fake_core: FakeCore) -> list[dict[str, Any]]:
    return [body for _, path, body in fake_core.calls if path == "/internal/local-models/status"]


async def wait_for(condition: Callable[[], bool]) -> None:
    with anyio.fail_after(5):
        while True:
            if condition():
                return
            await anyio.sleep(0.005)


async def pull_to_the_end(
    app_client: httpx.AsyncClient, fake_core: FakeCore
) -> list[dict[str, Any]]:
    response = await app_client.post("/local/models/pull", json=PULL)
    assert response.status_code == 202
    await wait_for(lambda: any(s["status"] != "downloading" for s in statuses(fake_core)))
    return statuses(fake_core)


async def test_search_maps_hf_results(
    app_client: httpx.AsyncClient, outside: FakeOutside, settings: Settings
) -> None:
    response = await app_client.get("/local/search", params={"query": "smollm2"})

    assert response.status_code == 200
    assert response.json() == {"data": EXPECTED_HITS}
    [(_, url, _)] = [r for r in outside.requests if r[0] == "GET"]
    params = httpx.URL(url).params
    assert params["search"] == "smollm2"
    assert params["filter"] == "gguf"
    assert params["sort"] == "downloads"
    assert params["limit"] == "20"


# The service's stderr goes into the serve log, and httpx logs every URL at INFO: the
# search query is the user's text (ADR 6), other URLs carry signed download links.
async def test_search_query_not_in_service_log(
    app_client: httpx.AsyncClient, caplog: pytest.LogCaptureFixture
) -> None:
    caplog.set_level(logging.INFO)
    configure_logging()

    response = await app_client.get("/local/search", params={"query": "private-words"})

    assert response.status_code == 200
    assert "private-words" not in caplog.text


async def test_search_size_null_on_metadata_error(
    app_client: httpx.AsyncClient, outside: FakeOutside
) -> None:
    outside.head_status = 500

    response = await app_client.get("/local/search", params={"query": "smollm2"})

    assert response.status_code == 200
    assert response.json() == {"data": [hit | {"size_bytes": None} for hit in EXPECTED_HITS]}


async def test_search_sums_parts_of_split_model(
    app_client: httpx.AsyncClient, outside: FakeOutside
) -> None:
    repo = "org/Big-GGUF"
    files = ["Q4_K_M/Big-Q4_K_M-00001-of-00002.gguf", "Q4_K_M/Big-Q4_K_M-00002-of-00002.gguf"]
    outside.hf_models = [
        {
            "id": repo,
            "downloads": 7,
            "siblings": [{"rfilename": f} for f in [*files, "Big-Q8_0.gguf"]],
        }
    ]
    outside.heads = {
        f"/{repo}/resolve/main/{f}": {"status": 302, "headers": {"x-linked-size": str(size)}}
        for f, size in zip(files, [40_000, 2_000], strict=True)
    }

    response = await app_client.get("/local/search", params={"query": "big"})

    assert response.json() == {
        "data": [
            {
                "hf_repo": repo,
                "quantizations": ["Q4_K_M", "Q8_0"],
                "size_bytes": 42_000,
                "downloads": 7,
            }
        ]
    }


async def test_search_answers_in_time_when_metadata_stalls(
    app_client: httpx.AsyncClient, outside: FakeOutside
) -> None:
    outside.head_hangs = True

    with anyio.fail_after(5):
        response = await app_client.get("/local/search", params={"query": "smollm2"})

    assert response.status_code == 200
    assert response.json() == {"data": [hit | {"size_bytes": None} for hit in EXPECTED_HITS]}


async def test_search_hf_down_is_502(app_client: httpx.AsyncClient, outside: FakeOutside) -> None:
    outside.hf_status = 503

    response = await app_client.get("/local/search", params={"query": "smollm2"})

    assert response.status_code == 502
    assert response.json()["error"]["code"] == "hf_unavailable"


async def test_pull_reports_progress_and_ready(
    app_client: httpx.AsyncClient, fake_core: FakeCore, outside: FakeOutside
) -> None:
    sent = await pull_to_the_end(app_client, fake_core)

    assert outside.requests_to("POST", "http://127.0.0.1:11434/api/pull") == [
        {"model": NAME, "stream": True}
    ]
    assert [s["status"] for s in sent] == ["downloading"] * (len(sent) - 1) + ["ready"]
    assert len(sent) > 3
    progress = [s["progress"] for s in sent]
    assert progress == sorted(progress)
    assert progress[0] == 0
    assert progress[-1] == 1
    assert sent[-1]["size_bytes"] == 105454432 + 1563 + 26
    assert all(
        (s["hf_repo"], s["quantization"], s["ollama_name"]) == (HF_REPO, "Q4_K_M", NAME)
        for s in sent
    )


@pytest.mark.parametrize("status_interval", [1.0])
async def test_pull_throttles_statuses(
    app_client: httpx.AsyncClient, fake_core: FakeCore, outside: FakeOutside
) -> None:
    outside.pull_lines = [progress_line(i * 10**7) for i in range(1, 101)]
    outside.pull_lines.append(json.dumps({"status": "success"}))

    sent = await pull_to_the_end(app_client, fake_core)

    assert len([s for s in sent if s["status"] == "downloading"]) <= 2
    assert sent[-1]["status"] == "ready"


async def test_pull_without_quantization(
    app_client: httpx.AsyncClient, fake_core: FakeCore, outside: FakeOutside
) -> None:
    name = f"hf.co/{HF_REPO}"
    response = await app_client.post(
        "/local/models/pull", json={"hf_repo": HF_REPO, "quantization": "", "ollama_name": name}
    )
    assert response.status_code == 202
    await wait_for(lambda: any(s["status"] == "ready" for s in statuses(fake_core)))

    assert outside.requests_to("POST", "http://127.0.0.1:11434/api/pull") == [
        {"model": name, "stream": True}
    ]
    assert {(s["quantization"], s["ollama_name"]) for s in statuses(fake_core)} == {("", name)}


@pytest.mark.parametrize(
    ("pull_status", "lines", "error"),
    [
        (200, fixture_lines("pull_error.ndjson"), MANIFEST_ERROR),
        (500, [json.dumps({"error": MANIFEST_ERROR})], MANIFEST_ERROR),
        (200, fixture_lines("pull_stream.ndjson")[:4], "ended before"),
    ],
    ids=["error_in_stream", "error_status", "stream_cut"],
)
async def test_pull_error_reported(
    app_client: httpx.AsyncClient,
    fake_core: FakeCore,
    outside: FakeOutside,
    pull_status: int,
    lines: list[str],
    error: str,
) -> None:
    outside.pull_status = pull_status
    outside.pull_lines = lines

    sent = await pull_to_the_end(app_client, fake_core)

    assert sent[-1]["status"] == "error"
    assert error in sent[-1]["error"]


async def test_pull_connection_dropped_is_error(
    app_client: httpx.AsyncClient, fake_core: FakeCore, outside: FakeOutside
) -> None:
    outside.pull_lines = fixture_lines("pull_stream.ndjson")[:4]
    outside.pull_fails_with = httpx.ReadError("connection reset by peer")

    sent = await pull_to_the_end(app_client, fake_core)

    assert sent[-1]["status"] == "error"
    assert "ReadError" in sent[-1]["error"]


async def test_pull_without_ollama_reports_error(
    app_client: httpx.AsyncClient, fake_core: FakeCore, system: FakeSystem
) -> None:
    # Nothing installed, and the official build cannot be downloaded.
    system.ollama_running = False

    sent = await pull_to_the_end(app_client, fake_core)

    assert [s["status"] for s in sent] == ["error"]
    assert "Ollama release" in sent[-1]["error"]


async def test_pull_stops_when_core_says_404(
    app_client: httpx.AsyncClient, fake_core: FakeCore, outside: FakeOutside
) -> None:
    fake_core.deleted_models.add(NAME)
    outside.pull_forever = True

    response = await app_client.post("/local/models/pull", json=PULL)

    assert response.status_code == 202
    with anyio.fail_after(5):
        await outside.pull_closed.wait()
    assert len(statuses(fake_core)) == 1
    assert (await app_client.get("/health")).status_code == 200


async def test_delete_during_pull_cancels(
    app_client: httpx.AsyncClient, fake_core: FakeCore, outside: FakeOutside
) -> None:
    outside.pull_forever = True
    outside.ollama_models.add(NAME)
    await app_client.post("/local/models/pull", json=PULL)
    await wait_for(lambda: len(statuses(fake_core)) > 0)

    response = await app_client.delete(DELETE_PATH)

    assert response.status_code == 204
    assert outside.pull_closed.is_set()
    sent_before = len(statuses(fake_core))
    await anyio.sleep(0.05)  # a pull still running would send a status every 5 ms
    assert len(statuses(fake_core)) == sent_before
    assert outside.requests_to("DELETE", "http://127.0.0.1:11434/api/delete") == [{"model": NAME}]


@pytest.mark.parametrize(
    ("in_ollama", "status", "code"),
    [(True, 204, None), (False, 404, "local_model_not_found")],
    ids=["present", "missing"],
)
async def test_delete(
    app_client: httpx.AsyncClient,
    outside: FakeOutside,
    in_ollama: bool,
    status: int,
    code: str | None,
) -> None:
    if in_ollama:
        outside.ollama_models.add(NAME)

    response = await app_client.delete(DELETE_PATH)

    assert response.status_code == status
    if code is not None:
        assert response.json()["error"]["code"] == code
    assert outside.ollama_models == set()


async def test_delete_without_ollama_is_404_and_installs_nothing(
    app_client: httpx.AsyncClient, outside: FakeOutside, system: FakeSystem
) -> None:
    system.ollama_running = False

    response = await app_client.delete(DELETE_PATH)

    assert response.status_code == 404
    assert response.json()["error"]["code"] == "local_model_not_found"
    assert outside.requests == []
    assert system.actions == []


async def test_delete_starts_installed_ollama(
    app_client: httpx.AsyncClient, outside: FakeOutside, system: FakeSystem
) -> None:
    system.ollama_running = False
    system.apps = {"Ollama": Path("/Applications/Ollama.app")}
    outside.ollama_models.add(NAME)

    response = await app_client.delete(DELETE_PATH)

    assert response.status_code == 204
    assert system.actions == [("open_app", Path("/Applications/Ollama.app"))]
    assert outside.ollama_models == set()


async def test_shutdown_during_pull_reports_error(
    app_client: httpx.AsyncClient, deps: Deps, fake_core: FakeCore, outside: FakeOutside
) -> None:
    outside.pull_forever = True
    await app_client.post("/local/models/pull", json=PULL)
    await wait_for(lambda: len(statuses(fake_core)) > 0)

    await deps.local_models.aclose()

    assert outside.pull_closed.is_set()
    last = statuses(fake_core)[-1]
    assert last["status"] == "error"
    assert "stopped" in last["error"]
