package release_test

import (
	"bytes"
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/andyshinn/lumicore-cli/internal/release"
	"github.com/andyshinn/lumicore-cli/internal/release/releasetest"
)

const build = "00112233aabbccdd"

func app(t *testing.T, r *release.Release, model string) release.File {
	t.Helper()
	chip, err := r.Chip(model)
	if err != nil {
		t.Fatal(err)
	}
	part, err := chip.Part(release.App)
	if err != nil {
		t.Fatal(err)
	}
	return part.File
}

func wantCode(t *testing.T, err error, code string) {
	t.Helper()
	var e *release.Error
	if !errors.As(err, &e) || e.Code != code {
		t.Errorf("got %v, want %s", err, code)
	}
}

func TestFolder(t *testing.T) {
	files := releasetest.New("0.2.0", build)
	folder := files.Folder(t)
	r, err := release.Folder(folder)
	if err != nil {
		t.Fatal(err)
	}
	chip, err := r.Chip("esp32")
	if err != nil || r.Version != "0.2.0" || chip.MinFlashSize != 4<<20 || chip.FlashMode != "dio" || len(chip.Files) != 4 {
		t.Fatalf("got %+v, %v", r.Manifest, err)
	}
	for _, part := range chip.Files {
		data, err := r.Read(t.Context(), part.File, nil)
		if err != nil || !bytes.Equal(data, files[part.Name]) {
			t.Errorf("%s: %v", part.Name, err)
		}
	}
	_, err = r.Chip("esp32c6")
	wantCode(t, err, "unsupported_chip")
	_, err = chip.Part("x")
	wantCode(t, err, "bad_release")
	_, err = r.Read(t.Context(), release.File{Name: "../x", Size: 1, SHA256: strings.Repeat("0", 64)}, nil)
	wantCode(t, err, "bad_release")

	for _, change := range [][]byte{files[app(t, r, "esp32").Name][1:], append(files[app(t, r, "esp32").Name], 0), {}} {
		if err := os.WriteFile(filepath.Join(folder, app(t, r, "esp32").Name), change, 0o600); err != nil {
			t.Fatal(err)
		}
		_, err := r.Read(t.Context(), app(t, r, "esp32"), nil)
		wantCode(t, err, "bad_checksum")
	}
	if _, err := release.Folder(t.TempDir()); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("an empty folder: %v", err)
	}
}

func TestBadManifests(t *testing.T) {
	good := string(releasetest.New("0.2.0", build)[release.ManifestName])
	for name, change := range map[string][2]string{
		"version":      {`"version":"0.2.0"`, `"version":"../0.2.0"`},
		"short":        {`"version":"0.2.0"`, `"version":"0.2"`},
		"name":         {`"name":"lua-api.json"`, `"name":"../lua-api.json"`},
		"windows name": {`"name":"lua-api.json"`, `"name":"c:\\x"`},
		"twice":        {`"name":"lua-api.json"`, `"name":"lumicore-esp32-app.bin"`},
		"kind":         {`"kind":"otadata"`, `"kind":"app"`},
		"offset":       {`"offset":4096`, `"offset":-1`},
		"size":         {`"size":2,`, `"size":0,`},
		"huge":         {`"size":2,`, `"size":99999999999,`},
		"no chips":     {`"chips":`, `"chip":`},
		"not JSON":     {`{`, `<`},
		"manifest":     {`"name":"lua-api.json"`, `"name":"Manifest.JSON"`},
		"other case":   {`"name":"lua-api.json"`, `"name":"LUMICORE-esp32-app.bin"`},
		"device":       {`"name":"lua-api.json"`, `"name":"nul"`},
		"device name":  {`"name":"lua-api.json"`, `"name":"Com1.tar.gz"`},
		"dot":          {`"name":"lua-api.json"`, `"name":"lua-api."`},
		"too large":    {`"size":2,`, `"size":33554433,`},
	} {
		text := strings.Replace(good, change[0], change[1], 1)
		if text == good {
			t.Fatalf("%s changes nothing", name)
		}
		folder := t.TempDir()
		if err := os.WriteFile(filepath.Join(folder, release.ManifestName), []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
		t.Run(name, func(t *testing.T) {
			_, err := release.Folder(folder)
			wantCode(t, err, "bad_release")
		})
	}
}

func TestLatestAndCache(t *testing.T) {
	server := releasetest.Serve(t)
	cache := filepath.Join(t.TempDir(), "cache")
	source := server.Source(cache)
	for _, pre := range []bool{false, true} {
		_, err := source.Latest(t.Context(), pre)
		wantCode(t, err, "no_release")
	}
	files := releasetest.New("0.2.0", build)
	server.Publish("0.2.0", files)
	server.Publish("0.10.0-rc1", releasetest.New("0.10.0-rc1", build))
	server.Publish("0.3.0-rc1", releasetest.New("0.3.0-rc1", build))

	r, err := source.Latest(t.Context(), false)
	if err != nil || r.Version != "0.2.0" {
		t.Fatalf("got %v, %v", r, err)
	}
	file, done := app(t, r, "esp32"), int64(0)
	for range 2 {
		data, err := r.Read(t.Context(), file, func(n int64) { done = n })
		if err != nil || !bytes.Equal(data, files[file.Name]) {
			t.Fatal(err)
		}
	}
	if done != file.Size {
		t.Errorf("progress ended at %d of %d", done, file.Size)
	}
	if n := strings.Count(strings.Join(server.Paths(), "\n"), file.Name); n != 1 {
		t.Errorf("downloaded %d times", n)
	}
	if r, err := source.Latest(t.Context(), true); err != nil || r.Version != "0.10.0-rc1" {
		t.Errorf("with pre-releases: %v, %v", r, err)
	}

	// A damaged file in the cache is downloaded again.
	if err := os.WriteFile(filepath.Join(cache, "0.2.0", file.Name), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := r.Read(t.Context(), file, nil); err != nil {
		t.Error(err)
	}

	server.Close()
	r, err = source.Version(t.Context(), "v0.2.0")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := r.Read(t.Context(), file, nil); err != nil {
		t.Errorf("from the cache: %v", err)
	}
	_, err = source.Version(t.Context(), "0.9.0")
	wantCode(t, err, "download_failed")
	_, err = source.Latest(t.Context(), false)
	wantCode(t, err, "download_failed")
}

func TestVersion(t *testing.T) {
	server := releasetest.Serve(t)
	server.Publish("0.2.0", releasetest.New("0.2.0", build))
	server.Publish("0.3.0", releasetest.New("0.2.0", build))
	source := server.Source("")
	if r, err := source.Version(t.Context(), "0.2.0"); err != nil || r.Version != "0.2.0" {
		t.Errorf("got %v, %v", r, err)
	}
	_, err := source.Version(t.Context(), "0.9.0")
	wantCode(t, err, "no_release")
	_, err = source.Version(t.Context(), "0.3.0") // the manifest is of another one
	wantCode(t, err, "bad_release")
	for _, bad := range []string{"", "latest", "0.2", "../0.2.0", "0.2.0/x", "vv0.2.0"} {
		if _, err := source.Version(t.Context(), bad); err == nil {
			t.Errorf("%q was taken", bad)
		}
	}
}

// A server that sends nonsense for a while must not cost the copy in the cache.
func TestCacheKeepsAGoodManifest(t *testing.T) {
	server := releasetest.Serve(t)
	server.Publish("0.2.0", releasetest.New("0.2.0", build))
	source := server.Source(t.TempDir())
	if _, err := source.Version(t.Context(), "0.2.0"); err != nil {
		t.Fatal(err)
	}
	for _, bad := range []releasetest.Release{{release.ManifestName: []byte("<html>")}, releasetest.New("0.3.0", build)} {
		server.Publish("0.2.0", bad)
		_, err := source.Version(t.Context(), "0.2.0")
		wantCode(t, err, "bad_release")
	}
	server.Close()
	if r, err := source.Version(t.Context(), "0.2.0"); err != nil || r.Version != "0.2.0" {
		t.Errorf("from the cache: %v, %v", r, err)
	}
}

func TestFolderIsConfined(t *testing.T) {
	files := releasetest.New("0.2.0", build)
	folder := files.Folder(t)
	r, err := release.Folder(folder)
	if err != nil {
		t.Fatal(err)
	}
	file := app(t, r, "esp32")
	path := filepath.Join(folder, file.Name)
	outside := filepath.Join(t.TempDir(), "app.bin")
	if err := os.WriteFile(outside, files[file.Name], 0o600); err != nil {
		t.Fatal(err)
	}
	link := func(target string) func(string) error {
		return func(path string) error { return os.Symlink(target, path) }
	}
	makes := map[string]func(string) error{
		"a folder":         func(path string) error { return os.Mkdir(path, 0o700) },
		"the right file":   link(outside),
		"with a long file": func(path string) error { return os.WriteFile(path, nil, 0o600) },
	}
	if runtime.GOOS != "windows" {
		makes["zeros"] = link("/dev/zero")
	}
	for name, put := range makes {
		for _, path := range []string{path, filepath.Join(folder, release.ManifestName)} {
			t.Run(name+" "+filepath.Base(path), func(t *testing.T) {
				before, err := os.ReadFile(path)
				if err != nil {
					t.Fatal(err)
				}
				_ = os.Remove(path)
				if err := put(path); err != nil {
					t.Skip(err) // links need a right on Windows
				}
				defer func() {
					_ = os.Remove(path)
					if err := os.WriteFile(path, before, 0o600); err != nil {
						t.Fatal(err)
					}
				}()
				if name == "with a long file" { // sparse, so it needs no room
					if err := os.Truncate(path, 1<<40); err != nil {
						t.Skip(err)
					}
				}
				if filepath.Base(path) == release.ManifestName {
					_, err = release.Folder(folder)
				} else {
					_, err = r.Read(t.Context(), file, nil)
				}
				if err == nil {
					t.Error("it was read")
				}
			})
		}
	}
	// A link within the folder is fine.
	if err := os.Rename(path, path+".real"); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(file.Name+".real", path); err != nil {
		t.Skip(err)
	}
	if _, err := r.Read(t.Context(), file, nil); err != nil {
		t.Error(err)
	}
}

func TestDownloadIsChecked(t *testing.T) {
	server := releasetest.Serve(t)
	files := releasetest.New("0.2.0", build)
	server.Publish("0.2.0", files)
	cache := t.TempDir()
	r, err := server.Source(cache).Latest(t.Context(), false)
	if err != nil {
		t.Fatal(err)
	}
	file := app(t, r, "esp32")
	good := files[file.Name]
	files[file.Name] = append([]byte{1}, good[1:]...)
	_, err = r.Read(t.Context(), file, nil)
	wantCode(t, err, "bad_checksum")
	files[file.Name] = append(good, 0)
	_, err = r.Read(t.Context(), file, nil)
	wantCode(t, err, "download_failed")
	if _, err := os.Stat(filepath.Join(cache, "0.2.0", file.Name)); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("a bad file is in the cache: %v", err)
	}
	delete(files, file.Name)
	_, err = r.Read(t.Context(), file, nil)
	wantCode(t, err, "download_failed")
}

func TestStalledDownload(t *testing.T) {
	release.SetStallTimeout(t, 50*time.Millisecond)
	stop := make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte("{"))
		_ = http.NewResponseController(w).Flush()
		<-stop
	}))
	defer server.Close()
	defer close(stop)
	source := &release.Source{URL: server.URL}
	_, err := source.Latest(t.Context(), false)
	wantCode(t, err, "download_failed")

	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := source.Latest(ctx, false); !errors.Is(err, context.Canceled) {
		t.Errorf("after Ctrl-C: %v", err)
	}
}

func TestNoRedirectToHTTP(t *testing.T) {
	plain := releasetest.Serve(t)
	plain.Publish("0.2.0", releasetest.New("0.2.0", build))
	secure := httptest.NewTLSServer(http.RedirectHandler(plain.URL+"/o/r/releases/latest/download/manifest.json", http.StatusFound))
	defer secure.Close()
	release.TrustServer(t, secure)
	source := &release.Source{URL: secure.URL}
	_, err := source.Latest(t.Context(), false)
	wantCode(t, err, "download_failed")
	if len(plain.Paths()) != 0 {
		t.Error("the redirect was followed")
	}
}

func TestParseImage(t *testing.T) {
	image, err := release.ParseImage(releasetest.Image(releasetest.ESP32S3, "0.2.0", build))
	if err != nil || image != (release.Image{Chip: "esp32s3", Project: "lumicore", Build: build}) {
		t.Errorf("got %+v, %v", image, err)
	}
	bootloader := releasetest.Image(releasetest.ESP32, "0.2.0", build)
	bootloader[32] = 0
	for _, bad := range [][]byte{nil, []byte("text"), make([]byte, 5000), bootloader} {
		if _, err := release.ParseImage(bad); err == nil {
			t.Error("this is no app image")
		}
	}
}

func TestCompare(t *testing.T) {
	order := []string{"", "0.1.0-rc1", "0.1.0", "0.2.0", "0.10.0"}
	for i := 1; i < len(order); i++ {
		if release.Compare(order[i-1], order[i]) != -1 || release.Compare(order[i], order[i-1]) != 1 {
			t.Errorf("%s is not older than %s", order[i-1], order[i])
		}
	}
}

func TestCacheFolder(t *testing.T) {
	root := t.TempDir()
	env := func(values map[string]string) func(string) string {
		return func(name string) string { return values[name] }
	}
	if runtime.GOOS == "windows" {
		if got := release.CacheFolder(env(map[string]string{"LocalAppData": root})); got != filepath.Join(root, "lumicore", "releases") {
			t.Error(got)
		}
	} else {
		if got := release.CacheFolder(env(map[string]string{"HOME": root, "XDG_CACHE_HOME": "x"})); got != filepath.Join(root, ".cache", "lumicore", "releases") {
			t.Error(got)
		}
		if got := release.CacheFolder(env(map[string]string{"HOME": "/", "XDG_CACHE_HOME": root})); got != filepath.Join(root, "lumicore", "releases") {
			t.Error(got)
		}
	}
	if got := release.CacheFolder(env(nil)); got != "" {
		t.Error(got)
	}
}

// TestRealRelease reads a folder that scripts/release.py of the firmware made, also over HTTP.
func TestRealRelease(t *testing.T) {
	folder := os.Getenv("LUMICORE_TEST_RELEASE")
	if folder == "" {
		t.Skip("LUMICORE_TEST_RELEASE is not set")
	}
	local, err := release.Folder(folder)
	if err != nil {
		t.Fatal(err)
	}
	files := releasetest.Release{}
	entries, err := os.ReadDir(folder)
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range entries {
		if files[entry.Name()], err = os.ReadFile(filepath.Join(folder, entry.Name())); err != nil {
			t.Fatal(err)
		}
	}
	server := releasetest.Serve(t)
	server.Publish(local.Version, files)
	remote, err := server.Source(t.TempDir()).Latest(t.Context(), false)
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range []*release.Release{local, remote} {
		for model, chip := range r.Chips {
			for _, part := range chip.Files {
				if _, err := r.Read(t.Context(), part.File, nil); err != nil {
					t.Error(err)
				}
			}
			data, err := r.Read(t.Context(), app(t, r, model), nil)
			if err != nil {
				t.Fatal(err)
			}
			if image, err := release.ParseImage(data); err != nil || image.Chip != model || image.Project != "lumicore" {
				t.Errorf("%s: %+v, %v", model, image, err)
			}
		}
		for _, file := range r.Files {
			if _, err := r.Read(t.Context(), file, nil); err != nil {
				t.Error(err)
			}
		}
	}
}
