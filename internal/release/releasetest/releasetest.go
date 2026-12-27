// Package releasetest makes releases for tests: images, folders as scripts/release.py of the firmware
// writes them, and a server that has the addresses of GitHub.
package releasetest

import (
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/andyshinn/lumicore-cli/internal/release"
)

// Chip numbers for Image.
const (
	ESP32   = 0
	ESP32S3 = 9
)

// Image makes an app image that the fake device takes. build has 16 hex digits, as in GET /info.
func Image(chip uint16, version, build string) []byte {
	image := make([]byte, 20000)
	image[0], image[23] = 0xe9, 1
	binary.LittleEndian.PutUint16(image[12:], chip)
	copy(image[32:], []byte{0x32, 0x54, 0xcd, 0xab})
	copy(image[32+16:], version)
	copy(image[32+48:], "lumicore")
	hash, err := hex.DecodeString(build)
	if err != nil {
		panic(err)
	}
	copy(image[32+144:], hash)
	sum := sha256.Sum256(image)
	return append(image, sum[:]...)
}

// Release has the files of a release by name, with the manifest.
type Release map[string][]byte

// New makes a release for ESP32 and ESP32-S3. The app of the ESP32 has the given build.
func New(version, build string) Release {
	r := Release{}
	chips := map[string]release.Chip{}
	for name, number := range map[string]uint16{"esp32": ESP32, "esp32s3": ESP32S3} {
		chip := release.Chip{MinFlashSize: 4 << 20, FlashMode: "dio", FlashFreq: "40m", FlashSize: "4MB"}
		for _, part := range []struct {
			kind   string
			offset int64
			data   []byte
		}{
			{release.Bootloader, 0x1000, []byte("bootloader " + name)},
			{release.PartitionTable, 0x8000, []byte("partitions " + name)},
			{release.OTAData, 0x10000, []byte("otadata " + name)},
			{release.App, 0x20000, Image(number, version, build)},
		} {
			file := r.add("lumicore-"+name+"-"+part.kind+".bin", part.data)
			chip.Files = append(chip.Files, release.Part{File: file, Kind: part.kind, Offset: part.offset})
		}
		chips[name] = chip
	}
	r.SetManifest(release.Manifest{
		Version: version, Chips: chips, Files: []release.File{r.add("lua-api.json", []byte("{}"))},
	})
	return r
}

func (r Release) add(name string, data []byte) release.File {
	r[name] = data
	sum := sha256.Sum256(data)
	return release.File{Name: name, Size: int64(len(data)), SHA256: hex.EncodeToString(sum[:])}
}

// SetManifest replaces the manifest.
func (r Release) SetManifest(m release.Manifest) {
	data, err := json.Marshal(m)
	if err != nil {
		panic(err)
	}
	r[release.ManifestName] = data
}

// Folder writes the files to a folder.
func (r Release) Folder(t testing.TB) string {
	t.Helper()
	folder := t.TempDir()
	for name, data := range r {
		if err := os.WriteFile(filepath.Join(folder, name), data, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return folder
}

// Server has releases at the addresses of GitHub.
type Server struct {
	*httptest.Server
	mu       sync.Mutex
	releases map[string]Release
	order    []string
	latest   string
	paths    []string
}

// Serve starts a server, which stops at the end of the test.
func Serve(t testing.TB) *Server {
	t.Helper()
	s := &Server{releases: map[string]Release{}}
	s.Server = httptest.NewServer(http.HandlerFunc(s.serve))
	t.Cleanup(s.Close)
	return s
}

// Publish adds a release. One with a hyphen in its version is a pre-release, all others become the latest.
func (s *Server) Publish(version string, r Release) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.releases[version] = r
	s.order = append([]string{version}, s.order...)
	if !strings.Contains(version, "-") {
		s.latest = version
	}
}

// Source uses the server and a cache.
func (s *Server) Source(cache string) *release.Source {
	return &release.Source{URL: s.URL + "/o/r/releases", ListURL: s.URL + "/repos/o/r/releases", Cache: cache}
}

// Paths are those of the requests so far.
func (s *Server) Paths() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]string(nil), s.paths...)
}

func (s *Server) serve(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.paths = append(s.paths, r.URL.Path)
	if r.URL.Path == "/repos/o/r/releases" {
		list := []map[string]any{{"tag_name": "v99.0.0", "draft": true}, {"tag_name": "nightly", "draft": false}}
		for _, version := range s.order {
			list = append(list, map[string]any{"tag_name": "v" + version, "draft": false})
		}
		_ = json.NewEncoder(w).Encode(list)
		return
	}
	version, name := "", ""
	if rest, found := strings.CutPrefix(r.URL.Path, "/o/r/releases/latest/download/"); found {
		if s.latest != "" { // GitHub answers with a redirect too
			http.Redirect(w, r, "/o/r/releases/download/v"+s.latest+"/"+rest, http.StatusFound)
			return
		}
	} else if rest, found := strings.CutPrefix(r.URL.Path, "/o/r/releases/download/v"); found {
		version, name, _ = strings.Cut(rest, "/")
	}
	data, found := s.releases[version][name]
	if !found {
		http.NotFound(w, r)
		return
	}
	_, _ = w.Write(data)
}
