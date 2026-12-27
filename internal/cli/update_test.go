package cli

import (
	"bytes"
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/andyshinn/lumicore-cli/internal/api"
	"github.com/andyshinn/lumicore-cli/internal/apitest"
	"github.com/andyshinn/lumicore-cli/internal/output"
	"github.com/andyshinn/lumicore-cli/internal/release"
	"github.com/andyshinn/lumicore-cli/internal/release/releasetest"
)

const newBuild = "00112233aabbccdd"

// thenChange is a Fault that changes the device and lets it answer then.
func thenChange(d *apitest.Device, change func(*apitest.Device)) apitest.Fault {
	return func(http.ResponseWriter, apitest.Request) bool {
		change(d) // the lock is held
		return false
	}
}

func imageFile(t *testing.T, image []byte) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "lumicore.bin")
	if err := os.WriteFile(path, image, 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func releases(t *testing.T) *release.Source {
	t.Helper()
	server := releasetest.Serve(t)
	server.Publish("0.2.0", releasetest.New("0.2.0", newBuild))
	return server.Source(t.TempDir())
}

func goodImage() []byte { return releasetest.Image(releasetest.ESP32, "0.2.0", newBuild) }

func TestDeviceRestart(t *testing.T) {
	d := apitest.New(t)
	s := tokenSession(t, d)
	s.golden(d, "device_restart", "device", "restart")
	at(d, "POST", "/restart", d.Lose())
	s.must("device", "restart") // the answer was lost, but it restarted
	d.Update(func(d *apitest.Device) { d.ClearFaults() })
	on(t, d).fails(output.ExitToken, "no_token", "device", "restart")
}

func TestDeviceRestartFails(t *testing.T) {
	d := apitest.New(t)
	s := tokenSession(t, d)
	at(d, "POST", "/restart", apitest.Drop)
	s.fails(output.ExitUnreachable, "unreachable", "device", "restart")
	restarting := apitest.Answer(200, nil, `{"restarting":true}`)
	at(d, "POST", "/restart", restarting)
	s.fails(output.ExitError, "not_restarted", "device", "restart")

	d = apitest.New(t)
	s = tokenSession(t, d)
	at(d, "POST", "/restart", func(w http.ResponseWriter, r apitest.Request) bool {
		d.Info.ID = "ffffffffffff" // the address moves to another device
		return restarting(w, r)
	})
	s.fails(output.ExitUnreachable, "unreachable", "device", "restart")
}

func TestDeviceUpdateFile(t *testing.T) {
	d := apitest.New(t)
	s := tokenSession(t, d)
	file := imageFile(t, goodImage())
	args := []string{"device", "update", "--file", file}
	r := s.must(append(args, "--json")...)
	want := `"to": {
    "version": "0.2.0",
    "build": "00112233aabbccdd",
    "slot": "ota_1"
  }`
	if !strings.Contains(r.out, `"updated": true`) || !strings.Contains(r.out, want) {
		t.Errorf("got %s", r.out)
	}
	if r := s.must(args...); !strings.Contains(r.out, "Nothing to do: the device runs this build already") {
		t.Errorf("got %+v", r)
	}
	if n := count(d, "POST", "/ota"); n != 1 {
		t.Errorf("%d uploads", n)
	}
}

func TestDeviceUpdateReports(t *testing.T) {
	d := apitest.New(t)
	s := tokenSession(t, d)
	s.releases = releases(t)
	s.golden(d, "device_update", "device", "update") // the second time there is nothing to do
}

func TestDeviceUpdateFailures(t *testing.T) {
	for _, test := range []struct {
		name     string
		firmware apitest.Firmware
		code     string
	}{
		{"crashes", apitest.Crashes, "rolled_back"},
		{"crashes later", apitest.CrashesLater, "rolled_back"},
		{"no Wi-Fi", apitest.NoWiFi, "not_confirmed"},
		{"not confirmed", apitest.NoTrial, "not_confirmed"},
	} {
		t.Run(test.name, func(t *testing.T) {
			d := apitest.New(t)
			d.NewFirmware = test.firmware
			tokenSession(t, d).fails(output.ExitUpdate, test.code, "device", "update", "--file", imageFile(t, goodImage()))
			d.Advance(10 * time.Minute)
			if d.Info.Firmware.Slot != "ota_0" || !d.Info.Firmware.Confirmed {
				t.Errorf("the firmware is %+v", d.Info.Firmware)
			}
		})
	}
	d := apitest.New(t)
	d.NewFirmware = apitest.CrashesLater
	s := tokenSession(t, d)
	s.releases = releases(t)
	s.golden(d, "device_update_rolled_back", "device", "update", "--version", "v0.2.0")
}

func TestDeviceUpdateBrokenConnection(t *testing.T) {
	file := imageFile(t, goodImage())
	update := func(d *apitest.Device) *session { return tokenSession(t, d) }
	args := []string{"device", "update", "--file", file}

	d := apitest.New(t)
	at(d, "POST", "/ota", d.Lose()) // it had everything
	update(d).must(args...)

	d = apitest.New(t)
	at(d, "POST", "/ota", apitest.Drop)
	r := update(d).fails(output.ExitUpdate, "not_updated", args...)
	if !strings.Contains(r.err, "keeps its firmware") {
		t.Error(r.err)
	}

	d = apitest.New(t)
	at(d, "POST", "/ota", func(w http.ResponseWriter, r apitest.Request) bool {
		d.Restart()
		return apitest.Drop(w, r)
	})
	r = update(d).fails(output.ExitUpdate, "not_updated", args...)
	if !strings.Contains(r.err, "restarted") {
		t.Error(r.err)
	}

	d = apitest.New(t)
	d.NewFirmware = apitest.NoWiFi
	at(d, "POST", "/ota", d.Lose())
	update(d).fails(output.ExitUpdate, "update_unknown", args...)
}

func TestDeviceUpdateRefused(t *testing.T) {
	d := apitest.New(t)
	s := tokenSession(t, d)
	damaged := goodImage()
	damaged[10000] = 1
	other := goodImage()
	copy(other[80:], "other\x00\x00\x00")
	for code, image := range map[string][]byte{
		"invalid_image": damaged, "wrong_project": other, "not_firmware": []byte("text"),
		"wrong_chip": releasetest.Image(releasetest.ESP32S3, "0.2.0", newBuild),
	} {
		s.fails(output.ExitRefused, code, "device", "update", "--file", imageFile(t, image))
	}
	if n := count(d, "POST", "/ota"); n != 1 { // only the device can find the damage
		t.Errorf("%d uploads", n)
	}
	file := imageFile(t, goodImage())
	on(t, d).fails(output.ExitToken, "no_token", "device", "update", "--file", file)
	s.env["LUMICORE_TOKEN"] = "wrong"
	s.fails(output.ExitToken, "unauthorized", "device", "update", "--file", file)
	s.env["LUMICORE_TOKEN"] = apitest.Token
	s.fails(output.ExitUsage, "usage", "device", "update", "--file", file, "--version", "0.2.0")
	s.fails(output.ExitUsage, "usage", "device", "update", "--pre", "--version", "0.2.0")
	s.fails(output.ExitUsage, "usage", "device", "update", "--version", "latest")
	d.Update(func(d *apitest.Device) { d.Info.Firmware.Confirmed = false })
	s.fails(output.ExitRefused, "not_confirmed", "device", "update", "--file", file)
}

func TestDeviceUpdateBySomeoneElse(t *testing.T) {
	d := apitest.New(t)
	s := tokenSession(t, d)
	file := imageFile(t, goodImage())
	other := func(d *apitest.Device) {
		d.Info.Firmware.Build, d.Info.Firmware.Slot = "ffffffffffffffff", "ota_1"
	}
	d.Next(apitest.Pass, apitest.Pass, apitest.Pass, thenChange(d, other))
	s.fails(output.ExitUpdate, "other_build", "device", "update", "--file", file)
	if n := count(d, "POST", "/ota"); n != 0 {
		t.Errorf("%d uploads", n)
	}
}

// The address can move to another device at any time. It gets neither the token nor the image.
func TestDeviceUpdateOtherDevice(t *testing.T) {
	file := imageFile(t, goodImage())
	args := []string{"device", "update", "--file", file}
	moves := func(d *apitest.Device) apitest.Fault {
		return thenChange(d, func(d *apitest.Device) { d.Info.ID = "ffffffffffff" })
	}
	// After the token was checked: before the second look, and between that and the upload.
	for passes := range 2 {
		d := apitest.New(t)
		var faults []apitest.Fault
		for range 3 + passes { // /info, then /info and /auth
			faults = append(faults, apitest.Pass)
		}
		d.Next(append(faults, moves(d))...)
		tokenSession(t, d).fails(output.ExitError, "wrong_device", args...)
		if n := count(d, "POST", "/ota"); n != 0 {
			t.Errorf("%d uploads", n)
		}
	}
	// After the upload: that device never confirms.
	d := apitest.New(t)
	at(d, "POST", "/ota", func(w http.ResponseWriter, r apitest.Request) bool {
		d.Info.ID = "ffffffffffff"
		return false
	})
	tokenSession(t, d).fails(output.ExitUpdate, "not_confirmed", args...)
}

// During a download, which has no request to the device.
func TestDeviceUpdateOtherDeviceAfterDownload(t *testing.T) {
	d := apitest.New(t)
	s := tokenSession(t, d)
	s.releases = releases(t)
	d.Next(apitest.Pass, apitest.Pass, apitest.Pass, thenChange(d, func(d *apitest.Device) {
		d.Info.ID, d.Info.Firmware.Build = "ffffffffffff", "ffffffffffffffff" // the id counts first
	}))
	s.fails(output.ExitError, "wrong_device", "device", "update")
	for _, r := range d.Requests()[3:] {
		if r.Header.Get("Authorization") != "" {
			t.Error("the other device got the token")
		}
	}
}

// stalling is an app with the real clock, and a device that takes requests and never answers.
func stalling(t *testing.T) (*App, *api.Client, context.CancelFunc) {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) { <-r.Context().Done() }))
	t.Cleanup(server.Close)
	ctx, cancel := context.WithCancel(t.Context())
	t.Cleanup(cancel)
	return &App{Ctx: ctx, clock: realClock()}, api.New(strings.TrimPrefix(server.URL, "http://"), api.Options{}), cancel
}

func TestPollKeepsItsTime(t *testing.T) {
	app, client, _ := stalling(t)
	start, looks := time.Now(), 0
	done, err := app.poll(10*time.Millisecond, 200*time.Millisecond, func(ctx context.Context) (bool, error) {
		looks++
		_, err := look(ctx, app, client)
		if err == nil {
			t.Error("it answered")
		}
		return false, nil
	})
	if took := time.Since(start); done || err != nil || looks != 1 || took < 200*time.Millisecond || took > 5*time.Second {
		t.Errorf("got %v, %v after %v and %d looks", done, err, took, looks)
	}
	// The pause does not go beyond the end either, and nothing is asked after it.
	start = time.Now()
	done, err = app.poll(time.Hour, 20*time.Millisecond, func(context.Context) (bool, error) {
		t.Error("it looked after the end")
		return true, nil
	})
	if done || err != nil || time.Since(start) > 5*time.Second {
		t.Errorf("got %v, %v", done, err)
	}
}

func TestPollStopsAtCtrlC(t *testing.T) {
	app, client, cancel := stalling(t)
	done, err := app.poll(time.Millisecond, time.Hour, func(ctx context.Context) (bool, error) {
		time.AfterFunc(20*time.Millisecond, cancel)
		_, _ = look(ctx, app, client)
		return false, nil
	})
	if done || !errors.Is(err, context.Canceled) {
		t.Errorf("got %v, %v", done, err)
	}
}

func TestDeviceUpdateReleases(t *testing.T) {
	d := apitest.New(t)
	s := tokenSession(t, d)
	server := releasetest.Serve(t)
	s.releases = server.Source(t.TempDir())
	s.fails(output.ExitError, "no_release", "device", "update")

	server.Publish("0.0.9", releasetest.New("0.0.9", "0000000000000009"))
	if r := s.must("device", "update"); !strings.Contains(r.out, "which is newer") || !strings.Contains(r.err, "--version 0.0.9") {
		t.Errorf("got %+v", r)
	}
	server.Publish("0.3.0-rc1", releasetest.New("0.3.0-rc1", "0000000000000031"))
	s.must("device", "update", "--pre")
	if d.Info.Version != "0.3.0-rc1" {
		t.Errorf("it runs %s", d.Info.Version)
	}
	s.must("device", "update", "--version", "0.0.9") // back
	if d.Info.Version != "0.0.9" {
		t.Errorf("it runs %s", d.Info.Version)
	}
	d.Update(func(d *apitest.Device) { d.Info.Chip.Model = "esp32c6" })
	s.fails(output.ExitError, "unsupported_chip", "device", "update")
	server.Close()
	s.fails(output.ExitError, "download_failed", "device", "update")
}

func TestDeviceUpdateInterrupted(t *testing.T) {
	d := apitest.New(t)
	s := tokenSession(t, d)
	ctx, cancel := context.WithCancel(t.Context())
	wait := s.clock.Wait
	s.clock.Wait = func(ctx context.Context, pause time.Duration) error {
		cancel()
		return wait(ctx, pause)
	}
	var out, err bytes.Buffer
	exit := Main(ctx, []string{"device", "update", "--file", imageFile(t, goodImage())}, s.streams(&out, &err))
	if exit != output.ExitInterrupted || !strings.Contains(err.String(), "The device goes on") {
		t.Errorf("exit code %d, %s", exit, err.String())
	}
}
