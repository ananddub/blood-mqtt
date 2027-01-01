#!/usr/bin/env bash
# Builds the full platform into ./blood_mqtt_platform: the dashboard (web/), the
# Blood core bridge (bridge/), then the Go control plane with both built in.
# Needs blood, bun and go.
set -euo pipefail
here="$(cd "$(dirname "$0")" && pwd)"
root="$(dirname "$here")"

(cd "$root/web" && bun install --frozen-lockfile && bun run build)

rm -rf -- "$here/assets"
mkdir -p "$here/assets"
"$root/bridge/build.sh" "$here/assets/core"
cp -r "$root/web/dist" "$here/assets/web"

cd "$here"
go build -trimpath -ldflags "-s -w" -o "$root/blood_mqtt_platform" .
ls -l "$root/blood_mqtt_platform"
