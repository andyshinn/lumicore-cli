// Command release-check decides whether a tag may be published. It is for release.yml, which publishes one
// tag at a time. Lines on stdin tell about the repository: "tag v1.2.3" and, if it is out, "release v1.2.3".
//
//	release-check <tag>
package main

import (
	"bufio"
	"fmt"
	"io"
	"os"
	"strings"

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

// check refuses what would take a step back: the image "latest", the formula and the latest release on GitHub,
// from which the install script comes, always move to the version that is published last. A version that
// failed halfway may have moved some of them, and only its tag tells about it. So any newer tag counts.
func check(tag string, repository io.Reader) error {
	if semver.Canonical(tag) != tag { // also v1.2 and v1.2.3+build
		return fmt.Errorf("%s is not v<version>, such as v1.2.3 or v1.2.3-rc.1", tag)
	}
	found := false
	lines := bufio.NewScanner(repository)
	for lines.Scan() {
		what, other, _ := strings.Cut(lines.Text(), " ")
		switch {
		case what == "release" && other == tag:
			return fmt.Errorf("%s is out already. If something is missing, release the next version", tag)
		case what == "tag" && other == tag:
			found = true
		case semver.IsValid(other) && semver.Prerelease(other) == "" && semver.Compare(tag, other) < 0:
			return fmt.Errorf("there is a newer version, %s. Even if that failed, release a version after it", other)
		}
	}
	if err := lines.Err(); err != nil {
		return err
	}
	if !found { // then the list is not complete
		return fmt.Errorf("the repository has no tag %s", tag)
	}
	return nil
}
