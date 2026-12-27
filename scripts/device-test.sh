#!/bin/bash
# Run the built binary against a real device, and restore what it changes:
#   mise run build
#   ../lumicore/scripts/with-board.sh scripts/device-test.sh <address>
# With the token of the device in $LUMICORE_TOKEN it also tests what needs one. It never shows it, and
# uses a config file of its own.
#
# With the serial port of the same device in $LUMICORE_PORT it tests the usb commands, which restart the
# device. With the folder of a firmware release in $LUMICORE_TEST_RELEASE it installs that too, and keeps the settings.
set -uo pipefail
host=${1:?usage: scripts/device-test.sh <address>}
lumicore=${LUMICORE_BIN:-$(dirname "$0")/../lumicore}
token=${LUMICORE_TOKEN:-}
declare +x token  # not for the programs that this starts
port=${LUMICORE_PORT:-}
unset LUMICORE_TOKEN LUMICORE_PROFILE LUMICORE_JSON LUMICORE_PORT LUMICORE_WIFI_PASSWORD
tmp=$(mktemp -d) && [[ $tmp == /* && -d $tmp ]] || {
    echo "no temporary folder, and the config file of the user must not be used" >&2
    exit 1
}
export XDG_CONFIG_HOME=$tmp AppData=$tmp LUMICORE_HOST=$host
failed=0
state=  # to put back

# shellcheck disable=SC2329  # the trap calls it
restore() {
    if [[ -n $state ]]; then
        # Not with the CLI, which could be what is broken.
        curl -sf -m 15 --retry 3 -o /dev/null -X PATCH --data-binary "$state" "http://$host/api/v1/state" ||
            { echo "FAIL  the state was not put back: $state" >&2; status=1; }
    fi
    rm -rf "$tmp"
}
trap 'status=$?; trap "" INT TERM HUP; restore; exit $status' EXIT
trap 'exit 130' INT TERM HUP

fail() {
    printf 'FAIL  %s\n' "$1"
    head -c 600 "$tmp/out" "$tmp/err"
    failed=1
}

# check <exit code> <jq filter for stdout, or for stderr if the code is not 0> <arguments>
check() {
    local want=$1 filter=$2 from=$tmp/out got
    shift 2
    "$lumicore" "$@" --json >"$tmp/out" 2>"$tmp/err" </dev/null
    got=$?
    [[ $want == 0 ]] || from=$tmp/err
    # Not as an argument: others can see those with ps.
    if [[ -n $token ]] && grep -qF -f <(printf '%s\n' "$token") "$tmp/out" "$tmp/err"; then
        : >"$tmp/out"
        : >"$tmp/err"
        fail "the token is shown: $*"
    elif [[ $got == "$want" ]] && jq -se "length == 1 and (.[0] | $filter)" "$from" >/dev/null 2>&1; then
        printf 'ok    %s %s\n' "$want" "$*"
    else
        fail "exit code $got, want $want and $filter: $*"
    fi
}

# --- state (C0)

original=$(curl -sf -m 15 "http://$host/api/v1/state") || { echo "no answer from $host" >&2; exit 1; }
state=$original

check 0 '.id | test("^[0-9a-f]{12}$")' device info
id=$(jq -r .id "$tmp/out")
check 0 ". == $original" state get
check 0 ".device.id == \"$id\"" version

check 0 '.on == false' state set --power off
check 0 '.on == false' state get
check 0 '.on and .brightness == 26' state set --power on --brightness 10%
check 0 '.target_fps == 30 and .transitions == {switch_ms: 0, value_ms: 100, interrupt: "cut", dither: "always"}' \
    state set --fps 30 --switch-ms 0 --value-ms 100 --interrupt cut --dither always --transition-ms 0
check 5 '.error | .code == "out_of_range" and .key == "target_fps"' state set --power off --fps 0
check 5 '.error | .code == "invalid_value" and .key == "transitions.dither"' state set --power off --dither nope
check 0 '.on' state get  # the refused ones changed nothing
check 2 '.error.code == "usage"' state set

# --- profiles (C0)

check 0 ".id == \"$id\" and (.has_token | not)" profile add test --host "$host"
check 4 '.error.code == "unauthorized"' profile add wrong --host "$host" \
    --token-file <(printf '0123456789abcdef0123456789abcdef')
if [[ -n $token ]]; then
    check 0 ".id == \"$id\" and .has_token" profile add test --yes --host "$host" --token-file <(printf '%s' "$token")
else
    echo "skip  what needs the token: LUMICORE_TOKEN is not set"
fi
unset LUMICORE_HOST
check 2 '.error.code == "no_host"' state set --power off
check 0 '.default' profile use test
check 0 ".id == \"$id\"" device info
check 0 '.profiles | length == 1' profile list
check 2 '.error.code == "confirmation_needed"' profile delete test
check 0 '.deleted == "test"' profile delete test --yes

# --- USB (C4)

if [[ -n $port ]]; then
    check 0 "[.ports[].name] | index(\"$port\")" usb list
    check 3 '.error.code == "port_not_found"' usb token --port /dev/lumicore-no-such-port
    check 2 '.error.code == "usage"' usb wifi --port "$port"
    check 2 '.error.code == "usage"' usb flash --port "$port" --host "$host" --keep
    if [[ -n ${LUMICORE_TEST_RELEASE:-} ]]; then
        check 2 '.error.code == "confirmation_needed"' usb flash --port "$port" --dir "$LUMICORE_TEST_RELEASE" --erase
        check 0 ".id == \"$id\" and (.erased | not)" usb flash --port "$port" --dir "$LUMICORE_TEST_RELEASE" --keep
    fi

    # The only command that shows the token, so not with check.
    shown=$("$lumicore" usb token --port "$port" 2>"$tmp/err" </dev/null)
    : >"$tmp/out"
    if [[ $shown =~ ^[0-9a-f]{32}$ && ( -z $token || $shown == "$token" ) ]]; then
        echo 'ok    0 usb token'
    else
        fail 'usb token does not show the right token'
    fi
    token=$shown  # to look for it in what follows

    "$lumicore" usb log --port "$port" --reset --json >"$tmp/out" 2>"$tmp/err" </dev/null &
    log=$!
    sleep 5
    kill -TERM $log
    wait $log
    got=$?
    if grep -qF -f <(printf '%s\n' "$token") "$tmp/out"; then
        : >"$tmp/out"
        fail 'usb log shows the token'
    elif [[ $got == 130 ]] && jq -se 'any(.[]; .line | endswith("API token: [hidden]"))' "$tmp/out" >/dev/null; then
        echo 'ok    130 usb log'
    else
        fail "usb log: exit code $got"
    fi

    # Last, because it waits until the device is back in the network.
    check 0 ".id == \"$id\" and .profile == \"usb\"" usb setup --port "$port" --skip flash,wifi --name usb
    check 0 '.profiles[] | select(.name == "usb") | .has_token' profile list
else
    echo "skip  the usb commands: LUMICORE_PORT is not set"
fi

exit $failed
