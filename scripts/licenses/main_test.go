package main

import (
	"strings"
	"testing"
)

const mit = "MIT License\n\nCopyright (c) 2020 Somebody\n\nPermission is hereby granted, free of charge, to any person.\nNo warranty.\n"

func TestCheck(t *testing.T) {
	reviewed, err := parseReviewed("# a comment\n\n" + fingerprint(mit) + " MIT example.org/a LICENSE\n")
	if err != nil {
		t.Fatal(err)
	}
	for name, test := range map[string]struct {
		component, file, content string
		ok                       bool
	}{
		"reviewed":           {"example.org/a v1.0.0", "/x/LICENSE", mit, true},
		"other year":         {"example.org/a v1.1.0", "/x/LICENSE", strings.Replace(mit, "2020 Somebody", "2020-2027 Somebody Else", 1), true},
		"other line breaks":  {"example.org/a v1.0.0", "/x/LICENSE", strings.ReplaceAll(mit, "free of", "free\r\n of"), true},
		"cut off":            {"example.org/a v1.0.0", "/x/LICENSE", strings.TrimSuffix(mit, "No warranty.\n"), false},
		"more":               {"example.org/a v1.0.0", "/x/LICENSE", mit + "Not for commercial use.\n", false},
		"more in the notice": {"example.org/a v1.0.0", "/x/LICENSE", strings.Replace(mit, "Somebody", "Somebody. Not for commercial use.", 1), false},
		"other module":       {"example.org/b v1.0.0", "/x/LICENSE", mit, false},
		"no license":         {"example.org/a v1.0.0", "/x/NOTICE", mit, false},
	} {
		got, err := check(map[string][]text{test.component: {{test.file, test.content}}}, reviewed)
		if (err == nil) != test.ok {
			t.Errorf("%s: %v", name, err)
		}
		if test.ok && strings.Join(got[test.component].kinds, " ") != "MIT" {
			t.Errorf("%s: %+v", name, got)
		}
	}
	if _, err := check(map[string][]text{"example.org/c v1.0.0": nil}, reviewed); err == nil {
		t.Error("a module without any file is accepted")
	}
}
