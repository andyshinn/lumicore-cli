package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/andyshinn/lumicore-cli/internal/apitest"
	"github.com/andyshinn/lumicore-cli/internal/output"
	"github.com/andyshinn/lumicore-cli/internal/release/releasetest"
	"github.com/andyshinn/lumicore-cli/internal/serial"
	"github.com/andyshinn/lumicore-cli/internal/usbtest"
)

// board is a session with a board on USB, and without a host.
func board(t *testing.T) (*session, *usbtest.Board) {
	t.Helper()
	s, b := newSession(t), usbtest.New()
	s.usb = USB{Ports: b.Ports, Open: b.Open, Flash: b.Loader}
	return s, b
}

func TestUSBList(t *testing.T) {
	s, _ := board(t)
	s.golden(nil, "usb_list", "usb", "list")
	s.usb.Ports = func() ([]serial.Port, error) {
		return []serial.Port{{Name: "COM3", VID: "1a86", PID: "7523", Product: "USB-SERIAL CH340"}, {Name: "COM10"}}, nil
	}
	s.golden(nil, "usb_list_ids", "usb", "list")
	s.usb.Ports = func() ([]serial.Port, error) { return nil, nil }
	s.golden(nil, "usb_list_empty", "usb", "list")
}

func TestUSBChoosesThePort(t *testing.T) {
	s, b := board(t)
	if r := s.must("usb", "token"); !strings.Contains(r.err, "Using the port "+usbtest.Port) {
		t.Errorf("got %+v", r)
	}
	s.usb.Ports = func() ([]serial.Port, error) { return nil, nil }
	s.fails(output.ExitUnreachable, "port_not_found", "usb", "token")
	s.usb.Ports = func() ([]serial.Port, error) { return []serial.Port{{Name: "a"}, {Name: "b"}}, nil }
	if r := s.fails(output.ExitUsage, "several_ports", "usb", "token"); !strings.Contains(r.err, "a, b") {
		t.Errorf("got %s", r.err)
	}
	s.must("usb", "token", "--port", usbtest.Port)
	s.env["LUMICORE_PORT"] = usbtest.Port
	s.must("usb", "token")
	s.fails(output.ExitUnreachable, "port_not_found", "usb", "token", "--port", "nope")
	steps := b.Did()
	for _, option := range []string{"--host", "--profile", "--token-file"} {
		for _, command := range []string{"list", "flash", "wifi", "token", "log", "setup"} {
			s.fails(output.ExitUsage, "usage", "usb", command, option, "x")
		}
	}
	if b.Did() != steps {
		t.Errorf("the board was used: %s", b.Did())
	}
}

func TestUSBToken(t *testing.T) {
	s, b := board(t)
	s.golden(nil, "usb_token", "usb", "token")
	b.Token = ""
	// Not the real wait of 30 s.
	ctx, cancel := context.WithTimeout(t.Context(), 100*time.Millisecond)
	defer cancel()
	var out, err bytes.Buffer
	if exit := Main(ctx, []string{"usb", "token"}, s.streams(&out, &err)); exit == 0 || out.Len() != 0 {
		t.Errorf("got %d, %s", exit, out.String())
	}

	s, b = board(t)
	b.Say("\nI (90000) main: API token: " + usbtest.Token + "\r\n")
	if r := s.must("usb", "token", "--no-reset"); r.out != usbtest.Token+"\n" || strings.Contains(b.Did(), "reset") {
		t.Errorf("got %+v, %s", r, b.Did())
	}
}

// showLog runs "usb log" for a moment.
func showLog(t *testing.T, s *session, args ...string) string {
	t.Helper()
	ctx, cancel := context.WithCancel(t.Context())
	time.AfterFunc(300*time.Millisecond, cancel)
	var out, err bytes.Buffer
	if exit := Main(ctx, append([]string{"usb", "log"}, args...), s.streams(&out, &err)); exit != output.ExitInterrupted {
		t.Errorf("exit code %d: %s", exit, err.String())
	}
	return out.String()
}

func TestUSBLog(t *testing.T) {
	s, b := board(t)
	compare(t, "usb_log", showLog(t, s, "--reset"))
	if got := b.Did(); got != "open, reset" {
		t.Errorf("steps: %s", got)
	}
	if got := showLog(t, s, "--reset", "--show-token"); !strings.Contains(got, "API token: "+usbtest.Token+"\n") {
		t.Errorf("got %s", got)
	}
	b.Say("\none\r\n\nIMPROV\x01\x01\x01\x04\xe4\ntwo \x1b[31m\r\n")
	if got := showLog(t, s, "--json"); got != `{"line":"one"}`+"\n"+`{"line":"two \u001b[31m"}`+"\n" {
		t.Errorf("got %q", got)
	}
}

func TestUSBWifi(t *testing.T) {
	s, b := board(t)
	s.env["LUMICORE_WIFI_PASSWORD"] = b.Password
	s.golden(nil, "usb_wifi", "usb", "wifi", "--ssid", "Example")

	s, b = board(t)
	s.input = b.Password + "\r\nmore"
	s.must("usb", "wifi", "--ssid", "Example")
	s.input = "wrong\n"
	r := s.fails(output.ExitRefused, "wifi_failed", "usb", "wifi", "--ssid", "Example")
	if strings.Contains(r.err, "wrong") {
		t.Errorf("shows the password: %s", r.err)
	}
	s.input = "\n" // no password
	s.must("usb", "wifi", "--ssid", "Café \x1b[31m")
	steps := b.Did()
	s.input = ""
	s.fails(output.ExitUsage, "usage", "usb", "wifi", "--ssid", "Example")
	s.fails(output.ExitUsage, "usage", "usb", "wifi")
	if b.Did() != steps {
		t.Errorf("the board was used: %s", b.Did())
	}
	b.Firmware = "WLED"
	s.input = "x\n"
	s.fails(output.ExitError, "wrong_firmware", "usb", "wifi", "--ssid", "Example")
	b.Firmware, b.Host = "Lumicore", "exa mple"
	s.input = b.Password + "\n"
	s.fails(output.ExitError, "bad_answer", "usb", "wifi", "--ssid", "Example")
}

func TestUSBWifiAsks(t *testing.T) {
	s, b := board(t)
	s.terminal, s.input, s.secret = true, "0\n1\n", b.Password
	r := s.must("usb", "wifi")
	compare(t, "usb_wifi_asks", r.err+r.out)
	if got := b.Did(); got != "open, join Example" { // 0 is not in the list
		t.Errorf("steps: %s", got)
	}

	s, b = board(t)
	s.terminal, s.input, s.secret = true, "Nope\nExample\n", b.Password
	r = s.must("usb", "wifi")
	compare(t, "usb_wifi_again", r.err+r.out)
	if got := b.Did(); got != "open, join Nope, join Example" {
		t.Errorf("steps: %s", got)
	}

	s, b = board(t)
	s.terminal, s.input, s.secret = true, "2\n", "not asked for"
	s.must("usb", "wifi")
	if got := b.Did(); !strings.HasSuffix(got, "join Café \x1b[31m") {
		t.Errorf("steps: %s", got)
	}

	s, b = board(t)
	s.terminal, s.secret = true, "wrong"
	if r := s.run("usb", "wifi", "--ssid", "Example"); r.exit != output.ExitRefused || strings.Contains(r.err, "wrong ") {
		t.Errorf("got %+v", r)
	}
	if got := strings.Count(b.Did(), "join Example"); got != 3 {
		t.Errorf("%d tries", got)
	}
}

func TestUSBFlash(t *testing.T) {
	folder := usbtest.Release(t, nil)
	s, b := board(t)
	r := s.must("usb", "flash", "--keep", "--dir", folder, "--json")
	compare(t, "usb_flash", r.out+r.err)
	if strings.Contains(b.Did(), "erase") || !strings.HasSuffix(b.Did(), "start") {
		t.Errorf("steps: %s", b.Did())
	}

	s, b = board(t)
	r = s.must("usb", "flash", "--erase", "--yes", "--dir", folder)
	compare(t, "usb_flash_erase", r.err+r.out)
	if !strings.HasPrefix(b.Did(), "loader, erase, write") {
		t.Errorf("steps: %s", b.Did())
	}
}

func TestUSBFlashAsksFirst(t *testing.T) {
	folder := usbtest.Release(t, nil)
	s, b := board(t)
	s.fails(output.ExitUsage, "usage", "usb", "flash", "--dir", folder)
	s.fails(output.ExitUsage, "usage", "usb", "flash", "--dir", folder, "--yes")
	s.fails(output.ExitUsage, "usage", "usb", "flash", "--dir", folder, "--keep", "--erase")
	for _, option := range []string{"--version=1.0.0", "--pre"} {
		s.fails(output.ExitUsage, "usage", "usb", "flash", "--dir", folder, "--keep", option)
	}
	s.fails(output.ExitUsage, "usage", "usb", "flash", "--version", "1", "--keep")
	s.releases = releasetest.Serve(t).Source("")
	s.fails(output.ExitError, "no_release", "usb", "flash", "--keep")
	s.fails(output.ExitUsage, "confirmation_needed", "usb", "flash", "--dir", folder, "--erase")
	s.fails(output.ExitError, "bad_release", "usb", "flash", "--dir", t.TempDir(), "--keep")
	s.terminal, s.input = true, "no\n"
	if r := s.run("usb", "flash", "--dir", folder, "--erase"); r.exit != output.ExitError || !strings.Contains(r.err, "Erase everything on the board at "+usbtest.Port) {
		t.Errorf("got %+v", r)
	}
	for _, input := range []string{"", "\n\n", "erase it"} {
		s.input = input
		if r := s.run("usb", "flash", "--dir", folder); r.exit != output.ExitError || !strings.Contains(r.err, "canceled") {
			t.Errorf("%q: got %+v", input, r)
		}
	}
	if b.Did() != "" {
		t.Errorf("the board was used: %s", b.Did())
	}
	s.input = "what\nerase\n"
	s.must("usb", "flash", "--dir", folder)
	s.input = "keep\n"
	s.must("usb", "flash", "--dir", folder)
	if got := strings.Count(b.Did(), "erase"); got != 1 {
		t.Errorf("steps: %s", b.Did())
	}
}

func TestUSBFlashFails(t *testing.T) {
	folder := usbtest.Release(t, nil)
	for _, test := range []struct {
		code   string
		exit   int
		change func(*usbtest.Board)
		erased bool
	}{
		{"no_bootloader", output.ExitUnreachable, func(b *usbtest.Board) { b.Fail = "connect" }, false},
		{"unsupported_chip", output.ExitError, func(b *usbtest.Board) { b.ChipName = "ESP32-C3" }, false},
		{"flash_too_small", output.ExitError, func(b *usbtest.Board) { b.ChipName = "ESP32-S3" }, false},
		{"flash_failed", output.ExitError, func(b *usbtest.Board) { b.Fail = "write" }, true},
	} {
		s, b := board(t)
		test.change(b)
		s.fails(test.exit, test.code, "usb", "flash", "--erase", "--yes", "--dir", folder)
		if strings.Contains(b.Did(), "erase") != test.erased {
			t.Errorf("%s: steps: %s", test.code, b.Did())
		}
		if test.code != "no_bootloader" && !strings.HasSuffix(b.Did(), "start") {
			t.Errorf("%s: the board was not started: %s", test.code, b.Did())
		}
	}
	s, b := board(t)
	b.Fail = "compare"
	if r := s.run("usb", "flash", "--keep", "--dir", folder); !strings.Contains(r.err, "Run the command again") {
		t.Errorf("got %s", r.err)
	}
}

// ready is a board and the fake device that it is in the network. They have the same id and token.
func ready(t *testing.T) (*session, *usbtest.Board, *apitest.Device) {
	t.Helper()
	s, b := board(t)
	d := apitest.New(t)
	b.Token, b.Host = apitest.Token, d.Host()
	s.clock = clockOf(d)
	s.env["LUMICORE_WIFI_PASSWORD"] = b.Password
	return s, b, d
}

func TestUSBSetup(t *testing.T) {
	s, b, d := ready(t)
	r := s.must("usb", "setup", "--name", "desk", "--ssid", "Example", "--erase", "--yes", "--dir", usbtest.Release(t, nil), "--json")
	var got map[string]any
	if err := json.Unmarshal([]byte(r.out), &got); err != nil || got["id"] != usbtest.ID || got["host"] != d.Host() || got["profile"] != "desk" || got["erased"] != true {
		t.Errorf("got %s, %v", r.out, err)
	}
	// The first start must not be interrupted.
	if steps := b.Did(); !strings.HasSuffix(steps, "start, open, join Example") {
		t.Errorf("steps: %s", steps)
	}
	config := s.readConfig()
	for _, part := range []string{"[profiles.desk]", d.Host(), apitest.Token, usbtest.ID} {
		if !strings.Contains(config, part) {
			t.Errorf("not in the profile: %s", part)
		}
	}
	if strings.Contains(config, "default") || strings.Contains(config, b.Password) {
		t.Error("the config file has too much")
	}
}

func TestUSBSetupAsks(t *testing.T) {
	s, b, d := ready(t)
	delete(s.env, "LUMICORE_WIFI_PASSWORD")
	s.terminal, s.input, s.secret = true, "\nkeep\n1\n\n\n\n\n", b.Password
	r := s.must("usb", "setup", "--dir", usbtest.Release(t, nil))
	compare(t, "usb_setup_asks", strings.ReplaceAll(r.err+r.out, d.Host(), "192.0.2.10:8080"))
	if !strings.Contains(s.readConfig(), "[profiles.lumicore]") {
		t.Error("no profile")
	}
	// Again, and now there is a profile.
	s.input = "\nn\n"
	if r := s.run("usb", "setup", "--dir", "x"); r.exit != output.ExitError || !strings.Contains(r.err, "Replace the profile lumicore") {
		t.Errorf("got %+v", r)
	}
}

func TestUSBSetupSkips(t *testing.T) {
	s, b, _ := ready(t)
	b.SSID = "Example"
	s.must("usb", "setup", "--skip", "flash,wifi", "--name", "desk")
	if got := b.Did(); got != "loader, start, open" {
		t.Errorf("steps: %s", got)
	}
	s, b, _ = ready(t)
	s.must("usb", "setup", "--skip", "flash,profile", "--ssid", "Example")
	if got := b.Did(); got != "open, join Example" || s.readConfig() != "" {
		t.Errorf("steps: %s", got)
	}
}

func TestUSBSetupChecksFirst(t *testing.T) {
	s, b, _ := ready(t)
	folder := usbtest.Release(t, nil)
	all := []string{"usb", "setup", "--name", "desk", "--ssid", "Example", "--keep", "--dir", folder}
	without := func(option string, values int) []string {
		for i, arg := range all {
			if arg == option {
				return append(append([]string{}, all[:i]...), all[i+1+values:]...)
			}
		}
		panic(option)
	}
	s.fails(output.ExitUsage, "usage", without("--name", 1)...)
	s.fails(output.ExitUsage, "usage", without("--ssid", 1)...)
	s.fails(output.ExitUsage, "usage", without("--keep", 0)...)
	for _, wrong := range [][]string{
		{"--pixel-type", "WS 2812"}, {"--data-pin", "x"}, {"--data-pin=-1"}, {"--clock-pin=-2"}, {"--led-count", "0"}, {"--color-order", "rgg"},
		{"--color-order", ""}, {"--led-count", "5", "--skip", "leds"}, {"--version", "1"},
	} {
		s.fails(output.ExitUsage, "usage", append(without("--dir", 1), wrong...)...)
	}
	s.releases = releasetest.Serve(t).Source("")
	s.fails(output.ExitError, "no_release", without("--dir", 1)...)
	s.fails(output.ExitUsage, "usage", append(all, "--skip", "nope")...)
	s.writeConfig("[profiles.desk]\nhost = \"192.0.2.1\"\n")
	s.fails(output.ExitUsage, "confirmation_needed", all...)
	erase := []string{"usb", "setup", "--name", "new", "--erase", "--yes", "--dir", folder, "--ssid"}
	s.fails(output.ExitUsage, "too_long", append(erase, strings.Repeat("x", 33))...)
	s.env["LUMICORE_WIFI_PASSWORD"] = strings.Repeat("x", 65)
	s.fails(output.ExitUsage, "too_long", append(erase, "Example")...)
	s.fails(output.ExitUsage, "too_long", "usb", "wifi", "--ssid", "Example")
	if b.Did() != "" {
		t.Errorf("the board was used: %s", b.Did())
	}
}

// A board with built-in USB takes its port away when it starts, and new firmware needs some time to answer.
func TestUSBSetupWaitsForTheFirstStart(t *testing.T) {
	s, b, _ := ready(t)
	b.Gone, b.Deaf = 2, 1
	s.must("usb", "setup", "--skip", "profile", "--ssid", "Example", "--erase", "--yes", "--dir", usbtest.Release(t, nil))
	if got := b.Did(); !strings.HasSuffix(got, "start, open, join Example") || strings.Contains(got, "reset") {
		t.Errorf("steps: %s", got)
	}
}

// Another board with the port's name must not get the password, nor another device the token.
func TestUSBSetupAnotherBoardTakesThePort(t *testing.T) {
	for name, change := range map[string]func(*usbtest.Board){
		"USB ID": func(b *usbtest.Board) {
			b.USB = serial.Port{VID: "303a", PID: "1001", Serial: "A"}
			b.After = serial.Port{VID: "303a", PID: "1001", Serial: "B"}
		},
		"log": func(b *usbtest.Board) { b.ID = "ffffffffffff" }, // as on macOS, or with a USB chip without a serial number
	} {
		for _, skip := range []string{"profile", "flash"} {
			s, b, d := ready(t)
			change(b)
			s.fails(output.ExitUnreachable, "port_changed", "usb", "setup", "--skip", skip, "--name", "desk", "--ssid", "Example",
				"--keep", "--dir", usbtest.Release(t, nil))
			if strings.Contains(b.Did(), "join") || len(d.Requests()) != 0 {
				t.Errorf("%s, without %s: steps: %s", name, skip, b.Did())
			}
		}
	}
	// The same board is taken.
	s, b, _ := ready(t)
	b.USB = serial.Port{VID: "303a", PID: "1001", Serial: "A"}
	s.must("usb", "setup", "--skip", "flash", "--name", "desk", "--ssid", "Example")
}

func TestUSBSetupCanceledAfterErasing(t *testing.T) {
	s, b, _ := ready(t)
	s.terminal, s.input = true, ""
	r := s.run("usb", "setup", "--name", "desk", "--erase", "--yes", "--dir", usbtest.Release(t, nil))
	if r.exit != output.ExitError || strings.Contains(r.err, "nothing was changed") || !strings.Contains(r.err, "The firmware is installed. Go on with:") {
		t.Errorf("got %+v", r)
	}
	if !strings.Contains(b.Did(), "erase") {
		t.Errorf("steps: %s", b.Did())
	}
}

func TestUSBWifiAsksAgainIfTooLong(t *testing.T) {
	s, b := board(t)
	s.terminal, s.input, s.secret = true, strings.Repeat("x", 33)+"\n1\n", b.Password
	if r := s.must("usb", "wifi"); !strings.Contains(r.err, "at most 32 bytes") {
		t.Errorf("got %s", r.err)
	}
}

func TestUSBSetupSaysHowToGoOn(t *testing.T) {
	folder := usbtest.Release(t, nil)
	run := func(s *session) result {
		return s.run("usb", "setup", "--name", "desk", "--ssid", "Example", "--keep", "--dir", folder)
	}
	s, _, _ := ready(t)
	s.env["LUMICORE_WIFI_PASSWORD"] = "wrong"
	r := run(s)
	want := "Go on with: lumicore usb setup --port " + usbtest.Port + " --skip flash --name desk\n"
	if r.exit != output.ExitRefused || !strings.HasSuffix(r.err, want) {
		t.Errorf("got %+v", r)
	}

	// It is not in a network, so the step must not be left out again. The wait for one is long.
	step := &setup{app: &App{}, port: "p", name: "desk", skip: []string{stepWifi}}
	if e := explain(step.goOn(step.noNetwork(), stepFlash)); !strings.HasSuffix(e.Hint, "--port p --skip flash --name desk") {
		t.Errorf("got %q", e.Hint)
	}

	s, _, d := ready(t)
	d.Update(func(d *apitest.Device) { d.Token = "another" })
	if r := run(s); r.exit != output.ExitToken || !strings.Contains(r.err, "--skip flash,wifi --name desk") {
		t.Errorf("got %+v", r)
	}
	d.Update(func(d *apitest.Device) { d.Info.ID = "ffffffffffff" })
	before := len(d.Requests())
	if r := run(s); r.exit != output.ExitError || !strings.Contains(r.err, "ffffffffffff") {
		t.Errorf("got %+v", r)
	}
	for _, r := range d.Requests()[before:] {
		if r.Header.Get("Authorization") != "" {
			t.Error("another device got the token")
		}
	}
	// Also if the firmware is there already: the id comes from the board, not from what answers.
	before = len(d.Requests())
	s.fails(output.ExitError, "wrong_device", "usb", "setup", "--name", "desk", "--ssid", "Example", "--skip", "flash")
	for _, r := range d.Requests()[before:] {
		if r.Header.Get("Authorization") != "" {
			t.Error("another device got the token")
		}
	}
	if _, err := os.Stat(s.configFile()); err == nil {
		t.Error("a profile was stored")
	}
}

// serveReleases publishes what is in a folder as each of the versions.
func serveReleases(t *testing.T, s *session, versions ...string) *releasetest.Server {
	t.Helper()
	server := releasetest.Serve(t)
	for _, version := range versions {
		folder := usbtest.Release(t, func(m map[string]any) { m["version"] = version })
		files, err := os.ReadDir(folder)
		if err != nil {
			t.Fatal(err)
		}
		all := releasetest.Release{}
		for _, file := range files {
			if all[file.Name()], err = os.ReadFile(filepath.Join(folder, file.Name())); err != nil {
				t.Fatal(err)
			}
		}
		server.Publish(version, all)
	}
	s.releases = server.Source(t.TempDir())
	return server
}

func TestUSBFlashDownloads(t *testing.T) {
	s, b := board(t)
	server := serveReleases(t, s, "0.1.0", "0.2.0", "0.3.0-rc.1")
	for _, test := range []struct {
		version string
		options []string
	}{
		{"0.2.0", nil}, {"0.1.0", []string{"--version", "v0.1.0"}}, {"0.3.0-rc.1", []string{"--pre"}},
	} {
		r := s.must(append([]string{"usb", "flash", "--keep", "--json"}, test.options...)...)
		if !strings.Contains(r.out, `"version": "`+test.version+`"`) {
			t.Errorf("%v: got %s", test.options, r.out)
		}
	}
	for _, path := range server.Paths() {
		if strings.Contains(path, "esp32s3") {
			t.Errorf("not needed: %s", path)
		}
	}
	steps := b.Did()
	s.fails(output.ExitError, "no_release", "usb", "flash", "--keep", "--version", "9.0.0")
	if b.Did() != steps {
		t.Errorf("the board was used: %s", b.Did())
	}
}

// All files must be there before the board is erased.
func TestUSBFlashDownloadFails(t *testing.T) {
	s, b := board(t)
	folder := usbtest.Release(t, nil)
	damaged := releasetest.Release{}
	for _, name := range []string{"manifest.json", "lumicore-esp32-bootloader.bin", "lumicore-esp32-partition-table.bin", "lumicore-esp32-otadata.bin"} {
		text, err := os.ReadFile(filepath.Join(folder, name))
		if err != nil {
			t.Fatal(err)
		}
		damaged[name] = text
	}
	server := releasetest.Serve(t)
	server.Publish("0.1.0", damaged)
	s.releases = server.Source("")
	s.fails(output.ExitError, "download_failed", "usb", "flash", "--erase", "--yes")
	if err := os.WriteFile(filepath.Join(folder, "lumicore-esp32-app.bin"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	s.fails(output.ExitError, "bad_checksum", "usb", "flash", "--erase", "--yes", "--dir", folder)
	if got := b.Did(); got != "loader, start, loader, start" {
		t.Errorf("steps: %s", got)
	}
}

func setupLEDs(s *session, options ...string) []string {
	s.t.Helper()
	return append([]string{"usb", "setup", "--skip", "flash", "--name", "desk", "--ssid", "Example"}, options...)
}

func TestUSBSetupLEDs(t *testing.T) {
	s, _, d := ready(t)
	r := s.must(setupLEDs(s, "--pixel-type", "ws2814", "--data-pin", "17", "--led-count", "144", "--color-order", "rgb")...)
	if !strings.Contains(r.out, "LEDs: 144 of type ws2814 at GPIO 17, color order rgb") {
		t.Errorf("got %s", r.out)
	}
	c := d.Config
	if c.PixelType != "ws2814" || c.DataPin != 17 || c.LEDCount != 144 || c.ColorOrder != "rgb" || len(c.Relays) != 1 {
		t.Errorf("got %+v", c)
	}
	if n := count(d, "POST", "/restart"); n != 1 {
		t.Errorf("%d restarts", n)
	}
	// Without an option a script leaves them alone.
	s, _, d = ready(t)
	if r := s.must(setupLEDs(s, "--json")...); !strings.Contains(r.out, `"leds": null`) || count(d, "PUT", "/config")+count(d, "POST", "/restart") != 0 {
		t.Errorf("got %s", r.out)
	}
	// Without a profile the token is still needed.
	s, b, d := ready(t)
	b.SSID = "Example"
	s.must("usb", "setup", "--skip", "flash,wifi,profile", "--led-count", "5")
	if d.Config.LEDCount != 5 || s.readConfig() != "" {
		t.Errorf("got %+v", d.Config)
	}
	// If only the restart failed, the second run makes up for it.
	s, _, d = ready(t)
	at(d, "POST", "/restart", apitest.Drop)
	if r := s.run(setupLEDs(s, "--led-count", "5")...); r.exit == 0 || !strings.Contains(r.err, "the config was saved, but the restart failed") {
		t.Errorf("got %+v", r)
	}
	d.Update(func(d *apitest.Device) { d.ClearFaults() })
	before := count(d, "POST", "/restart")
	s.must(setupLEDs(s, "--led-count", "5", "--yes")...)
	if n := count(d, "POST", "/restart"); n != before+1 {
		t.Errorf("%d restarts", n-before)
	}
}

func TestUSBSetupLEDsRefused(t *testing.T) {
	s, _, d := ready(t)
	old := d.Config
	r := s.run(setupLEDs(s, "--data-pin", "6", "--led-count", "5")...)
	want := "The profile desk is stored. Go on with: lumicore usb setup --port " + usbtest.Port +
		" --skip flash,wifi,profile --led-count=5 --data-pin=VALUE\n"
	if r.exit != output.ExitRefused || !strings.HasSuffix(r.err, want) || !strings.Contains(r.err, "data_pin") || !reflect.DeepEqual(d.Config, old) {
		t.Errorf("got %+v", r)
	}
	if !strings.Contains(s.readConfig(), "[profiles.desk]") {
		t.Error("no profile")
	}
	// Somebody else changes the config meanwhile.
	at(d, "PUT", "/config", thenChange(d, func(d *apitest.Device) { d.Config.LEDCount = 7 }))
	s.fails(output.ExitConflict, "config_changed", setupLEDs(s, "--led-count", "5", "--yes")...)
	if d.Config.LEDCount != 7 {
		t.Errorf("got %d LEDs", d.Config.LEDCount)
	}
}

// The device names a relay or the button if a pin of the LEDs is used twice. What is asked for, and what the command to
// go on leaves open, is the pin of the LEDs.
func TestUSBSetupLEDPinUsedTwice(t *testing.T) {
	for _, test := range []struct {
		options       []string
		answers, open string // in a terminal, and in the command for a script
	}{
		{[]string{"--data-pin=12"}, "\n\n\n17\n", " --skip flash,wifi,profile --data-pin=VALUE\n"},
		{[]string{"--data-pin=14"}, "\n\n\n17\n", " --skip flash,wifi,profile --data-pin=VALUE\n"},
		{[]string{"--pixel-type=apa102"}, "\n\n\n18\n", " --skip flash,wifi,profile --pixel-type=apa102 --clock-pin=VALUE\n"},
		{[]string{"--pixel-type=apa102", "--clock-pin=16"}, "\n\n\n18\n", " --skip flash,wifi,profile --pixel-type=apa102 --clock-pin=VALUE\n"},
		{[]string{"--pixel-type=apa102", "--clock-pin=12"}, "\n\n\n18\n", " --skip flash,wifi,profile --pixel-type=apa102 --clock-pin=VALUE\n"},
		{[]string{"--pixel-type=apa102", "--clock-pin=14"}, "\n\n\n18\n", " --skip flash,wifi,profile --pixel-type=apa102 --clock-pin=VALUE\n"},
	} {
		s, _, d := ready(t)
		d.Config.ButtonPin = 14
		if r := s.run(setupLEDs(s, test.options...)...); r.exit != output.ExitRefused || !strings.HasSuffix(r.err, test.open) {
			t.Errorf("%v: got %+v", test.options, r)
		}
		s, _, d = ready(t)
		d.Config.ButtonPin = 14
		s.terminal, s.input = true, test.answers
		s.must(setupLEDs(s, test.options...)...)
		if c := d.Config; c.ButtonPin != 14 || c.Relays[0].Pin != 12 || (c.DataPin != 17 && c.ClockPin != 18) {
			t.Errorf("%v: got %+v", test.options, c)
		}
	}
	s, _, d := ready(t)
	s.must(setupLEDs(s, "--pixel-type=apa102", "--clock-pin=18")...)
	if d.Config.ClockPin != 18 {
		t.Errorf("got %+v", d.Config)
	}
}

func TestUSBSetupAsksForLEDs(t *testing.T) {
	s, _, d := ready(t)
	// A count that is no number, a pin that does not work, one that the relay has, and a type that needs a clock pin.
	s.terminal, s.input = true, "apa102\n6\nmany\n30\n\n12\n18\n17\n"
	r := s.must(setupLEDs(s)...)
	compare(t, "usb_setup_leds", strings.ReplaceAll(r.err+r.out, d.Host(), "192.0.2.10:8080"))
	if c := d.Config; c.PixelType != "apa102" || c.DataPin != 17 || c.ClockPin != 18 || c.LEDCount != 30 || c.ColorOrder != "grb" {
		t.Errorf("got %+v", c)
	}
	// What is given is not asked for.
	s, _, d = ready(t)
	s.terminal, s.input = true, "\n\n\n"
	if r := s.must(setupLEDs(s, "--led-count", "9")...); strings.Contains(r.err, "Number of LEDs") || d.Config.LEDCount != 9 {
		t.Errorf("got %+v", r)
	}
	s, _, d = ready(t)
	s.terminal, s.input = true, ""
	if r := s.run(setupLEDs(s)...); r.exit != output.ExitError || count(d, "PUT", "/config") != 0 {
		t.Errorf("got %+v", r)
	}
	s.must(setupLEDs(s, "--skip", "leds", "--yes")...)
}
