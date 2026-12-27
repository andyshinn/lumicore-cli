package apitest

import (
	"net/http"
	"strconv"
)

// Relay is one that the device has.
type Relay struct {
	Name   string `json:"name"`
	Mode   string `json:"mode"`
	On     bool   `json:"on"`
	Target bool   `json:"target"`
	// Slow: it switches later, after a delay.
	Slow bool `json:"-"`
}

func newRelays() []Relay {
	return []Relay{
		{Name: "Strip power", Mode: "light", On: true, Target: true},
		{Name: "Fan", Mode: "manual"},
	}
}

func relayRoutes() []route {
	return []route{
		{method: http.MethodGet, path: "/relays", handle: func(d *Device, _ Request) response {
			return ok(map[string]any{"relays": append([]Relay{}, d.Relays...)})
		}},
		{method: http.MethodGet, path: "/relays/*", handle: oneRelay},
		{method: http.MethodPatch, path: "/relays/*", handle: oneRelay},
	}
}

func oneRelay(d *Device, r Request) response {
	index := afterPrefix(r, "/relays/")
	n, err := strconv.Atoi(index)
	if err != nil || len(index) != 1 || n >= len(d.Relays) {
		return failure(http.StatusNotFound, "not_found", "no such relay")
	}
	relay := &d.Relays[n]
	if r.Method == http.MethodGet {
		return ok(*relay)
	}
	fields, bad := parseObject(r.Body)
	if bad != nil {
		return *bad
	}
	on, change := false, false
	for _, f := range fields {
		if f.name != "on" {
			return *f.unknown()
		}
		if bad := f.boolean(&on); bad != nil {
			return *bad
		}
		change = true
	}
	if change && relay.Mode != "manual" {
		return keyFailure(http.StatusConflict, "follows_light", "this relay follows the light and cannot be switched", "on")
	}
	if change {
		relay.Target = on
		if !relay.Slow {
			relay.On = on
		}
	}
	return ok(*relay)
}
