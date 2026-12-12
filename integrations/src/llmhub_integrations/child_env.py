from collections.abc import Mapping

# What the service's environment holds for the service alone: a process it starts (an
# MCP server, Ollama) has no business with the core's address and service password.
SERVICE_ONLY_ENV = ("LLMHUB_URL", "LLMHUB_TOKEN")


def child_env(service_env: Mapping[str, str]) -> dict[str, str]:
    """The environment for a child process: the service's own, minus SERVICE_ONLY_ENV."""
    return {k: v for k, v in service_env.items() if k not in SERVICE_ONLY_ENV}
