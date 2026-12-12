"""Registry records to catalog entries (api.md section 6, PUT /internal/mcp/catalog).

The catalog holds only servers the core can start from an entry as is: an npm or PyPI
package over stdio that needs no required argument. The core passes the service
nothing but transport, command_or_url and env. Remote servers are left out: nearly all
of them want OAuth, which neither the service nor the core does, and they are ~90% of
the registry, which the core hands to the GUI whole. The user adds one by its URL.
"""

import shlex
from collections.abc import Iterable

from llmhub_integrations.mcp_catalog.registry import Item, Package, Server
from llmhub_integrations.models import CatalogEntry


def to_entries(items: Iterable[Item], recommended: frozenset[str]) -> list[CatalogEntry]:
    """One entry per active server, its latest version."""
    latest: dict[str, CatalogEntry] = {}
    for item in items:
        if not item.official.is_latest or item.official.status != "active":
            continue
        entry = _entry(item.server, recommended)
        if entry is not None:
            latest[entry.registry_name] = entry
    return list(latest.values())


def _entry(server: Server, recommended: frozenset[str]) -> CatalogEntry | None:
    for package in server.packages:
        command = _command(package)
        if command is not None:
            return CatalogEntry(
                registry_name=server.name,
                version=package.version or server.version,
                description=server.description,
                package_type=package.registry_type,
                is_recommended=server.name in recommended,
                run_config={
                    "transport": "stdio",
                    "command_or_url": command,
                    "env_keys": [v.name for v in package.environment_variables],
                },
            )
    return None


def _command(package: Package) -> str | None:
    if package.transport is not None and package.transport.type != "stdio":
        return None
    if any(a.is_required for a in (*package.package_arguments, *package.runtime_arguments)):
        return None
    # Joined with shlex: the service splits command_or_url with shlex.split, and what
    # the registry sends must stay one argument, whatever it holds.
    pinned = f"{package.identifier}@{package.version}" if package.version else package.identifier
    if package.registry_type == "npm":
        return shlex.join(["npx", "-y", pinned])
    if package.registry_type == "pypi":
        # `uvx <package>@<version>` is the form uv documents for a pinned tool.
        return shlex.join(["uvx", pinned])
    return None
