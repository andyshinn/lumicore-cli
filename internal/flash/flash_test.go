package flash_test

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/andyshinn/lumicore-cli/internal/flash"
	"github.com/andyshinn/lumicore-cli/internal/release"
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
	from, err := release.Folder(folder)
	if err != nil {
		t.Fatal(err)
	}
	parts, err := from.Chip(chip)
	if err != nil {
		t.Fatal(err)
	}
	image, err := flash.NewImage(parts, func(file release.File) ([]byte, error) { return from.Read(t.Context(), file, nil) })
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

func TestNewImage(t *testing.T) {
	s3, _, err := image(t, "esp32s3", nil)
	if err != nil || s3.Parts[0].Offset != 0 || s3.Size != "8MB" || s3.Freq != "80m" {
		t.Errorf("got %+v, %v", s3, err)
	}
	part := func(kind string, size int64) release.Part {
		return release.Part{Kind: kind, File: release.File{Name: kind, Size: size}}
	}
	good := []release.Part{part(release.Bootloader, 1), part(release.PartitionTable, 1), part(release.OTAData, 1), part(release.App, 1)}
	broken := errors.New("broken")
	for name, test := range map[string]struct {
		files []release.Part
		flash int64
		reads int
	}{
		"good":            {good, 4 << 20, 1},
		"another kind":    {append(good[:4:4], part("nvs", 1)), 4 << 20, 0},
		"twice":           {append(good[:4:4], part(release.App, 1)), 4 << 20, 0},
		"without app":     {good[:3], 4 << 20, 0},
		"none":            {nil, 4 << 20, 0},
		"too large":       {append(good[:3:3], part(release.App, 4<<20)), 4 << 20, 0},
		"large for a CLI": {append(good[:3:3], part(release.App, 32<<20)), 128 << 20, 0},
	} {
		reads := 0
		_, err := flash.NewImage(release.Chip{MinFlashSize: test.flash, Files: test.files}, func(release.File) ([]byte, error) {
			reads++
			return nil, broken
		})
		if reads != test.reads || (reads == 0 && code(err) != "bad_release") || (reads > 0 && !errors.Is(err, broken)) {
			t.Errorf("%s: %d reads, %v", name, reads, err)
		}
	}
}

// Whoever reads a release: a bad one must be refused before the board is changed.
func TestBadImages(t *testing.T) {
	partition := func(kind, subtype byte, offset, size uint32) usbtest.Partition {
		return usbtest.Partition{Type: kind, Subtype: subtype, Offset: offset, Size: size, Name: "x"}
	}
	otaData, slot := partition(1, 0, 0x10000, 0x2000), partition(0, 0x10, 0x20000, 0x180000)
	table := func(partitions ...usbtest.Partition) func(*flash.Image) {
		return func(i *flash.Image) { i.Parts[1].Data = usbtest.Table(partitions...) }
	}
	patch := func(part, at int, value byte) func(*flash.Image) {
		return func(i *flash.Image) {
			i.Parts[part].Data = bytes.Clone(i.Parts[part].Data)
			i.Parts[part].Data[at] = value
		}
	}
	for name, change := range map[string]func(*flash.Image){
		"":                       func(*flash.Image) {},
		"a table with less":      table(otaData, slot),
		"-otadata over NVS":      func(i *flash.Image) { i.Parts[2].Offset = 0x9000 },
		"-app over LittleFS":     func(i *flash.Image) { i.Parts[3].Offset = 0x320000 },
		"-app in the other slot": func(i *flash.Image) { i.Parts[3].Offset = 0x1a0000 },
		"-app too long for its slot": func(i *flash.Image) {
			i.Parts[3].Data = append(bytes.Clone(i.Parts[3].Data), make([]byte, 0x180000)...)
		},
		"-table over a partition":      table(partition(1, 2, 0x8000, 0x1000), otaData, slot),
		"-bootloader over a partition": table(partition(1, 2, 0x2000, 0x3000), otaData, slot),
		"-partitions overlap":          table(otaData, slot, partition(1, 0x83, 0x19f000, 0x2000)),
		"-partition after the flash":   table(otaData, slot, partition(1, 0x83, 0x3f0000, 0x20000)),
		"-no slot":                     table(otaData),
		"-no OTA data":                 table(slot),
		"-two slots 0":                 table(otaData, slot, partition(0, 0x10, 0x200000, 0x1000)),
		"-no partitions":               table(),
		"-table checksum":              patch(1, 40, 7),
		"-table is something else":     func(i *flash.Image) { i.Parts[1].Data = []byte("nope") },
		"-unknown kind": func(i *flash.Image) {
			i.Parts = append(i.Parts, flash.Part{Kind: "nvs", Offset: 0x9000, Data: []byte{1}})
		},
		"-unknown kind instead":        func(i *flash.Image) { i.Parts[2].Kind = "nvs" },
		"-twice":                       func(i *flash.Image) { i.Parts = append(i.Parts, i.Parts[2]) },
		"-no app":                      func(i *flash.Image) { i.Parts = i.Parts[:3] },
		"-empty part":                  func(i *flash.Image) { i.Parts[2].Data = nil },
		"-not on a sector":             func(i *flash.Image) { i.Parts[3].Offset++ },
		"-bootloader place":            func(i *flash.Image) { i.Parts[0].Offset = 0 },
		"-table place":                 func(i *flash.Image) { i.Parts[1].Offset = 0x7000 },
		"-mode":                        func(i *flash.Image) { i.Mode = "invalid" },
		"-no frequency":                func(i *flash.Image) { i.Freq = "" },
		"-size":                        func(i *flash.Image) { i.Size = "3MB" },
		"-mode of the header":          func(i *flash.Image) { i.Mode = "qio" },
		"-size of the header":          func(i *flash.Image) { i.Size = "2MB" },
		"-minimum too low":             func(i *flash.Image) { i.MinFlashSize = 2 << 20 },
		"-app for another chip":        patch(3, 12, 9),
		"-bootloader for another chip": patch(0, 12, 9),
		"-app is no program":           patch(3, 0, 0),
		"-app is short":                func(i *flash.Image) { i.Parts[3].Data = []byte{0xe9} },
	} {
		image, _, err := image(t, "esp32", nil)
		if err != nil {
			t.Fatal(err)
		}
		change(image)
		b := usbtest.New()
		chip, err := flash.Open(t.Context(), b.Loader, usbtest.Port, nil)
		if err != nil {
			t.Fatal(err)
		}
		err = chip.Write(t.Context(), image, func(int64) {})
		if name == "" || name[0] != '-' {
			if err != nil {
				t.Errorf("%s: %v", name, err)
			}
		} else if code(err) != "bad_release" || b.Did() != "loader" {
			t.Errorf("%s: got %v, steps: %s", name, err, b.Did())
		}
	}

	s3, _, err := image(t, "esp32s3", nil)
	if err != nil {
		t.Fatal(err)
	}
	b := usbtest.New()
	b.ChipName, b.JEDEC = "ESP32-S3", 0x4017
	chip, err := flash.Open(t.Context(), b.Loader, usbtest.Port, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := chip.Check(s3); err != nil {
		t.Errorf("S3: %v", err)
	}
	slow, _, err := image(t, "esp32s3", nil)
	if err != nil {
		t.Fatal(err)
	}
	slow.Freq = "26m" // a classic ESP32 has that, and the library knows it only there
	for _, part := range []int{0, 3} {
		slow.Parts[part].Data = bytes.Clone(slow.Parts[part].Data)
		slow.Parts[part].Data[3] = 0x31
	}
	if err := chip.Write(t.Context(), slow, func(int64) {}); code(err) != "bad_release" || b.Did() != "loader" {
		t.Errorf("S3 with 26m: %v, steps: %s", err, b.Did())
	}
	s3.MinFlashSize = 4 << 20
	if err := chip.Check(s3); code(err) != "bad_release" {
		t.Errorf("S3 with a minimum of 4 MB: %v", err)
	}
}

func TestReadID(t *testing.T) {
	b := usbtest.New()
	if id, err := flash.ReadID(t.Context(), b.Loader, usbtest.Port, nil); err != nil || id != usbtest.ID || b.Did() != "loader, start" {
		t.Errorf("got %q, %v, %s", id, err, b.Did())
	}
}
