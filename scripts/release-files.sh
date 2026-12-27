#!/bin/bash
# Make the files of a release that are not in the repository: licenses and shell completions.
#   scripts/release-files.sh <folder>
set -euo pipefail
cd "$(dirname "$0")/.."
out=$1
mkdir -p "$out/completions"
go run ./scripts/licenses >"$out/THIRD_PARTY_LICENSES.txt"
completion() { go run ./cmd/lumicore completion "$1" --json=false >"$out/completions/$2"; }
completion bash lumicore.bash
completion zsh _lumicore # zsh finds it by this name
completion fish lumicore.fish
completion powershell lumicore.ps1
