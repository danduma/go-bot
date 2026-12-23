#!/usr/bin/env bash
set -euo pipefail
cd "$(dirname "$0")/.."
if go list -deps ./cmd/host ./cmd/controller ./cmd/kami | rg 'internal/testsupport|server/internal'; then
  echo 'Production dependency boundary failed.' >&2; exit 1
fi
if go list -deps ./cmd/host | rg -i '/(go-redis|miniredis|redigo)'; then
  echo 'Redis belongs to the Controller. The Host must remain independent.' >&2; exit 1
fi
if go list -deps ./cmd/controller | rg '^kami/internal/(host|spaces|spacemarket)$'; then
  echo 'Space installation, storage and media processing belong to the Host, not the Controller.' >&2; exit 1
fi
if go list -deps ./cmd/kami | rg '^kami/(harness(/|$)|internal/(host|hostruntime|engineadapters|config|team/(ipc|service|store))(/|$))'; then
  echo 'The standalone CLI must not depend on Host startup, Team service or server storage.' >&2; exit 1
fi
if go list -deps ./cmd/host | rg '^kami/internal/(cli|team/cli)$'; then
  echo 'Host must not embed the standalone command client.' >&2; exit 1
fi
if go list -deps ./enginebridge | rg '^kami/' | rg -v '^kami/enginebridge(/|$)'; then
  echo 'Engine Bridge must not depend on project engines or product modules.' >&2; exit 1
fi
if go list -deps ./internal/team/... | rg '^kami/(harness(/|$)|internal/(host|hostruntime|engineadapters)(/|$))'; then
  echo 'Team must use Engine Bridge rather than concrete Host or Harness packages.' >&2; exit 1
fi
if [[ -n "$(git ls-files -- ':(glob)**/*.env' ':(glob)**/*.env.*' ':(exclude,top,literal).env.example' .local/ configs/local.yaml docs/eci-nas-validation.zh-CN.md)" ]]; then
  echo 'Private environment files, local overrides and private deployment records must not be tracked.' >&2; exit 1
fi
echo 'Dependency and local-credential boundaries: OK'
