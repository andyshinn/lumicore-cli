package cli

import (
	"net/http"
	"testing"

	"github.com/andyshinn/lumicore-cli/internal/apitest"
	"github.com/andyshinn/lumicore-cli/internal/output"
)

func TestStateGet(t *testing.T) {
	d := apitest.New(t)
	on(t, d).golden(d, "state_get", "state", "get")
}

func TestStateSet(t *testing.T) {
	d := apitest.New(t)
	on(t, d).golden(d, "state_set", "state", "set", "--power", "off", "--brightness", "10%", "--fps", "30",
		"--switch-ms", "0", "--value-ms", "100", "--interrupt", "cut", "--dither", "fades", "--transition-ms", "0")
	want := `{"on":false,"brightness":26,"target_fps":30,"transitions":` +
		`{"switch_ms":0,"value_ms":100,"interrupt":"cut","dither":"fades"},"transition_ms":0}`
	if r := d.Requests()[0]; r.Method != http.MethodPatch || string(r.Body) != want {
		t.Errorf("sent %s %s, want %s", r.Method, r.Body, want)
	}
}

func TestStateSetSendsOnlyWhatIsGiven(t *testing.T) {
	for want, args := range map[string][]string{
		`{"on":true}`:                       {"--power", "on"},
		`{"brightness":0}`:                  {"--brightness", "0"},
		`{"brightness":255}`:                {"--brightness", "100%"},
		`{"transitions":{"dither":"off"}}`:  {"--dither", "off"},
		`{"on":false,"transition_ms":1500}`: {"--power", "off", "--transition-ms", "1500"},
	} {
		d := apitest.New(t)
		on(t, d).must(append([]string{"state", "set"}, args...)...)
		if got := d.Requests(); len(got) != 1 || string(got[0].Body) != want {
			t.Errorf("%v: sent %s", args, got[0].Body)
		}
	}
}

func TestStateSetRefused(t *testing.T) {
	d := apitest.New(t)
	on(t, d).golden(d, "state_set_refused", "state", "set", "--power", "off", "--dither", "x")
	on(t, d).fails(output.ExitRefused, "out_of_range", "state", "set", "--fps", "0")
	d.Update(func(d *apitest.Device) {
		if !d.State.On {
			t.Error("a refused change was made")
		}
	})
}
