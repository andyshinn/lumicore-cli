package apitest

import (
	"context"
	"encoding/json"
	"io"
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
	_, original := request(t, host, "GET", "/state", "", "")
	t.Cleanup(func() {
		if status, _ := request(t, host, "PATCH", "/state", "", original); status != http.StatusOK {
			t.Errorf("the state was not put back: %s", original)
		}
	})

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
		{"GET", "/effects/nope/source", "", "", 404, "not_found", nil},
		{"PUT", "/effects/x", "", "--", 401, "unauthorized", nil},
		{"DELETE", "/effects/x", "", "", 401, "unauthorized", nil},
		{"GET", "/segments/0", "", "", 200, "", nil},
		{"GET", "/segments/9", "", "", 404, "not_found", nil},
		{"GET", "/segments/0/live", "", "", 405, "method_not_allowed", nil},
		{"PUT", "/segments/0/live", "", "--", 401, "unauthorized", nil},
		{"DELETE", "/segments/0/live", "", "", 401, "unauthorized", nil},
	}
	for _, test := range tests {
		t.Run(test.method+" "+test.path+" "+strings.TrimSpace(test.body), func(t *testing.T) {
			status, body := request(t, host, test.method, test.path, test.auth, test.body)
			if status != test.status {
				t.Fatalf("status %d, want %d: %s", status, test.status, body)
			}
			var answer struct {
				Error map[string]any `json:"error"`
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
	_, got := request(t, host, "GET", "/state", "", "")
	var state State
	decoder := json.NewDecoder(strings.NewReader(got))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&state); err != nil {
		t.Errorf("the fields of the state are different: %v", err)
	}
	if !state.On || state.Brightness != 12 || state.TargetFPS != 30 || state.Transitions.SwitchMS != 0 || state.Transitions.Dither != "always" {
		t.Errorf("state is %s", got)
	}

	_, got = request(t, host, "GET", "/info", "", "")
	fake, _ := json.Marshal(newInfo())
	if want := shape(t, string(fake)); !reflect.DeepEqual(shape(t, got), want) {
		t.Errorf("the fields of /info are %v, want %v", shape(t, got), want)
	}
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
			return reflect.TypeOf(value).String()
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
