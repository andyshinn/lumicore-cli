package apitest

import (
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
)

const (
	maxScript = 8000
	liveTime  = 30 * time.Second // after the last PUT
)

// The device does not run Lua. A script says in comments what a real device would say about it:
//
//	-- refused: 3: unexpected symbol near 'x'
//	-- fails: 5: attempt to call a nil value (global 'x')
var (
	refusedMark = regexp.MustCompile(`(?m)^-- refused: ((\d+): .*)$`)
	failsMark   = regexp.MustCompile(`(?m)^-- fails: (\d+: .*)$`)
	nameField   = regexp.MustCompile(`name = "([^"]*)"`)
	slugFormat  = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,31}$`)
)

// Script is an effect with its script.
type Script struct {
	Slug    string
	Builtin bool
	Source  string
	Damaged bool // the file in flash
}

// Live is a script that runs without being stored.
type Live struct {
	Source  string
	LastPut time.Time
	Running bool
	Failing string // the error with which it fails before the next request
	Error   string // set for one request while it still runs, as the device needs a moment to stop it
}

type scriptEntry struct {
	Slug    string  `json:"slug"`
	Builtin bool    `json:"builtin"`
	Name    string  `json:"name"`
	Version *int    `json:"version"`
	Hash    *string `json:"hash"`
}

type liveSegment struct {
	Effect    *string        `json:"effect"`
	Params    map[string]any `json:"params"`
	Error     *string        `json:"error"`
	Live      *bool          `json:"live,omitempty"`
	Hash      string         `json:"hash,omitempty"`
	LiveError string         `json:"live_error,omitempty"`
}

func newScripts() []Script {
	return []Script{
		{Slug: "fire", Builtin: true, Source: "effect { name = \"Fire\", version = 1 }\n"},
		{Slug: "flow", Builtin: true, Source: "effect { name = \"Flow\", version = 1 }\n"},
	}
}

// Select is what another client does by selecting an effect. Call it within Update.
func (d *Device) Select(effect string) { d.Selected, d.Live = effect, nil }

// ScriptHash is the hash that the device tells for a script.
func ScriptHash(source string) string {
	sum := sha256.Sum256([]byte(source))
	return hex.EncodeToString(sum[:])
}

func scriptRoutes() []route {
	return []route{
		{method: http.MethodGet, path: "/effects", handle: listScripts},
		{method: http.MethodGet, path: "/effects/*", handle: scriptSource},
		{method: http.MethodPut, path: "/effects/*", auth: true, limit: maxScript, handle: putScript},
		{method: http.MethodDelete, path: "/effects/*", auth: true, handle: deleteScript},
		{method: http.MethodGet, path: "/segments/0", handle: func(d *Device, _ Request) response {
			d.tendLive()
			return ok(d.segment())
		}},
		{method: http.MethodPut, path: "/segments/0/live", auth: true, limit: maxScript, handle: putLive},
		{method: http.MethodDelete, path: "/segments/0/live", auth: true, handle: func(d *Device, _ Request) response {
			d.Live = nil
			return noContent()
		}},
	}
}

func (s Script) entry() scriptEntry {
	if s.Damaged {
		return scriptEntry{Slug: s.Slug, Name: s.Slug}
	}
	name, version, hash := s.Slug, 1, ScriptHash(s.Source)
	if found := nameField.FindStringSubmatch(s.Source); found != nil {
		name = found[1]
	}
	return scriptEntry{Slug: s.Slug, Builtin: s.Builtin, Name: name, Version: &version, Hash: &hash}
}

func listScripts(d *Device, _ Request) response {
	entries := []scriptEntry{}
	for _, script := range d.Scripts {
		entries = append(entries, script.entry())
	}
	return ok(map[string]any{"effects": entries})
}

func (d *Device) findScript(slug string) int {
	return slices.IndexFunc(d.Scripts, func(s Script) bool { return s.Slug == slug })
}

func scriptSource(d *Device, r Request) response {
	slug, isSource := strings.CutSuffix(strings.TrimPrefix(r.Path, "/effects/"), "/source")
	at := d.findScript(slug)
	if !isSource || at < 0 {
		return failure(http.StatusNotFound, "not_found", "no such effect")
	}
	if d.Scripts[at].Damaged {
		return failure(http.StatusInternalServerError, "script_error",
			"the stored script is damaged, upload it again or delete it")
	}
	return response{
		status: http.StatusOK, header: http.Header{"Content-Type": {"text/plain; charset=utf-8"}},
		body: []byte(d.Scripts[at].Source),
	}
}

func putScript(d *Device, r Request) response {
	slug := strings.TrimPrefix(r.Path, "/effects/")
	if len(r.Body) == 0 {
		return failure(http.StatusBadRequest, "empty_body", "send the script as the body")
	}
	if !slugFormat.MatchString(slug) {
		return failure(http.StatusBadRequest, "invalid_slug",
			"must have 1 to 32 of a-z, 0-9, _ and -, and start with a letter or digit")
	}
	at := d.findScript(slug)
	if at >= 0 && d.Scripts[at].Builtin {
		return builtinFailure()
	}
	script := Script{Slug: slug, Source: string(r.Body)}
	if bad := refusedScript(slug, script.Source); bad != nil {
		return *bad
	}
	if at >= 0 {
		d.Scripts[at] = script
		return ok(script.entry())
	}
	d.Scripts = append(d.Scripts, script)
	return response{status: http.StatusCreated, body: script.entry()}
}

func deleteScript(d *Device, r Request) response {
	slug, err := url.PathUnescape(strings.TrimPrefix(r.Path, "/effects/"))
	at := d.findScript(slug)
	switch {
	case err != nil || at < 0:
		return failure(http.StatusNotFound, "not_found", "no such effect")
	case d.Scripts[at].Builtin:
		return builtinFailure()
	}
	d.Scripts = slices.Delete(d.Scripts, at, at+1)
	if d.Selected == slug {
		d.Selected = "fire"
	}
	return noContent()
}

func builtinFailure() response {
	return failure(http.StatusConflict, "builtin", "what is built in cannot be replaced or deleted")
}

func refusedScript(slug, source string) *response {
	mark := refusedMark.FindStringSubmatch(source)
	if mark == nil {
		return nil
	}
	line, _ := strconv.Atoi(mark[2])
	return refuse(scriptFailure(slug+":"+mark[1], line))
}

func scriptFailure(message string, line int) response {
	return response{status: http.StatusBadRequest, body: map[string]apiError{
		"error": {Code: "script_error", Message: message, Line: line},
	}}
}

// tendLive is what the device does by itself: it ends a live script that failed, or 30 s after the last PUT.
func (d *Device) tendLive() {
	if d.Live == nil {
		return
	}
	if d.Now().Sub(d.Live.LastPut) >= liveTime {
		d.Live = nil
		return
	}
	if d.Live.Running && d.Live.Error != "" {
		d.Live.Running = false
	} else if d.Live.Running {
		d.Live.Error = d.Live.Failing
	}
}

// FailLive makes the live script fail. Call it within Update.
func (d *Device) FailLive(message string) { d.Live.Failing = message }

func (d *Device) segment() liveSegment {
	segment := liveSegment{Effect: &d.Selected, Params: map[string]any{}}
	if live := d.Live; live != nil {
		running := live.Running
		segment.Live, segment.Hash = &running, ScriptHash(live.Source)
		if !running {
			segment.LiveError = live.Error
		} else if segment.Effect = nil; live.Error != "" {
			segment.Error = &live.Error
		}
	}
	return segment
}

func putLive(d *Device, r Request) response {
	d.tendLive()
	source := string(r.Body)
	if source == "" {
		return failure(http.StatusBadRequest, "empty_body", "send the script as the body")
	}
	if d.Live != nil {
		d.Live.LastPut = d.Now()
		if source == d.Live.Source {
			if d.Live.Error == "" {
				return ok(d.segment())
			}
			line, _, _ := strings.Cut(strings.TrimPrefix(d.Live.Error, "live:"), ":")
			n, _ := strconv.Atoi(line)
			return scriptFailure(d.Live.Error, n)
		}
	}
	if bad := refusedScript("live", source); bad != nil {
		return *bad
	}
	d.Live = &Live{Source: source, LastPut: d.Now(), Running: true}
	if mark := failsMark.FindStringSubmatch(source); mark != nil {
		d.Live.Failing = "live:" + mark[1]
	}
	return ok(d.segment())
}
