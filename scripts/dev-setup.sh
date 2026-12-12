#!/usr/bin/env bash
# Builds LLM Hub from this checkout: llmhub into ~/.local/bin, the integrations service,
# the GUI. Safe to run again: every step overwrites its own output.
set -euo pipefail

repo="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
bin_dir="$HOME/.local/bin"
llmhub="$bin_dir/llmhub"

step() { printf '\n==> %s\n' "$1"; }
need() {
	if ! command -v "$1" >/dev/null 2>&1; then
		echo "$1 not found: $2" >&2
		exit 1
	fi
}

need go "install Go (https://go.dev/dl/)"
need uv "install uv (https://docs.astral.sh/uv/)"

step "core: llmhub -> $llmhub"
mkdir -p "$bin_dir"
(cd "$repo/core" && go build -o "$llmhub" ./cmd/llmhub)
case ":$PATH:" in
*":$bin_dir:"*) ;;
*) echo "warning: $bin_dir is not in PATH; add it to your shell profile, e.g. export PATH=\"$bin_dir:\$PATH\"" ;;
esac

step "integrations: uv sync"
(cd "$repo/integrations" && uv sync)

step "gui"
if ! command -v npm >/dev/null 2>&1; then
	echo "skipped: npm not found (Node.js is needed to build the GUI)"
elif ! command -v wails3 >/dev/null 2>&1; then
	echo "skipped: wails3 not found; install it and run this script again:"
	echo "  go install github.com/wailsapp/wails/v3/cmd/wails3@v3.1.0"
else
	(cd "$repo/gui/frontend" && npm ci)
	(cd "$repo/gui" && wails3 build)
	echo "built $repo/gui/bin/llm-hub"
fi

step "integrations.command"
# Absolute path to uv: serve started from the GUI (Finder) does not get the terminal's PATH.
# serve runs it with /bin/sh -c, so paths with spaces are quoted.
command="$(printf %q "$(command -v uv)") run --project $(printf %q "$repo/integrations") llmhub-integrations"
# `settings list` talks to serve, so it fails when serve is not running (`status` does not).
if "$llmhub" settings list >/dev/null 2>&1; then
	"$llmhub" settings set integrations.command "$command"
	echo "restart llmhub serve to start the integrations service"
else
	echo "llmhub serve is not running; start it, then run:"
	printf '  %s settings set integrations.command %q\n' "$llmhub" "$command"
	echo "and restart llmhub serve"
fi
