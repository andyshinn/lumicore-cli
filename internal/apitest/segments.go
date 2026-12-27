package apitest

import (
	"encoding/json"
	"net/http"
	"strings"
)

// Segment is what is selected on segment 0, the only one. A live script (Device.Live) can cover it.
type Segment struct {
	Effect string
	Params Values
	Error  string // of the script
}

func newSegment(effect Effect) Segment {
	return Segment{Effect: effect.Slug, Params: effect.defaults()}
}

// Select is what another client does by selecting an effect. Call it within Update.
func (d *Device) Select(slug string) {
	next, bad := d.selectEffect(slug)
	if bad != nil {
		panic("cannot select " + slug) // a mistake in a test
	}
	d.Segment, d.Live = next, nil
}

func segmentRoutes() []route {
	return []route{
		{method: http.MethodPut, path: "/segments/*/live", auth: true, limit: maxScript, handle: putLive},
		{method: http.MethodDelete, path: "/segments/*/live", auth: true, handle: deleteLive},
		{method: http.MethodGet, path: "/segments/*", handle: getSegment},
		{method: http.MethodPatch, path: "/segments/*", limit: 2048, handle: patchSegment},
	}
}

type segmentAnswer struct {
	Effect    *string `json:"effect"`
	Params    Values  `json:"params"`
	Error     *string `json:"error"`
	Live      *bool   `json:"live,omitempty"`
	Hash      string  `json:"hash,omitempty"`
	LiveError string  `json:"live_error,omitempty"`
}

func (d *Device) segment() segmentAnswer {
	effect, failed := d.Segment.Effect, d.Segment.Error
	answer := segmentAnswer{Effect: &effect, Params: d.Segment.Params}
	if live := d.Live; live != nil {
		running := live.Running
		answer.Live, answer.Hash = &running, ScriptHash(live.Script.Source)
		if running {
			answer.Effect, answer.Params, failed = nil, live.Params, live.Error
		} else {
			answer.LiveError = live.Error
		}
	}
	if failed != "" {
		answer.Error = &failed
	}
	return answer
}

func noSegment() response { return failure(http.StatusNotFound, "not_found", "no such segment") }

func getSegment(d *Device, r Request) response {
	if r.Path != "/segments/0" {
		return noSegment()
	}
	d.tendLive()
	return ok(d.segment())
}

func patchSegment(d *Device, r Request) response {
	if r.Path != "/segments/0" {
		return noSegment()
	}
	d.tendLive()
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
	next, live := d.Segment, d.Live
	if effect != nil {
		if next, bad = d.selectEffect(*effect); bad != nil {
			return *bad
		}
		live = nil
	}
	if live != nil && live.Running {
		values, bad := live.Script.apply(d, live.Params, params)
		if bad != nil {
			return *bad
		}
		live.Params = values
		return ok(d.segment())
	}
	if next.Params, bad = d.findEffect(next.Effect).apply(d, next.Params, params); bad != nil {
		return *bad
	}
	d.Segment, d.Live = next, live
	return ok(d.segment())
}

// selectEffect returns the segment with an effect. The one that is selected already keeps its values.
func (d *Device) selectEffect(slug string) (Segment, *response) {
	effect := d.findEffect(slug)
	if effect == nil {
		return Segment{}, refuse(keyFailure(http.StatusBadRequest, "unknown_effect", "there is no such effect", "effect"))
	}
	if effect.Damaged {
		return Segment{}, refuse(damagedScript())
	}
	if slug != d.Segment.Effect {
		return newSegment(*effect), nil
	}
	return Segment{Effect: slug, Params: d.Segment.Params}, nil
}

func afterPrefix(r Request, prefix string) string { return strings.TrimPrefix(r.Path, prefix) }
