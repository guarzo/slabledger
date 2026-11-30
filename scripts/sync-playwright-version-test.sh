#!/usr/bin/env bash
set -euo pipefail
root=$(cd "$(dirname "$0")/.." && pwd)
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT
write_lock() { printf '{"packages":{"node_modules/@playwright/test":{"version":"%s"}}}\n' "$1" > "$tmp/package-lock.json"; }
write_docker() { printf '%s\n' "$1" > "$tmp/Dockerfile.harvest"; }
run_sync() { DOCKERFILE="$tmp/Dockerfile.harvest" LOCKFILE="$tmp/package-lock.json" "$root/scripts/check-playwright-version.sh" "$@"; }
expect_fail() {
  if run_sync "$@" >/dev/null 2>&1; then
    echo "FAIL: expected rejection: $*" >&2
    exit 1
  fi
}
write_lock 1.2.3; write_docker 'FROM mcr.microsoft.com/playwright:v1.2.3-noble'
chmod 640 "$tmp/Dockerfile.harvest"
run_sync --sync >/dev/null
[ "$(stat -c '%a' "$tmp/Dockerfile.harvest")" = 640 ]
grep -qx 'FROM mcr.microsoft.com/playwright:v1.2.3-noble' "$tmp/Dockerfile.harvest"
write_lock 1.2.4
write_docker $'# mcr.microsoft.com/playwright:v1.2.4-noble\n# mcr.microsoft.com/playwright:v1.2.3-noble\nFROM mcr.microsoft.com/playwright:v1.2.3-noble'
expect_fail
run_sync --sync >/dev/null
expected=$'# mcr.microsoft.com/playwright:v1.2.4-noble\n# mcr.microsoft.com/playwright:v1.2.3-noble\nFROM mcr.microsoft.com/playwright:v1.2.4-noble'
[ "$(cat "$tmp/Dockerfile.harvest")" = "$expected" ]
write_lock 1.2.4
write_docker 'FROM mcr.microsoft.com/playwright:v1.2.3-noble'
printf ' trailing garbage' >> "$tmp/package-lock.json"
expect_fail --sync
printf '{}\n%s\n' '{"packages":{"node_modules/@playwright/test":{"version":"1.2.4"}}}' > "$tmp/package-lock.json"
expect_fail --sync
printf '%s\n' '{"packages":{"node_modules/@playwright/test":{"version":"1.2.4\n"}}}' > "$tmp/package-lock.json"
expect_fail --sync
write_lock 1.2.4
write_docker 'FROM alpine:latest'
expect_fail --sync
printf '%s\n' \
  'FROM mcr.microsoft.com/playwright:v1.2.3-noble' \
  'FROM mcr.microsoft.com/playwright:v1.2.2-noble' > "$tmp/Dockerfile.harvest"
expect_fail --sync
echo 'Playwright sync tests passed.'
