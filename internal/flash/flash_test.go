package flash_test

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/andyshinn/lumicore-cli/internal/flash"
	"github.com/andyshinn/lumicore-cli/internal/serial"
	"github.com/andyshinn/lumicore-cli/internal/usbtest"
)

func code(err error) string {
	var e *flash.Error
	var onSerial *serial.Error
	switch {
	case errors.As(err, &e):
		return e.Code
	case errors.As(err, &onSerial):
		return onSerial.Code
	case err != nil:
		return err.Error()
	}
	return ""
}

func image(t *testing.T, chip string, change func(map[string]any)) (*flash.Image, string, error) {
	t.Helper()
	folder := usbtest.Release(t, change)
	release, err := flash.OpenFolder(folder)
	if err != nil {
		t.Fatal(err)
	}
	image, err := release.Image(chip)
	return image, folder, err
}

func TestWrite(t *testing.T) {
	b := usbtest.New()
	image, folder, err := image(t, "esp32", nil)
	if err != nil {
		t.Fatal(err)
	}
	chip, err := flash.Open(t.Context(), b.Loader, usbtest.Port, nil)
	if err != nil {
		t.Fatal(err)
	}
	if chip.Model != "esp32" || chip.ID != usbtest.ID || chip.FlashSize != 4<<20 {
		t.Errorf("got %+v", chip)
	}
	if err := chip.Erase(t.Context()); err != nil {
		t.Fatal(err)
	}
	last := int64(0)
	err = chip.Write(t.Context(), image, func(done int64) {
		if done < last || done > image.Bytes() {
			t.Errorf("progress from %d to %d", last, done)
		}
		last = done
	})
	if err != nil || last != image.Bytes() {
		t.Errorf("wrote %d of %d: %v", last, image.Bytes(), err)
	}
	chip.Close()
	want := "loader, erase, write 0x001000 dio 40m 4MB, write 0x008000 dio 40m 4MB, write 0x010000 dio 40m 4MB, write 0x020000 dio 40m 4MB, start"
	if got := b.Did(); got != want {
		t.Errorf("got %s", got)
	}
	app, err := os.ReadFile(filepath.Join(folder, "lumicore-esp32-app.bin"))
	if err != nil || !bytes.Equal(b.Flash[0x20000:0x20000+len(app)], app) || b.Flash[0x9000] != 0xff {
		t.Errorf("the flash is wrong: %v", err)
	}
}

func TestFailures(t *testing.T) {
	image, _, err := image(t, "esp32", nil)
	if err != nil {
		t.Fatal(err)
	}
	for step, want := range map[string]string{
		"connect": "no_bootloader", "mac": "flash_failed", "erase": "flash_failed", "write": "flash_failed", "compare": "flash_failed",
	} {
		b := usbtest.New()
		b.Fail = step
		chip, err := flash.Open(t.Context(), b.Loader, usbtest.Port, nil)
		if err == nil {
			if err = chip.Erase(t.Context()); err == nil {
				err = chip.Write(t.Context(), image, func(int64) {})
			}
			chip.Close()
		}
		if code(err) != want {
			t.Errorf("%s: got %v", step, err)
		}
	}
	if _, err := flash.Open(t.Context(), usbtest.New().Loader, "nope", nil); code(err) != "port_not_found" {
		t.Errorf("got %v", err)
	}
	if _, err := flash.Open(t.Context(), flash.Library, "/dev/lumicore-no-such-port", nil); code(err) != "port_not_found" {
		t.Errorf("the library: got %v", err)
	}
}

func TestInterrupted(t *testing.T) {
	image, _, err := image(t, "esp32", nil)
	if err != nil {
		t.Fatal(err)
	}
	b := usbtest.New()
	b.Fail, b.Block = "write", make(chan struct{})
	defer close(b.Block)
	chip, err := flash.Open(t.Context(), b.Loader, usbtest.Port, nil)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	if err := chip.Write(ctx, image, func(int64) { cancel() }); !errors.Is(err, context.Canceled) {
		t.Errorf("got %v", err)
	}
	chip.Close()
}

func TestFlashSize(t *testing.T) {
	image, _, err := image(t, "esp32", nil)
	if err != nil {
		t.Fatal(err)
	}
	for id, want := range map[uint16]struct {
		size int64
		code string
	}{
		0x4015: {2 << 20, "flash_too_small"}, 0x4016: {4 << 20, ""}, 0x4018: {16 << 20, ""}, 0x4020: {64 << 20, ""},
		0x2536: {4 << 20, ""}, 0x2532: {256 << 10, "flash_too_small"}, 0: {0, "flash_size_unknown"}, 0xffff: {0, "flash_size_unknown"},
	} {
		b := usbtest.New()
		b.JEDEC = id
		chip, err := flash.Open(t.Context(), b.Loader, usbtest.Port, nil)
		if err != nil {
			t.Fatal(err)
		}
		if err := chip.Write(t.Context(), image, func(int64) {}); chip.FlashSize != want.size || code(err) != want.code {
			t.Errorf("%#x: got %d, %v", id, chip.FlashSize, err)
		}
	}
}

func TestRelease(t *testing.T) {
	s3, _, err := image(t, "esp32s3", nil)
	if err != nil || s3.Parts[0].Offset != 0 || s3.Size != "8MB" || s3.Freq != "80m" {
		t.Errorf("got %+v, %v", s3, err)
	}
	if _, _, err := image(t, "esp32c3", nil); code(err) != "wrong_chip" {
		t.Errorf("got %v", err)
	}

	esp32 := func(m map[string]any) map[string]any { return m["chips"].(map[string]any)["esp32"].(map[string]any) }
	file := func(m map[string]any, i int) map[string]any { return esp32(m)["files"].([]any)[i].(map[string]any) }
	for name, change := range map[string]func(map[string]any){
		"checksum":     func(m map[string]any) { file(m, 3)["sha256"] = "00" },
		"size":         func(m map[string]any) { file(m, 3)["size"] = 1 },
		"name":         func(m map[string]any) { file(m, 3)["name"] = "../app.bin" },
		"no offset":    func(m map[string]any) { delete(file(m, 3), "offset") },
		"bad offset":   func(m map[string]any) { file(m, 3)["offset"] = 0x20001 },
		"overlap":      func(m map[string]any) { file(m, 1)["offset"] = 0x2000 },
		"too big":      func(m map[string]any) { file(m, 3)["offset"] = 0x3f0000 },
		"no app":       func(m map[string]any) { esp32(m)["files"] = esp32(m)["files"].([]any)[:3] },
		"twice":        func(m map[string]any) { file(m, 2)["kind"] = "app" },
		"no mode":      func(m map[string]any) { delete(esp32(m), "flash_mode") },
		"no min size":  func(m map[string]any) { delete(esp32(m), "min_flash_size") },
		"no frequency": func(m map[string]any) { esp32(m)["flash_freq"] = "" },
	} {
		if _, _, err := image(t, "esp32", change); code(err) != "bad_release" {
			t.Errorf("%s: got %v", name, err)
		}
	}

	folder := t.TempDir()
	if _, err := flash.OpenFolder(folder); code(err) != "bad_release" {
		t.Errorf("got %v", err)
	}
	for _, text := range []string{"{", "{}", `{"version":"1","chips":{}}`} {
		if err := os.WriteFile(filepath.Join(folder, "manifest.json"), []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
		if _, err := flash.OpenFolder(folder); code(err) != "bad_release" {
			t.Errorf("%s: got %v", text, err)
		}
	}
}
