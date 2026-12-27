package cli

import (
	"errors"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func TestReplaceFile(t *testing.T) {
	folder := t.TempDir()
	path := filepath.Join(folder, "x.json")
	writeFile(t, path, "old")
	full := errors.New("no space left")
	err := replaceFile(path, func(w io.Writer) error {
		_, _ = io.WriteString(w, "ne")
		return full
	})
	if !errors.Is(err, full) || readFile(t, path) != "old" {
		t.Errorf("got %v, and the file has %q", err, readFile(t, path))
	}
	if runtime.GOOS != "windows" {
		if err := os.Chmod(path, 0o640); err != nil {
			t.Fatal(err)
		}
		link := filepath.Join(folder, "link.json")
		if err := os.Symlink(path, link); err != nil {
			t.Fatal(err)
		}
		path = link
	}
	err = replaceFile(path, func(w io.Writer) error {
		_, err := io.WriteString(w, "new")
		return err
	})
	if got := readFile(t, filepath.Join(folder, "x.json")); err != nil || got != "new" {
		t.Errorf("got %v, and the file has %q", err, got)
	}
	if info, err := os.Stat(path); runtime.GOOS != "windows" && (err != nil || info.Mode().Perm() != 0o640) {
		t.Errorf("the permissions are %v, %v", info.Mode(), err)
	}
	left, _ := filepath.Glob(filepath.Join(folder, ".x*"))
	if len(left) > 0 {
		t.Errorf("left behind: %v", left)
	}
}

func TestFinishRemovesAPart(t *testing.T) {
	file, err := os.Create(filepath.Join(t.TempDir(), "x"))
	if err != nil {
		t.Fatal(err)
	}
	if err := finish(file, func(io.Writer) error { return io.ErrShortWrite }); !errors.Is(err, io.ErrShortWrite) {
		t.Errorf("got %v", err)
	}
	if _, err := os.Stat(file.Name()); !os.IsNotExist(err) {
		t.Errorf("a part is left: %v", err)
	}
}
