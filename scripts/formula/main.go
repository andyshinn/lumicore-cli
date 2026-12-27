// Command formula writes the Homebrew formula for the tap to stdout. Without arguments it can only be
// installed with --HEAD, which is for the time before the first release.
//
//	formula [<version> <checksums.txt>]
package main

import (
	"bytes"
	_ "embed"
	"fmt"
	"os"
	"regexp"
	"strings"
	"text/template"

	"golang.org/x/mod/semver"
)

//go:embed lumicore.rb.tmpl
var text string

func main() {
	var version string
	var checksums []byte
	var err error
	switch len(os.Args) {
	case 1:
	case 3:
		version = os.Args[1]
		if !semver.IsValid("v" + version) {
			fail(fmt.Errorf("%q is not a version, such as 1.2.3", version))
		}
		if checksums, err = os.ReadFile(os.Args[2]); err != nil {
			fail(err)
		}
	default:
		fmt.Fprintln(os.Stderr, "usage: formula [<version> <checksums.txt>]")
		os.Exit(2)
	}
	formula, err := write(version, string(checksums))
	if err != nil {
		fail(err)
	}
	fmt.Print(formula)
}

func fail(err error) {
	fmt.Fprintln(os.Stderr, "formula:", err)
	os.Exit(1)
}

type release struct {
	Version string
	sums    map[string]string // by the name of the file
}

// The names come from .goreleaser.yaml.
func (r release) file(platform string) string {
	return "lumicore_" + r.Version + "_" + platform + ".tar.gz"
}

// URL is for the template.
func (r release) URL(platform string) string {
	return "https://github.com/andyshinn/lumicore-cli/releases/download/v" + r.Version + "/" + r.file(platform)
}

var isSHA256 = regexp.MustCompile("^[0-9a-f]{64}$")

// SHA256 is for the template.
func (r release) SHA256(platform string) (string, error) {
	sum := r.sums[r.file(platform)]
	if !isSHA256.MatchString(sum) {
		return "", fmt.Errorf("no SHA-256 of %s", r.file(platform))
	}
	return sum, nil
}

func write(version, checksums string) (string, error) {
	r := release{Version: version, sums: map[string]string{}}
	for line := range strings.Lines(checksums) {
		if fields := strings.Fields(line); len(fields) == 2 {
			r.sums[fields[1]] = fields[0]
		}
	}
	parsed, err := template.New("formula").Parse(text)
	if err != nil {
		return "", err
	}
	var out bytes.Buffer
	err = parsed.Execute(&out, r)
	return out.String(), err
}
