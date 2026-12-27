// Package apitest is a fake device for tests. It follows §6 of the firmware's design and
// components/lc_http/src/http_api.cpp there. contract_test.go can compare it with a real one.
// One difference is on purpose: OPTIONS, which browsers send, is answered with 405.
//
// To add endpoints, make a file with the handlers and a function that returns their routes, and add
// that function to New. Handlers run one at a time and hold the lock of the Device.
package apitest

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

// Token is the token of each new Device. It is made up.
const Token = "00112233445566778899aabbccddeeff"

const (
	basePath = "/api/v1"
	maxBody  = 1024 // of most requests
)

// Device is a fake device that listens on a port of this computer. Change its fields before the first
// request, or within Update.
type Device struct {
	server *httptest.Server
	routes []route

	mu       sync.Mutex
	requests []Request
	faults   []Fault

	Token string
	Info  Info
	State State

	// C1 and C2: effects, segments, palettes, presets, relays
	Effects  []Effect
	Segment  Segment
	Live     *Live            // the live script of the segment. nil: none
	Now      func() time.Time // for the end of a live script
	Palettes []Palette
	Presets  []Preset
	Relays   []Relay

	// C3: config, restart, update
	Config Config
	// NewFirmware is what firmware from POST /ota does after its start.
	NewFirmware Firmware
	power       power
}

// Request is one that the device got.
type Request struct {
	Method string
	Path   string // after /api/v1, still encoded
	Header http.Header
	Body   []byte
}

// Fault answers a request instead of the device. Return false to let the device do it.
type Fault func(w http.ResponseWriter, r Request) bool

// New starts a device, which stops at the end of the test.
func New(t testing.TB) *Device {
	t.Helper()
	d := &Device{Token: Token, Info: newInfo(), State: newState()}

	d.routes = append(d.routes, infoRoutes()...)

	d.routes = append(d.routes, stateRoutes()...)

	d.Config = newConfig()
	d.power = newPower(d)
	d.routes = append(d.routes, configRoutes()...)
	d.routes = append(d.routes, updateRoutes()...)
	d.Effects, d.Now, d.Palettes, d.Relays = newEffects(), time.Now, newPalettes(), newRelays()
	d.Segment = newSegment(d.Effects[0])
	d.routes = slices.Concat(d.routes, effectRoutes(), segmentRoutes(), paletteRoutes(), presetRoutes(), relayRoutes())

	d.server = httptest.NewServer(http.HandlerFunc(d.serve))
	t.Cleanup(d.server.Close)
	return d
}

// Host is the address for --host.
func (d *Device) Host() string { return strings.TrimPrefix(d.server.URL, "http://") }

// Stop turns the device off. Nothing answers at its address any more.
func (d *Device) Stop() { d.server.Close() }

// Update changes or reads the device between requests.
func (d *Device) Update(change func(*Device)) {
	d.mu.Lock()
	defer d.mu.Unlock()
	change(d)
}

// Requests are those that the device got so far, also the ones that a Fault answered.
func (d *Device) Requests() []Request {
	d.mu.Lock()
	defer d.mu.Unlock()
	return slices.Clone(d.requests)
}

// Next lets each of the faults answer one of the next requests, in this order.
func (d *Device) Next(faults ...Fault) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.faults = append(d.faults, faults...)
}

// ClearFaults drops the faults that are left. Call it within Update.
func (d *Device) ClearFaults() { d.faults = nil }

// Busy is what the device answers when it can do nothing at the moment.
func Busy(w http.ResponseWriter, _ Request) bool {
	write(w, failure(http.StatusServiceUnavailable, "busy", "try again"))
	return true
}

// Pass lets the device answer.
func Pass(http.ResponseWriter, Request) bool { return false }

// Drop closes the connection without an answer.
func Drop(http.ResponseWriter, Request) bool { panic(http.ErrAbortHandler) }

// BreakOff closes the connection in the middle of an answer.
func BreakOff(w http.ResponseWriter, _ Request) bool {
	w.Header().Set("Content-Type", "application/json")
	_, _ = io.WriteString(w, `{"on":true,`)
	_ = http.NewResponseController(w).Flush()
	panic(http.ErrAbortHandler)
}

// Raw sends bytes that need not be HTTP, and closes the connection.
func Raw(text string) Fault {
	return func(w http.ResponseWriter, _ Request) bool {
		conn, _, err := http.NewResponseController(w).Hijack()
		if err != nil {
			panic(err)
		}
		_, _ = io.WriteString(conn, text)
		_ = conn.Close()
		return true
	}
}

// Answer sends a fixed answer.
func Answer(status int, header http.Header, body string) Fault {
	return func(w http.ResponseWriter, _ Request) bool {
		for name, values := range header {
			w.Header()[name] = values
		}
		w.WriteHeader(status)
		_, _ = io.WriteString(w, body)
		return true
	}
}

// A route is one method of one path. The path can have one "*", which matches any text. The first path
// that matches counts, with all its methods. So "/effects/*/source" comes before "/effects/*".
type route struct {
	method, path string
	auth         bool
	limit        int // of the body in bytes, 0: maxBody
	handle       func(d *Device, r Request) response
}

type response struct {
	status int
	header http.Header
	body   any // as JSON. nil: no body. []byte: sent as it is
}

func ok(body any) response { return response{status: http.StatusOK, body: body} }

func noContent() response { return response{status: http.StatusNoContent} }

type apiError struct {
	Code    string  `json:"code"`
	Message string  `json:"message"`
	Key     *string `json:"key,omitempty"`
	Line    int     `json:"line,omitempty"`
}

func failure(status int, code, message string) response {
	return response{status: status, body: map[string]apiError{"error": {Code: code, Message: message}}}
}

// keyFailure is a failure that names the wrong field.
func keyFailure(status int, code, message, key string) response {
	return response{status: status, body: map[string]apiError{"error": {Code: code, Message: message, Key: &key}}}
}

func (d *Device) serve(w http.ResponseWriter, in *http.Request) {
	d.mu.Lock()
	defer d.mu.Unlock()
	body, err := io.ReadAll(in.Body)
	if err != nil {
		return
	}
	path, _, _ := strings.Cut(in.URL.EscapedPath(), "?")
	r := Request{Method: in.Method, Path: strings.TrimPrefix(path, basePath), Header: in.Header.Clone(), Body: body}
	d.requests = append(d.requests, r)
	if len(d.faults) > 0 {
		fault := d.faults[0]
		d.faults = d.faults[1:]
		if fault(w, r) {
			return
		}
	}
	if d.off() {
		panic(http.ErrAbortHandler)
	}
	if !strings.HasPrefix(path, basePath+"/") {
		write(w, failure(http.StatusNotFound, "not_found", "no such resource"))
		return
	}
	write(w, d.answer(r, len(in.TransferEncoding) > 0))
}

func (d *Device) answer(r Request, chunked bool) response {
	var found string
	var allowed []string
	for _, route := range d.routes {
		if found == "" && route.matches(r.Path) {
			found = route.path
		}
		if found == "" || route.path != found {
			continue
		}
		if route.method != r.Method {
			allowed = append(allowed, route.method)
			continue
		}
		limit := route.limit
		if limit == 0 {
			limit = maxBody
		}
		switch {
		case chunked:
			return failure(http.StatusLengthRequired, "length_required", "send a Content-Length header")
		case route.auth && !d.authorized(r.Header.Get("Authorization")):
			answer := failure(http.StatusUnauthorized, "unauthorized", "missing or wrong device token")
			answer.header = http.Header{"Www-Authenticate": {"Bearer"}}
			return answer
		case r.Method != http.MethodGet && len(r.Body) > limit:
			return failure(http.StatusRequestEntityTooLarge, "body_too_large", fmt.Sprintf("body is limited to %d bytes", limit))
		}
		return route.handle(d, r)
	}
	if len(allowed) > 0 {
		answer := failure(http.StatusMethodNotAllowed, "method_not_allowed", "method not supported here")
		answer.header = http.Header{"Allow": {strings.Join(append(allowed, "OPTIONS"), ", ")}}
		return answer
	}
	return failure(http.StatusNotFound, "not_found", "no such resource")
}

func (r route) matches(path string) bool {
	if before, after, found := strings.Cut(r.path, "*"); found {
		return len(path) >= len(before)+len(after) && strings.HasPrefix(path, before) && strings.HasSuffix(path, after)
	}
	return path == r.path
}

func (d *Device) authorized(header string) bool {
	scheme, token, _ := strings.Cut(header, " ")
	return strings.EqualFold(scheme, "bearer") && d.Token != "" && token == d.Token
}

func write(w http.ResponseWriter, r response) {
	header := w.Header()
	header.Set("Access-Control-Allow-Origin", "*")
	for name, values := range r.header {
		header[name] = values
	}
	var body []byte
	switch value := r.body.(type) {
	case nil:
	case []byte:
		body = value
	default:
		header.Set("Content-Type", "application/json")
		var out bytes.Buffer
		encoder := json.NewEncoder(&out)
		encoder.SetEscapeHTML(false)
		if err := encoder.Encode(value); err != nil {
			panic(err) // a mistake in this package
		}
		body = bytes.TrimSuffix(out.Bytes(), []byte("\n"))
	}
	w.WriteHeader(r.status)
	_, _ = w.Write(body)
}
