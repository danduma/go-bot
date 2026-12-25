#!/usr/bin/env bash
# Run every project check locally. Usage: scripts/ci.sh [all|fast|full]
#   fast  everything that does not need Docker
#   all   fast, plus image builds and Docker smoke tests (default)
#   full  all, plus the complete Docker integration suite
set -euo pipefail
cd "$(dirname "${BASH_SOURCE[0]}")/.."
mode="${1:-all}"
case "$mode" in all|fast|full) ;; *) echo "usage: scripts/ci.sh [all|fast|full]" >&2; exit 2 ;; esac
for tool in go node npm python3 rg uv; do
  command -v "$tool" >/dev/null || { echo "Missing required tool: $tool" >&2; exit 1; }
done
if [[ "$mode" != fast ]] && ! docker info >/dev/null 2>&1; then
  echo "Docker is not running. Start it, or run 'make ci-fast' to skip the Docker checks." >&2; exit 1
fi

# The patched Go 1.26 release to test with; raise it when govulncheck reports standard library fixes.
export GOTOOLCHAIN="${GOTOOLCHAIN:-go1.26.12}"
export GOFLAGS="${GOFLAGS:--p=4}"
logs="$PWD/.cache/ci"
mkdir -p "$logs"
# Plugin installation depends on the exact pnpm the Host image ships, so use that
# version from a private copy instead of whatever is installed globally.
pnpm_version="$(node -p 'require("./extensions/cordis/package.json").packageManager.split("@")[1]')"
pnpm_home="$PWD/.cache/pnpm-$pnpm_version"
[[ -x "$pnpm_home/node_modules/.bin/pnpm" ]] ||
  npm install --prefix "$pnpm_home" --ignore-scripts --no-audit --no-fund --loglevel=error "pnpm@$pnpm_version"
export PATH="$pnpm_home/node_modules/.bin:$PATH"
names=(); pids=(); failed=()

start() { local name="$1"; shift; "$@" >"$logs/$name.log" 2>&1 & names+=("$name"); pids+=("$!"); }
finish() {
  local i
  for i in "${!pids[@]}"; do
    if wait "${pids[$i]}"; then echo "ok    ${names[$i]}"
    else echo "FAIL  ${names[$i]}  (.cache/ci/${names[$i]}.log)"; failed+=("${names[$i]}"); fi
  done
  names=(); pids=()
}
stop_on_failure() {
  ((${#failed[@]} == 0)) && return
  for name in "${failed[@]}"; do 
    echo; echo "== $name"
    grep -E '^ *--- FAIL|^FAIL|^✖|rror:|DATA RACE' "$logs/$name.log" | cut -c1-300 | head -n 40 || true
    echo "..."; tail -n 15 "$logs/$name.log" | cut -c1-300
  done
  exit 1
}

plugin_runtime() {
  pnpm --dir extensions/cordis install --frozen-lockfile --ignore-scripts
  pnpm --dir extensions/sdk install --frozen-lockfile --ignore-scripts
  pnpm --dir extensions/cordis test
  pnpm --dir extensions/sdk test
}
formatting() {
  local unformatted
  unformatted="$(git ls-files -z '*.go' | xargs -0 "$(go env GOROOT)/bin/gofmt" -l)"
  [[ -z "$unformatted" ]] || { printf '%s\n' "$unformatted"; return 1; }
}
web_desktop() {
  make build-web
  npm --prefix frontend test
  npm --prefix desktop ci
  npm --prefix desktop run check
}
mobile() {
  npm --prefix mobile ci
  npm --prefix mobile run typecheck
  npm --prefix mobile test
}
simulation() {
  # The Host that simulations drive. Only packages that differ in it are tested again.
  local packages
  packages="$(rg -l -g '*.go' '^//go:build !?sim$' . | xargs -n1 dirname | sort -u)"
  go vet -tags sim ./...
  # shellcheck disable=SC2086 # one word per package
  go test -tags sim $packages
  # Bash starts background stages with Ctrl-C ignored, which programs inherit and `trap - INT`
  # does not undo. The tests interrupt real programs, so give them the usual handling back.
  (cd sim && python3 -c 'import os, signal, sys
signal.signal(signal.SIGINT, signal.SIG_DFL)
os.execvp(sys.argv[1], sys.argv[1:])' uv run --locked pytest)
}
images() { make image image-controller; }
installer() { python3 scripts/test-install.py; }
compose_smoke() { python3 scripts/smoke-cli.py; }

# Go tests use the installed plugin runtime, so prepare it first.
start plugin-runtime plugin_runtime
start formatting formatting
start mobile mobile
start web-desktop web_desktop
finish; stop_on_failure
# Several Go tests have short deadlines, so nothing else runs beside them.
start go make test vet check; finish
start race make race; finish
start vulnerabilities go run golang.org/x/vuln/cmd/govulncheck@v1.11.0 ./...
start simulation simulation
finish; stop_on_failure

if [[ "$mode" != fast ]]; then
  start images images; finish; stop_on_failure
  start host-image ./scripts/smoke-image.sh; finish
  export RUN_DOCKER_INTEGRATION=1
  if [[ "$mode" == full ]]; then start integration go test -tags webui ./tests/integration -v
  else start web-chat go test -tags webui ./tests/integration -run '^TestDockerWebChatPreview$' -v; fi
  finish
  start installer installer; finish
  start compose compose_smoke; finish
  stop_on_failure
fi
echo "All $mode checks passed."
