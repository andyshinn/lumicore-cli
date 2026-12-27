#!/bin/bash
# Install what "mise run snapshot" made, in containers: .deb, .rpm, container image and install script.
#   scripts/test-packages.sh          CONTAINER=podman scripts/test-packages.sh
# shellcheck disable=SC2016,SC2329 # scripts for the containers, and functions that are called by name
set -euo pipefail
cd "$(dirname "$0")/.."
tool=${CONTAINER:-docker}
version=$(sed -n 's/.*"version":"\([^"]*\)".*/\1/p' dist/metadata.json)
case $("$tool" version --format '{{.Server.Arch}}' 2>/dev/null || uname -m) in
amd64 | x86_64) arch=amd64 ;;
arm64 | aarch64) arch=arm64 ;;
*) echo "no packages for this computer" >&2 && exit 1 ;;
esac

run=lumicore-test-$$
logs=$(mktemp -d)
clean_up() {
    "$tool" rm -f "$run-web" >/dev/null 2>&1 || true
    "$tool" network rm "$run" >/dev/null 2>&1 || true
    rm -rf "$logs"
}
trap clean_up EXIT

# For each package: it runs, has its licenses, completes in bash and fish, and leaves nothing.
read -r -d '' checks <<'EOF' || true
set -eu
test "$(lumicore version | head -n 1 | cut -d ' ' -f 2)" = "$1"
lumicore version | grep -E '^commit [0-9a-f]{40}, 20'
grep -q alecthomas/kong "$2"/THIRD_PARTY_LICENSES.txt
bash -euc '
    source /usr/share/bash-completion/completions/lumicore
    COMP_LINE="lumicore state set --power=o" COMP_POINT=28 COMP_WORDS=(lumicore state set --power = o) COMP_CWORD=5
    _lumicore
    test "${COMPREPLY[*]}" = "on  off "'
test "$(fish -c "complete -C \"lumicore state set --power=o\"" | tr "\n" " ")" = "--power=off --power=on "
test -s "$3/_lumicore"
EOF

deb() {
    "$tool" run --platform "linux/$arch" --rm -v "$PWD/dist:/dist:ro" debian:13-slim sh -euc '
        # The slim image leaves out /usr/share/doc.
        rm -f /etc/dpkg/dpkg.cfg.d/docker
        export DEBIAN_FRONTEND=noninteractive
        apt-get update -qq && apt-get install -qq -y fish >/dev/null
        apt-get install -y "/dist/lumicore_$1_linux_$2.deb"
        sh -c "$3" checks "$1" /usr/share/doc/lumicore /usr/share/zsh/vendor-completions
        apt-get purge -qq -y lumicore
        ! command -v lumicore' deb "$version" "$arch" "$checks"
}
rpm() {
    "$tool" run --platform "linux/$arch" --rm -v "$PWD/dist:/dist:ro" fedora:43 sh -euc '
        dnf install -q -y fish >/dev/null
        dnf install -q -y "/dist/lumicore_$1_linux_$2.rpm"
        sh -c "$3" checks "$1" /usr/share/licenses/lumicore /usr/share/zsh/site-functions
        dnf remove -q -y lumicore
        ! command -v lumicore' rpm "$version" "$arch" "$checks"
}
image() {
    "$tool" run --platform "linux/$arch" --rm "ghcr.io/andyshinn/lumicore-cli:$version-$arch" version | grep -F "lumicore $version ("
}
# The install script as GitHub would give it, with curl and with only what BusyBox has.
script() {
    "$tool" network create "$run" >/dev/null
    "$tool" run --platform "linux/$arch" -d --name "$run-web" --network "$run" -v "$PWD/dist:/dist:ro" -v "$PWD/install.sh:/install.sh:ro" busybox sh -euc '
        mkdir -p /srv/latest/download "/srv/download/v$1"
        ln -s /dist/checksums.txt /srv/latest/download/
        sed "s#releases=https://[^ ]*#releases=http://$2#" /install.sh >/srv/latest/download/install.sh
        ln -s /dist/*.tar.gz /srv/download/"v$1"/
        exec httpd -f -h /srv' web "$version" "$run-web" >/dev/null
    local install='
        for _ in $(seq 20); do # until the server and its name are there
            $2 http://$1/latest/download/checksums.txt >/dev/null 2>&1 && break
            sleep 1
        done
        $2 http://$1/latest/download/install.sh | sh
        test "$(~/.local/bin/lumicore version | head -n 1 | cut -d " " -f 2)" = "$3"
        test "$(find ~/.local -type f)" = ~/.local/bin/lumicore'
    "$tool" run --platform "linux/$arch" --rm --network "$run" alpine sh -euc "$install" sh "$run-web" "wget -qO-" "$version"
    "$tool" run --platform "linux/$arch" --rm --network "$run" fedora:43 sh -euc "$install" sh "$run-web" "curl -fsSL" "$version"
}

failed=0
pids=()
tests=(deb rpm image script)
for name in "${tests[@]}"; do
    (set -x && "$name") >"$logs/$name" 2>&1 &
    pids+=($!)
done
for i in "${!tests[@]}"; do
    if wait "${pids[i]}"; then
        echo "ok    ${tests[i]}"
    else
        failed=1
        echo "FAIL  ${tests[i]}"
        cat "$logs/${tests[i]}"
    fi
done
exit $failed
