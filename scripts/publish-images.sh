#!/usr/bin/env bash
# Build and push the multi-platform Controller and Host images from this machine.
# Usage: scripts/publish-images.sh vX.Y.Z [--no-latest]
set -euo pipefail
cd "$(dirname "${BASH_SOURCE[0]}")/.."
version="${1:-}"; latest=true
[[ "$version" =~ ^v[0-9]+\.[0-9]+\.[0-9]+$ ]] || { echo "usage: scripts/publish-images.sh vX.Y.Z [--no-latest]" >&2; exit 2; }
case "${2:-}" in '') ;; --no-latest) latest=false ;; *) echo "Unknown option: $2" >&2; exit 2 ;; esac
[[ -z "$(git status --porcelain)" ]] || { echo "Commit or stash your changes before publishing." >&2; exit 1; }
docker buildx version >/dev/null
namespace="${IMAGE_NAMESPACE:-danduma}"

for role in controller host; do
  image="ghcr.io/$namespace/kami-$role"
  if docker buildx imagetools inspect "$image:$version" >/dev/null 2>&1; then
    echo "$image:$version is already published; choose a new version." >&2; exit 1
  fi
done
for role in controller host; do
  docker buildx build --platform linux/amd64,linux/arm64 --push \
    -f "build/Dockerfile.$role" -t "ghcr.io/$namespace/kami-$role:$version" \
    --label "org.opencontainers.image.source=https://github.com/danduma/kami" \
    --label "org.opencontainers.image.version=$version" \
    --label "org.opencontainers.image.revision=$(git rev-parse HEAD)" \
    --label "org.opencontainers.image.licenses=AGPL-3.0-or-later" .
done
# Move latest only after both roles are published for both architectures.
if [[ "$latest" == true ]]; then
  for role in controller host; do
    image="ghcr.io/$namespace/kami-$role"
    docker buildx imagetools create --tag "$image:latest" "$image:$version"
  done
fi
# An empty Docker configuration checks anonymous access without logging you out.
anonymous="$(mktemp -d)"; trap 'rm -rf "$anonymous"' EXIT
for role in controller host; do
  DOCKER_CONFIG="$anonymous" docker manifest inspect "ghcr.io/$namespace/kami-$role:$version" >/dev/null ||
    { echo "Published, but kami-$role is not public. Make the package public in its GitHub settings." >&2; exit 1; }
done
echo "Published $version."
