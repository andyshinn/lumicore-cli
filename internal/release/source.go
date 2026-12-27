package release

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"
)

const (
	repository = "andyshinn/lumicore"
	maxList    = 8 << 20
	listLength = 30 // releases in which a pre-release is looked for
)

// How long a server may send nothing.
var stallTimeout = 30 * time.Second

// Source is where releases are downloaded. Without an account, and without the API of GitHub if possible,
// because that allows only 60 requests per hour and address.
type Source struct {
	URL       string // of the releases, such as https://github.com/o/r/releases
	ListURL   string // of the list of the API, only for pre-releases
	Cache     string // folder, empty for none
	UserAgent string
	Log       func(line string) // can be nil
}

// GitHub is where the firmware is published.
func GitHub(cache string) *Source {
	return &Source{
		URL:     "https://github.com/" + repository + "/releases",
		ListURL: "https://api.github.com/repos/" + repository + "/releases",
		Cache:   cache,
	}
}

// CacheFolder is where downloads are kept: in $XDG_CACHE_HOME, which is followed on macOS too, or
// %LocalAppData% on Windows. It is empty if there is no place.
func CacheFolder(getenv func(string) string) string {
	folder := getenv("XDG_CACHE_HOME")
	if runtime.GOOS == "windows" {
		folder = getenv("LocalAppData")
	} else if !filepath.IsAbs(folder) && getenv("HOME") != "" {
		folder = filepath.Join(getenv("HOME"), ".cache")
	}
	if !filepath.IsAbs(folder) {
		return ""
	}
	return filepath.Join(folder, "lumicore", "releases")
}

// Latest finds the latest release. With pre, that can be a pre-release: the highest version counts.
func (s *Source) Latest(ctx context.Context, pre bool) (*Release, error) {
	if pre {
		version, err := s.highest(ctx)
		if err != nil {
			return nil, err
		}
		return s.Version(ctx, version)
	}
	data, err := s.get(ctx, s.URL+"/latest/download/"+ManifestName, maxManifest, nil)
	if isMissing(err) {
		return nil, &Error{Code: "no_release", Message: "there is no release of the firmware yet"}
	}
	if err != nil {
		return nil, err
	}
	manifest, err := parseManifest(data)
	if err != nil {
		return nil, err
	}
	s.store(manifest.Version, ManifestName, data)
	return s.open(manifest), nil
}

// Version finds a release by its version, with or without a v. If the server cannot be reached and the
// release is in the cache, that is used.
func (s *Source) Version(ctx context.Context, version string) (*Release, error) {
	version, err := ParseVersion(version)
	if err != nil {
		return nil, err
	}
	data, err := s.get(ctx, s.fileURL(version, ManifestName), maxManifest, nil)
	fresh := err == nil
	var failed *Error
	switch {
	case isMissing(err):
		return nil, &Error{Code: "no_release", Message: "there is no release " + version + " of the firmware"}
	case errors.As(err, &failed) && failed.Offline && s.Cache != "":
		kept, missing := readFile(s.folder(version), ManifestName, maxManifest)
		if missing != nil {
			return nil, err
		}
		s.log("using the cache: %v", err)
		data = kept
	case err != nil:
		return nil, err
	}
	manifest, err := parseManifest(data)
	if err == nil && manifest.Version != version {
		err = badRelease("this is version %s, not %s", manifest.Version, version)
	}
	if err != nil {
		return nil, err
	}
	if fresh { // only now: a bad one must not replace a good one
		s.store(version, ManifestName, data)
	}
	return s.open(manifest), nil
}

func (s *Source) highest(ctx context.Context) (string, error) {
	data, err := s.get(ctx, fmt.Sprintf("%s?per_page=%d", s.ListURL, listLength), maxList, nil)
	if err != nil {
		return "", err
	}
	var list []struct {
		Tag   string `json:"tag_name"`
		Draft bool   `json:"draft"`
	}
	if json.Unmarshal(data, &list) != nil {
		return "", &Error{Code: "download_failed", Message: "the list of releases could not be read"}
	}
	highest := ""
	for _, release := range list {
		version, err := ParseVersion(release.Tag)
		if err == nil && !release.Draft && (highest == "" || Compare(version, highest) > 0) {
			highest = version
		}
	}
	if highest == "" {
		return "", &Error{Code: "no_release", Message: "there is no release of the firmware yet"}
	}
	return highest, nil
}

func (s *Source) open(manifest Manifest) *Release {
	return &Release{Manifest: manifest, read: func(ctx context.Context, file File, progress Progress) ([]byte, error) {
		if err := file.check(); err != nil {
			return nil, err
		}
		if s.Cache != "" {
			data, err := readFile(s.folder(manifest.Version), file.Name, file.Size)
			if err == nil && checkSum(file, data) == nil {
				s.log("%s is in the cache", file.Name)
				return data, nil
			}
		}
		data, err := s.get(ctx, s.fileURL(manifest.Version, file.Name), file.Size, progress)
		if isMissing(err) {
			return nil, &Error{Code: "download_failed", Message: "the release " + manifest.Version + " has no file " + file.Name}
		}
		if err != nil {
			return nil, err
		}
		if err := checkSum(file, data); err != nil {
			return nil, err
		}
		s.store(manifest.Version, file.Name, data)
		return data, nil
	}}
}

func (s *Source) fileURL(version, name string) string {
	return s.URL + "/download/v" + version + "/" + name
}

func (s *Source) folder(version string) string { return filepath.Join(s.Cache, version) }

// store keeps a file in the cache, in one step. The cache is only a help, so an error is not one of the command.
func (s *Source) store(version, name string, data []byte) {
	if s.Cache == "" {
		return
	}
	if err := writeFile(filepath.Join(s.folder(version), name), data); err != nil {
		s.log("not kept in the cache: %v", err)
	}
}

func writeFile(path string, data []byte) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	temporary, err := os.CreateTemp(filepath.Dir(path), ".download-*")
	if err != nil {
		return err
	}
	defer func() { _ = os.Remove(temporary.Name()) }() // fails after the rename, as it should
	_, err = temporary.Write(data)
	if closing := temporary.Close(); err == nil {
		err = closing
	}
	if err != nil {
		return err
	}
	return os.Rename(temporary.Name(), path)
}

// errMissing is a 404.
var errMissing = errors.New("not found")

func isMissing(err error) bool { return errors.Is(err, errMissing) }

var errStalled = errors.New("nothing arrived any more")

// noDowngrade follows redirects, as GitHub needs, but never from https to http.
var noDowngrade = &http.Client{CheckRedirect: func(next *http.Request, before []*http.Request) error {
	if len(before) >= 10 {
		return errors.New("too many redirects")
	}
	if before[0].URL.Scheme == "https" && next.URL.Scheme != "https" {
		return errors.New("a redirect to http was refused")
	}
	return nil
}}

func failed(address string, offline bool, reason string) error {
	host := address
	if parsed, err := url.Parse(address); err == nil {
		host = parsed.Host
	}
	return &Error{Code: "download_failed", Message: fmt.Sprintf("cannot download from %s: %s", host, reason), Offline: offline}
}

func (s *Source) get(ctx context.Context, address string, limit int64, progress Progress) ([]byte, error) {
	alive, cancel := context.WithCancelCause(ctx)
	defer cancel(nil)
	stalled := time.AfterFunc(stallTimeout, func() { cancel(errStalled) })
	defer stalled.Stop()

	request, err := http.NewRequestWithContext(alive, http.MethodGet, address, nil)
	if err != nil {
		return nil, err
	}
	if s.UserAgent != "" {
		request.Header.Set("User-Agent", s.UserAgent)
	}
	s.log("> GET %s", address)
	broken := func(err error) error {
		var outer *url.Error
		switch {
		case ctx.Err() != nil:
			return ctx.Err()
		case errors.Is(context.Cause(alive), errStalled):
			err = errStalled
		case errors.As(err, &outer):
			err = outer.Err // the rest repeats the address
		}
		s.log("< %v", err)
		return failed(address, true, err.Error())
	}
	answer, err := noDowngrade.Do(request)
	if err != nil {
		return nil, broken(err)
	}
	defer func() { _ = answer.Body.Close() }()
	s.log("< %s", answer.Status)
	switch {
	case answer.StatusCode == http.StatusNotFound:
		return nil, errMissing
	case answer.StatusCode != http.StatusOK:
		reason := "the answer was " + answer.Status
		busy := answer.StatusCode == http.StatusForbidden || answer.StatusCode == http.StatusTooManyRequests
		if busy {
			reason += ". It may allow no more requests for some time"
		}
		return nil, failed(address, busy || answer.StatusCode >= 500, reason)
	}
	data, err := io.ReadAll(&watched{in: io.LimitReader(answer.Body, limit+1), tell: func(done int64) {
		stalled.Reset(stallTimeout)
		if progress != nil {
			progress(done)
		}
	}})
	if err != nil {
		return nil, broken(err)
	}
	if int64(len(data)) > limit {
		return nil, failed(address, false, "the file is longer than it should be")
	}
	return data, nil
}

type watched struct {
	in   io.Reader
	done int64
	tell func(done int64)
}

func (w *watched) Read(p []byte) (int, error) {
	n, err := w.in.Read(p)
	if n > 0 {
		w.done += int64(n)
		w.tell(w.done)
	}
	return n, err
}

func (s *Source) log(format string, args ...any) {
	if s.Log != nil {
		s.Log(strings.TrimSpace(fmt.Sprintf(format, args...)))
	}
}
