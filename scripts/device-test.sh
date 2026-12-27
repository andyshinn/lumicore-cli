#!/bin/bash
# Run the built binary against a real device, and restore what it changes:
#   mise run build
#   ../lumicore/scripts/with-board.sh scripts/device-test.sh <address> [image]
# With the token of the device in $LUMICORE_TOKEN it also tests what needs one. It never shows it, and
# uses a config file of its own.
# With an app image, of another build than the running one, it also updates the device: first with images that
# must not stay, then with this one. The device keeps it.
#
# With the serial port of the same device in $LUMICORE_PORT it tests the usb commands, which restart the
# device. With the folder of a firmware release in $LUMICORE_TEST_RELEASE it installs that too, and keeps the settings.
set -uo pipefail
host=${1:?usage: scripts/device-test.sh <address> [image]}
image=${2:-}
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
# request <path>: not with the CLI, which could be what is broken. No proxy and no config of curl.
request() { curl -q --noproxy '*' -sf -m 15 "http://$host/api/v1/$1" "${@:2}"; }
# put_back <arguments of scripts/put-back>: writes to the device with $id and to no other
(cd "$(dirname "$0")/.." && go build -o "$tmp/put-back" ./scripts/put-back) || { rm -rf "$tmp"; exit 1; }
put_back() { "$tmp/put-back" "$host" "$id" "$@" < <(printf '%s' "$token"); }
failed=0
state=    # to put back
segment=  # the same
timing=   # the same, for the effect "fire"
light=    # palette and start of the presets to delete. Only set once it is known that nobody has it
slug=     # effect to delete, the same
dev=      # effect dev in the background
config=   # the original, until it is known to be back

# shellcheck disable=SC2329  # the trap calls it
restore() {
    if [[ -n $dev ]]; then
        kill -INT "$dev" 2>/dev/null  # it ends its own script. If it cannot, the device does after 30 s
        for _ in $(seq 75); do kill -0 "$dev" 2>/dev/null || break; sleep 0.2; done
        kill -KILL "$dev" 2>/dev/null
        wait "$dev" 2>/dev/null
    fi
    ((status < 128)) || sleep 5  # a restart can be on its way, and would lose what is put back until then
    if [[ -n $state ]] && put_back GET info; then
        [[ -z $config ]] || put_back config "$config" "$first" "$second" || lost "config $config"
        [[ -z $slug ]] || put_back DELETE "effects/$slug" || lost "effect $slug"
        if [[ -n $light ]]; then
            for name in "palettes/$light" "presets/$light%2F" "presets/$light%2F%20%C3%A4"; do
                put_back DELETE "$name" || lost "$name"
            done
        fi
        [[ -z $timing ]] || put_back PATCH effects/fire "$timing" || lost "effects/fire $timing"
        [[ -z $segment ]] || put_back PATCH segments/0 "$segment" || lost "segments/0 $segment"
        put_back PATCH state "$state" || lost "state $state"
        # The device saves 3 s after the last change. The next user of the board may reset it at once.
        sleep 5
    elif [[ -n $state ]]; then
        lost "anything, because this is not device $id: state $state $segment $timing $config $slug $light"
    fi
    rm -rf "$tmp"
}

# shellcheck disable=SC2329  # restore calls it
lost() {
    echo "FAIL  not put back: $1" >&2
    status=1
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

# same <got> <want> <what it shows>
same() {
    if [[ $1 == "$2" ]]; then
        printf 'ok    %s\n' "$3"
    else
        : >"$tmp/out"
        : >"$tmp/err"
        fail "not $3: got $1, want $2"
    fi
}

# list <effects, palettes or presets>: what is stored, sorted. Fails if that is not known.
list() { request "$1" | jq -ceS ".$1 | sort_by(.slug // .name)"; }

# new_name <lists>: a name that is in none of them
new_name() {
    local name=cli-test-$RANDOM
    while [[ $1 == *"$name"* ]]; do name=cli-test-$RANDOM; done
    echo "$name"
}

# --- state (C0)

if ! original=$(request state) || ! jq -e 'has("brightness")' <<<"$original" >/dev/null; then
    echo "no answer from $host" >&2
    exit 1
fi
id=$(request info | jq -r .id)
[[ $id =~ ^[0-9a-f]{12}$ ]] || { echo "no id from $host" >&2; exit 1; }
state=$original

check 0 ".id == \"$id\"" device info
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

# --- light (C1)

original=$(request segments/0)
timing=$(request effects/fire | jq -ce '{transition_ms: .saved_transition_ms}')
segment=$(jq -ce 'select(.effect != null) | {effect, params}' <<<"$original")
if [[ -z $timing || -z $segment ]]; then
    segment='' timing=''
    echo "segment 0 cannot be put back later: $original" >&2
    exit 1
fi
presets='[]'
has_presets=1
if [[ $(request presets -o /dev/null -w '%{http_code}') == 404 ]]; then
    has_presets=
elif ! presets=$(list presets); then
    echo "cannot read the presets" >&2
    exit 1
fi
if ! palettes=$(list palettes); then
    echo "cannot read the palettes" >&2
    exit 1
fi
light=$(new_name "$palettes$presets")
check 0 ". == $original" segment get 0
check 5 '.error.code == "not_found"' segment get 1

check 0 '.effects | map(.slug) | contains(["fire", "comets"])' effect list
check 0 '.schema.properties.cooling.default == 55' effect show fire
check 5 '.error.code == "not_found"' effect show nope
check 0 '. == {slug: "fire", saved_transition_ms: 150}' effect timing fire 150
check 0 '.saved_transition_ms == 150' effect show fire
check 0 '.saved_transition_ms == null' effect timing fire default

check 0 '.effect == "comets" and .params.count == 5 and .params.bounce and .params.palette == "ocean"' \
    segment set 0 --effect comets -p count=5 -p bounce=true -p palette=ocean --transition-ms 0
check 0 '.params | .count == 2 and .bounce and .palette == "ocean"' segment set 0 -p count=2
check 2 '.error | .code == "unknown_key" and .key == "params.cooling"' segment set 0 -p cooling=30
check 2 '.error | .code == "invalid_type" and .key == "params.count"' segment set 0 -p count=many
check 5 '.error | .code == "out_of_range" and .key == "params.count"' segment set 0 -p count=1000
check 5 '.error.code == "unknown_effect"' segment set 0 --effect nope
check 0 '.params | .count == 2 and .bounce' segment get 0  # the refused ones changed nothing

if [[ -z $has_presets ]]; then
    echo "skip  presets: the firmware has none"
else
    check 0 '.transition_ms == 200 and .segments[0].effect == "comets"' preset save "$light/" --transition-ms 200 --yes
    check 0 '.effect == "fire"' segment set 0 --effect fire --transition-ms 0
    check 0 '.segments[0] | .effect == "comets" and .params.count == 2 and .params.bounce' preset apply "$light/" --transition-ms 0
    check 2 '.error.code == "confirmation_needed"' preset save "$light/"
    check 0 '.name == "'"$light"'/ \u00e4" and .transition_ms == 200' preset rename "$light/" "$light/ "$'a\xcc\x88'
    check 0 '.presets | map(.name) | index("'"$light"'/ \u00e4") != null and index("'"$light"'/") == null' preset list
    check 5 '.error.code == "not_found"' preset apply "$light/"
    check 0 '.deleted == "'"$light"'/ \u00e4"' preset delete "$light/ "$'a\xcc\x88' --yes
fi
check 0 '.params | .count == 3 and (.bounce | not) and .palette == "neon"' segment set 0 --reset

check 0 '.palettes | map(.slug) | contains(["heat"])' palette list
check 0 '.stops | length == 4' palette show heat
check 0 '.file' palette pull heat --output "$tmp/$light.json"
check 0 '.slug == "'"$light"'" and (.builtin | not) and .name == "Heat"' palette push "$tmp/$light.json"
check 0 '.params.palette == "'"$light"'"' segment set 0 -p palette="$light"
check 5 '.error.code == "builtin"' palette push "$tmp/$light.json" --slug heat
check 0 '.deleted == "'"$light"'"' palette delete "$light" --yes
check 0 '.params.palette == "neon"' segment get 0

check 0 '.relays | type == "array"' relay list
check 5 '.error.code == "not_found"' relay set 99 on
follows=$(jq '.relays | map(.mode) | index("light") // empty' < <("$lumicore" relay list --json))
if [[ -n $follows ]]; then
    check 5 '.error.code == "follows_light"' relay set "$follows" on
else
    echo "skip  a relay that follows the light: there is none"
fi

# --- discovery (C5)

check 0 ".devices | map(select(.id == \"$id\" and .api == \"/api/v1\")) | length == 1" device discover
name=$(jq -r ".devices[] | select(.id == \"$id\") | .host" "$tmp/out")
if [[ -n $name ]]; then
    check 0 ".id == \"$id\"" device info --host "$name"
else
    echo "skip  the .local name: device discover did not find it"
fi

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

# With the id in a profile, no other device gets the token from here on.
if [[ -n $token ]]; then
    check 0 ".id == \"$id\" and .has_token" profile add board --host "$host" --token-file <(printf '%s' "$token") || exit 1
fi

# --- effect files and effect dev (C2)

export LUMICORE_HOST=$host
no_script=cli-test-none
check 0 '.slug == "fire" and (.source | contains("effect"))' effect pull fire
check 0 '.file != null' effect pull fire --output "$tmp/fire.lua"
check 0 '.hash != null' effect pull fire --output "$tmp/fire.lua"
check 5 '.error.code == "not_found"' effect pull $no_script
check 4 '.error.code == "no_token"' effect push "$tmp/fire.lua"
check 2 '.error.code == "confirmation_needed"' effect delete $no_script --token-file <(printf 'x')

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

if ! stored=$(list effects) || ! before=$(request segments/0); then
    echo "cannot read the effects" >&2
    exit 1
fi
if [[ -n $token ]] && jq -e 'has("live")' <<<"$before" >/dev/null; then
    echo "skip  effect dev, push and delete: somebody uses a live script"
elif [[ -n $token ]]; then
    name=$(new_name "$stored")
    script=$tmp/$name.lua
    good='effect { name = "Test", version = 1 }
function render(ctx, p) ctx:fade(1) end'

    printf '%s\n' "$good" >"$script"
    "$lumicore" effect dev "$script" --json --profile board >"$tmp/dev" 2>"$tmp/dev.err" </dev/null &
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
    same "$(request segments/0)" "$before" "the segment is as before"
    same "$(list effects)" "$stored" "nothing was stored"

    slug=$name
    check 0 ".slug == \"$slug\" and .name == \"Test\"" effect push "$script" --profile board
    check 0 ".slug == \"$slug\"" effect push "$script" --profile board
    check 0 '.source | endswith("-- 3\n")' effect pull "$slug"
    printf 'effect {\n= }\n' >"$script"
    check 5 '.error | .code == "script_error" and .line == 2' effect push "$script" --profile board
    check 5 '.error.code == "builtin"' effect push "$tmp/fire.lua" --slug flow --profile board
    check 0 ".deleted == \"$slug\"" effect delete "$slug" --yes --profile board && slug=
    same "$(list effects)" "$stored" "the script is gone"
fi

# --- config, restart and update (C3)

original_config=$(request config) || { echo "no config from $host" >&2; exit 1; }
leds=$(jq .led_count <<<"$original_config")
[[ $leds =~ ^[0-9]+$ ]] || { echo "no LED count from $host" >&2; exit 1; }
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
    check "$@" --profile board
}
if [[ -n $token ]]; then
    config=$original_config
    check_with_token 5 '.error | .code == "out_of_range" and .key == "led_count"' config set led_count=0
    # Only a refused one: a file would also overwrite what somebody else has just changed.
    jq ".led_count = 0" <<<"$original_config" >"$tmp/config.json"
    check_with_token 5 '.error | .code == "out_of_range" and .key == "led_count"' config apply "$tmp/config.json"
    check_with_token 0 ".restart_required and .config.led_count == $first" config set led_count=$first
    check_with_token 0 "(.restart_required | not) and .config.led_count == $second" config set led_count=$second --restart
    check 0 '.uptime_s < 60' device info
    put_back config "$config" "$first" "$second" || exit 1  # restore says what is lost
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

# --- USB (C4)

# It ends early if something is not as it should be: the port could have another board than $host, and that must not
# be changed, nor its token sent to $host.
usb() {
    local shown log got
    check 0 "[.ports[].name] | index(\"$port\")" usb list
    check 3 '.error.code == "port_not_found"' usb token --port /dev/lumicore-no-such-port
    check 2 '.error.code == "usage"' usb wifi --port "$port"
    check 2 '.error.code == "usage"' usb flash --port "$port" --host "$host" --keep
    # The id comes from the chip on the port, and $id from $host. This only restarts the board.
    check 0 ".id == \"$id\" and .profile == \"usb\"" usb setup --port "$port" --skip flash,wifi --name usb || return
    check 0 '.profiles[] | select(.name == "usb") | .has_token' profile list

    # The only command that shows the token, so not with check.
    shown=$("$lumicore" usb token --port "$port" 2>"$tmp/err" </dev/null)
    : >"$tmp/out"
    if [[ $shown =~ ^[0-9a-f]{32}$ && ( -z $token || $shown == "$token" ) ]]; then
        echo 'ok    0 usb token'
    else
        fail 'usb token does not show the right token'
        return
    fi
    token=$shown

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

    if [[ -n ${LUMICORE_TEST_RELEASE:-} ]]; then
        check 2 '.error.code == "confirmation_needed"' usb flash --port "$port" --dir "$LUMICORE_TEST_RELEASE" --erase
        check 0 ".id == \"$id\" and (.erased | not)" usb flash --port "$port" --dir "$LUMICORE_TEST_RELEASE" --keep || return
    fi

    # The LEDs: only their number, as above. It waits until the device is back in the network.
    check 2 '.error.code == "usage"' usb setup --port "$port" --skip flash,wifi,profile --color-order rgg
    config=$original_config
    check 0 ".id == \"$id\" and .leds.led_count == $first" usb setup --port "$port" --skip flash,wifi,profile --led-count "$first"
    check 0 '.uptime_s < 60' device info
    put_back config "$config" "$first" || exit 1  # restore says what is lost
    config=
    check 0 '.restarted' device restart --profile usb
    check 0 ". == $original_config" config get
}
if [[ -n $port ]]; then
    usb
else
    echo "skip  the usb commands: LUMICORE_PORT is not set"
fi

exit $failed
