package cli

import (
	"strings"
	"testing"

	"github.com/andyshinn/lumicore-cli/internal/apitest"
)

func TestDeviceInfo(t *testing.T) {
	d := apitest.New(t)
	on(t, d).golden(d, "device_info", "device", "info")
}

func TestDeviceInfoIsEscaped(t *testing.T) {
	d := apitest.New(t)
	d.Info.Network.SSID = "a\x1b]0;x\ab"
	for _, args := range [][]string{{"device", "info"}, {"device", "info", "--json"}} {
		if r := on(t, d).must(args...); strings.ContainsAny(r.out, "\x1b\a") {
			t.Errorf("%v: control characters in %q", args, r.out)
		}
	}
}
