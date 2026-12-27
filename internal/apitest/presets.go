package apitest

import (
	"encoding/json"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"unicode/utf8"
)

// Preset is one that is on the device.
type Preset struct {
	Name         string `json:"name"`
	TransitionMS *int   `json:"transition_ms"`
	// Segments is nil if the stored preset is damaged.
	Segments json.RawMessage `json:"segments"`
}

func presetRoutes() []route {
	return []route{
		{method: http.MethodGet, path: "/presets", handle: listPresets},
		{method: http.MethodPut, path: "/presets/*", limit: 4096, handle: putPreset},
		{method: http.MethodDelete, path: "/presets/*", handle: deletePreset},
		{method: http.MethodPost, path: "/presets/*", handle: applyPreset},
	}
}

func listPresets(d *Device, _ Request) response {
	return ok(map[string]any{"presets": append([]Preset{}, d.Presets...)})
}

// presetName decodes a name. It is empty if there cannot be such a preset.
func presetName(encoded string) string {
	name, err := url.PathUnescape(encoded)
	if err != nil || strings.Contains(encoded, "/") || len(name) > 32 || name == "." || name == ".." ||
		!utf8.ValidString(name) || strings.ContainsFunc(name, func(r rune) bool { return r < ' ' || r == 0x7f }) {
		return ""
	}
	return name
}

func (d *Device) findPreset(name string) int {
	return slices.IndexFunc(d.Presets, func(p Preset) bool { return p.Name == name })
}

func putPreset(d *Device, r Request) response {
	preset := Preset{Name: presetName(afterPrefix(r, "/presets/"))}
	if len(r.Body) > 0 {
		fields, bad := parseObject(r.Body)
		if bad != nil {
			return *bad
		}
		if bad := preset.read(fields); bad != nil {
			return *bad
		}
	}
	if preset.Name == "" {
		return failure(http.StatusBadRequest, "invalid_name",
			"must have 1 to 32 bytes of UTF-8 without control characters, and not be . or .. (send / as %2F)")
	}
	at := d.findPreset(preset.Name)
	if at < 0 && len(d.Presets) >= maxStored {
		return failure(http.StatusInsufficientStorage, "storage_full", "there are 32 presets already, delete one")
	}
	if preset.Segments == nil {
		segment := d.Segment
		if segment.Script != nil { // what is selected behind it. Its values are not kept here
			segment.Params = d.findEffect(segment.Effect).defaults()
		}
		preset.Segments, _ = json.Marshal([]any{map[string]any{"effect": segment.Effect, "params": segment.Params}})
	}
	if at >= 0 {
		d.Presets[at] = preset
		return ok(preset)
	}
	d.Presets = append(d.Presets, preset)
	return response{status: http.StatusCreated, body: preset}
}

// read is read_preset() in preset_request.cpp.
func (p *Preset) read(fields []field) *response {
	for _, f := range fields {
		switch f.name {
		case "transition_ms":
			_, ms, bad := readTransition([]field{f})
			if bad != nil {
				return bad
			}
			p.TransitionMS = ms
		case "segments":
			var list []json.RawMessage
			if json.Unmarshal(f.value, &list) != nil || len(list) != 1 {
				return refuse(keyFailure(http.StatusBadRequest, "invalid_type", "must be a list with one segment", "segments"))
			}
			if bad := checkPresetSegment(list[0]); bad != nil {
				return bad
			}
			p.Segments = f.value
		default:
			return f.unknown()
		}
	}
	return nil
}

func checkPresetSegment(segment json.RawMessage) *response {
	wrong := func(message, key string) *response {
		return refuse(keyFailure(http.StatusBadRequest, "invalid_type", message, "segments[0]"+key))
	}
	if segment[0] != '{' {
		return wrong("must be an object", "")
	}
	var effect string
	hasParams := false
	for _, f := range fieldsOf(segment, "segments[0].") {
		switch f.name {
		case "effect":
			_ = json.Unmarshal(f.value, &effect)
		case "params":
			hasParams = f.value[0] == '{'
		default:
			return f.unknown()
		}
	}
	if !slugs.MatchString(effect) {
		return wrong("must be the slug of an effect", ".effect")
	}
	if !hasParams {
		return wrong("must be an object", ".params")
	}
	return nil
}

func deletePreset(d *Device, r Request) response {
	at := d.findPreset(presetName(afterPrefix(r, "/presets/")))
	if at < 0 {
		return noFile()
	}
	d.Presets = slices.Delete(d.Presets, at, at+1)
	return noContent()
}

func applyPreset(d *Device, r Request) response {
	name, applying := strings.CutSuffix(afterPrefix(r, "/presets/"), "/apply")
	if !applying {
		return failure(http.StatusMethodNotAllowed, "method_not_allowed", "method not supported here")
	}
	if len(r.Body) > 0 {
		fields, bad := parseObject(r.Body)
		if bad != nil {
			return *bad
		}
		if _, _, bad := readTransition(fields); bad != nil {
			return *bad
		}
	}
	at := d.findPreset(presetName(name))
	if at < 0 {
		return noFile()
	}
	if d.Presets[at].Segments == nil {
		return failure(http.StatusInternalServerError, "preset_damaged", "the preset is damaged, save it again or delete it")
	}
	var segments []struct {
		Effect string          `json:"effect"`
		Params json.RawMessage `json:"params"`
	}
	if err := json.Unmarshal(d.Presets[at].Segments, &segments); err != nil {
		panic(err) // a mistake in a test
	}
	next, bad := d.selectEffect(&segments[0].Effect)
	if d.findEffect(segments[0].Effect) == nil {
		return keyFailure(http.StatusConflict, "unknown_effect", "there is no such effect", "segments[0].effect")
	}
	if bad != nil {
		return *bad
	}
	// It replaces all values. What cannot be used is the default.
	effect := d.findEffect(next.Effect)
	next.Params = effect.defaults()
	for _, f := range fieldsOf(segments[0].Params, "") {
		if values, bad := effect.apply(d, next.Params, []field{f}); bad == nil {
			next.Params = values
		}
	}
	d.Segment = next
	return ok(map[string]any{"segments": []any{next.answer()}})
}
