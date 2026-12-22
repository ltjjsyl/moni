#!/usr/bin/env bash
set -euo pipefail

ROOT_DIR="$(cd "$(dirname "$0")/../.." && pwd)"
APP_NAME="Moni"
APP_BUNDLE="${ROOT_DIR}/bin/${APP_NAME}.app"
ARCH="${1:-arm64}"

echo "==> Building web frontend..."
(cd "${ROOT_DIR}/web" && npm run build)
rm -rf "${ROOT_DIR}/internal/webui/dist"
cp -r "${ROOT_DIR}/web/dist" "${ROOT_DIR}/internal/webui/dist"

echo "==> Cross-compiling Go daemon (darwin/${ARCH})..."
mkdir -p "${ROOT_DIR}/bin"
CGO_ENABLED=0 GOOS=darwin GOARCH="${ARCH}" go build -ldflags="-s -w" -o "${ROOT_DIR}/bin/moni-darwin-${ARCH}" "${ROOT_DIR}/cmd/moni"

if [[ "$(uname -s)" != "Darwin" ]]; then
  echo "Note: Swift AppKit bundle requires macOS Xcode/Swift toolchain; darwin Go daemon built at bin/moni-darwin-${ARCH}."
  exit 0
fi

echo "==> Building SwiftPM macOS menu-bar shell..."
(cd "${ROOT_DIR}/macos" && swift build -c release)

rm -rf "${APP_BUNDLE}"
mkdir -p "${APP_BUNDLE}/Contents/MacOS" "${APP_BUNDLE}/Contents/Resources"
cp "${ROOT_DIR}/macos/.build/release/MoniApp" "${APP_BUNDLE}/Contents/MacOS/${APP_NAME}"
cp "${ROOT_DIR}/bin/moni-darwin-${ARCH}" "${APP_BUNDLE}/Contents/Resources/moni"
chmod +x "${APP_BUNDLE}/Contents/MacOS/${APP_NAME}" "${APP_BUNDLE}/Contents/Resources/moni"

cat > "${APP_BUNDLE}/Contents/Info.plist" <<'PLIST'
<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
  <key>CFBundleExecutable</key><string>Moni</string>
  <key>CFBundleIdentifier</key><string>dev.moni.menubar</string>
  <key>CFBundleName</key><string>Moni</string>
  <key>CFBundleVersion</key><string>1.0.0</string>
  <key>CFBundleShortVersionString</key><string>1.0.0</string>
  <key>LSUIElement</key><true/>
  <key>NSHighResolutionCapable</key><true/>
</dict>
</plist>
PLIST

echo "==> Built ${APP_BUNDLE}"
