package apitest

import (
	"crypto/sha256"
	"encoding/hex"
	"net/http"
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
)

// Live is a script that runs without being stored. What is selected stays in Device.Segment.
type Live struct {
	Script  Effect // without a slug
	Params  Values // its own values
	LastPut time.Time
	Running bool
	Failing string // the error with which it fails before the next request
	Error   string // set for one request while it still runs, as the device needs a moment to stop it
}

// RunLive lets a live script run, as PUT /segments/0/live does. Call it within Update.
func (d *Device) RunLive(script Effect) {
	d.Live = &Live{Script: script, Params: script.defaults(), LastPut: d.Now(), Running: true}
	if mark := failsMark.FindStringSubmatch(script.Source); mark != nil {
		d.Live.Failing = "live:" + mark[1]
	}
}

// ScriptHash is the hash that the device tells for a script.
func ScriptHash(source string) string {
	sum := sha256.Sum256([]byte(source))
	return hex.EncodeToString(sum[:])
}

func getSource(d *Device, r Request) response {
	effect := d.findEffect(strings.TrimSuffix(afterPrefix(r, "/effects/"), "/source"))
	if effect == nil {
		return noFile()
	}
	if effect.Damaged {
		return damagedScript()
	}
	return response{
		status: http.StatusOK, header: http.Header{"Content-Type": {"text/plain; charset=utf-8"}},
		body: []byte(effect.Source),
	}
}

func putEffect(d *Device, r Request) response {
	slug, source := afterPrefix(r, "/effects/"), string(r.Body)
	if source == "" {
		return emptyBody()
	}
	if !slugs.MatchString(slug) {
		return invalidSlug()
	}
	effect := d.findEffect(slug)
	if effect != nil && effect.Builtin {
		return isBuiltin()
	}
	if bad := refusedScript(slug, source); bad != nil {
		return *bad
	}
	if effect == nil {
		d.Effects = append(d.Effects, Effect{Slug: slug, Source: source})
		return response{status: http.StatusCreated, body: d.findEffect(slug).entry()}
	}
	*effect = Effect{Slug: slug, Source: source, SavedTransitionMS: effect.SavedTransitionMS}
	if d.Segment.Effect == slug {
		d.Segment = newSegment(*effect)
	}
	return ok(effect.entry())
}

func deleteEffect(d *Device, r Request) response {
	slug := afterPrefix(r, "/effects/")
	effect := d.findEffect(slug)
	switch {
	case effect == nil:
		return noFile()
	case effect.Builtin:
		return isBuiltin()
	}
	d.Effects = slices.DeleteFunc(d.Effects, func(e Effect) bool { return e.Slug == slug })
	if d.Segment.Effect == slug {
		d.Segment = newSegment(d.Effects[0])
	}
	return noContent()
}

func emptyBody() response {
	return failure(http.StatusBadRequest, "empty_body", "send the script as the body")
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

func putLive(d *Device, r Request) response {
	if r.Path != "/segments/0/live" {
		return noSegment()
	}
	d.tendLive()
	source := string(r.Body)
	if source == "" {
		return emptyBody()
	}
	if d.Live != nil {
		d.Live.LastPut = d.Now()
		if source == d.Live.Script.Source {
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
	d.RunLive(Effect{Source: source})
	return ok(d.segment())
}

func deleteLive(d *Device, r Request) response {
	if r.Path != "/segments/0/live" {
		return noSegment()
	}
	d.Live = nil
	return noContent()
}
