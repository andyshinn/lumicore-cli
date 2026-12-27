package cli

import (
	"testing"

	"github.com/andyshinn/lumicore-cli/internal/apitest"
	"github.com/andyshinn/lumicore-cli/internal/output"
)

func TestRelayList(t *testing.T) {
	d := apitest.New(t)
	d.Relays[1].Target = true
	on(t, d).golden(d, "relay_list", "relay", "list")
	d.Relays = nil
	on(t, d).golden(d, "relay_list_empty", "relay", "list")
}

func TestRelaySet(t *testing.T) {
	d := apitest.New(t)
	on(t, d).golden(d, "relay_set", "relay", "set", "1", "on")
	d.Relays[1].Slow = true
	on(t, d).golden(d, "relay_set_slow", "relay", "set", "1", "off")
	on(t, d).golden(d, "relay_set_follows", "relay", "set", "0", "off")
	on(t, d).fails(output.ExitRefused, "not_found", "relay", "set", "2", "on")
	on(t, d).fails(output.ExitUsage, "usage", "relay", "set", "1", "true")
}
