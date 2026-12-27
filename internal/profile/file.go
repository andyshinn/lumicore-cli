// Package profile has the config file of the CLI, and the choice of a device and its token (§4).
package profile

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"time"

	"github.com/BurntSushi/toml"

	"github.com/andyshinn/lumicore-cli/internal/api"
)

// Profile is a device that the CLI knows.
type Profile struct {
	Name  string
	Host  string    // as ParseHost returns it
	Token api.Token // empty if none is stored
	ID    string    // of the device, empty if not known
}

// How long to wait for another process. It only writes a small file.
var lockTimeout = 5 * time.Second

// File is the config file as it was read. Only Change writes it.
type File struct {
	path string
	// All of the file, so that saving keeps what a newer version of the CLI wrote.
	all map[string]any
	// Exposed: other users of the computer can read the file, and with it the tokens.
	Exposed bool
}

// Path is where the config file is, following $XDG_CONFIG_HOME, or %AppData% on Windows.
func Path(getenv func(string) string) (string, error) {
	return pathFor(runtime.GOOS, getenv)
}

func pathFor(goos string, getenv func(string) string) (string, error) {
	folder := ""
	if goos == "windows" {
		if folder = getenv("AppData"); folder == "" {
			return "", errors.New("%AppData% is not set, so there is no place for the config file")
		}
	} else if folder = getenv("XDG_CONFIG_HOME"); !filepath.IsAbs(folder) { // the standard ignores a relative one
		home := getenv("HOME")
		if home == "" {
			return "", errors.New("$HOME is not set, so there is no place for the config file")
		}
		folder = filepath.Join(home, ".config")
	}
	return filepath.Join(folder, "lumicore", "config.toml"), nil
}

// Load reads the file. A missing one is the same as an empty one. The errors never contain text of the
// file, because that could be a token.
func Load(path string) (*File, error) {
	f := &File{path: path, all: map[string]any{}}
	text, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return f, nil
	}
	if err != nil {
		return nil, err
	}
	if info, err := os.Stat(path); err == nil && runtime.GOOS != "windows" {
		f.Exposed = info.Mode().Perm()&0o077 != 0
	}
	if err := toml.Unmarshal(text, &f.all); err != nil {
		var bad toml.ParseError
		if errors.As(err, &bad) {
			return nil, fmt.Errorf("%s: line %d is not valid TOML", path, bad.Position.Line)
		}
		return nil, fmt.Errorf("%s is not valid TOML", path)
	}
	if err := f.check(); err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	return f, nil
}

func (f *File) check() error {
	if value, found := f.all["default"]; found {
		if _, ok := value.(string); !ok {
			return errors.New("default must be a string")
		}
	}
	value, found := f.all["profiles"]
	if !found {
		return nil
	}
	profiles, ok := value.(map[string]any)
	if !ok {
		return errors.New("profiles must be a table")
	}
	for name, value := range profiles {
		fields, ok := value.(map[string]any)
		if !ok {
			return fmt.Errorf("profiles.%s must be a table", name)
		}
		for _, key := range []string{"host", "token", "id"} {
			if value, found := fields[key]; found {
				if _, ok := value.(string); !ok {
					return fmt.Errorf("profiles.%s.%s must be a string", name, key)
				}
			}
		}
		if _, err := api.ParseHost(text(fields, "host")); err != nil {
			return fmt.Errorf("profiles.%s.host: %w", name, err)
		}
		if token := text(fields, "token"); token != "" {
			if _, err := api.ParseToken(token); err != nil {
				return fmt.Errorf("profiles.%s.token: %w", name, err)
			}
		}
	}
	return nil
}

func text(table map[string]any, key string) string {
	value, _ := table[key].(string)
	return value
}

func (f *File) profiles() map[string]any {
	profiles, _ := f.all["profiles"].(map[string]any)
	return profiles
}

// Path is where the file is.
func (f *File) Path() string { return f.path }

// Default is the name of the profile that is used when nothing else says which. It can be empty.
func (f *File) Default() string { return text(f.all, "default") }

// Names are those of all profiles, sorted.
func (f *File) Names() []string { return slices.Sorted(maps.Keys(f.profiles())) }

// Get returns a profile.
func (f *File) Get(name string) (Profile, bool) {
	fields, found := f.profiles()[name].(map[string]any)
	if !found {
		return Profile{}, false
	}
	host, _ := api.ParseHost(text(fields, "host")) // checked by Load
	return Profile{Name: name, Host: host, Token: api.Token(text(fields, "token")), ID: text(fields, "id")}, true
}

// Find is Get with an error for a profile that does not exist.
func (f *File) Find(name string) (Profile, error) {
	p, found := f.Get(name)
	if !found {
		return p, f.unknown(name)
	}
	return p, nil
}

var nameFormat = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,63}$`)

// CheckName tells whether a new profile can have this name.
func CheckName(name string) error {
	if !nameFormat.MatchString(name) {
		return &Error{
			Code:    "invalid_name",
			Message: "a profile name has 1 to 64 letters, digits, dots, dashes or underscores, and starts with a letter or digit",
		}
	}
	return nil
}

// Put adds a profile, or replaces the one with its name. Fields that the CLI does not know stay.
func (f *File) Put(p Profile) {
	if f.profiles() == nil {
		f.all["profiles"] = map[string]any{}
	}
	fields, found := f.profiles()[p.Name].(map[string]any)
	if !found {
		fields = map[string]any{}
		f.profiles()[p.Name] = fields
	}
	for key, value := range map[string]string{"host": p.Host, "token": string(p.Token), "id": p.ID} {
		if value == "" {
			delete(fields, key)
		} else {
			fields[key] = value
		}
	}
}

// SetDefault makes a profile the default.
func (f *File) SetDefault(name string) error {
	if _, err := f.Find(name); err != nil {
		return err
	}
	f.all["default"] = name
	return nil
}

// Delete removes a profile. If it was the default, there is none afterwards.
func (f *File) Delete(name string) error {
	if _, err := f.Find(name); err != nil {
		return err
	}
	delete(f.profiles(), name)
	if f.Default() == name {
		delete(f.all, "default")
	}
	return nil
}

// Change reads the file, lets change edit it, and writes it, while no other process can do the same. If
// change fails or ctx ends, nothing is written. Ask questions and the device before, because others wait.
func Change(ctx context.Context, path string, change func(*File) error) (*File, error) {
	if target, err := filepath.EvalSymlinks(path); err == nil {
		path = target // keep the link that people have for their dotfiles
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return nil, err
	}
	unlock, err := lock(ctx, path+".lock")
	if err != nil {
		return nil, err
	}
	defer unlock()
	f, err := Load(path)
	if err != nil {
		return nil, err
	}
	if err := change(f); err != nil {
		return nil, err
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return f, f.save()
}

// lock waits for the lock on a file, which is made if needed. The file stays: deleting it could give two
// processes a lock each. The system frees the lock if the process ends.
func lock(ctx context.Context, path string) (unlock func(), err error) {
	file, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, err
	}
	for end := time.Now().Add(lockTimeout); ; {
		locked, err := tryLock(file)
		if locked {
			return func() { _ = file.Close() }, nil // this frees it
		}
		if err == nil && time.Now().After(end) {
			err = errors.New("another process is changing the file")
		}
		if err != nil {
			_ = file.Close()
			return nil, fmt.Errorf("cannot lock %s: %w", path, err)
		}
		select {
		case <-ctx.Done():
			_ = file.Close()
			return nil, ctx.Err()
		case <-time.After(20 * time.Millisecond):
		}
	}
}

// save replaces the file in one step, readable by its owner only. Comments in it are lost.
func (f *File) save() error {
	path := f.path
	data, err := toml.Marshal(f.all)
	if err != nil {
		return errors.New("the config file could not be written as TOML") // the cause could have a value in it
	}
	folder := filepath.Dir(path)
	temporary, err := os.CreateTemp(folder, ".config-*.toml") // with mode 0600
	if err != nil {
		return err
	}
	defer func() { _ = os.Remove(temporary.Name()) }() // fails after the rename, as it should
	_, err = temporary.Write(data)
	if err == nil {
		err = temporary.Sync()
	}
	if closing := temporary.Close(); err == nil {
		err = closing
	}
	if err != nil {
		return err
	}
	if err := os.Rename(temporary.Name(), path); err != nil {
		return err
	}
	f.Exposed = false
	return nil
}
