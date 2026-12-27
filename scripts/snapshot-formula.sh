#!/bin/bash
# Write the Homebrew formula of the snapshot in dist to dist/lumicore.rb. Its addresses do not exist.
set -euo pipefail
cd "$(dirname "$0")/.."
version=$(sed -n 's/.*"version":"\([^"]*\)".*/\1/p' dist/metadata.json)
go run ./scripts/formula "$version" dist/checksums.txt >dist/lumicore.rb
