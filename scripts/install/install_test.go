// Package install tests install.sh with a server that has made-up releases.
package install

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
)

var platforms = []string{"macos_arm64", "macos_amd64", "linux_amd64", "linux_arm64", "linux_armv7"}

// site has the releases of a test, as GitHub shows them: path to content.
type site struct {
	*httptest.Server
	mutex    sync.Mutex
	files    map[string][]byte
	requests []string
}

func newSite(t *testing.T) *site {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("install.sh is for macOS and Linux")
	}
	s := &site{files: map[string][]byte{}}
	s.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		s.mutex.Lock()
		defer s.mutex.Unlock()
		s.requests = append(s.requests, r.URL.Path)
		content, ok := s.files[r.URL.Path]
		if !ok {
			http.NotFound(w, r)
			return
		}
		_, _ = w.Write(content)
	}))
	t.Cleanup(s.Close)
	return s
}

// add makes a release, in which lumicore is this shell script.
func (s *site) add(t *testing.T, version, script string) {
	t.Helper()
	var packed bytes.Buffer
	zip := gzip.NewWriter(&packed)
	files := tar.NewWriter(zip)
	for name, content := range map[string]string{"README.md": "readme", "lumicore": script} {
		if err := files.WriteHeader(&tar.Header{Name: name, Mode: 0o755, Size: int64(len(content))}); err != nil {
			t.Fatal(err)
		}
		if _, err := files.Write([]byte(content)); err != nil {
			t.Fatal(err)
		}
	}
	if err := files.Close(); err != nil {
		t.Fatal(err)
	}
	if err := zip.Close(); err != nil {
		t.Fatal(err)
	}
	var sums strings.Builder
	folder := "/download/v" + version + "/"
	for _, platform := range platforms {
		name := "lumicore_" + version + "_" + platform + ".tar.gz"
		s.files[folder+name] = packed.Bytes()
		fmt.Fprintf(&sums, "%x  %s\n", sha256.Sum256(packed.Bytes()), name)
	}
	fmt.Fprintf(&sums, "%064d  install.sh\n", 0)
	s.files[folder+"checksums.txt"] = []byte(sums.String())
	s.files["/latest/download/checksums.txt"] = []byte(sums.String())
}

const works = "#!/bin/sh\necho works\n"

// script is install.sh with the address of the server. Nothing but a change of the file may choose another
// address than that of GitHub: whoever chooses it, chooses the checksums too.
func script(t *testing.T, s *site) string {
	t.Helper()
	text, err := os.ReadFile("../../install.sh")
	if err != nil {
		t.Fatal(err)
	}
	const line = "\n    releases=https://github.com/andyshinn/lumicore-cli/releases #"
	if strings.Count(string(text), line) != 1 || strings.Count(string(text), "releases=") != 1 || strings.Contains(string(text), "LUMICORE_") {
		t.Fatal("install.sh has not one fixed address")
	}
	return strings.Replace(string(text), line, "\n    releases="+s.URL+" #", 1)
}

// computer is where the script runs: an empty home and an empty folder for temporary files.
type computer struct{ home, temp string }

func newComputer(t *testing.T) computer {
	t.Helper()
	return computer{home: t.TempDir(), temp: t.TempDir()}
}

func (c computer) run(script string, args ...string) (string, error) {
	command := exec.Command("sh", append([]string{"-s", "--"}, args...)...)
	command.Stdin = strings.NewReader(script)
	command.Dir = c.home
	command.Env = []string{"HOME=" + c.home, "TMPDIR=" + c.temp, "PATH=" + os.Getenv("PATH")}
	out, err := command.CombinedOutput()
	return string(out), err
}

// files are all files and folders that are there.
func (c computer) files(t *testing.T) string {
	t.Helper()
	var found []string
	for _, root := range []string{c.home, c.temp} {
		err := filepath.WalkDir(root, func(path string, _ os.DirEntry, err error) error {
			if path != root {
				found = append(found, strings.TrimPrefix(path, root+"/"))
			}
			return err
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	return strings.Join(found, " ")
}

func TestInstall(t *testing.T) {
	s := newSite(t)
	s.add(t, "1.2.3-rc.1", "#!/bin/sh\necho old\n")
	s.add(t, "1.2.3", works)
	c := newComputer(t)
	const installed = ".local .local/bin .local/bin/lumicore"

	out, err := c.run(script(t, s), "--version", "v1.2.3-rc.1")
	if err != nil || c.files(t) != installed || !strings.Contains(out, "is not in your PATH") {
		t.Fatalf("%v: %s, %s", err, out, c.files(t))
	}
	if out, err = c.run(script(t, s)); err != nil || c.files(t) != installed { // the latest one, over the old one
		t.Fatalf("%v: %s, %s", err, out, c.files(t))
	}
	got, err := exec.Command(filepath.Join(c.home, ".local/bin/lumicore")).Output()
	if err != nil || string(got) != "works\n" {
		t.Errorf("%v: got %q", err, got)
	}

	c = newComputer(t)
	if out, err := c.run(script(t, s), "--dir", "my tools/bin"); err != nil || c.files(t) != "my tools my tools/bin my tools/bin/lumicore" {
		t.Errorf("%v: %s, %s", err, out, c.files(t))
	}
}

func TestFailureLeavesNothing(t *testing.T) {
	for name, test := range map[string]struct {
		change func(*site)
		args   []string
		want   string
	}{
		"wrong checksum": {func(s *site) {
			for path := range s.files {
				if strings.HasSuffix(path, ".tar.gz") {
					s.files[path] = append(bytes.Clone(s.files[path]), 0)
				}
			}
		}, nil, "SHA-256"},
		"no archive": {func(s *site) {
			for path := range s.files {
				if strings.HasSuffix(path, ".tar.gz") {
					delete(s.files, path)
				}
			}
		}, nil, "cannot download"},
		"no release":     {func(s *site) { clear(s.files) }, nil, "cannot download"},
		"other platform": {func(s *site) { s.files["/latest/download/checksums.txt"] = []byte("x  y\n") }, nil, "has no file for"},
		"does not run":   {func(s *site) { s.add(t, "1.2.4", "#!/bin/sh\necho broken >&2\nexit 1\n") }, nil, "does not run on this computer: broken"},
		"no version":     {func(*site) {}, []string{"--version", "9.9.9"}, "cannot download"},
		"option":         {func(*site) {}, []string{"--nope"}, "unknown option"},
		"no value":       {func(*site) {}, []string{"--dir"}, "needs a value"},
	} {
		t.Run(name, func(t *testing.T) {
			s := newSite(t)
			s.add(t, "1.2.3", works)
			test.change(s)
			c := newComputer(t)
			out, err := c.run(script(t, s), test.args...)
			if err == nil || !strings.Contains(out, test.want) || c.files(t) != "" {
				t.Errorf("%v: %s, left behind: %s", err, out, c.files(t))
			}
		})
	}
}

// A failed update keeps the version that is there.
func TestFailedUpdate(t *testing.T) {
	s := newSite(t)
	s.add(t, "1.2.3", works)
	c := newComputer(t)
	if out, err := c.run(script(t, s)); err != nil {
		t.Fatal(out)
	}
	s.add(t, "1.2.4", "#!/bin/sh\nexit 1\n")
	if out, err := c.run(script(t, s)); err == nil {
		t.Error(out)
	}
	got, _ := exec.Command(filepath.Join(c.home, ".local/bin/lumicore")).Output()
	if string(got) != "works\n" || c.files(t) != ".local .local/bin .local/bin/lumicore" {
		t.Errorf("got %q, %s", got, c.files(t))
	}
}

// With "curl | sh", the shell gets only a part of the script if the connection breaks.
func TestCutOff(t *testing.T) {
	s := newSite(t)
	s.add(t, "1.2.3", works)
	text := strings.TrimSpace(script(t, s))
	var group sync.WaitGroup
	slots := make(chan struct{}, runtime.NumCPU())
	c := newComputer(t)
	for length := range text {
		if length%7 != 0 && length < len(text)-200 { // all of them near the end, where it is most likely to go wrong
			continue
		}
		slots <- struct{}{}
		group.Go(func() {
			defer func() { <-slots }()
			_, _ = c.run(text[:length])
		})
	}
	group.Wait()
	if len(s.requests) != 0 || c.files(t) != "" {
		t.Errorf("requests: %q, files: %s", s.requests, c.files(t))
	}
}

// Only what the script made itself may be removed after a failure.
func TestFailureKeepsOtherFolders(t *testing.T) {
	s := newSite(t)
	s.add(t, "1.2.3", "#!/bin/sh\nexit 1\n")
	c := newComputer(t)
	for _, folder := range []string{"other", "there/empty"} {
		if err := os.MkdirAll(filepath.Join(c.home, folder), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	const before = "other there there/empty"
	for _, dir := range []string{
		"there/empty", "there/empty/new/bin", "there/new/../bin",
		c.home + "/new\n" + c.home + "/other",
	} {
		if out, err := c.run(script(t, s), "--dir", dir); err == nil || c.files(t) != before {
			t.Errorf("%q: %v: %s, %s", dir, err, out, c.files(t))
		}
	}
}
