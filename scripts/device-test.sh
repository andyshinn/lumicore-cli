#!/bin/bash
# Run the built binary against a real device, and restore what it changes:
#   mise run build
#   ../lumicore/scripts/with-board.sh scripts/device-test.sh <address>
# With the token of the device in $LUMICORE_TOKEN it also tests what needs one. It never shows it, and
# uses a config file of its own.
set -uo pipefail
host=${1:?usage: scripts/device-test.sh <address>}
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
state=    # to put back
segment=  # the same
timing=   # the same, for the effect "fire"
light=    # palette and start of the presets to delete. Only set once it is known that nobody has it

# shellcheck disable=SC2329  # the trap calls it
restore() {
    if [[ -n $light ]]; then
        for name in "palettes/$light" "presets/$light%2F" "presets/$light%2F%20%C3%A4"; do
            curl -s -m 15 --retry 3 -o /dev/null -X DELETE "http://$host/api/v1/$name"
        done
    fi
    if [[ -n $segment ]]; then
        if ! curl -sf -m 15 --retry 3 -o /dev/null -X PATCH --data-binary "$timing" "http://$host/api/v1/effects/fire" ||
            ! curl -sf -m 15 --retry 3 -o /dev/null -X PATCH --data-binary "$segment" "http://$host/api/v1/segments/0"; then
            echo "FAIL  the effect was not put back: $timing $segment" >&2
            status=1
        fi
    fi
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

# --- light (C1)

# names_of <palettes or presets>: what is stored, as a list. Fails if that is not known.
names_of() { curl -sf -m 15 "http://$host/api/v1/$1" | jq -ce ".$1 | map(.slug // .name)"; }

original=$(curl -sf -m 15 "http://$host/api/v1/segments/0")
timing=$(curl -sf -m 15 "http://$host/api/v1/effects/fire" | jq -ce '{transition_ms: .saved_transition_ms}')
segment=$(jq -ce 'select(.effect != null) | {effect, params}' <<<"$original")
if [[ -z $timing || -z $segment ]]; then
    segment=
    echo "segment 0 cannot be put back later: $original" >&2
    exit 1
fi
presets='[]'
has_presets=1
if [[ $(curl -s -m 15 -o /dev/null -w '%{http_code}' "http://$host/api/v1/presets") == 404 ]]; then
    has_presets=
elif ! presets=$(names_of presets); then
    echo "cannot read the presets" >&2
    exit 1
fi
if ! palettes=$(names_of palettes); then
    echo "cannot read the palettes" >&2
    exit 1
fi
name=cli-test-$RANDOM
while [[ $palettes$presets == *"$name"* ]]; do name=cli-test-$RANDOM; done
light=$name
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

exit $failed
