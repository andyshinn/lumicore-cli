package flash

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

// Release is a firmware that can be installed.
//
// TODO(C3): internal/release will read the manifest, check the files and download them. Then this
// file goes away.
type Release interface {
	Version() string
	// Image returns what belongs on a chip, with a name such as "esp32s3". Chip.Check checks what is in it.
	Image(chip string) (*Image, error)
}

type folder struct {
	path     string
	manifest manifest
}

// §5.8 of the firmware's design.
type manifest struct {
	Version string `json:"version"`
	Chips   map[string]struct {
		MinFlashSize int64  `json:"min_flash_size"`
		Mode         string `json:"flash_mode"`
		Freq         string `json:"flash_freq"`
		Size         string `json:"flash_size"`
		Files        []struct {
			Kind   string `json:"kind"`
			Name   string `json:"name"`
			Offset *int64 `json:"offset"`
			Size   int64  `json:"size"`
			SHA256 string `json:"sha256"`
		} `json:"files"`
	} `json:"chips"`
}

// OpenFolder reads the manifest in a folder with the files of a release.
func OpenFolder(path string) (Release, error) {
	name := filepath.Join(path, "manifest.json")
	text, err := os.ReadFile(name)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, &Error{
			Code: "bad_release", Message: fmt.Sprintf("there is no manifest.json in %s", path),
			Hint: "--dir takes a folder with all files of a firmware release.",
		}
	}
	if err != nil {
		return nil, err
	}
	f := &folder{path: path}
	if err := json.Unmarshal(text, &f.manifest); err != nil {
		return nil, bad("%s is damaged: %v", name, err)
	}
	if f.manifest.Version == "" || len(f.manifest.Chips) == 0 {
		return nil, bad("%s is not the manifest of a firmware release", name)
	}
	return f, nil
}

func (f *folder) Version() string { return f.manifest.Version }

func (f *folder) Image(chip string) (*Image, error) {
	entry, found := f.manifest.Chips[chip]
	if !found {
		return nil, &Error{
			Code: "wrong_chip", Message: fmt.Sprintf("the release has nothing for the chip %s, only for %s",
				chip, strings.Join(slices.Sorted(maps.Keys(f.manifest.Chips)), ", ")),
		}
	}
	image := &Image{MinFlashSize: entry.MinFlashSize, Mode: entry.Mode, Freq: entry.Freq, Size: entry.Size}
	for _, file := range entry.Files {
		if file.Name != filepath.Base(file.Name) || !filepath.IsLocal(file.Name) {
			return nil, bad("the manifest has a bad file name: %q", file.Name)
		}
		if file.Offset == nil || *file.Offset < 0 || *file.Offset > 1<<31 {
			return nil, bad("the manifest has no valid offset for %s", file.Name)
		}
		data, err := os.ReadFile(filepath.Join(f.path, file.Name))
		if err != nil {
			return nil, err
		}
		sum := sha256.Sum256(data)
		if int64(len(data)) != file.Size || !strings.EqualFold(hex.EncodeToString(sum[:]), file.SHA256) {
			return nil, bad("%s is damaged: its size or checksum is not that of the manifest", file.Name)
		}
		image.Parts = append(image.Parts, Part{Kind: file.Kind, Offset: uint32(*file.Offset), Data: data})
	}
	return image, nil
}
