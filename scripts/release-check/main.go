// Command release-check decides whether a tag may be published. The tags of the releases that are out come
// from stdin, one per line. It is for release.yml, which publishes one tag at a time.
//
//	release-check <tag>
package main

import (
	"bufio"
	"fmt"
	"io"
	"os"

	"golang.org/x/mod/semver"
)

func main() {
	if len(os.Args) != 2 {
		fmt.Fprintln(os.Stderr, "usage: release-check <tag>")
		os.Exit(2)
	}
	if err := check(os.Args[1], os.Stdin); err != nil {
		fmt.Printf("::error::%v\n", err)
		os.Exit(1)
	}
}

// check refuses what would take a step back: the image "latest", the cask and the latest release on GitHub,
// from which the install script comes, always move to the version that is published last.
func check(tag string, releases io.Reader) error {
	if semver.Canonical(tag) != tag { // also v1.2 and v1.2.3+build
		return fmt.Errorf("%s is not v<version>, such as v1.2.3 or v1.2.3-rc.1", tag)
	}
	lines := bufio.NewScanner(releases)
	for lines.Scan() {
		out := lines.Text()
		if out == tag {
			return fmt.Errorf("%s is out already. Release the next version", tag)
		}
		if semver.IsValid(out) && semver.Prerelease(out) == "" && semver.Compare(tag, out) < 0 {
			return fmt.Errorf("%s is older than %s, which is out", tag, out)
		}
	}
	return lines.Err()
}
