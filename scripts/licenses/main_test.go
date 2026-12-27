package main

import (
	"os"
	"path/filepath"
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
		"other year":         {"example.org/a v1.1.0", "/x/LICENSE", strings.Replace(mit, "2020", "2019, 2021-2027", 1), true},
		"other line breaks":  {"example.org/a v1.0.0", "/x/LICENSE", strings.ReplaceAll(mit, "free of", "free\r\n of"), true},
		"cut off":            {"example.org/a v1.0.0", "/x/LICENSE", strings.TrimSuffix(mit, "No warranty.\n"), false},
		"more":               {"example.org/a v1.0.0", "/x/LICENSE", mit + "Not for commercial use.\n", false},
		"more in the notice": {"example.org/a v1.0.0", "/x/LICENSE", strings.Replace(mit, "Somebody", "Somebody. Not for commercial use.", 1), false},
		"more in brackets":   {"example.org/a v1.0.0", "/x/LICENSE", strings.Replace(mit, "Somebody", "Somebody (noncommercial use only)", 1), false},
		"other owner":        {"example.org/a v1.0.0", "/x/LICENSE", strings.Replace(mit, "Somebody", "Somebody Else", 1), false},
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

// From the folders of the modules to the result, as in a release.
func TestGather(t *testing.T) {
	reviewed, err := parseReviewed(fingerprint(mit) + " MIT example.org/a LICENSE\n")
	if err != nil {
		t.Fatal(err)
	}
	root := t.TempDir()
	module := func(name string, files map[string]string) pkg {
		folder := filepath.Join(root, name)
		if err := os.MkdirAll(filepath.Join(folder, "sub"), 0o755); err != nil {
			t.Fatal(err)
		}
		for file, content := range files {
			if err := os.WriteFile(filepath.Join(folder, file), []byte(content), 0o600); err != nil {
				t.Fatal(err)
			}
		}
		return pkg{"example.org/" + name + "/sub", filepath.Join(folder, "sub"), "example.org/" + name + " v1.0.0", folder}
	}
	good := module("a", map[string]string{"LICENSE": mit, "license.go": "package a"})
	got, err := gather([]pkg{good, good}, reviewed)
	if err != nil || len(got) != 1 || len(got["example.org/a v1.0.0"].texts) != 1 {
		t.Errorf("%v: %+v", err, got)
	}
	for name, test := range map[string]struct {
		files map[string]string
		want  string
	}{
		"none":   {map[string]string{"README.md": "free for all", "license.go": "package none"}, "example.org/none v1.0.0 has no file with a license"},
		"notice": {map[string]string{"NOTICE": "by us"}, "example.org/notice v1.0.0 has no file with a license"},
		"unread": {map[string]string{"LICENSE": mit}, "KIND example.org/unread LICENSE"},
		"nested": {map[string]string{"LICENSE": mit, "sub/COPYING": "other"}, "KIND example.org/nested COPYING"},
	} {
		if _, err := gather([]pkg{good, module(name, test.files)}, reviewed); err == nil || !strings.Contains(err.Error(), test.want) {
			t.Errorf("%s: %v", name, err)
		}
	}
}
