package main

import (
	"fmt"
	"strings"
	"testing"
)

func TestRelease(t *testing.T) {
	var checksums strings.Builder
	platforms := []string{"macos_arm64", "macos_amd64", "linux_arm64", "linux_amd64", "linux_armv7"}
	for i, platform := range platforms {
		fmt.Fprintf(&checksums, "%064d  lumicore_1.2.3_%s.tar.gz\n", i, platform)
	}
	formula, err := write("1.2.3", checksums.String())
	if err != nil {
		t.Fatal(err)
	}
	for i, platform := range platforms[:4] {
		want := fmt.Sprintf(`      url "https://github.com/andyshinn/lumicore-cli/releases/download/v1.2.3/lumicore_1.2.3_%s.tar.gz"
      sha256 "%064d"
`, platform, i)
		if !strings.Contains(formula, want) {
			t.Errorf("missing:\n%s\nin:\n%s", want, formula)
		}
	}
	if !strings.Contains(formula, "\n  version \"1.2.3\"\n") || !strings.Contains(formula, "\n  head do\n") {
		t.Errorf("got:\n%s", formula)
	}

	for name, wrong := range map[string]string{
		"nothing":         "",
		"no Intel Mac":    strings.Replace(checksums.String(), "macos_amd64", "x", 1),
		"another version": strings.ReplaceAll(checksums.String(), "1.2.3", "1.2.4"),
		"no checksum":     strings.Replace(checksums.String(), "0000", "", 1),
	} {
		if _, err := write("1.2.3", wrong); err == nil {
			t.Errorf("%s: no error", name)
		}
	}
}

func TestOnlyHead(t *testing.T) {
	formula, err := write("", "")
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(formula, "sha256") || strings.Contains(formula, "  version ") || !strings.Contains(formula, "\n  head do\n") {
		t.Errorf("got:\n%s", formula)
	}
}
