package apitest

import (
	"encoding/json"
	"net/http"
	"strings"
)

// Segment is the state of segment 0, the only one.
type Segment struct {
	Effect string
	Params Values
	Error  string // of the script
	// Script is a live script that runs. Params are then its values.
	Script *Effect
	// Selected are the values of Effect meanwhile. They return after the script.
	Selected Values
}

func newSegment(effects []Effect) Segment {
	return Segment{Effect: effects[0].Slug, Params: effects[0].defaults()}
}

// RunScript lets a live script run, as PUT /segments/0/live does. Call it within Update.
func (d *Device) RunScript(script Effect) {
	if d.Segment.Script == nil {
		d.Segment.Selected = d.Segment.Params
	}
	d.Segment.Script, d.Segment.Params = &script, script.defaults()
}

func segmentRoutes() []route {
	return []route{
		{method: http.MethodGet, path: "/segments/*", handle: getSegment},
		{method: http.MethodPatch, path: "/segments/*", limit: 2048, handle: patchSegment},
	}
}

func (s Segment) answer() any {
	answer := struct {
		Effect *string `json:"effect"`
		Params Values  `json:"params"`
		Error  *string `json:"error"`
		Live   *bool   `json:"live,omitempty"`
		Hash   string  `json:"hash,omitempty"`
	}{Params: s.Params}
	if s.Error != "" {
		answer.Error = &s.Error
	}
	if s.Script != nil {
		live := true
		answer.Live, answer.Hash = &live, s.Script.Hash
	} else {
		answer.Effect = &s.Effect
	}
	return answer
}

func getSegment(d *Device, r Request) response {
	if r.Path != "/segments/0" {
		return failure(http.StatusNotFound, "not_found", "no such segment")
	}
	return ok(d.Segment.answer())
}

func patchSegment(d *Device, r Request) response {
	if r.Path != "/segments/0" {
		return getSegment(d, r)
	}
	fields, bad := parseObject(r.Body)
	if bad != nil {
		return *bad
	}
	var effect *string
	var params []field
	for _, f := range fields {
		var unused int
		switch f.name {
		case "effect":
			effect = new(string)
			if f.value[0] != '"' || json.Unmarshal(f.value, effect) != nil {
				return keyFailure(http.StatusBadRequest, "invalid_type", "must be a string", f.key)
			}
		case "params":
			params, bad = f.object()
		case "transition_ms":
			bad = f.integer(0, maxTransitionMS, &unused)
		default:
			bad = f.unknown()
		}
		if bad != nil {
			return *bad
		}
	}
	next, bad := d.selectEffect(effect)
	if bad != nil {
		return *bad
	}
	using := next.Script
	if using == nil {
		using = d.findEffect(next.Effect)
	}
	if next.Params, bad = using.apply(d, next.Params, params); bad != nil {
		return *bad
	}
	d.Segment = next
	return ok(d.Segment.answer())
}

// selectEffect returns the segment with an effect, or as it is for nil. The effect that is selected
// already keeps its values.
func (d *Device) selectEffect(slug *string) (Segment, *response) {
	next := d.Segment
	if slug == nil {
		return next, nil
	}
	effect := d.findEffect(*slug)
	if effect == nil {
		return next, refuse(keyFailure(http.StatusBadRequest, "unknown_effect", "there is no such effect", "effect"))
	}
	if effect.Hash == "" {
		return next, refuse(damagedScript())
	}
	switch {
	case *slug != next.Effect:
		next.Params = effect.defaults()
	case next.Script != nil:
		next.Params = next.Selected
	}
	next.Effect, next.Script, next.Selected, next.Error = *slug, nil, nil, ""
	return next, nil
}

func afterPrefix(r Request, prefix string) string { return strings.TrimPrefix(r.Path, prefix) }
