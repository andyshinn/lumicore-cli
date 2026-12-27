package cli

import (
	"bytes"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/andyshinn/lumicore-cli/internal/output"
)

// Local files that commands write.

// saveFile writes what came from the device to a file, and asks if there is a different one.
func saveFile(app *App, path string, content []byte) error {
	if isNull(path) {
		return nil
	}
	write := func(w io.Writer) error {
		_, err := w.Write(content)
		return err
	}
	// Such as a device or a pipe, maybe behind a link. Reading it could wait forever, and writing do damage.
	// Before OpenFile, which has another error for a folder on Windows.
	if info, err := os.Stat(path); err == nil && !info.Mode().IsRegular() {
		return output.Usage("%s is not a regular file", path)
	}
	file, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o666)
	if err == nil {
		return finish(file, write)
	}
	if !errors.Is(err, fs.ErrExist) {
		return err
	}
	old, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	if bytes.Equal(old, content) {
		return nil
	}
	if err := app.Confirm("Replace the file %s?", path); err != nil {
		return err
	}
	return replaceFile(path, write)
}

// isNull tells whether it is the null device, also behind a link.
func isNull(path string) bool {
	if strings.EqualFold(path, os.DevNull) {
		return true
	}
	null, err := os.Stat(os.DevNull)
	if err != nil {
		return false
	}
	info, err := os.Stat(path)
	return err == nil && os.SameFile(info, null)
}

// replaceFile replaces a file only when the new one is complete. It keeps the permissions, and a link.
func replaceFile(path string, write func(io.Writer) error) error {
	path, err := filepath.EvalSymlinks(path)
	if err != nil {
		return err
	}
	info, err := os.Stat(path)
	if err != nil {
		return err
	}
	file, err := os.CreateTemp(filepath.Dir(path), "."+filepath.Base(path)+".*")
	if err != nil {
		return err
	}
	if err := finish(file, write); err != nil {
		return err
	}
	err = os.Chmod(file.Name(), info.Mode().Perm())
	if err == nil {
		err = os.Rename(file.Name(), path)
	}
	if err != nil {
		_ = os.Remove(file.Name())
	}
	return err
}

// finish writes a new file and closes it. If that fails, it removes the part that is there.
func finish(file *os.File, write func(io.Writer) error) error {
	err := write(file)
	if err == nil {
		err = file.Sync()
	}
	if err = errors.Join(err, file.Close()); err != nil {
		_ = os.Remove(file.Name())
	}
	return err
}
