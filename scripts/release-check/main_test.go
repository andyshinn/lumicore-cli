package main

import (
	"strings"
	"testing"
)

func TestCheck(t *testing.T) {
	const old = "tag v1.9.0\nrelease v1.9.0\ntag nightly\ntag v2.0.0-rc.2\nrelease v2.0.0-rc.2\ntag v1.10.0\n"
	for name, test := range map[string]struct {
		tag, repository string
		ok              bool
	}{
		"next":                         {"v1.10.1", old + "release v1.10.0\ntag v1.10.1\n", true},
		"first":                        {"v0.1.0", "tag v0.1.0\n", true},
		"stable after its pre-release": {"v2.0.0", old + "tag v2.0.0\n", true},
		"next pre-release":             {"v2.0.0-rc.3", old + "tag v2.0.0-rc.3\n", true},
		"again, not out yet":           {"v1.10.0", old, true},
		"again, out":                   {"v1.10.0", old + "release v1.10.0\n", false},
		"pre-release again, out":       {"v2.0.0-rc.2", old, false},
		"older than a release":         {"v1.9.1", old + "release v1.10.0\ntag v1.9.1\n", false},
		"older than one that failed":   {"v1.9.1", old + "tag v1.9.1\n", false}, // v1.10.0 has only a tag
		"pre-release of an older one":  {"v1.10.0-rc.1", old + "tag v1.10.0-rc.1\n", false},
		"list without the tag":         {"v1.10.1", old, false},
		"empty list":                   {"v1.10.1", "", false},
		"no v":                         {"1.11.0", "tag 1.11.0\n", false},
		"short":                        {"v1.11", "tag v1.11\n", false},
		"with build":                   {"v1.11.0+x", "tag v1.11.0+x\n", false},
	} {
		if err := check(test.tag, strings.NewReader(test.repository)); (err == nil) != test.ok {
			t.Errorf("%s: %v", name, err)
		}
	}
}
