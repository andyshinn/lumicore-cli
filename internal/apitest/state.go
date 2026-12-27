package apitest

import "net/http"

const maxTransitionMS = 60000

// State is what GET /state answers.
type State struct {
	On          bool        `json:"on"`
	Brightness  int         `json:"brightness"`
	TargetFPS   int         `json:"target_fps"`
	Transitions Transitions `json:"transitions"`
}

// Transitions are the settings within State.
type Transitions struct {
	SwitchMS  int    `json:"switch_ms"`
	ValueMS   int    `json:"value_ms"`
	Interrupt string `json:"interrupt"`
	Dither    string `json:"dither"`
}

func newState() State {
	return State{
		On: true, Brightness: 10, TargetFPS: 60,
		Transitions: Transitions{SwitchMS: 1000, ValueMS: 250, Interrupt: "blend", Dither: "off"},
	}
}

func stateRoutes() []route {
	return []route{
		{method: http.MethodGet, path: "/state", handle: func(d *Device, _ Request) response { return ok(d.State) }},
		{method: http.MethodPatch, path: "/state", handle: patchState},
	}
}

func patchState(d *Device, r Request) response {
	fields, bad := parseObject(r.Body)
	if bad != nil {
		return *bad
	}
	next := d.State // all or nothing
	for _, f := range fields {
		var unused int
		switch f.name {
		case "on":
			bad = f.boolean(&next.On)
		case "brightness":
			bad = f.integer(0, 255, &next.Brightness)
		case "target_fps":
			bad = f.integer(1, 240, &next.TargetFPS)
		case "transitions":
			bad = patchTransitions(f, &next.Transitions)
		case "transition_ms":
			bad = f.integer(0, maxTransitionMS, &unused)
		default:
			bad = f.unknown()
		}
		if bad != nil {
			return *bad
		}
	}
	d.State = next
	return ok(d.State)
}

func patchTransitions(parent field, next *Transitions) *response {
	fields, bad := parent.object()
	for _, f := range fields {
		switch f.name {
		case "switch_ms":
			bad = f.integer(0, maxTransitionMS, &next.SwitchMS)
		case "value_ms":
			bad = f.integer(0, maxTransitionMS, &next.ValueMS)
		case "interrupt":
			bad = f.oneOf([]string{"blend", "finish", "cut"}, &next.Interrupt)
		case "dither":
			bad = f.oneOf([]string{"fades", "always", "off", "fixed"}, &next.Dither)
		default:
			bad = f.unknown()
		}
		if bad != nil {
			return bad
		}
	}
	return bad
}
