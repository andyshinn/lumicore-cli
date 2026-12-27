package main

import (
	"strings"
	"testing"
)

func TestCheck(t *testing.T) {
	const out = "v1.10.0\nv1.9.0\nv2.0.0-rc.2\nnightly\n"
	for tag, ok := range map[string]bool{
		"v1.10.1": true, "v2.0.0": true, "v2.0.0-rc.3": true, "v2.0.0-rc.1": true,
		"v1.9.1": false, "v1.10.0": false, "v1.10.0-rc.1": false, "v2.0.0-rc.2": false,
		"1.11.0": false, "v1.11": false, "v1.11.0+x": false, "v1.011.0": false, "version": false, "": false,
	} {
		if err := check(tag, strings.NewReader(out)); (err == nil) != ok {
			t.Errorf("%s: %v", tag, err)
		}
	}
	if err := check("v0.1.0", strings.NewReader("")); err != nil {
		t.Errorf("the first release: %v", err)
	}
}
