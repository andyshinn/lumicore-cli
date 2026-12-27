package apitest

import (
	"encoding/json"
	"net/http"
	"os"
	"slices"
	"strings"
	"testing"
	"time"
)

// Scripts that a real device and the fake one judge in the same way: Lua for one, comments for the other.
const (
	liveGood    = "effect { name = \"Live\", version = 1 }\nfunction render(ctx, p) end\n"
	liveRefused = "effect {\n-- refused: 3: unexpected symbol\n= }\n"
	liveFails   = "effect { name = \"Live\", version = 1 }\nfunction render(ctx, p)\n  nothing()\nend\n-- fails: 3: attempt to call a nil value\n"
)

// TestScriptContract is TestContract for scripts, which need the token. With LUMICORE_TEST_HOST it needs
// LUMICORE_TOKEN too. On a real device it stores one script for a moment and deletes it.
func TestScriptContract(t *testing.T) {
	host, token := os.Getenv("LUMICORE_TEST_HOST"), os.Getenv("LUMICORE_TOKEN")
	switch {
	case host == "":
		host, token = New(t).Host(), Token
	case token == "":
		t.Skip("LUMICORE_TOKEN is not set")
	}
	const slug = "cli-contract-test"
	auth := "Bearer " + token
	send := func(method, path, body string, status int, code string, line int) map[string]any {
		t.Helper()
		got, text := request(t, host, method, path, auth, body)
		answer := map[string]any{}
		if text != "" && !strings.HasSuffix(path, "/source") {
			if err := json.Unmarshal([]byte(text), &answer); err != nil {
				t.Fatalf("%v: %s", err, text)
			}
		}
		failed, _ := answer["error"].(map[string]any)
		gotLine, _ := failed["line"].(float64)
		if got != status || (code != "" && (failed["code"] != code || int(gotLine) != line)) {
			t.Errorf("%s %s: got %d %s, want %d %s and line %d", method, path, got, text, status, code, line)
		}
		return answer
	}
	fields := func(answer map[string]any, want ...string) {
		t.Helper()
		var got []string
		for name := range answer {
			got = append(got, name)
		}
		slices.Sort(got)
		slices.Sort(want)
		if !slices.Equal(got, want) {
			t.Errorf("the fields are %v, want %v", got, want)
		}
	}

	path := "/effects/" + slug
	if status, _ := request(t, host, "GET", path+"/source", "", ""); status != http.StatusNotFound {
		t.Fatalf("there is a script %s already", slug)
	}
	t.Cleanup(func() { request(t, host, "DELETE", path, auth, "") })
	fields(send("PUT", path, liveGood, 201, "", 0), "slug", "builtin", "name", "version", "hash")
	if got := send("PUT", path, liveGood, 200, "", 0); got["hash"] != ScriptHash(liveGood) || got["name"] != "Live" {
		t.Errorf("got %v", got)
	}
	if _, source := request(t, host, "GET", path+"/source", "", ""); source != liveGood {
		t.Errorf("the source is %q", source)
	}
	send("PUT", path, liveRefused, 400, "script_error", 3)
	send("PUT", path, "", 400, "empty_body", 0)
	send("PUT", path, strings.Repeat("-", 8001), 413, "body_too_large", 0)
	send("PUT", "/effects/Not-A-Slug", liveGood, 400, "invalid_slug", 0)
	send("PUT", "/effects/fire", liveGood, 409, "builtin", 0)
	send("DELETE", "/effects/fire", "", 409, "builtin", 0)
	send("DELETE", path, "", 204, "", 0)
	send("DELETE", path, "", 404, "not_found", 0)

	const live = "/segments/0/live"
	t.Cleanup(func() { request(t, host, "DELETE", live, auth, "") })
	before := send("GET", "/segments/0", "", 200, "", 0)
	fields(before, "effect", "params", "error")
	send("DELETE", live, "", 204, "", 0) // also without one
	send("PUT", live, liveRefused, 400, "script_error", 3)
	send("PUT", live, "", 400, "empty_body", 0)
	send("PUT", "/segments/9/live", liveGood, 404, "not_found", 0)
	fields(send("GET", "/segments/0", "", 200, "", 0), "effect", "params", "error")

	for range 2 { // the second one keeps it
		now := send("PUT", live, liveGood, 200, "", 0)
		fields(now, "effect", "params", "error", "live", "hash")
		if now["effect"] != nil || now["live"] != true || now["hash"] != ScriptHash(liveGood) {
			t.Errorf("got %v", now)
		}
	}
	send("PUT", live, liveRefused, 400, "script_error", 3)
	if now := send("GET", "/segments/0", "", 200, "", 0); now["live"] != true || now["hash"] != ScriptHash(liveGood) {
		t.Errorf("a refused version has stopped the one before: %v", now)
	}

	send("PUT", live, liveFails, 200, "", 0)
	var now map[string]any
	for range 30 {
		if now = send("GET", "/segments/0", "", 200, "", 0); now["live"] == false {
			break
		}
		time.Sleep(100 * time.Millisecond)
	}
	fields(now, "effect", "params", "error", "live", "hash", "live_error")
	text, _ := now["live_error"].(string)
	if now["effect"] != before["effect"] || now["hash"] != ScriptHash(liveFails) || !strings.HasPrefix(text, "live:3: ") {
		t.Errorf("got %v", now)
	}
	send("PUT", live, liveFails, 400, "script_error", 3)
	send("DELETE", live, "", 204, "", 0)
	fields(send("GET", "/segments/0", "", 200, "", 0), "effect", "params", "error")
}
