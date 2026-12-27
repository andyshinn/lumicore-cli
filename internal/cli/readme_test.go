package cli

import (
	"os"
	"regexp"
	"strings"
	"testing"

	"github.com/alecthomas/kong"

	"github.com/andyshinn/lumicore-cli/internal/apitest"
)

// Each command in the README must exist, with its options.
func TestReadme(t *testing.T) {
	text, err := os.ReadFile("../../README.md")
	if err != nil {
		t.Fatal(err)
	}
	found := regexp.MustCompile("(?m)^lumicore (.*)$|`lumicore ([^`]+)`").FindAllStringSubmatch(string(text), -1)
	if len(found) < 15 {
		t.Fatalf("only %d commands", len(found))
	}
	for _, match := range found {
		line := match[1] + match[2]
		var g grammar
		exits := 0
		parser, err := kong.New(&g, kong.Name("lumicore"), kong.Exit(func(int) { exits++ }), kong.PostBuild(hideStubs),
			kong.Writers(&strings.Builder{}, &strings.Builder{}))
		if err != nil {
			t.Fatal(err)
		}
		_, err = parser.Parse(strings.Fields(line))
		if _, bare := needsCommand(err); err != nil && !bare && exits == 0 {
			t.Errorf("lumicore %s: %v", line, err)
		}
	}
}

// Those that control the light are run too.
func TestReadmeControl(t *testing.T) {
	text, err := os.ReadFile("../../README.md")
	if err != nil {
		t.Fatal(err)
	}
	_, part, _ := strings.Cut(string(text), "Control it:")
	_, part, _ = strings.Cut(part, "```bash\n")
	part, _, _ = strings.Cut(part, "```")
	lines := strings.Split(strings.TrimSpace(part), "\n")
	if len(lines) < 5 {
		t.Fatalf("got %q", lines)
	}
	s := on(t, apitest.New(t))
	for _, line := range lines {
		s.must(strings.Fields(line)[1:]...)
	}
}
