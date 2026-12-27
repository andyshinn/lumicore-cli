#!/bin/sh
# Install lumicore on macOS or Linux, for this user and without sudo:
#
#   curl -fsSL https://github.com/andyshinn/lumicore-cli/releases/latest/download/install.sh | sh
#   curl -fsSL https://github.com/andyshinn/lumicore-cli/releases/latest/download/install.sh | sh -s -- --help
#
# Everything is between { and }, so that a shell that gets only a part of this file runs nothing.
{
set -eu

usage() {
    cat <<'EOF'
Install lumicore from its releases on GitHub.

  --version <version>  Install this version instead of the latest one
  --dir <folder>       Install to this folder instead of ~/.local/bin
  --help               Show this
EOF
}

say() { printf '%s\n' "$*"; }
fail() {
    printf 'install.sh: %s\n' "$*" >&2
    exit 1
}
has() { command -v "$1" >/dev/null 2>&1; }

work='' new='' made=''
# shellcheck disable=SC2329 # called by the trap
clean_up() {
    [ -z "$work" ] || rm -rf "$work"
    [ -z "$new" ] || rm -f "$new"
    # Only the folders that were made here, the last one first, and only as long as they are empty.
    printf '%s' "$made" | while IFS= read -r folder; do rmdir "$folder" 2>/dev/null || :; done
}

# Like mkdir -p, but remembers in $made what it made.
make_folder() {
    [ ! -d "$1" ] || return 0
    make_folder "$(dirname "$1")"
    if mkdir "$1"; then
        made="$1
$made"
    else
        [ -d "$1" ] || fail "cannot make $1. Choose another folder with --dir"
    fi
}

# The name of the platform in the names of the files.
platform() {
    os=$(uname -s) arch=$(uname -m)
    case $os in
    Darwin)
        os=macos
        # A shell under Rosetta says x86_64.
        if [ "$(sysctl -n sysctl.proc_translated 2>/dev/null || :)" = 1 ]; then arch=arm64; fi
        ;;
    Linux) os=linux ;;
    *) fail "there is no version for $os here. For Windows, see https://github.com/andyshinn/lumicore-cli" ;;
    esac
    case $arch in
    x86_64 | amd64) arch=amd64 ;;
    arm64 | aarch64) arch=arm64 ;;
    armv7* | armv8l) arch=armv7 ;;
    *) fail "there is no version for the processor $arch" ;;
    esac
    [ "$os $arch" != "macos armv7" ] || fail "there is no version for macOS on $arch"
    say "${os}_$arch"
}

# download <url> <file>. Without --retry: with it, curl 8.14.1 of macOS reports success after a failure.
download() {
    if has curl; then
        curl -fsSL --proto "=${releases%%:*}" --connect-timeout 20 -o "$2" "$1" # also after a redirect
    elif has wget; then
        wget -q -O "$2" "$1"
    else
        fail "this needs curl or wget"
    fi && [ -s "$2" ] || fail "cannot download $1"
}

sha256() {
    if has sha256sum; then
        sha256sum "$1"
    elif has shasum; then
        shasum -a 256 "$1"
    elif has openssl; then
        openssl dgst -sha256 -r "$1"
    else
        fail "this needs sha256sum, shasum or openssl to check the download"
    fi | cut -d ' ' -f 1
}

main() {
    version='' dir=''
    while [ $# -gt 0 ]; do
        case $1 in
        --version | --dir)
            [ -n "${2:-}" ] || fail "$1 needs a value"
            if [ "$1" = --version ]; then version=${2#v}; else dir=$2; fi
            shift 2
            ;;
        --help | -h)
            usage
            return
            ;;
        *) fail "unknown option $1. See --help" ;;
        esac
    done
    if [ -z "$dir" ]; then
        [ -n "${HOME:-}" ] || fail "HOME is not set. Choose a folder with --dir"
        dir=$HOME/.local/bin
    fi
    case $dir in /*) ;; *) dir=$PWD/$dir ;; esac
    case $dir in *"
"*) fail "the folder has a line break in its name" ;; esac
    releases=https://github.com/andyshinn/lumicore-cli/releases # the tests replace this line

    platform=$(platform)
    trap clean_up EXIT
    trap 'exit 129' HUP
    trap 'exit 130' INT
    trap 'exit 143' TERM
    work=$(mktemp -d)

    # The names in the list have the version. The other files are then taken from exactly that version, also if
    # a new one comes out now.
    if [ -n "$version" ]; then from=$releases/download/v$version; else from=$releases/latest/download; fi
    download "$from/checksums.txt" "$work/checksums.txt"
    line=$(grep -E "^[0-9a-f]{64}  lumicore_[0-9A-Za-z.+~-]+_$platform\.tar\.gz\$" "$work/checksums.txt") ||
        fail "$from has no file for $platform"
    [ "$(printf '%s\n' "$line" | wc -l)" -eq 1 ] || fail "$from has several files for $platform"
    want=${line%% *} file=${line##* }
    found=${file#lumicore_}
    found=${found%"_$platform.tar.gz"}
    [ -z "$version" ] || [ "$version" = "$found" ] || fail "$from has version $found"

    say "Downloading lumicore $found for $platform"
    download "$releases/download/v$found/$file" "$work/$file"
    got=$(sha256 "$work/$file")
    [ "$got" = "$want" ] || fail "the SHA-256 of $file is wrong: $got instead of $want. Nothing was installed"
    tar -xzf "$work/$file" -C "$work" lumicore || fail "cannot unpack $file"
    chmod 755 "$work/lumicore"

    make_folder "$dir"
    [ ! -d "$dir/lumicore" ] || fail "$dir/lumicore is a folder"
    # Written next to the old one first, so that there is always a complete one.
    new=$(mktemp "$dir/.lumicore.XXXXXX") || fail "cannot write to $dir. Choose another folder with --dir"
    cat "$work/lumicore" >"$new" || fail "cannot write to $dir"
    chmod 755 "$new"
    "$new" --help >/dev/null 2>"$work/error" </dev/null ||
        fail "lumicore does not run on this computer: $(cat "$work/error")"
    mv -f "$new" "$dir/lumicore" || fail "cannot write $dir/lumicore"
    new='' made=''

    say "Installed $dir/lumicore"
    case :${PATH:-}: in
    *:"$dir":*)
        used=$(command -v lumicore || :)
        if [ -n "$used" ] && [ "$used" != "$dir/lumicore" ]; then
            say "Your shell uses another one that comes first in PATH: $used"
        fi
        ;;
    *) say "$dir is not in your PATH. Add this line to the start file of your shell:
  export PATH=\"$dir:\$PATH\"" ;;
    esac
}

main "$@"
}
