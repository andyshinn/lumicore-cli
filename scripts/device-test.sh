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
# No proxy and no config of curl: either could get the token, or send requests to something else.
curl() { command curl -q --noproxy '*' "$@"; }
failed=0
state=  # to put back
slug=   # to delete. Only set once it is known that nobody has it
dev=    # effect dev in the background
config= # the original, until it is known to be back

# shellcheck disable=SC2329  # the trap calls it
restore() {
    if [[ -n $dev ]]; then
        kill -INT "$dev" 2>/dev/null  # it ends its own script. If it cannot, the device does after 30 s
        for _ in $(seq 75); do kill -0 "$dev" 2>/dev/null || break; sleep 0.2; done
        kill -KILL "$dev" 2>/dev/null
        wait "$dev" 2>/dev/null
    fi
    if [[ -n $state ]]; then
        # Not with the CLI, which could be what is broken.
        curl -sf -m 15 --retry 3 -o /dev/null -X PATCH --data-binary "$state" "http://$host/api/v1/state" ||
            { echo "FAIL  the state was not put back: $state" >&2; status=1; }
    fi
    if [[ -n $slug ]]; then
        with_token DELETE "effects/$slug"
    fi
    [[ -z $config ]] || restore_config || status=1
    # The device saves 3 s after the last change. The next user of the board may reset it at once.
    [[ -z $state ]] || sleep 5
    rm -rf "$tmp"
}

# shellcheck disable=SC2329
with_token() {
    curl -s -m 15 --retry 3 -o /dev/null -X "$1" "http://$host/api/v1/$2" \
        -K <(printf 'header = "Authorization: Bearer %s"\n' "$token")
}

# Puts the config back if it is one that this script wrote. Any other is from somebody else, and stays.
# shellcheck disable=SC2329
restore_config() {
    local now tag
    for _ in 1 2 3 4 5; do
        # Another device can have the address now. It must not get the token.
        if [[ $(curl -sf -m 15 "http://$host/api/v1/info" | jq -r .id) != "$id" ]] ||
            ! now=$(curl -sf -m 15 -D "$tmp/headers" "http://$host/api/v1/config"); then
            sleep 5  # it may be restarting
            continue
        fi
        jq -e --argjson old "$config" '. == $old' <<<"$now" >/dev/null && {
            echo "The config is back. If the number of LEDs is wrong, restart the device" >&2
            return 0
        }
        jq -e --argjson old "$config" --argjson ours "[$first, $second]" \
            '(.led_count | IN($ours[])) and (.led_count = $old.led_count) == $old' <<<"$now" >/dev/null || break
        tag=$(sed -n 's/^[Ee][Tt]ag: *\("[^"]*"\).*/\1/p' "$tmp/headers")
        [[ -n $tag ]] || break  # curl would leave out an empty If-Match, and replace any config
        curl -sf -m 15 -o /dev/null -X PUT "http://$host/api/v1/config" --data-binary "$config" \
            -K <(printf 'header = "Authorization: Bearer %s"\n' "$token") -H "If-Match: $tag" || sleep 5
    done
    echo "FAIL  the config was not put back: the device does not answer, or somebody else changed it. It was: $config" >&2
    return 1
}
trap 'status=$?; trap "" INT TERM HUP; restore; exit $status' EXIT
trap 'exit 130' INT TERM HUP

fail() {
    printf 'FAIL  %s\n' "$1"
    head -c 600 "$tmp/out" "$tmp/err"
    failed=1
    return 1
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

if ! original=$(curl -sf -m 15 "http://$host/api/v1/state") || ! jq -e 'has("brightness")' <<<"$original" >/dev/null; then
    echo "no answer from $host" >&2
    exit 1
fi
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

# --- discovery (C5)

check 0 ".devices | map(select(.id == \"$id\" and .api == \"/api/v1\")) | length == 1" device discover
name=$(jq -r ".devices[] | select(.id == \"$id\") | .host" "$tmp/out")
check 0 ".id == \"$id\"" device info --host "${name:-not-found.local}"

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

# --- effect files and effect dev (C2)

export LUMICORE_HOST=$host
effects() { curl -sf -m 15 "http://$host/api/v1/effects" | jq -cS '.effects | sort_by(.slug)'; }
selected() { curl -sf -m 15 "http://$host/api/v1/segments/0" | jq -cS .; }
no_script=cli-device-test-none
check 0 '.slug == "fire" and (.source | contains("effect"))' effect pull fire
check 0 '.file != null' effect pull fire --output "$tmp/fire.lua"
check 0 '.hash != null' effect pull fire --output "$tmp/fire.lua"
check 5 '.error.code == "not_found"' effect pull $no_script
check 4 '.error.code == "no_token"' effect push "$tmp/fire.lua"
check 2 '.error.code == "confirmation_needed"' effect delete $no_script --token-file <(printf 'x')

# same <got> <want> <what it shows>
same() {
    if [[ $1 == "$2" ]]; then
        printf 'ok    %s\n' "$3"
    else
        fail "not $3: got $1, want $2"
    fi
}

# event <jq filter>: wait for a line of effect dev, after those that were found before
line=0
event() {
    for _ in $(seq 50); do
        if tail -n +$((line + 1)) "$tmp/dev" | head -1 | jq -e "$1" >/dev/null 2>&1; then
            line=$((line + 1))
            printf 'ok    dev: %s\n' "$1"
            return
        fi
        sleep 0.2
    done
    cp "$tmp/dev" "$tmp/out"
    cp "$tmp/dev.err" "$tmp/err"
    fail "dev: $1"
}

stored=''
if [[ -n $token ]]; then
    if ! stored=$(effects) || ! before=$(selected); then
        echo "cannot read the effects" >&2
        exit 1
    fi
fi
if [[ -n $token ]] && jq -e 'has("live")' <<<"$before" >/dev/null; then
    echo "skip  effect dev, push and delete: somebody uses a live script"
elif [[ -n $token ]]; then
    name=cli-device-test-$RANDOM
    while jq -e --arg name "$name" 'any(.[]; .slug == $name)' <<<"$stored" >/dev/null; do
        name=cli-device-test-$RANDOM
    done
    script=$tmp/$name.lua
    good='effect { name = "Test", version = 1 }
function render(ctx, p) ctx:fade(1) end'

    printf '%s\n' "$good" >"$script"
    "$lumicore" effect dev "$script" --json --token-file <(printf '%s' "$token") >"$tmp/dev" 2>"$tmp/dev.err" </dev/null &
    dev=$!
    event '.event == "running" and .segment.live and .segment.effect == null'
    printf '%s\nend\n' "$good" >"$script"  # in place
    event '.event == "refused" and .error.line == 3 and (.error.message | contains("'"$name"'.lua:3: "))'
    printf '%s\n-- 2\n' "$good" >"$tmp/new" && mv "$tmp/new" "$script"  # replaced
    event '.event == "running"'
    printf 'effect { name = "Test", version = 1 }\nfunction render()\n  nothing()\nend\n' >"$script"
    event '.event == "running"'
    event '.event == "failed" and .error.line == 3'
    printf '%s\n-- 3\n' "$good" >"$script"
    event '.event == "running"'
    kill -INT $dev
    event '.event == "ended" and .segment.effect != null and .segment.live == null'
    wait $dev
    ended=$?
    dev=
    same $ended 0 "effect dev ends with exit code 0"
    same "$(selected)" "$before" "the segment is as before"
    same "$(effects)" "$stored" "nothing was stored"

    slug=$name
    check 0 ".slug == \"$slug\" and .name == \"Test\"" effect push "$script" --token-file <(printf '%s' "$token")
    check 0 ".slug == \"$slug\"" effect push "$script" --token-file <(printf '%s' "$token")
    check 0 '.source | endswith("-- 3\n")' effect pull "$slug"
    printf 'effect {\n= }\n' >"$script"
    check 5 '.error | .code == "script_error" and .line == 2' effect push "$script" --token-file <(printf '%s' "$token")
    check 5 '.error.code == "builtin"' effect push "$tmp/fire.lua" --slug flow --token-file <(printf '%s' "$token")
    check 0 ".deleted == \"$slug\"" effect delete "$slug" --yes --token-file <(printf '%s' "$token")
    same "$(effects)" "$stored" "the script is gone"
fi

# --- config, restart and update (C3)

original_config=$(curl -sf -m 15 "http://$host/api/v1/config") || { echo "no config from $host" >&2; exit 1; }
leds=$(jq .led_count <<<"$original_config")
[[ $leds =~ ^[0-9]+$ && $id =~ ^[0-9a-f]{12}$ ]] || { echo "no LED count or id from $host" >&2; exit 1; }
# Only the number of LEDs is ever changed: a wrong pin could damage something.
first=$((leds == 1 ? 3 : 1))
second=$((leds == 2 ? 3 : 2))
check 0 ". == $original_config" config get
check 0 ". == $leds" config get led_count
check 2 '.error.code == "usage"' config get leds
jq ".led_count = $first" <<<"$original_config" >"$tmp/config.json"
check 0 ".changes == [{key: \"led_count\", old: $leds, new: $first}]" config apply "$tmp/config.json" --dry-run
check 4 '.error.code == "no_token"' config set led_count=$first
check 4 '.error.code == "no_token"' device restart
check 4 '.error.code == "no_token"' device update

check_with_token() {
    check "$@" --token-file <(printf '%s' "$token")
}
if [[ -n $token ]]; then
    config=$original_config
    check_with_token 5 '.error | .code == "out_of_range" and .key == "led_count"' config set led_count=0
    check_with_token 0 ".restart_required and .config.led_count == $first" config set led_count=$first
    check_with_token 0 "(.restart_required | not) and .config.led_count == $second" config set led_count=$second --restart
    check 0 '.uptime_s < 60' device info
    printf '%s' "$original_config" >"$tmp/config.json"
    check_with_token 0 ".config == $original_config" config apply "$tmp/config.json" --restart
    if ! check 0 ". == $original_config" config get; then
        echo "the config is not back, so the rest is left out" >&2
        exit 1  # and restore tries again
    fi
    config=
    check_with_token 0 ".restarted and .id == \"$id\"" device restart
    printf 'not firmware' >"$tmp/bad.bin"
    check_with_token 5 '.error.code == "not_firmware"' device update --file "$tmp/bad.bin"
fi
if [[ -n $token && -n $image ]]; then
    before=$("$lumicore" device info --json | jq .firmware)
    # Damaged in the middle, so the device finds it only at the end of the upload.
    cp "$image" "$tmp/bad.bin"
    printf 'damaged' | dd of="$tmp/bad.bin" bs=1 seek=70000 conv=notrunc 2>/dev/null
    check_with_token 5 '.error.code == "invalid_image"' device update --file "$tmp/bad.bin"
    # One that is installed and crashes.
    if (cd "$(dirname "$0")/.." && go run ./scripts/crash-image /dev/stdin "$tmp/bad.bin") <"$image"; then
        check_with_token 7 '.error.code == "rolled_back"' device update --file "$tmp/bad.bin"
        check 0 ".firmware == $before" device info
    else
        fail "no image that crashes"
    fi
    check_with_token 0 ".updated and .from.build == $(jq .build <<<"$before") and .to.build != .from.build" device update --file "$image"
    check 0 '.firmware.confirmed' device info
    check_with_token 0 '.updated | not' device update --file "$image"
else
    echo "skip  updates: they need the token and an app image"
fi

exit $failed
