package api_test

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/andyshinn/lumicore-cli/internal/api"
	"github.com/andyshinn/lumicore-cli/internal/apitest"
)

// What a client logs, to look for the token in it.
type logged struct{ lines []string }

func (l *logged) add(line string) { l.lines = append(l.lines, line) }

func client(d *apitest.Device, opts api.Options) *api.Client {
	c := api.New(d.Host(), opts)
	api.NoWait(c)
	return c
}

func paths(d *apitest.Device) []string {
	var list []string
	for _, r := range d.Requests() {
		list = append(list, r.Method+" "+r.Path)
	}
	return list
}

func sentToken(d *apitest.Device) bool {
	for _, r := range d.Requests() {
		if r.Header.Get("Authorization") != "" || strings.Contains(fmt.Sprint(r), apitest.Token) {
			return true
		}
	}
	return false
}

func TestTokenOnlyWithAuth(t *testing.T) {
	d := apitest.New(t)
	c := client(d, api.Options{Token: apitest.Token})
	if _, err := c.State(t.Context()); err != nil {
		t.Fatal(err)
	}
	if sentToken(d) {
		t.Error("the token was sent with a request that does not need it")
	}
	if err := c.CheckToken(t.Context()); err != nil {
		t.Fatal(err)
	}
	if !sentToken(d) {
		t.Error("the token was not sent")
	}
}

func TestNoToken(t *testing.T) {
	d := apitest.New(t)
	if err := client(d, api.Options{}).CheckToken(t.Context()); !errors.Is(err, api.ErrNoToken) {
		t.Errorf("got %v", err)
	}
	if n := len(d.Requests()); n != 0 {
		t.Errorf("%d requests were sent", n)
	}
}

func TestIDIsCheckedBeforeTheToken(t *testing.T) {
	d := apitest.New(t)
	c := client(d, api.Options{Token: apitest.Token, ExpectID: "0102a3040abc"})
	for range 2 {
		if err := c.CheckToken(t.Context()); err != nil {
			t.Fatal(err)
		}
	}
	if got, want := paths(d), []string{"GET /info", "GET /auth", "GET /info", "GET /auth"}; !slices.Equal(got, want) {
		t.Errorf("requests %v, want %v", got, want)
	}

	// After a break, something else can be at the address.
	d.Update(func(d *apitest.Device) { d.Info.ID = "ffffffffffff" })
	before := len(d.Requests())
	d.Next(apitest.BreakOff)
	err := c.CheckToken(t.Context())
	var wrong *api.WrongDeviceError
	if !errors.As(err, &wrong) || wrong.Got != "ffffffffffff" {
		t.Fatalf("got %v", err)
	}
	for _, r := range d.Requests()[before+1:] {
		if r.Header.Get("Authorization") != "" {
			t.Error("the token was sent to another device")
		}
	}
}

func TestChangedIDGetsNoToken(t *testing.T) {
	d := apitest.New(t)
	d.Info.ID = "ffffffffffff"
	err := client(d, api.Options{Token: apitest.Token, ExpectID: "0102a3040abc"}).CheckToken(t.Context())
	var wrong *api.WrongDeviceError
	if !errors.As(err, &wrong) {
		t.Errorf("got %v", err)
	}
	if sentToken(d) {
		t.Error("the token was sent")
	}
	if got := paths(d); !slices.Equal(got, []string{"GET /info"}) {
		t.Errorf("requests %v", got)
	}
}

func TestKeepDevice(t *testing.T) {
	for _, first := range []api.Request{{Method: "GET", Path: "/state"}, {Method: "GET", Path: "/info"}, {Method: "GET", Path: "/auth", Auth: true}} {
		d := apitest.New(t)
		c := client(d, api.Options{Token: apitest.Token})
		c.KeepDevice()
		if _, err := c.Do(t.Context(), first); err != nil {
			t.Fatal(err)
		}
		if err := c.CheckToken(t.Context()); err != nil {
			t.Error(err)
		}
		if n := strings.Count(strings.Join(paths(d), " "), "/info"); first.Path == "/info" && n != 2 {
			t.Errorf("%d times /info", n)
		}
		before := len(d.Requests())
		d.Update(func(d *apitest.Device) { d.Info.ID = "ffffffffffff" })
		var wrong *api.WrongDeviceError
		if err := c.CheckToken(t.Context()); !errors.As(err, &wrong) {
			t.Errorf("after %s: got %v", first.Path, err)
		}
		if _, err := c.Config(t.Context()); !errors.As(err, &wrong) {
			t.Errorf("after %s: the config of another device: %v", first.Path, err)
		}
		if _, err := c.State(t.Context()); err != nil { // light control does not mind
			t.Error(err)
		}
		for _, r := range d.Requests()[before:] {
			if r.Header.Get("Authorization") != "" {
				t.Error("another device got the token")
			}
		}
	}
}

// The device that told its id closes the connection, and another one gets the next.
func TestTokenStaysOnTheCheckedConnection(t *testing.T) {
	const info = `"version":"1","firmware":{"build":"b","slot":"s","confirmed":true},"chip":{"model":"m","cores":2},"flash_size":1,` +
		`"heap":{"free":1,"min_free":1},"uptime_s":1,"network":{"connected":true,"ssid":"s","ip":"i","hostname":"h"},` +
		`"light":{"fps":1,"render_us":1,"wire_us":1,"max_late_us":1,"estimated_ma":1,"limited":false}}`
	expected := `{"id":"0102a3040abc",` + info
	closing := http.Header{"Connection": {"close"}}
	put := api.Request{Method: http.MethodPut, Path: "/x", Body: []byte("x"), Auth: true}
	get := api.Request{Method: http.MethodGet, Path: "/auth", Auth: true}

	for _, req := range []api.Request{get, put} {
		d := apitest.New(t)
		d.Info.ID = "ffffffffffff" // of the other one
		d.Next(apitest.Answer(200, closing, expected))
		_, err := client(d, api.Options{Token: apitest.Token, ExpectID: "0102a3040abc"}).Do(t.Context(), req)
		var wrong *api.WrongDeviceError
		if !errors.As(err, &wrong) {
			t.Errorf("%s: got %v", req.Method, err)
		}
		if sentToken(d) {
			t.Errorf("%s: the token was sent to another device", req.Method)
		}

		// If it always closes, there is no way to send it.
		d.Next(slices.Repeat([]apitest.Fault{apitest.Answer(200, closing, expected)}, 4)...)
		_, err = client(d, api.Options{Token: apitest.Token, ExpectID: "0102a3040abc"}).Do(t.Context(), req)
		var network *api.NetworkError
		if !errors.As(err, &network) || network.Unsure {
			t.Errorf("%s: got %v", req.Method, err)
		}
		if sentToken(d) {
			t.Errorf("%s: the token was sent without a check", req.Method)
		}
	}

	// Go itself repeats a GET if a used connection breaks before the answer.
	d := apitest.New(t)
	d.Next(apitest.Pass, apitest.Drop)
	if err := client(d, api.Options{Token: apitest.Token, ExpectID: "0102a3040abc"}).CheckToken(t.Context()); err != nil {
		t.Error(err)
	}
	if got, want := paths(d), []string{"GET /info", "GET /auth", "GET /info", "GET /auth"}; !slices.Equal(got, want) {
		t.Errorf("requests %v, want %v", got, want)
	}
}

// A .local name can have several addresses, and move to another device while its address is remembered.
func TestLocalNameGetsTheTokenOnlyAfterTheCheck(t *testing.T) {
	for name, use := range map[string]func(*testing.T){"system": api.LocalName, "mDNS": func(t *testing.T) { api.LocalNameFromNetwork(t, 0) }} {
		t.Run(name, func(t *testing.T) {
			use(t)
			d := apitest.New(t)
			host := strings.Replace(d.Host(), "127.0.0.1", "lumicore.local", 1)
			c := api.New(host, api.Options{Token: apitest.Token, ExpectID: d.Info.ID})
			if err := c.CheckToken(t.Context()); err != nil {
				t.Fatal(err)
			}

			// The change can have been made when the connection breaks, so it is sent once.
			d.Next(apitest.Pass, apitest.Drop)
			_, err := c.Do(t.Context(), api.Request{Method: http.MethodPut, Path: "/x", Body: []byte("x"), Auth: true})
			var network *api.NetworkError
			if !errors.As(err, &network) || !network.Unsure {
				t.Errorf("got %v", err)
			}

			d.Update(func(d *apitest.Device) { d.Info.ID = "ffffffffffff" })
			var wrong *api.WrongDeviceError
			if err := c.CheckToken(t.Context()); !errors.As(err, &wrong) {
				t.Errorf("got %v", err)
			}
			want := []string{"GET /info", "GET /auth", "GET /info", "PUT /x", "GET /info"}
			if got := paths(d); !slices.Equal(got, want) {
				t.Errorf("requests %v, want %v", got, want)
			}
		})
	}
}

func TestOnlyADeviceGetsTheToken(t *testing.T) {
	for _, id := range []string{"server", "0102A3040ABC", "0102a3040abc0", ""} {
		d := apitest.New(t)
		d.Info.ID = id
		if err := client(d, api.Options{Token: apitest.Token, ExpectID: id}).CheckToken(t.Context()); id != "" && (err == nil || sentToken(d)) {
			t.Errorf("%q: got %v", id, err)
		}
		if _, err := client(d, api.Options{}).Info(t.Context()); err == nil {
			t.Errorf("%q is accepted", id)
		}
	}
	d := apitest.New(t)
	d.Next(apitest.Answer(200, nil, "<html>"))
	var answer *api.AnswerError
	if err := client(d, api.Options{Token: apitest.Token}).CheckToken(t.Context()); !errors.As(err, &answer) {
		t.Errorf("got %v", err)
	}
}

func TestIncompleteState(t *testing.T) {
	const good = `{"on":false,"brightness":0,"target_fps":0,"transitions":{"switch_ms":0,"value_ms":0,"interrupt":"","dither":""},"new":null}`
	bad := []string{
		`{}`, `{"on":true}`, strings.Replace(good, `"on":false`, `"on":null`, 1), strings.Replace(good, `"brightness":0,`, "", 1),
		strings.Replace(good, `"value_ms":0,`, "", 1), strings.Replace(good, `"switch_ms":0`, `"switch_ms":"0"`, 1),
	}
	on := true
	for _, body := range append(bad, good) {
		d := apitest.New(t)
		d.Next(apitest.Answer(200, nil, body), apitest.Answer(200, nil, body))
		_, getErr := client(d, api.Options{}).State(t.Context())
		_, patchErr := client(d, api.Options{}).PatchState(t.Context(), api.StatePatch{On: &on})
		for _, err := range []error{getErr, patchErr} {
			var answer *api.AnswerError
			if errors.As(err, &answer) == (body == good) {
				t.Errorf("%s: got %v", body, err)
			}
		}
	}
}

func TestRedirectIsRefused(t *testing.T) {
	for _, status := range []int{301, 302, 303, 307, 308} {
		d, other := apitest.New(t), apitest.New(t)
		d.Next(apitest.Answer(status, http.Header{"Location": {"http://" + other.Host() + "/api/v1/auth"}}, ""))
		err := client(d, api.Options{Token: apitest.Token}).CheckToken(t.Context())
		var answer *api.AnswerError
		if !errors.As(err, &answer) || answer.Code != "redirect" {
			t.Errorf("%d: got %v", status, err)
		}
		if n := len(other.Requests()); n != 0 {
			t.Errorf("%d: it was followed", status)
		}
	}
}

func TestProxyIsIgnored(t *testing.T) {
	// Checked like this because Go never uses a proxy for localhost, and reads HTTP_PROXY only once.
	if api.UsesProxy(client(apitest.New(t), api.Options{})) {
		t.Error("a proxy would see the token")
	}
}

func TestTokenIsNeverInErrorsOrTheLog(t *testing.T) {
	d := apitest.New(t)
	var log logged
	c := client(d, api.Options{Token: apitest.Token, Log: log.add})
	d.Next(apitest.Answer(400, nil, `{"error":{"code":"x","message":"bad `+apitest.Token+`","key":"`+apitest.Token+`"}}`))
	err := c.CheckToken(t.Context())
	if err == nil || strings.Contains(fmt.Sprintf("%v %+v %#v", err, err, err), apitest.Token) {
		t.Errorf("got %v", err)
	}
	// Go quotes these in its errors.
	for _, raw := range []string{
		"HTTP/1.1 302 Found\r\nLocation: http://%zz" + apitest.Token + "\r\nContent-Length: 0\r\n\r\n",
		"HTTP/1.1 " + apitest.Token + "\r\n\r\n",
		apitest.Token + "\r\n\r\n",
		"HTTP/1.1 200 OK\r\n" + apitest.Token + "\r\n\r\n",
		"HTTP/1.1 200 OK\r\nContent-Length: " + apitest.Token + "\r\n\r\n",
	} {
		d.Next(slices.Repeat([]apitest.Fault{apitest.Raw(raw)}, 4)...)
		if err := c.CheckToken(t.Context()); err == nil || strings.Contains(fmt.Sprintf("%v %+v %#v", err, err, err), apitest.Token) {
			t.Errorf("%q: got %v", raw, err)
		}
		d.Update(func(d *apitest.Device) { d.ClearFaults() })
	}
	d.Stop()
	if err := c.CheckToken(t.Context()); err == nil || strings.Contains(err.Error(), apitest.Token) {
		t.Errorf("got %v", err)
	}
	if len(log.lines) == 0 || strings.Contains(strings.Join(log.lines, "\n"), apitest.Token) {
		t.Errorf("log: %q", log.lines)
	}
}

func TestBusyIsTriedAgain(t *testing.T) {
	d := apitest.New(t)
	on := false
	d.Next(apitest.Busy, apitest.Busy, apitest.Busy)
	state, err := client(d, api.Options{}).PatchState(t.Context(), api.StatePatch{On: &on})
	if err != nil || state.Value.On {
		t.Fatalf("got %v, %v", state.Value, err)
	}
	if n := len(d.Requests()); n != 4 {
		t.Errorf("%d requests", n)
	}

	d.Next(apitest.Busy, apitest.Busy, apitest.Busy, apitest.Busy)
	_, err = client(d, api.Options{}).State(t.Context())
	var refused *api.Error
	if !errors.As(err, &refused) || refused.Code != "busy" {
		t.Errorf("got %v", err)
	}
}

func TestOnceIsNotTriedAgain(t *testing.T) {
	d := apitest.New(t)
	for _, fault := range []apitest.Fault{apitest.Busy, apitest.Drop} {
		before := len(d.Requests())
		d.Next(fault)
		_, err := client(d, api.Options{}).Do(t.Context(), api.Request{Method: http.MethodGet, Path: "/state", Once: true})
		if n := len(d.Requests()) - before; err == nil || n != 1 {
			t.Errorf("%d requests, %v", n, err)
		}
	}
}

func TestOtherErrorsAreNotTriedAgain(t *testing.T) {
	d := apitest.New(t)
	d.Next(apitest.Answer(503, nil, `{"error":{"code":"not_confirmed","message":"wait"}}`))
	if _, err := client(d, api.Options{}).State(t.Context()); err == nil {
		t.Error("no error")
	}
	if n := len(d.Requests()); n != 1 {
		t.Errorf("%d requests", n)
	}
}

func TestBrokenConnection(t *testing.T) {
	d := apitest.New(t)
	d.Next(apitest.BreakOff)
	if _, err := client(d, api.Options{}).State(t.Context()); err != nil {
		t.Errorf("a read was not tried again: %v", err)
	}

	before := len(d.Requests())
	d.Next(apitest.BreakOff)
	on := true
	_, err := client(d, api.Options{}).PatchState(t.Context(), api.StatePatch{On: &on})
	var network *api.NetworkError
	if !errors.As(err, &network) || !network.Connected || !network.Unsure {
		t.Errorf("got %#v", err)
	}
	if n := len(d.Requests()) - before; n != 1 {
		t.Errorf("a change was sent %d times", n)
	}
}

func TestUnreachable(t *testing.T) {
	d := apitest.New(t)
	d.Stop()
	on := true
	_, err := client(d, api.Options{}).PatchState(t.Context(), api.StatePatch{On: &on})
	var network *api.NetworkError
	if !errors.As(err, &network) || network.Connected || network.Unsure {
		t.Errorf("got %#v", err)
	}
}

// The time for the answer does not include finding the address.
func TestSlowNameIsNotATimeout(t *testing.T) {
	api.LocalNameFromNetwork(t, 300*time.Millisecond)
	d := apitest.New(t)
	_, port, _ := strings.Cut(d.Host(), ":")
	c := api.New("lumicore.local:"+port, api.Options{})
	if _, err := c.Do(t.Context(), api.Request{Method: "GET", Path: "/state", Timeout: 200 * time.Millisecond}); err != nil {
		t.Error(err)
	}
}

// The headers are there in time, and the rest is not.
func TestTimeoutInTheAnswer(t *testing.T) {
	d := apitest.New(t)
	d.Next(func(w http.ResponseWriter, _ apitest.Request) bool {
		w.WriteHeader(http.StatusOK)
		w.(http.Flusher).Flush()
		time.Sleep(300 * time.Millisecond)
		return true
	})
	_, err := client(d, api.Options{}).Do(t.Context(), api.Request{Method: "GET", Path: "/state", Timeout: 50 * time.Millisecond})
	var network *api.NetworkError
	if !errors.As(err, &network) || !network.Timeout {
		t.Errorf("got %v", err)
	}
}

func TestTimeout(t *testing.T) {
	d := apitest.New(t)
	d.Next(func(http.ResponseWriter, apitest.Request) bool { time.Sleep(300 * time.Millisecond); return true })
	_, err := client(d, api.Options{}).Do(t.Context(), api.Request{Method: "GET", Path: "/state", Timeout: 50 * time.Millisecond})
	var network *api.NetworkError
	if !errors.As(err, &network) || !network.Timeout {
		t.Errorf("got %v", err)
	}
	if n := len(d.Requests()); n != 1 {
		t.Errorf("%d requests", n)
	}
}

func TestCancelled(t *testing.T) {
	d := apitest.New(t)
	ctx, cancel := context.WithCancel(t.Context())
	d.Next(func(http.ResponseWriter, apitest.Request) bool {
		cancel()
		time.Sleep(50 * time.Millisecond)
		return true
	})
	if _, err := client(d, api.Options{}).State(ctx); !errors.Is(err, context.Canceled) {
		t.Errorf("got %v", err)
	}
}

func TestAnswerOfSomethingElse(t *testing.T) {
	for _, body := range []string{"<html>", "", "[]", "null", `"x"`, `{"id":1}`} {
		d := apitest.New(t)
		d.Next(apitest.Answer(200, nil, body))
		_, err := client(d, api.Options{}).Info(t.Context())
		var answer *api.AnswerError
		if !errors.As(err, &answer) || answer.Code != "bad_answer" {
			t.Errorf("%q: got %v", body, err)
		}
	}
	d := apitest.New(t)
	d.Next(apitest.Answer(500, nil, "<html>"))
	_, err := client(d, api.Options{}).Info(t.Context())
	var refused *api.Error
	if !errors.As(err, &refused) || refused.Code != "http_500" {
		t.Errorf("got %v", err)
	}
}

func TestUnknownFieldsAreKept(t *testing.T) {
	d := apitest.New(t)
	d.Next(apitest.Answer(200, nil, `{"on":true,"brightness":1,"target_fps":1,"transitions":{"switch_ms":1,"value_ms":1,"interrupt":"cut","dither":"off"},"new":[1.50]}`))
	state, err := client(d, api.Options{}).State(t.Context())
	if err != nil || !strings.Contains(string(state.Raw), `"new":[1.50]`) {
		t.Errorf("got %s, %v", state.Raw, err)
	}
}

func TestParseHost(t *testing.T) {
	good := map[string]string{
		"lumicore.local":        "lumicore.local",
		" 192.0.2.1 ":           "192.0.2.1",
		"http://192.0.2.1/":     "192.0.2.1",
		"192.0.2.1:80":          "192.0.2.1",
		"HTTP://lumicore:8080/": "lumicore:8080",
		"2001:db8::1":           "[2001:db8::1]",
		"[2001:db8::1]:8080":    "[2001:db8::1]:8080",
		"[fe80::1%en0]":         "[fe80::1%en0]",
	}
	for text, want := range good {
		if got, err := api.ParseHost(text); err != nil || got != want {
			t.Errorf("%q: got %q, %v, want %q", text, got, err, want)
		}
	}
	for _, text := range []string{
		"", "http://", "https://lumicore.local", "a/b", "user:pass@lumicore", "user@lumicore", "lumicore:0",
		"lumicore:x", "lumicore:99999", ":80", "a b", "a?b", "a#b", "a\nb", "[lumicore]", "[::1", "-a", "[]",
	} {
		if got, err := api.ParseHost(text); err == nil {
			t.Errorf("%q: got %q, want an error", text, got)
		}
	}
}

func TestParseToken(t *testing.T) {
	if _, err := api.ParseToken(apitest.Token); err != nil {
		t.Error(err)
	}
	for _, text := range []string{"", "secret secret", "secret\r\nX: y", "secré", strings.Repeat("s", 81)} {
		if _, err := api.ParseToken(text); err == nil || strings.Contains(err.Error(), "secr") {
			t.Errorf("%q: got %v", text, err)
		}
	}
	token := api.Token(apitest.Token)
	if text := fmt.Sprintf("%v %s %q %#v %+v", token, token, token, token, struct{ T api.Token }{token}); strings.Contains(text, apitest.Token) {
		t.Errorf("it prints as %s", text)
	}
}

func TestPath(t *testing.T) {
	if got, want := api.Path("presets", "a/b c+ä%", "apply"), "/presets/a%2Fb%20c+%C3%A4%25/apply"; got != want {
		t.Errorf("got %s, want %s", got, want)
	}
	d := apitest.New(t)
	_, _ = client(d, api.Options{}).Do(t.Context(), api.Request{Method: "GET", Path: api.Path("presets", "a/b c")})
	if got := paths(d); got[0] != "GET /presets/a%2Fb%20c" {
		t.Errorf("sent %v", got)
	}
}

func TestInfoWithinKeepsItsTimeout(t *testing.T) {
	d := apitest.New(t)
	d.Next(func(http.ResponseWriter, apitest.Request) bool { time.Sleep(300 * time.Millisecond); return true })
	c := client(d, api.Options{})
	c.KeepDevice() // so the check of the device is the request itself
	_, err := c.InfoWithin(t.Context(), 50*time.Millisecond)
	var network *api.NetworkError
	if !errors.As(err, &network) || !network.Timeout {
		t.Errorf("got %v", err)
	}
}
