package apitest

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"math/rand/v2"
	"net/http"
	"os"
	"reflect"
	"strings"
	"testing"
	"time"
)

// TestContract sends requests and checks the answers. With LUMICORE_TEST_HOST it does the same with a
// real device, to find out whether the fake one still behaves like it. It restores the state. Nothing
// here needs the token.
func TestContract(t *testing.T) {
	host := os.Getenv("LUMICORE_TEST_HOST")
	if host == "" {
		host = New(t).Host()
	}
	status, original := request(t, host, "GET", "/state", "", "")
	if status != http.StatusOK {
		t.Fatalf("no state: %d %s", status, original)
	}
	t.Cleanup(func() {
		if status, _ := request(t, host, "PATCH", "/state", "", original); status != http.StatusOK {
			t.Errorf("the state was not put back: %s", original)
		}
	})

	// Instead of @ in a request: a name that nothing on the device has.
	name := restoreLight(t, host)

	tests := []struct {
		method, path, auth, body string
		status                   int
		code                     string // of an error
		key                      any    // nil: none
	}{
		{"GET", "/info", "", "", 200, "", nil},
		{"GET", "/state", "", "", 200, "", nil},
		{"GET", "/nope", "", "", 404, "not_found", nil},
		{"DELETE", "/state", "", "", 405, "method_not_allowed", nil},
		{"POST", "/auth", "", "", 405, "method_not_allowed", nil},
		{"GET", "/auth", "", "", 401, "unauthorized", nil},
		{"GET", "/auth", "Bearer 0123456789abcdef0123456789abcdef", "", 401, "unauthorized", nil},
		{"PATCH", "/state", "", `{"on":true,"brightness":12,"target_fps":30,"transition_ms":0}`, 200, "", nil},
		{"PATCH", "/state", "", `{"transitions":{"switch_ms":0,"dither":"always"}}`, 200, "", nil},
		{"PATCH", "/state", "", `{}`, 200, "", nil},
		{"PATCH", "/state", "", ``, 400, "empty_body", nil},
		{"PATCH", "/state", "", `{"on":`, 400, "invalid_json", nil},
		{"PATCH", "/state", "", `{"on":true} extra`, 400, "invalid_json", nil},
		{"PATCH", "/state", "", `[]`, 400, "invalid_type", nil},
		{"PATCH", "/state", "", `{"on":1}`, 400, "invalid_type", "on"},
		{"PATCH", "/state", "", `{"brightness":"10"}`, 400, "invalid_type", "brightness"},
		{"PATCH", "/state", "", `{"brightness":10.5}`, 400, "invalid_type", "brightness"},
		{"PATCH", "/state", "", `{"brightness":256}`, 400, "out_of_range", "brightness"},
		{"PATCH", "/state", "", `{"brightness":-1}`, 400, "out_of_range", "brightness"},
		{"PATCH", "/state", "", `{"target_fps":0}`, 400, "out_of_range", "target_fps"},
		{"PATCH", "/state", "", `{"target_fps":241}`, 400, "out_of_range", "target_fps"},
		{"PATCH", "/state", "", `{"":1}`, 400, "unknown_key", ""},
		{"PATCH", "/state", "", `{"bri":1,"on":1}`, 400, "unknown_key", "bri"},
		{"PATCH", "/state", "", `{"transition_ms":60001}`, 400, "out_of_range", "transition_ms"},
		{"PATCH", "/state", "", `{"transitions":1}`, 400, "invalid_type", "transitions"},
		{"PATCH", "/state", "", `{"transitions":{"x":1}}`, 400, "unknown_key", "transitions.x"},
		{"PATCH", "/state", "", `{"transitions":{"dither":"on"}}`, 400, "invalid_value", "transitions.dither"},
		{"PATCH", "/state", "", `{"transitions":{"interrupt":null}}`, 400, "invalid_type", "transitions.interrupt"},
		{"PATCH", "/state", "", strings.Repeat(" ", 1025), 413, "body_too_large", nil},

		{"GET", "/effects", "", "", 200, "", nil},
		{"GET", "/effects/fire", "", "", 200, "", nil},
		{"GET", "/effects/@", "", "", 404, "not_found", nil},
		{"POST", "/effects", "", "", 405, "method_not_allowed", nil},
		{"PATCH", "/effects/fire", "", `{"transition_ms":60001}`, 400, "out_of_range", "transition_ms"},
		{"PATCH", "/effects/fire", "", `{"transition_ms":"1"}`, 400, "invalid_type", "transition_ms"},
		{"PATCH", "/effects/fire", "", `{"ms":1}`, 400, "unknown_key", "ms"},
		{"PATCH", "/effects/fire", "", `{}`, 200, "", nil},
		{"PATCH", "/effects/@", "", `{"transition_ms":1}`, 404, "not_found", nil},

		{"PATCH", "/segments/0", "", `{"effect":"fire","params":{"cooling":30},"transition_ms":0}`, 200, "", nil},
		{"PATCH", "/segments/0", "", `{"params":{"cooling":3e1,"sparking":100.0}}`, 200, "", nil},
		{"PATCH", "/segments/0", "", `{"effect":"@"}`, 400, "unknown_effect", "effect"},
		{"PATCH", "/segments/0", "", `{"effect":1}`, 400, "invalid_type", "effect"},
		{"PATCH", "/segments/0", "", `{"params":[]}`, 400, "invalid_type", "params"},
		{"PATCH", "/segments/0", "", `{"params":{"cooling":1,"nope":1}}`, 400, "unknown_key", "params.nope"},
		{"PATCH", "/segments/0", "", `{"params":{"cooling":256}}`, 400, "out_of_range", "params.cooling"},
		{"PATCH", "/segments/0", "", `{"params":{"cooling":1.5}}`, 400, "invalid_type", "params.cooling"},
		{"PATCH", "/segments/0", "", `{"params":{"cooling":null}}`, 400, "invalid_type", "params.cooling"},
		{"PATCH", "/segments/0", "", `{"params":{"reverse":1}}`, 400, "invalid_type", "params.reverse"},
		{"PATCH", "/segments/0", "", `{"params":{"palette":"@"}}`, 400, "unknown_palette", "params.palette"},
		{"PATCH", "/segments/0", "", `{"params":{"palette":1}}`, 400, "invalid_type", "params.palette"},
		{"PATCH", "/segments/0", "", `{"param":{}}`, 400, "unknown_key", "param"},
		{"PATCH", "/segments/0", "", strings.Repeat(" ", 2049), 413, "body_too_large", nil},
		{"GET", "/segments/0", "", "", 200, "", nil},
		{"GET", "/segments/1", "", "", 404, "not_found", nil},
		{"PATCH", "/segments/1", "", `{}`, 404, "not_found", nil},

		{"GET", "/palettes", "", "", 200, "", nil},
		{"GET", "/palettes/@", "", "", 404, "not_found", nil},
		{"PUT", "/palettes/@", "", testPalette, 201, "", nil},
		{"PUT", "/palettes/@", "", testPalette, 200, "", nil},
		{"GET", "/palettes/@", "", "", 200, "", nil},
		{"PUT", "/palettes/heat", "", testPalette, 409, "builtin", nil},
		{"PUT", "/palettes/No", "", testPalette, 400, "invalid_slug", nil},
		{"PUT", "/palettes/@", "", `{"name":"x"}`, 400, "invalid_type", "stops"},
		{"PUT", "/palettes/@", "", `{"name":"","stops":[]}`, 400, "invalid_value", "name"},
		{"PUT", "/palettes/@", "", `{"name":"x","stops":[]}`, 400, "out_of_range", "stops"},
		{"PUT", "/palettes/@", "", `{"name":"x","stops":[1]}`, 400, "invalid_type", "stops[0]"},
		{"PUT", "/palettes/@", "", `{"name":"x","stops":[{"at":0}]}`, 400, "invalid_type", "stops[0].color"},
		{"PUT", "/palettes/@", "", `{"name":"x","stops":[{"at":1,"color":"#000000"},{"at":255,"color":"#000000"}]}`, 400, "out_of_range", "stops[0].at"},
		{"PUT", "/palettes/@", "", `{"name":"x","stops":[{"at":0,"color":"#000000"},{"at":9,"color":"#000000"}]}`, 400, "out_of_range", "stops[1].at"},
		{"PUT", "/palettes/@", "", `{"name":"x","stops":[],"slug":"x"}`, 400, "unknown_key", "slug"},
		// Not DELETE /palettes/heat: it deletes a file of the user that a new built-in palette hides.
		{"DELETE", "/palettes/@", "", "", 204, "", nil},
		{"DELETE", "/palettes/@", "", "", 404, "not_found", nil},

		{"GET", "/relays", "", "", 200, "", nil},
		{"GET", "/relays/99", "", "", 404, "not_found", nil},
		{"PATCH", "/relays/99", "", `{"on":true}`, 404, "not_found", nil},

		{"GET", "/presets", "", "", 200, "", nil},
		{"PUT", testPreset, "", "", 201, "", nil},
		{"PUT", testPreset, "", `{"transition_ms":5}`, 200, "", nil},
		{"PUT", testPreset, "", `{"transition_ms":null,"segments":[{"effect":"fire","params":{"cooling":44,"nope":1}}]}`, 200, "", nil},
		{"PUT", testPreset, "", `{"name":"x"}`, 400, "unknown_key", "name"},
		{"PUT", testPreset, "", `{"transition_ms":-1}`, 400, "out_of_range", "transition_ms"},
		{"PUT", testPreset, "", `{"segments":[]}`, 400, "invalid_type", "segments"},
		{"PUT", testPreset, "", `{"segments":[1]}`, 400, "invalid_type", "segments[0]"},
		{"PUT", testPreset, "", `{"segments":[{"effect":"fire"}]}`, 400, "invalid_type", "segments[0].params"},
		{"PUT", testPreset, "", `{"segments":[{"effect":"","params":{}}]}`, 400, "invalid_type", "segments[0].effect"},
		{"PUT", "/presets/" + strings.Repeat("x", 33), "", "", 400, "invalid_name", nil},
		{"PUT", "/presets/a%01", "", "", 400, "invalid_name", nil},
		{"GET", testPreset, "", "", 405, "method_not_allowed", nil},
		{"POST", testPreset, "", "", 405, "method_not_allowed", nil},
		{"POST", testPreset + "/apply", "", `{"transition_ms":0}`, 200, "", nil},
		{"POST", testPreset + "/apply", "", "", 200, "", nil},
		{"POST", testPreset + "/apply", "", `{"x":0}`, 400, "unknown_key", "x"},
		{"PUT", testPreset, "", `{"segments":[{"effect":"@","params":{}}]}`, 200, "", nil},
		{"POST", testPreset + "/apply", "", "", 409, "unknown_effect", "segments[0].effect"},
		{"DELETE", testPreset, "", "", 204, "", nil},
		{"DELETE", testPreset, "", "", 404, "not_found", nil},
		{"POST", testPreset + "/apply", "", "", 404, "not_found", nil},

		// Scripts need the token: see TestScriptContract.
		{"GET", "/effects/@/source", "", "", 404, "not_found", nil},
		{"PUT", "/effects/@", "", "--", 401, "unauthorized", nil},
		{"DELETE", "/effects/@", "", "", 401, "unauthorized", nil},
		{"PUT", "/effects/@/source", "", "--", 405, "method_not_allowed", nil},
		{"GET", "/segments/0/live", "", "", 405, "method_not_allowed", nil},
		{"PUT", "/segments/0/live", "", "--", 401, "unauthorized", nil},
		{"DELETE", "/segments/0/live", "", "", 401, "unauthorized", nil},
	}
	presets, _ := request(t, host, "GET", "/presets", "", "")
	for _, test := range tests {
		t.Run(test.method+" "+test.path+" "+strings.TrimSpace(test.body), func(t *testing.T) {
			test.path, test.body = strings.ReplaceAll(test.path, "@", name), strings.ReplaceAll(test.body, "@", name)
			if presets == http.StatusNotFound && strings.HasPrefix(test.path, "/presets") {
				t.Skip("the firmware of this device has no presets")
			}
			status, body := request(t, host, test.method, test.path, test.auth, test.body)
			if status != test.status {
				t.Fatalf("status %d, want %d: %s", status, test.status, body)
			}
			var answer struct {
				Error map[string]any `json:"error"`
			}
			if status == http.StatusNoContent && body == "" {
				return
			}
			if err := json.Unmarshal([]byte(body), &answer); err != nil {
				t.Fatalf("%v: %s", err, body)
			}
			if test.code == "" {
				return
			}
			if answer.Error["code"] != test.code || answer.Error["key"] != test.key || answer.Error["message"] == "" {
				t.Errorf("got %v, want code %s and key %v", answer.Error, test.code, test.key)
			}
		})
	}

	// The refused ones changed nothing.
	_, got := request(t, host, "GET", "/segments/0", "", "")
	want := `{"effect":"fire","params":{"cooling":44,"sparking":120,"palette":"heat","reverse":false},"error":null}`
	if presets == http.StatusNotFound {
		want = strings.Replace(strings.Replace(want, "44", "30", 1), "120", "100", 1) // from before the preset
	}
	if got != want {
		t.Errorf("the segment is %s, want %s", got, want)
	}
	_, got = request(t, host, "GET", "/state", "", "")
	var state State
	decoder := json.NewDecoder(strings.NewReader(got))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&state); err != nil {
		t.Errorf("the fields of the state are different: %v", err)
	}
	if !state.On || state.Brightness != 12 || state.TargetFPS != 30 || state.Transitions.SwitchMS != 0 || state.Transitions.Dither != "always" {
		t.Errorf("state is %s", got)
	}

	own := New(t).Host()
	for _, path := range []string{"/effects/fire", "/palettes/heat"} {
		_, got := request(t, host, "GET", path, "", "")
		_, want := request(t, own, "GET", path, "", "")
		if got, want := shape(t, got), shape(t, want); !reflect.DeepEqual(got, want) {
			t.Errorf("the fields of %s are %v, want %v", path, got, want)
		}
	}

	_, got = request(t, host, "GET", "/info", "", "")
	fake, _ := json.Marshal(newInfo())
	if want := shape(t, string(fake)); !reflect.DeepEqual(shape(t, got), want) {
		t.Errorf("the fields of /info are %v, want %v", shape(t, got), want)
	}
}

const (
	testPalette = `{"name":"Test","stops":[{"at":0,"color":"#000000"},{"at":255,"color":"#FF8000"}]}`
	testPreset  = "/presets/@%2F%20%C3%A4"
)

// restoreLight puts the segment back at the end. It returns a name that nobody uses, and deletes the
// palette and the preset with it.
func restoreLight(t *testing.T, host string) string {
	t.Helper()
	status, text := request(t, host, "GET", "/segments/0", "", "")
	var segment struct {
		Effect *string         `json:"effect"`
		Params json.RawMessage `json:"params"`
	}
	if err := json.Unmarshal([]byte(text), &segment); err != nil || status != http.StatusOK || segment.Effect == nil {
		t.Fatalf("segment 0 cannot be put back later: %s", text)
	}
	name := fmt.Sprintf("contract-test-%08x", rand.Uint32())
	for _, path := range []string{"/effects", "/palettes", "/presets"} {
		status, list := request(t, host, "GET", path, "", "")
		if status == http.StatusNotFound && path == "/presets" {
			continue // older firmware
		}
		if status != http.StatusOK || strings.Contains(list, name) {
			t.Fatalf("%s cannot be used on this device: %d %s", name, status, list)
		}
	}
	t.Cleanup(func() {
		for _, path := range []string{"/palettes/@", testPreset} {
			path = strings.ReplaceAll(path, "@", name)
			if status, body := request(t, host, "DELETE", path, "", ""); status != http.StatusNoContent && status != http.StatusNotFound {
				t.Errorf("%s was not deleted: %s", path, body)
			}
		}
		back, _ := json.Marshal(segment)
		if status, body := request(t, host, "PATCH", "/segments/0", "", string(back)); status != http.StatusOK {
			t.Errorf("the segment was not put back: %s: %s", back, body)
		}
	})
	return name
}

// shape replaces the values of an object by their types.
func shape(t *testing.T, object string) any {
	t.Helper()
	var value any
	if err := json.Unmarshal([]byte(object), &value); err != nil {
		t.Fatal(err)
	}
	var walk func(any) any
	walk = func(value any) any {
		fields, isObject := value.(map[string]any)
		if !isObject {
			return fmt.Sprintf("%T", value)
		}
		for name := range fields {
			fields[name] = walk(fields[name])
		}
		return fields
	}
	return walk(value)
}

func request(t *testing.T, host, method, path, auth, body string) (int, string) {
	t.Helper()
	header := http.Header{}
	if auth != "" {
		header.Set("Authorization", auth)
	}
	status, header, text := exchange(t, host, method, path, header, body)
	if header.Get("Access-Control-Allow-Origin") != "*" {
		t.Error("no CORS header")
	}
	return status, text
}

// direct is for requests that can have the token of a real device: no proxy sees it. It is used without an
// http.Client, so that nothing follows a redirect.
var direct = &http.Transport{Proxy: nil, MaxConnsPerHost: 1}

// exchange sends one request. The token is never in what it returns or prints.
func exchange(t *testing.T, host, method, path string, header http.Header, body string) (int, http.Header, string) {
	t.Helper()
	secret := strings.TrimPrefix(header.Get("Authorization"), "Bearer ")
	redact := func(text string) string {
		if secret == "" {
			return text
		}
		return strings.ReplaceAll(text, secret, "[hidden]")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second) // also in Cleanup
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, method, "http://"+host+"/api/v1"+path, strings.NewReader(body))
	if err != nil {
		t.Fatal(redact(err.Error()))
	}
	req.Header = header
	answer, err := direct.RoundTrip(req)
	if err != nil {
		t.Fatal(redact(err.Error()))
	}
	defer func() { _ = answer.Body.Close() }()
	text, err := io.ReadAll(io.LimitReader(answer.Body, 1<<20))
	if err != nil {
		t.Fatal(redact(err.Error()))
	}
	if answer.StatusCode >= 300 && answer.StatusCode < 400 {
		t.Fatalf("%s %s: a redirect", method, path)
	}
	return answer.StatusCode, answer.Header, redact(string(text))
}

func TestExchangeKeepsTheToken(t *testing.T) {
	t.Setenv("HTTP_PROXY", "http://127.0.0.1:1")
	if direct.Proxy != nil {
		t.Error("there is a proxy")
	}
	d := New(t)
	d.Next(Answer(http.StatusOK, nil, `{"x":"`+Token+`"}`))
	_, _, text := exchange(t, d.Host(), "GET", "/state", http.Header{"Authorization": {"Bearer " + Token}}, "")
	if text != `{"x":"[hidden]"}` {
		t.Errorf("got %s", text)
	}
}

func TestTokenIsAccepted(t *testing.T) {
	if status, _ := request(t, New(t).Host(), "GET", "/auth", "Bearer "+Token, ""); status != http.StatusNoContent {
		t.Errorf("status %d", status)
	}
}
