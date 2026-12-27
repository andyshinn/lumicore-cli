package main

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/andyshinn/lumicore-cli/internal/apitest"
)

func TestConfig(t *testing.T) {
	for name, test := range map[string]struct {
		change func(*apitest.Device)
		leds   int // afterwards
		fails  bool
	}{
		"ours":           {func(d *apitest.Device) { d.Config.LEDCount = 2 }, 60, false},
		"unchanged":      {func(*apitest.Device) {}, 60, false},
		"other count":    {func(d *apitest.Device) { d.Config.LEDCount = 99 }, 99, true},
		"other field":    {func(d *apitest.Device) { d.Config.LEDCount, d.Config.ChannelMA = 2, 5 }, 2, true},
		"another device": {func(d *apitest.Device) { d.Config.LEDCount, d.Info.ID = 2, "ffffffffffff" }, 2, true},
		"changed after the read": {func(d *apitest.Device) {
			d.Config.LEDCount = 2
			// /info and /config, then /info and the change
			d.Next(apitest.Pass, apitest.Pass, func(http.ResponseWriter, apitest.Request) bool {
				d.Config.LEDCount = 1
				return false
			})
		}, 1, true},
	} {
		t.Run(name, func(t *testing.T) {
			d := apitest.New(t)
			original, err := json.Marshal(d.Config)
			if err != nil {
				t.Fatal(err)
			}
			args := []string{d.Host(), d.Info.ID, "config", string(original), "1", "2"}
			test.change(d)
			err = run(args, strings.NewReader(apitest.Token))
			if (err != nil) != test.fails || d.Config.LEDCount != test.leds {
				t.Errorf("got %v and %d LEDs", err, d.Config.LEDCount)
			}
		})
	}
}

func TestSend(t *testing.T) {
	d := apitest.New(t)
	id := d.Info.ID
	if err := run([]string{d.Host(), id, "DELETE", "effects/cli-test-1"}, strings.NewReader(apitest.Token)); err != nil {
		t.Error(err) // it was gone already
	}
	if err := run([]string{d.Host(), id, "PATCH", "state", `{"brightness":7}`}, strings.NewReader("")); err != nil || d.State.Brightness != 7 {
		t.Errorf("got %v and %+v", err, d.State)
	}
	d.Update(func(d *apitest.Device) { d.Info.ID = "ffffffffffff" })
	before := len(d.Requests())
	for _, args := range [][]string{{"DELETE", "effects/cli-test-1"}, {"PATCH", "state", `{"brightness":8}`}} {
		if err := run(append([]string{d.Host(), id}, args...), strings.NewReader(apitest.Token)); err == nil {
			t.Errorf("%v: another device was taken", args)
		}
	}
	for _, r := range d.Requests()[before:] {
		if r.Path != "/info" || r.Header.Get("Authorization") != "" {
			t.Errorf("another device got %s %s", r.Method, r.Path)
		}
	}
}
