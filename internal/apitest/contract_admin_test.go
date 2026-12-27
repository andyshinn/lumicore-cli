package apitest

import (
	"encoding/json"
	"io"
	"maps"
	"net/http"
	"os"
	"reflect"
	"strings"
	"testing"
)

// TestAdminContract is TestContract for the config, restart and update. With a real device it needs
// LUMICORE_TOKEN for most of it. Everything that is sent is refused, or the config that the device has.
func TestAdminContract(t *testing.T) {
	host, token := os.Getenv("LUMICORE_TEST_HOST"), os.Getenv("LUMICORE_TOKEN")
	if host == "" {
		host, token = New(t).Host(), Token
	}
	send := func(method, path, token string, header map[string]string, body string) (int, http.Header, string) {
		t.Helper()
		req, err := http.NewRequest(method, "http://"+host+"/api/v1"+path, strings.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		for name, value := range header {
			req.Header[name] = []string{value}
		}
		if token != "" {
			req.Header.Set("Authorization", "Bearer "+token)
		}
		answer, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = answer.Body.Close() }()
		text, err := io.ReadAll(answer.Body)
		if err != nil {
			t.Fatal(err)
		}
		return answer.StatusCode, answer.Header, string(text)
	}

	status, header, original := send("GET", "/config", "", nil, "")
	tag := header.Get("ETag")
	if status != http.StatusOK || header.Get("Access-Control-Expose-Headers") != "ETag" {
		t.Fatalf("status %d, %v", status, header)
	}
	var config Config
	decoder := json.NewDecoder(strings.NewReader(original))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&config); err != nil {
		t.Fatalf("the fields of the config are different: %v", err)
	}
	if again, _ := json.Marshal(config); string(again) != original || etag(config) != tag {
		t.Errorf("the config is %s with %s, want %s with %s", original, tag, again, etag(config))
	}

	// with returns the config with some fields changed. nil removes one.
	with := func(change map[string]any) string {
		var fields map[string]any
		_ = json.Unmarshal([]byte(original), &fields)
		maps.Copy(fields, change)
		for name, value := range change {
			if value == nil {
				delete(fields, name)
			}
		}
		text, _ := json.Marshal(fields)
		return string(text)
	}
	relay := func(fields string) string {
		return with(map[string]any{"relays": json.RawMessage(`[{` + fields + `}]`)})
	}
	match := func(tag string) map[string]string { return map[string]string{"If-Match": tag} }
	tests := []struct {
		name, method, path string
		header             map[string]string
		body               string
		status             int
		code               string
		key                any
	}{
		{"same", "PUT", "/config", match(tag), original, 200, "", nil},
		{"list", "PUT", "/config", match(`"x", ` + tag), original, 200, "", nil},
		{"any", "PUT", "/config", match("*"), original, 200, "", nil},
		{"no tag", "PUT", "/config", nil, original, 200, "", nil},
		{"kept", "PUT", "/config", match(tag), with(map[string]any{"mdns_enabled": nil, "channel_ma": nil}), 200, "", nil},
		{"old", "PUT", "/config", match(`"0123456789abcdef"`), original, 412, "config_changed", nil},
		{"weak", "PUT", "/config", match("W/" + tag), original, 412, "config_changed", nil},
		{"empty tag", "PUT", "/config", match(""), original, 412, "config_changed", nil},
		{"bad and old", "PUT", "/config", match(`"x"`), with(map[string]any{"led_count": 0}), 400, "out_of_range", "led_count"},
		{"missing", "PUT", "/config", nil, with(map[string]any{"led_count": nil}), 400, "missing_key", "led_count"},
		{"unknown", "PUT", "/config", nil, with(map[string]any{"leds": 1}), 400, "unknown_key", "leds"},
		{"type", "PUT", "/config", nil, with(map[string]any{"led_count": "60"}), 400, "invalid_type", "led_count"},
		{"text", "PUT", "/config", nil, with(map[string]any{"hostname": 1}), 400, "invalid_type", "hostname"},
		{"name", "PUT", "/config", nil, with(map[string]any{"device_name": ""}), 400, "invalid_value", "device_name"},
		{"hostname", "PUT", "/config", nil, with(map[string]any{"hostname": "a b"}), 400, "invalid_value", "hostname"},
		{"pixel type", "PUT", "/config", nil, with(map[string]any{"pixel_type": "x"}), 400, "invalid_value", "pixel_type"},
		{"white", "PUT", "/config", nil, with(map[string]any{"white_position": "x"}), 400, "invalid_value", "white_position"},
		{"pin", "PUT", "/config", nil, with(map[string]any{"data_pin": 6}), 400, "invalid_value", "data_pin"},
		{"relays", "PUT", "/config", nil, with(map[string]any{"relays": 1}), 400, "invalid_type", "relays"},
		{"relay", "PUT", "/config", nil, with(map[string]any{"relays": []int{1}}), 400, "invalid_type", "relays[0]"},
		{"relay pin", "PUT", "/config", nil, relay(`"name":"x"`), 400, "missing_key", "relays[0].pin"},
		{"relay flash", "PUT", "/config", nil, relay(`"name":"x","pin":6`), 400, "invalid_value", "relays[0].pin"},
		{"relay mode", "PUT", "/config", nil, relay(`"name":"x","pin":13,"settle_ms":1`), 400, "wrong_mode", "relays[0].settle_ms"},
		{"relay key", "PUT", "/config", nil, relay(`"name":"x","pin":13,"x":1`), 400, "unknown_key", "relays[0].x"},
		{"empty", "PUT", "/config", nil, "", 400, "empty_body", nil},
		{"long", "PUT", "/config", nil, strings.Repeat(" ", 4097), 413, "body_too_large", nil},
		{"no image", "POST", "/ota", nil, "", 400, "empty_body", nil},
		{"text", "POST", "/ota", nil, "not firmware", 400, "not_firmware", nil},
	}
	for _, test := range tests {
		t.Run(test.path+" "+test.name, func(t *testing.T) {
			if status, _, body := send(test.method, test.path, "", test.header, test.body); status != 401 {
				t.Errorf("without a token: %d %s", status, body)
			}
			if token == "" {
				t.Skip("LUMICORE_TOKEN is not set")
			}
			status, header, body := send(test.method, test.path, token, test.header, test.body)
			var answer struct {
				Error  map[string]any  `json:"error"`
				Config json.RawMessage `json:"config"`
			}
			if err := json.Unmarshal([]byte(body), &answer); err != nil || status != test.status {
				t.Fatalf("status %d, want %d: %s", status, test.status, body)
			}
			if test.code == "" {
				if string(answer.Config) != original || header.Get("ETag") != tag {
					t.Errorf("got %s with %s", body, header.Get("ETag"))
				}
			} else if answer.Error["code"] != test.code || !reflect.DeepEqual(answer.Error["key"], test.key) {
				t.Errorf("got %v, want %s and %v", answer.Error, test.code, test.key)
			}
		})
	}
	for _, path := range []string{"/restart", "/ota"} {
		if status, _, _ := send("GET", path, "", nil, ""); status != http.StatusMethodNotAllowed {
			t.Errorf("GET %s: %d", path, status)
		}
	}
	if status, _, body := send("POST", "/restart", "", nil, ""); status != http.StatusUnauthorized {
		t.Errorf("restart without a token: %d %s", status, body)
	}
}
