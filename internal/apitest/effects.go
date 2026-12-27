package apitest

import (
	"encoding/json"
	"fmt"
	"math"
	"net/http"
	"regexp"
	"slices"
	"strings"
)

// Effect is one that is on the device, or a live script.
type Effect struct {
	Slug    string
	Builtin bool
	Source  string // the script. The name is in it
	Damaged bool   // the file in flash
	// Attribution, TransitionMS and SavedTransitionMS can be missing.
	Attribution       string
	TransitionMS      *int
	SavedTransitionMS *int
	Params            Values // the properties of the schema
}

// Values is a JSON object that keeps its order.
type Values []Value

// Value is a field of Values.
type Value struct {
	Key  string
	JSON string
}

// MarshalJSON writes the object.
func (v Values) MarshalJSON() ([]byte, error) {
	fields := make([]string, len(v))
	for i, value := range v {
		key, _ := json.Marshal(value.Key)
		fields[i] = string(key) + ":" + value.JSON
	}
	return []byte("{" + strings.Join(fields, ",") + "}"), nil
}

func (v Values) find(key string) int {
	return slices.IndexFunc(v, func(value Value) bool { return value.Key == key })
}

const slugPattern = `^[a-z0-9][a-z0-9_-]{0,31}$`

var (
	slugs  = regexp.MustCompile(slugPattern)
	colors = regexp.MustCompile(`^#[0-9a-fA-F]{6}([0-9a-fA-F]{2})?$`)
)

// newEffects are two built-in ones as the firmware has them, and one of the user with each type of parameter.
func newEffects() []Effect {
	own := 400
	return []Effect{
		{
			Slug: "fire", Builtin: true, Source: "effect { name = \"Fire\", version = 1 }\n",
			Attribution: "Fire2012 — Mark Kriegsman (FastLED, MIT)",
			Params: Values{
				{"cooling", `{"title":"Cooling","type":"integer","minimum":0,"maximum":255,"default":55,"x-lumicore":{"type":"int","group":"Flame","ui":[20,100],"scale":"linear","decimals":0,"transition":"glide"}}`},
				{"sparking", `{"title":"Sparking","type":"integer","minimum":0,"maximum":255,"default":120,"x-lumicore":{"type":"int","group":"Flame","ui":[50,200],"scale":"linear","decimals":0,"transition":"glide"}}`},
				{"palette", `{"title":"Palette","type":"string","pattern":"^[a-z0-9][a-z0-9_-]{0,31}$","default":"heat","x-lumicore":{"type":"palette","group":"Look","transition":"glide"}}`},
				{"reverse", `{"title":"Reverse","type":"boolean","default":false,"x-lumicore":{"type":"bool","transition":"crossfade"}}`},
			},
		},
		{
			Slug: "comets", Builtin: true, Source: "effect { name = \"Comets\", version = 1 }\n",
			Attribution: "Lumicore (MIT)",
			Params: Values{
				{"count", `{"title":"Count","type":"integer","minimum":1,"maximum":12,"default":3,"x-lumicore":{"type":"int","group":"Shape","ui":[1,12],"scale":"linear","decimals":0,"transition":"crossfade"}}`},
				{"size", `{"title":"Size","type":"integer","minimum":1,"maximum":50,"default":2,"x-lumicore":{"type":"int","unit":"px","group":"Shape","ui":[1,10],"scale":"linear","decimals":0,"transition":"glide"}}`},
				{"bounce", `{"title":"Bounce","type":"boolean","default":false,"x-lumicore":{"type":"bool","group":"Motion","transition":"crossfade"}}`},
				{"reverse", `{"title":"Reverse","type":"boolean","default":false,"x-lumicore":{"type":"bool","group":"Motion","dep":{"key":"bounce","is":false},"transition":"crossfade"}}`},
				{"palette", `{"title":"Palette","type":"string","pattern":"^[a-z0-9][a-z0-9_-]{0,31}$","default":"neon","x-lumicore":{"type":"palette","group":"Look","transition":"glide"}}`},
			},
		},
		{
			Slug: "kinds", Source: "effect { name = \"All kinds\", version = 1 }\n", TransitionMS: &own,
			Params: Values{
				{"speed", `{"title":"Speed","type":"number","minimum":-2.5,"maximum":10,"default":0.5,"x-lumicore":{"type":"float","unit":"m/s","ui":[0,5],"scale":"linear","decimals":2,"sentinels":[{"value":0,"label":"Off"}],"aliases":["pace"],"transition":"glide"}}`},
				{"hold", `{"title":"Hold","type":"integer","minimum":0,"maximum":5000,"default":100,"x-lumicore":{"type":"duration","unit":"ms","ui":[0,5000],"scale":"linear","decimals":0,"transition":"glide"}}`},
				{"shape", `{"title":"Shape","type":"string","enum":["wave","2"],"default":"wave","x-lumicore":{"type":"enum","labels":["wave","Two rings"],"transition":"crossfade"}}`},
				{"color", `{"title":"Color","type":"string","pattern":"^#[0-9a-fA-F]{6}([0-9a-fA-F]{2})?$","default":"#ff8000","x-lumicore":{"type":"color","dep":{"key":"shape","is_not":"2"},"transition":"glide"}}`},
				{"center", `{"title":"Center","type":"array","minItems":2,"maxItems":2,"items":{"type":"number","minimum":-1,"maximum":1},"default":[0,0.5],"x-lumicore":{"type":"vec2","ui":[-1,1],"scale":"linear","decimals":2,"transition":"glide"}}`},
				{"ease", `{"title":"Ease","type":"array","minItems":4,"maxItems":4,"items":{"type":"integer","minimum":0,"maximum":255},"default":[0,0,255,255],"x-lumicore":{"type":"curve","transition":"crossfade"}}`},
				{"flash", `{"title":"Flash","const":true,"writeOnly":true,"x-lumicore":{"type":"trigger"}}`},
			},
		},
	}
}

func effectRoutes() []route {
	return []route{
		{method: http.MethodGet, path: "/effects", handle: listEffects},
		{method: http.MethodGet, path: "/effects/*/source", handle: getSource},
		{method: http.MethodGet, path: "/effects/*", handle: getEffect},
		{method: http.MethodPatch, path: "/effects/*", handle: patchEffect},
		{method: http.MethodPut, path: "/effects/*", auth: true, limit: maxScript, handle: putEffect},
		{method: http.MethodDelete, path: "/effects/*", auth: true, handle: deleteEffect},
	}
}

type effectEntry struct {
	Slug    string  `json:"slug"`
	Builtin bool    `json:"builtin"`
	Name    string  `json:"name"`
	Version *int    `json:"version"`
	Hash    *string `json:"hash"`
}

func (e *Effect) entry() effectEntry {
	if e.Damaged {
		return effectEntry{Slug: e.Slug, Name: e.Slug}
	}
	version, hash := 1, ScriptHash(e.Source)
	return effectEntry{Slug: e.Slug, Builtin: e.Builtin, Name: e.name(), Version: &version, Hash: &hash}
}

func (e *Effect) name() string {
	if found := nameField.FindStringSubmatch(e.Source); found != nil {
		return found[1]
	}
	return e.Slug
}

func listEffects(d *Device, _ Request) response {
	entries := []effectEntry{}
	for _, effect := range d.Effects {
		entries = append(entries, effect.entry())
	}
	return ok(map[string]any{"effects": entries})
}

func noFile() response { return failure(http.StatusNotFound, "not_found", "there is no such file") }

func damagedScript() response {
	return failure(http.StatusInternalServerError, "script_error", "the stored script is damaged, upload it again or delete it")
}

func (d *Device) findEffect(slug string) *Effect {
	for i := range d.Effects {
		if d.Effects[i].Slug == slug {
			return &d.Effects[i]
		}
	}
	return nil
}

func getEffect(d *Device, r Request) response {
	effect := d.findEffect(afterPrefix(r, "/effects/"))
	if effect == nil {
		return noFile()
	}
	if effect.Damaged {
		return damagedScript()
	}
	type schema struct {
		Schema     string `json:"$schema"`
		Type       string `json:"type"`
		Additional bool   `json:"additionalProperties"`
		Properties Values `json:"properties"`
	}
	return ok(struct {
		Slug              string `json:"slug"`
		Builtin           bool   `json:"builtin"`
		Hash              string `json:"hash"`
		Name              string `json:"name"`
		Version           int    `json:"version"`
		Attribution       string `json:"attribution,omitempty"`
		TransitionMS      *int   `json:"transition_ms,omitempty"`
		Schema            schema `json:"schema"`
		SavedTransitionMS *int   `json:"saved_transition_ms"`
	}{
		effect.Slug, effect.Builtin, ScriptHash(effect.Source), effect.name(), 1, effect.Attribution, effect.TransitionMS,
		schema{"https://json-schema.org/draft/2020-12/schema", "object", false, effect.Params}, effect.SavedTransitionMS,
	})
}

func patchEffect(d *Device, r Request) response {
	fields, bad := parseObject(r.Body)
	if bad != nil {
		return *bad
	}
	change, ms, bad := readTransition(fields)
	if bad != nil {
		return *bad
	}
	if !change {
		return getEffect(d, r)
	}
	slug := afterPrefix(r, "/effects/")
	effect := d.findEffect(slug)
	if effect == nil {
		return noFile()
	}
	effect.SavedTransitionMS = ms
	return ok(struct {
		Slug              string `json:"slug"`
		SavedTransitionMS *int   `json:"saved_transition_ms"`
	}{slug, ms})
}

// readTransition reads a body that can only have transition_ms, which can be null.
func readTransition(fields []field) (change bool, ms *int, bad *response) {
	for _, f := range fields {
		if f.name != "transition_ms" {
			return false, nil, f.unknown()
		}
		change, ms = true, nil
		if string(f.value) != "null" {
			ms = new(int)
			if bad := f.integer(0, maxTransitionMS, ms); bad != nil {
				return false, nil, bad
			}
		}
	}
	return change, ms, nil
}

// property is a parameter as the schema describes it.
type property struct {
	Default json.RawMessage `json:"default"`
	Enum    []string        `json:"enum"`
	Minimum float64         `json:"minimum"`
	Maximum float64         `json:"maximum"`
	Items   *property       `json:"items"`
	Extra   struct {
		Type    string   `json:"type"`
		Aliases []string `json:"aliases"`
	} `json:"x-lumicore"`
}

func (e *Effect) property(key string) (string, *property) {
	for _, param := range e.Params {
		var p property
		if err := json.Unmarshal([]byte(param.JSON), &p); err != nil {
			panic(err) // a mistake in a test
		}
		if param.Key == key || slices.Contains(p.Extra.Aliases, key) {
			return param.Key, &p
		}
	}
	return "", nil
}

func (e *Effect) defaults() Values {
	values := Values{}
	for _, param := range e.Params {
		if _, p := e.property(param.Key); p.Default != nil {
			values = append(values, Value{param.Key, string(p.Default)})
		}
	}
	return values
}

// apply changes values as a request does: strictly, and all of it or nothing.
func (e *Effect) apply(d *Device, values Values, params []field) (Values, *response) {
	next := slices.Clone(values)
	seen := map[string]bool{}
	for _, f := range params {
		key, p := e.property(f.name)
		if p == nil {
			return nil, refuse(keyFailure(http.StatusBadRequest, "unknown_key", "unknown parameter", f.key))
		}
		if seen[key] {
			return nil, refuse(keyFailure(http.StatusBadRequest, "duplicate_key", "sets "+key+" a second time", f.key))
		}
		seen[key] = true
		if code, message := p.check(d, f.value); code != "" {
			return nil, refuse(keyFailure(http.StatusBadRequest, code, message, f.key))
		}
		if i := next.find(key); i >= 0 {
			next[i].JSON = string(f.value)
		}
	}
	return next, nil
}

func (p *property) check(d *Device, value json.RawMessage) (code, message string) {
	const wrong = "invalid_type"
	var text string
	isText := value[0] == '"' && json.Unmarshal(value, &text) == nil
	var list []json.RawMessage
	_ = json.Unmarshal(value, &list)
	switch p.Extra.Type {
	case "int", "duration":
		n, ok := readNumber(value)
		if !ok || math.Trunc(n) != n {
			return wrong, "must be an integer"
		}
		return p.inRange(n)
	case "float":
		n, ok := readNumber(value)
		if !ok {
			return wrong, "must be a number"
		}
		return p.inRange(n)
	case "bool":
		if s := string(value); s != "true" && s != "false" {
			return wrong, "must be true or false"
		}
	case "enum":
		if !isText {
			return wrong, "must be a string"
		}
		if !slices.Contains(p.Enum, text) {
			return "unknown_option", "must be one of " + strings.Join(p.Enum, ", ")
		}
	case "color":
		if !isText || !colors.MatchString(text) {
			return wrong, `must be a color such as "#ff8000", or "#ff800020" with white`
		}
	case "palette":
		if !isText {
			return wrong, "must be the slug of a palette"
		}
		if d.findPalette(text) < 0 {
			return "unknown_palette", "there is no such palette"
		}
	case "trigger":
		if string(value) != "true" {
			return wrong, "must be true"
		}
	case "vec2":
		if len(list) != 2 {
			return wrong, "must be a list of 2 numbers"
		}
		for _, part := range list {
			n, ok := readNumber(part)
			if !ok {
				return wrong, "must be a list of 2 numbers"
			}
			if code, message := p.Items.inRange(n); code != "" {
				return code, message
			}
		}
	case "curve":
		valid := len(list) == 4
		for _, part := range list {
			n, ok := readNumber(part)
			valid = valid && ok && math.Trunc(n) == n && n >= 0 && n <= 255
		}
		if !valid {
			return wrong, "must be a list of 4 integers from 0 to 255"
		}
	}
	return "", ""
}

func readNumber(value json.RawMessage) (float64, bool) {
	var n *float64
	err := json.Unmarshal(value, &n)
	if err != nil || n == nil {
		return 0, false
	}
	return *n, true
}

func (p *property) inRange(n float64) (code, message string) {
	if n < p.Minimum || n > p.Maximum {
		return "out_of_range", fmt.Sprintf("must be from %.6g to %.6g", p.Minimum, p.Maximum)
	}
	return "", ""
}
