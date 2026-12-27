#!/bin/bash
# Run the built binary against a real device, and restore what it changes:
#   mise run build
#   ../lumicore/scripts/with-board.sh scripts/device-test.sh <address> [image]
# With the token of the device in $LUMICORE_TOKEN it also tests what needs one. It never shows it, and
# uses a config file of its own.
# With an app image, of another build than the running one, it also updates the device: first with images that
# must not stay, then with this one. The device keeps it.
set -uo pipefail
host=${1:?usage: scripts/device-test.sh <address> [image]}
image=${2:-}
lumicore=${LUMICORE_BIN:-$(dirname "$0")/../lumicore}
token=${LUMICORE_TOKEN:-}
declare +x token  # not for the programs that this starts
unset LUMICORE_TOKEN LUMICORE_PROFILE LUMICORE_JSON
tmp=$(mktemp -d) && [[ $tmp == /* && -d $tmp ]] || {
    echo "no temporary folder, and the config file of the user must not be used" >&2
    exit 1
}
export XDG_CONFIG_HOME=$tmp AppData=$tmp LUMICORE_HOST=$host
failed=0
state=  # to put back
config=

# shellcheck disable=SC2329  # the trap calls it
restore() {
    if [[ -n $state ]]; then
        # Not with the CLI, which could be what is broken.
        curl -sf -m 15 --retry 3 -o /dev/null -X PATCH --data-binary "$state" "http://$host/api/v1/state" ||
            { echo "FAIL  the state was not put back: $state" >&2; status=1; }
    fi
    if [[ -n $config ]]; then
        curl -sf -m 15 --retry 3 -o /dev/null -X PUT -H @<(printf 'Authorization: Bearer %s\n' "$token") \
            --data-binary "$config" "http://$host/api/v1/config" ||
            { echo "FAIL  the config was not put back: $config" >&2; status=1; }
    fi
    # The device saves 3 s after the last change. The next user of the board may reset it at once.
    [[ -z $state ]] || sleep 5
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

# --- config, restart and update (C3)

export LUMICORE_HOST=$host
original_config=$(curl -sf -m 15 "http://$host/api/v1/config") || { echo "no config from $host" >&2; exit 1; }
leds=$(jq .led_count <<<"$original_config")
check 0 ". == $original_config" config get
check 0 ". == $leds" config get led_count
check 2 '.error.code == "usage"' config get leds
jq ".led_count = $((leds % 1000 + 1))" <<<"$original_config" >"$tmp/config.json"
check 0 ".changes == [{key: \"led_count\", old: $leds, new: $((leds % 1000 + 1))}]" config apply "$tmp/config.json" --dry-run
check 4 '.error.code == "no_token"' config set led_count=1
check 4 '.error.code == "no_token"' device restart
check 4 '.error.code == "no_token"' device update

with_token() {
    check "$@" --token-file <(printf '%s' "$token")
}
if [[ -n $token ]]; then
    config=$original_config
    with_token 5 '.error | .code == "invalid_value" and .key == "data_pin"' config set led_count=1 data_pin=6
    with_token 0 '.restart_required and .config.led_count == 1' config set led_count=1
    with_token 0 '(.restart_required | not) and .config.led_count == 2' config set led_count=2 --restart
    check 0 '.uptime_s < 60' device info
    jq . <<<"$original_config" >"$tmp/config.json"
    with_token 0 ".config == $original_config" config apply "$tmp/config.json" --restart
    config=
    with_token 0 ".restarted and .id == \"$id\"" device restart
    check 0 ". == $original_config" config get
    printf 'not firmware' >"$tmp/bad.bin"
    with_token 5 '.error.code == "not_firmware"' device update --file "$tmp/bad.bin"
fi
if [[ -n $token && -n $image ]]; then
    running() { "$lumicore" device info --json | jq .firmware; }
    before=$(running)
    # Damaged in the middle, so the device finds it only at the end of the upload.
    cp "$image" "$tmp/bad.bin"
    printf 'damaged' | dd of="$tmp/bad.bin" bs=1 seek=70000 conv=notrunc 2>/dev/null
    with_token 5 '.error.code == "invalid_image"' device update --file "$tmp/bad.bin"
    # One that is installed and crashes.
    (cd "$(dirname "$0")/.." && go run ./scripts/crash-image /dev/stdin "$tmp/bad.bin") <"$image" || fail "no image that crashes"
    with_token 7 '.error.code == "rolled_back"' device update --file "$tmp/bad.bin"
    check 0 ".firmware == $before" device info
    with_token 0 ".updated and .from.build == $(jq .build <<<"$before") and .to.build != .from.build" device update --file "$image"
    check 0 '.firmware.confirmed' device info
    with_token 0 '.updated | not' device update --file "$image"
else
    echo "skip  updates: they need the token and an app image"
fi

exit $failed
