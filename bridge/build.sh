#!/usr/bin/env bash
# Builds, checks or tests the core bridge (blood_mqtt_core).
#
#   bridge/build.sh [OUTPUT]      build, by default to ./blood_mqtt_core
#                                 (extra build flags: BLOOD_BUILD_FLAGS)
#   bridge/build.sh check|lint|test
#   bridge/build.sh lock          rewrite bridge/package.lock after a toolchain or dependency change
#
# bridge/ depends on the broker in `..`, which Blood only resolves inside one
# workspace. The workspace is staged in a temporary directory, so that the core
# package at the repository root stays a plain standalone package.
set -euo pipefail
here="$(cd "$(dirname "$0")" && pwd)"
root="$(dirname "$here")"

verb=build out="$root/blood_mqtt_core"
case "${1:-}" in
  check | lint | test | lock) verb="$1" ;;
  ?*) out="$(realpath -m -- "$1")" ;;
esac

work="$(mktemp -d)"
trap 'rm -rf -- "$work"' EXIT
mkdir "$work/bridge"
cp -r "$root/src" "$root/package.blood" "$root/blood-lint.json" "$work/"
cp "$here/staging.workspace.blood" "$work/workspace.blood"
cp "$here/package.lock" "$work/package.lock"
cp -r "$here/src" "$here/package.blood" "$work/bridge/"

cd "$work/bridge"
# Fills an empty cache with exactly what the lockfile pins (--frozen cannot).
[ "$verb" = lock ] || blood pkg fetch
case "$verb" in
  # Word splitting of the flags is wanted.
  # shellcheck disable=SC2086
  build) blood --frozen build --release ${BLOOD_BUILD_FLAGS:-} -o "$out" ;;
  lock) blood pkg update && cp "$work/package.lock" "$here/package.lock" ;;
  *) blood --frozen "$verb" ;;
esac
