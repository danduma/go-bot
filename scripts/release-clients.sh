#!/usr/bin/env bash
# Build signed macOS and Android clients locally, add a Windows installer, and
# create or update a draft GitHub Release. Usage: scripts/release-clients.sh TAG
set -euo pipefail
cd "$(dirname "${BASH_SOURCE[0]}")/.."
root="$PWD"
export RELEASE_TAG="${1:?usage: scripts/release-clients.sh TAG}"
for name in APPLE_TEAM_ID APPLE_SIGNING_IDENTITY APPLE_API_KEY APPLE_API_KEY_ID \
  ANDROID_HOME ANDROID_KEYSTORE_PATH ANDROID_KEYSTORE_PASSWORD ANDROID_KEY_ALIAS ANDROID_KEY_PASSWORD \
  ANDROID_SIGNING_CERT_SHA256 WINDOWS_INSTALLER; do
  [[ -n "${!name:-}" ]] || { echo "Missing release setting: $name" >&2; exit 1; }
done
[[ -f "$WINDOWS_INSTALLER" ]] || { echo "WINDOWS_INSTALLER is not a file" >&2; exit 1; }
[[ -z "$(git status --porcelain)" ]] || { echo "Commit or stash your changes before releasing." >&2; exit 1; }
RELEASE_COMMIT="$(git rev-parse HEAD)"
git fetch -q origin
[[ -n "$(git branch -r --contains "$RELEASE_COMMIT")" ]] || { echo "Push this commit before releasing it." >&2; exit 1; }
config="$(node scripts/client-release-config.cjs)"
RELEASE_VERSION="${config#version=}"
RELEASE_TEMP="$(mktemp -d)"; trap 'rm -rf "$RELEASE_TEMP"' EXIT
export RELEASE_COMMIT RELEASE_VERSION RELEASE_TEMP
export ANDROID_BUILD_TOOLS="${ANDROID_BUILD_TOOLS:-$ANDROID_HOME/build-tools/37.0.0}"
export GH_REPO="${GH_REPO:-danduma/kami}"
rm -rf release-artifacts desktop/out/release mobile/out/release
mkdir release-artifacts

npm --prefix frontend ci
npm --prefix desktop ci
npm --prefix desktop test
for arch in arm64 x64; do
  npm --prefix desktop run release:mac -- "$arch"
  cp "desktop/out/release/macos-$arch/"* release-artifacts/
done

npm --prefix mobile ci
npm --prefix mobile run typecheck
npm --prefix mobile test
(cd mobile && CI=1 npx --no-install expo prebuild --platform android --clean --no-install)
(cd mobile/android && ./gradlew :app:assembleRelease -PreactNativeArchitectures=arm64-v8a --no-daemon --max-workers=2)
(cd mobile && node scripts/android-release.cjs)
cp mobile/out/release/android-arm64/* release-artifacts/

cp "$WINDOWS_INSTALLER" "release-artifacts/kami-$RELEASE_VERSION-windows-x64-setup.exe"
node desktop/scripts/collect-desktop-release.cjs "$root/release-artifacts"
bash scripts/publish-client-release.sh
