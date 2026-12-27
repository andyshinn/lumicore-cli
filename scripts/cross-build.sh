#!/bin/bash
# Compile the static binary for each platform of a release (§9 of the design). Keeps nothing.
set -euo pipefail
cd "$(dirname "$0")/.."
out=$(mktemp -d)
trap 'rm -rf "$out"' EXIT
export CGO_ENABLED=0
for platform in darwin/arm64 darwin/amd64 linux/amd64 linux/arm64 linux/arm/7 windows/amd64; do
    IFS=/ read -r os arch arm <<<"$platform"
    GOOS=$os GOARCH=$arch GOARM=${arm:-} go build -o "$out/lumicore" ./cmd/lumicore
    echo "ok    $platform"
done
