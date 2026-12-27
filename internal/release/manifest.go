// Package release has the releases of the firmware: the manifest, files with checksums, downloads and
// the cache (§5.4 and §7.1 of the design). It knows nothing about devices.
//
// A Release comes from Folder, or from a Source, which is GitHub with a cache. Read then returns its
// files, always checked against the manifest.
package release

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"golang.org/x/mod/semver"
)

// ManifestName is the file that describes a release.
const ManifestName = "manifest.json"

// The kinds of files that a chip needs.
const (
	Bootloader     = "bootloader"
	PartitionTable = "partition-table"
	OTAData        = "otadata"
	App            = "app" // also what an update over Wi-Fi sends
)

const (
	maxManifest = 1 << 20
	maxFile     = 32 << 20 // the largest flash of the chips
)

// Error is an error of a release that has a stable code for programs.
type Error struct {
	Code    string // "no_release", "download_failed", "bad_release", "bad_checksum", "unsupported_chip"
	Message string
	// Offline: there was no answer, or the server could not give one. What is in the cache can be used.
	Offline bool
}

func (e *Error) Error() string { return e.Message }

func badRelease(format string, args ...any) error {
	return &Error{Code: "bad_release", Message: ManifestName + ": " + fmt.Sprintf(format, args...)}
}

// Manifest is manifest.json, §5.8 of the firmware's design.
type Manifest struct {
	Version string          `json:"version"` // without a v
	Chips   map[string]Chip `json:"chips"`   // the names are those of chip.model in GET /info
	Files   []File          `json:"files"`   // that are for no chip, such as the simulator
}

// Chip is what a kind of chip needs.
type Chip struct {
	MinFlashSize int64 `json:"min_flash_size"` // bytes
	// As esptool takes them, such as "dio", "40m" and "4MB".
	FlashMode string `json:"flash_mode"`
	FlashFreq string `json:"flash_freq"`
	FlashSize string `json:"flash_size"`
	Files     []Part `json:"files"`
}

// File is a file of a release.
type File struct {
	Name   string `json:"name"`
	Size   int64  `json:"size"`
	SHA256 string `json:"sha256"`
}

// Part is a file for the flash of a chip.
type Part struct {
	File
	Kind   string `json:"kind"`
	Offset int64  `json:"offset"`
}

// Part returns the file of a kind.
func (c Chip) Part(kind string) (Part, error) {
	for _, part := range c.Files {
		if part.Kind == kind {
			return part, nil
		}
	}
	return Part{}, badRelease("there is no %s", kind)
}

// Names become part of paths and addresses.
var (
	fileName  = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,127}$`)
	hashValue = regexp.MustCompile(`^[0-9a-f]{64}$`)
)

// Names that Windows keeps for devices, also with an extension.
var reservedName = regexp.MustCompile(`(?i)^(con|prn|aux|nul|com[0-9]|lpt[0-9])(\.|$)`)

// The rules are those of all systems, on each of them: a release must work everywhere.
func goodName(name string) bool {
	return fileName.MatchString(name) && !strings.HasSuffix(name, ".") && !reservedName.MatchString(name) &&
		!strings.EqualFold(name, ManifestName)
}

func (f File) check() error {
	switch {
	case !goodName(f.Name):
		return badRelease("%q is not a name of a file", f.Name)
	case f.Size <= 0 || f.Size > maxFile:
		return badRelease("%s has the size %d", f.Name, f.Size)
	case !hashValue.MatchString(f.SHA256):
		return badRelease("%s has no SHA-256", f.Name)
	}
	return nil
}

// ParseVersion returns a version without the v that tags have. It must be complete: 0.1.0, not 0.1.
func ParseVersion(text string) (string, error) {
	version := strings.TrimPrefix(text, "v")
	if canonical := semver.Canonical("v" + version); canonical == "" || canonical != "v"+version {
		return "", fmt.Errorf("%q is not a version such as 0.1.0", text)
	}
	return version, nil
}

// Compare returns -1 if version a is older than b, 0 if they are the same, and 1 otherwise. What is not a
// version is older than all that are.
func Compare(a, b string) int { return semver.Compare("v"+a, "v"+b) }

func parseManifest(data []byte) (Manifest, error) {
	var m Manifest
	if json.Unmarshal(data, &m) != nil {
		return m, badRelease("this is not the manifest of a release")
	}
	version, err := ParseVersion(m.Version)
	if err != nil || version != m.Version {
		return m, badRelease("%q is not a version", m.Version)
	}
	if len(m.Chips) == 0 {
		return m, badRelease("there are no chips")
	}
	names := map[string]bool{}
	add := func(f File) error {
		key := strings.ToLower(f.Name) // many file systems do not see a difference
		if names[key] {
			return badRelease("%s is there twice", f.Name)
		}
		names[key] = true
		return f.check()
	}
	for _, chip := range m.Chips {
		kinds := map[string]bool{}
		for _, part := range chip.Files {
			if err := add(part.File); err != nil {
				return m, err
			}
			if part.Offset < 0 || part.Offset > maxFile {
				return m, badRelease("%s has the offset %d", part.Name, part.Offset)
			}
			if part.Kind == "" || kinds[part.Kind] {
				return m, badRelease("the kind %q of %s is empty or there twice", part.Kind, part.Name)
			}
			kinds[part.Kind] = true
		}
	}
	for _, file := range m.Files {
		if err := add(file); err != nil {
			return m, err
		}
	}
	return m, nil
}

// Progress is told how many bytes of a file have arrived.
type Progress func(done int64)

// Release is one release, whose files can be read.
type Release struct {
	Manifest
	read func(ctx context.Context, file File, progress Progress) ([]byte, error)
}

// Chip returns what a chip needs. model is chip.model of GET /info, such as "esp32s3".
func (r *Release) Chip(model string) (Chip, error) {
	chip, found := r.Chips[model]
	if !found {
		return Chip{}, &Error{
			Code: "unsupported_chip",
			Message: fmt.Sprintf("Lumicore %s has nothing for the chip %s, only for %s",
				r.Version, model, strings.Join(slices.Sorted(maps.Keys(r.Chips)), ", ")),
		}
	}
	return chip, nil
}

// Read returns a file of the release. Its size and SHA-256 are those of the manifest. progress can be nil,
// and is not called if nothing has to be downloaded.
func (r *Release) Read(ctx context.Context, file File, progress Progress) ([]byte, error) {
	return r.read(ctx, file, progress)
}

func checkSum(file File, data []byte) error {
	sum := sha256.Sum256(data)
	if int64(len(data)) != file.Size || hex.EncodeToString(sum[:]) != file.SHA256 {
		return &Error{
			Code:    "bad_checksum",
			Message: file.Name + " is damaged: its size or SHA-256 is not the one in " + ManifestName,
		}
	}
	return nil
}

// Folder opens a folder with the files of a release, as scripts/release.py of the firmware makes them. It
// reads nothing outside of it, also not through a link.
func Folder(folder string) (*Release, error) {
	data, err := readFile(folder, ManifestName, maxManifest)
	if err != nil {
		return nil, err
	}
	manifest, err := parseManifest(data)
	if err != nil {
		return nil, err
	}
	return &Release{Manifest: manifest, read: func(ctx context.Context, file File, _ Progress) ([]byte, error) {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if err := file.check(); err != nil {
			return nil, err
		}
		data, err := readFile(folder, file.Name, file.Size)
		if err != nil {
			return nil, err
		}
		return data, checkSum(file, data)
	}}, nil
}

// readFile reads a regular file in a folder. One that is longer than limit is an error, and is not read. A
// link may only lead to a file in the folder.
func readFile(folder, name string, limit int64) ([]byte, error) {
	root, err := os.OpenRoot(folder)
	if err != nil {
		return nil, err
	}
	defer func() { _ = root.Close() }()
	check := func(info os.FileInfo, err error) error {
		switch {
		case err != nil:
			return err
		case !info.Mode().IsRegular():
			return badFile("%s is not a regular file", filepath.Join(folder, name))
		case info.Size() > limit && name != ManifestName:
			return &Error{Code: "bad_checksum", Message: name + " is damaged: it is longer than " + ManifestName + " says"}
		case info.Size() > limit:
			return badFile("%s is too long", filepath.Join(folder, name))
		}
		return nil
	}
	if err := check(root.Stat(name)); err != nil { // before opening it: with a pipe, that would wait
		return nil, err
	}
	file, err := root.Open(name)
	if err != nil {
		return nil, err
	}
	defer func() { _ = file.Close() }()
	if err := check(file.Stat()); err != nil {
		return nil, err
	}
	return io.ReadAll(io.LimitReader(file, limit+1)) // it can still grow
}

func badFile(format string, args ...any) error {
	return &Error{Code: "bad_release", Message: fmt.Sprintf(format, args...)}
}
