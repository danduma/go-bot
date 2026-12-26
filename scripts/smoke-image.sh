#!/usr/bin/env bash
set -euo pipefail
image="${1:-ghcr.io/danduma/kami-host:latest}"
docker run --rm --entrypoint /bin/sh "$image" -ec '
  python --version
  python -m pip --version
  node --version
  npm --version
  npx --version
  node -e "require(\"pdf-lib\")"
  chromium --version
  soffice --version
  python -c "import pypdf,pdfplumber,reportlab,pymupdf,pypdfium2,pptx"
  # Official CLIs are installed by plugin lifecycle scripts, not preinstalled.
  ! command -v officecli
  ! command -v agent-browser
  ! command -v xurl
  ! command -v gws
  ! command -v gemini-api
  test ! -e /usr/share/kami/skill-seed
  test ! -e /usr/share/kami/plugins
  test -s /usr/share/kami/cordis/package.json
  test -s /usr/share/kami/sdk/index.mjs
  # Installed tools live on the data volume; see build/apt and build/host-launcher.
  test "$HOME" = /root/harness/home
  test ! -e "$HOME/.packages"
  tini --version
  test -x /usr/local/bin/host
  test -x /usr/local/lib/kami/host
  grep -qx chromium /usr/share/kami/apt/image-packages.txt
  test "$(apt-config dump --format "%v" DPkg::Lock::Timeout)" = 300
  grep -q "^post-invoke=/usr/share/kami/apt/record-packages " /etc/dpkg/dpkg.cfg.d/90kami
  chromium --headless --no-sandbox --disable-dev-shm-usage --no-zygote --screenshot=/tmp/browser.png "data:text/html,<h1>Kami</h1>" >/dev/null 2>&1
  test -s /tmp/browser.png
  # Kami opens every build of an app with these before it publishes it.
  test -x "$AGENT_BROWSER_EXECUTABLE_PATH"
  node -e "import(\"/usr/share/kami/apps/sdk/document.ts\").then(sdk => sdk.mediaDocument.name)"
  echo "Base environment and packaged plugin smoke: OK"
'
