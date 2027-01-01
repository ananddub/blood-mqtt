#!/usr/bin/env bash
# Builds the full platform into ./blood_mqtt_platform: the dashboard (web/), the
# Blood core bridge (bridge/), then the Go control plane with both built in.
# Needs blood, bun and go.
set -euo pipefail
here="$(cd "$(dirname "$0")" && pwd)"
root="$(dirname "$here")"

(cd "$root/web" && bun install --frozen-lockfile && bun run build)

files="$here/internal/assets/files" # embedded by internal/assets
rm -rf -- "$files"
mkdir -p "$files"
"$root/bridge/build.sh" "$files/core"
cp -r "$root/web/dist" "$files/web"

cd "$here"
go build -trimpath -ldflags "-s -w" -o "$root/blood_mqtt_platform" ./cmd/blood-mqtt-platform
ls -l "$root/blood_mqtt_platform"
