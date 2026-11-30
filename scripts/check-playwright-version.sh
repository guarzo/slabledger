#!/usr/bin/env bash
# Fail if the Playwright base image tag in Dockerfile.harvest does not match the
# lockfile-resolved @playwright/test version in web/package-lock.json.
#
# Why: the harvester image bakes in a Chromium build that must match the
# npm-installed @playwright/test client. A Dependabot bump to @playwright/test that
# does not also bump the Docker base tag crashes every harvest at chromium.launch()
# ("Executable doesn't exist ... Please update docker image as well"), which took the
# PSA pipeline down for days in 2026-07. This check makes that mismatch fail loudly.
set -euo pipefail

DOCKERFILE=${DOCKERFILE:-Dockerfile.harvest}
LOCKFILE=${LOCKFILE:-web/package-lock.json}
sync=false
case "${1:-}" in
  "") ;;
  --sync) sync=true ;;
  *) echo "Usage: $0 [--sync]" >&2; exit 2 ;;
esac

# Use the unique FROM line for both validation and synchronization; ignore comments.
image_pattern='^[[:space:]]*FROM mcr\.microsoft\.com/playwright:v[0-9]+\.[0-9]+\.[0-9]+-noble([[:space:]]*)$'
image_lines=$(grep -cE "$image_pattern" "$DOCKERFILE" || true)
image_ver=$(sed -nE 's|^[[:space:]]*FROM mcr\.microsoft\.com/playwright:v([0-9]+\.[0-9]+\.[0-9]+)-noble[[:space:]]*$|\1|p' "$DOCKERFILE")

# Use the lockfile-resolved version — that is what `npm ci` installs into the
# harvester image, so it must match the baked-in Chromium. The package.json range
# (e.g. "^1.61.1") can resolve to a different patch.
if ! pkg_ver=$(jq -ers 'if length == 1 and (.[0].packages["node_modules/@playwright/test"].version | type) == "string" and (.[0].packages["node_modules/@playwright/test"].version | test("\\A[0-9]+\\.[0-9]+\\.[0-9]+\\z")) then .[0].packages["node_modules/@playwright/test"].version else error("invalid Playwright version document") end' "$LOCKFILE" 2>/dev/null); then
  echo "FAIL: could not parse @playwright/test version from $LOCKFILE"
  exit 1
fi

if [ "$image_lines" -ne 1 ] || [ -z "$image_ver" ]; then
  echo "FAIL: expected exactly one Playwright base image tag in $DOCKERFILE"
  exit 1
fi
if [[ ! "$pkg_ver" =~ ^[0-9]+\.[0-9]+\.[0-9]+$ ]]; then
  echo "FAIL: could not read a strict @playwright/test version from $LOCKFILE"
  exit 1
fi

if [ "$image_ver" != "$pkg_ver" ]; then
  if $sync; then
    tmp=$(mktemp "${DOCKERFILE}.tmp.XXXXXX")
    sed -E "s|^([[:space:]]*FROM mcr\\.microsoft\\.com/playwright:)v[0-9]+\\.[0-9]+\\.[0-9]+-noble([[:space:]]*)$|\\1v${pkg_ver}-noble\\2|" \
      "$DOCKERFILE" > "$tmp"
    chmod --reference="$DOCKERFILE" "$tmp"
    mv "$tmp" "$DOCKERFILE"
    echo "Synced Playwright version: v$image_ver -> v$pkg_ver."
    exit 0
  fi
  echo "FAIL: Playwright version mismatch — harvester Chromium will not launch."
  echo "  $DOCKERFILE base image: v$image_ver"
  echo "  $LOCKFILE @playwright/test: $pkg_ver"
  echo "Bump the '$DOCKERFILE' base tag (mcr.microsoft.com/playwright:v${pkg_ver}-noble) to match."
  exit 1
fi

echo "Playwright version check passed: $DOCKERFILE and $LOCKFILE both at v$image_ver."
