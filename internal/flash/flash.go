// Package flash installs firmware over USB. It is the only code that knows tinygo.org/x/espflasher, v0.10.0.
//
// Tried on a classic ESP32 with macOS. Not tried: ESP32-S3, neither with a USB chip nor with its built-in
// port, and Linux and Windows.
package flash

import (
	"context"
	"crypto/md5"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"net"
	"runtime"
	"slices"
	"strings"
	"sync"

	driver "go.bug.st/serial"
	"tinygo.org/x/espflasher/pkg/espflasher"

	"github.com/andyshinn/lumicore-cli/internal/serial"
)

const sectorSize = 0x1000

// Error is a firmware or a chip that cannot be used, or a failure while writing.
type Error struct {
	Code    string // stable: bad_release, wrong_chip, flash_too_small, flash_size_unknown, no_bootloader, flash_failed
	Message string
	Hint    string
}

func (e *Error) Error() string { return e.Message }

// Options are those of the library, for tests that replace it.
type Options = espflasher.FlasherOptions

// Progress gets what is done and the total.
type Progress = espflasher.ProgressFunc

// Loader is the program in the chip that writes its flash: what we use of the library.
//
// Its ReadFlash is left out on purpose, because it returns wrong data without an error.
type Loader interface {
	ChipName() string
	MAC() (net.HardwareAddr, error)
	FlashID() (manufacturer uint8, device uint16, err error)
	EraseFlash(Progress) error
	FlashImage(data []byte, offset uint32, progress Progress) error
	GetFlashMD5(offset, size uint32, progress Progress) (string, error)
	Reset()
	Close() error
}

// Connect restarts the chip on a port into its loader.
type Connect func(port string, options *Options) (Loader, error)

// Library is the Connect of the library.
func Library(port string, options *Options) (Loader, error) {
	flasher, err := espflasher.New(port, options)
	if err != nil {
		return nil, err // not a nil *Flasher in a Loader
	}
	return flasher, nil
}

// Chip is a board that waits for firmware. Close it, or it stays dark.
type Chip struct {
	Model     string // as in the manifest and in GET /info, such as "esp32s3"
	ID        string // the id of the device, as in GET /info
	FlashSize int64

	name    string // of the port
	loader  Loader
	options *Options
	port    *openPort
}

type logger func(string)

func (l logger) Logf(format string, args ...any) { l(fmt.Sprintf(format, args...)) }

// openPort is the port that the library has open now, so that it can be taken away on Ctrl-C. The library opens
// a port again when it is gone after a reset, and then it must still be the same board.
type openPort struct {
	name  string
	board serial.Port // at the start. Without the IDs on macOS
	ports func() ([]serial.Port, error)
	dial  func(string, *driver.Mode) (driver.Port, error)

	mu     sync.Mutex
	port   driver.Port
	closed bool
}

func newPort(name string) *openPort {
	o := &openPort{name: name, ports: serial.Ports, dial: driver.Open}
	o.board, _ = o.find()
	return o
}

func (o *openPort) find() (serial.Port, bool) {
	ports, err := o.ports()
	if err != nil {
		return serial.Port{}, false
	}
	i := slices.IndexFunc(ports, func(p serial.Port) bool { return p.Name == o.name })
	if i < 0 {
		return serial.Port{}, false
	}
	return ports[i], true
}

// usbPorts is what the library may know about USB: only the chosen port. If it saw others, it could take one
// of them after a reset. It also does not get to know about USB-OTG, because it would restart the board and then
// look for a port with another name, which nobody can tell from that of another board.
func (o *openPort) usbPorts() ([]espflasher.USBPort, error) {
	const espressif, serialJTAG = "303a", "1001"
	if o.board.VID == espressif && o.board.PID != serialJTAG {
		return nil, nil
	}
	return []espflasher.USBPort{{Name: o.name, VID: o.board.VID, PID: o.board.PID}}, nil
}

func (o *openPort) open(name string, mode *driver.Mode) (driver.Port, error) {
	o.mu.Lock()
	defer o.mu.Unlock()
	if o.closed {
		return nil, context.Canceled
	}
	changed := &serial.Error{
		Port: o.name, Code: "port_changed", Message: fmt.Sprintf("another board is on the port %s now", o.name),
	}
	if name != o.name {
		return nil, changed
	}
	if o.port != nil && o.board.VID != "" {
		now, found := o.find()
		if !found {
			return nil, serial.Explain(name, fs.ErrNotExist)
		}
		if now != o.board {
			return nil, changed
		}
	}
	port, err := o.dial(name, mode)
	if err != nil {
		return nil, serial.Explain(name, err)
	}
	o.port = port
	return port, nil
}

func (o *openPort) close() {
	o.mu.Lock()
	defer o.mu.Unlock()
	o.closed = true
	if o.port != nil {
		_ = o.port.Close()
	}
}

func (o *openPort) isClosed() bool {
	o.mu.Lock()
	defer o.mu.Unlock()
	return o.closed
}

// do runs a part of the library, which knows no context. On Ctrl-C it takes the port away and does not wait.
func do[T any](ctx context.Context, port *openPort, work func() (T, error)) (T, error) {
	type result struct {
		value T
		err   error
	}
	var none T
	if err := ctx.Err(); err != nil {
		return none, err
	}
	done := make(chan result, 1)
	go func() {
		value, err := work()
		done <- result{value, err}
	}()
	select {
	case <-ctx.Done():
		port.close()
		return none, ctx.Err()
	case r := <-done:
		return r.value, r.err
	}
}

// Open restarts the board on a port into its loader and finds out which chip it is. log can be nil.
func Open(ctx context.Context, connect Connect, port string, log func(string)) (*Chip, error) {
	c := &Chip{name: port, port: newPort(port), options: espflasher.DefaultOptions()}
	c.options.SerialOpener = c.port.open
	c.options.ListUSBPorts = c.port.usbPorts
	if log != nil {
		c.options.Logger = logger(log)
	}
	if runtime.GOOS == "darwin" && strings.Contains(port, "usbmodem") {
		// This can be the built-in port of an ESP32-S3, which needs another reset. The library asks for the
		// USB ID, which it cannot get here without cgo, so let it try both. (Not tried on a board.)
		c.options.ResetMode = espflasher.ResetAuto
	}
	loader, err := do(ctx, c.port, func() (Loader, error) { return connect(port, c.options) })
	if err != nil {
		if ctx.Err() != nil {
			restart(port)
			return nil, ctx.Err()
		}
		var unusable *serial.Error
		if errors.As(err, &unusable) {
			return nil, unusable
		}
		return nil, &Error{
			Code: "no_bootloader", Message: fmt.Sprintf("no ESP32 answers on %s: %v", port, err),
			Hint: "Hold the BOOT button of the board, press RESET, release both, and try again.",
		}
	}
	c.loader = loader
	c.Model = strings.ToLower(strings.ReplaceAll(loader.ChipName(), "-", ""))
	err = c.identify(ctx)
	if err != nil {
		c.Close()
		return nil, err
	}
	return c, nil
}

func (c *Chip) identify(ctx context.Context) error {
	mac, err := do(ctx, c.port, c.loader.MAC)
	if err != nil {
		return c.failed(ctx, "the chip does not tell its address", err)
	}
	c.ID = hex.EncodeToString(mac)
	capacity, err := do(ctx, c.port, func() (uint8, error) {
		_, device, err := c.loader.FlashID()
		return uint8(device), err
	})
	if err != nil {
		return c.failed(ctx, "the chip does not tell the size of its flash", err)
	}
	c.FlashSize = flashSize(capacity)
	return nil
}

// flashSize reads the capacity in the JEDEC ID, as esptool does. 0 if it is not known.
func flashSize(capacity uint8) int64 {
	switch {
	case capacity >= 0x12 && capacity <= 0x1c: // 256 KB to 256 MB
		return 1 << capacity
	case capacity >= 0x20 && capacity <= 0x22: // 64 MB to 256 MB
		return 1 << (capacity - 0x20 + 26)
	case capacity >= 0x32 && capacity <= 0x3a: // 256 KB to 64 MB
		return 1 << (capacity - 0x20)
	}
	return 0
}

// Close starts the firmware and closes the port.
func (c *Chip) Close() {
	if c.port.isClosed() { // by Ctrl-C, and the library may still be using it
		restart(c.name)
		return
	}
	c.loader.Reset()
	_ = c.loader.Close()
}

// restart starts the firmware if the library cannot do it any more. If that fails, the user has to.
func restart(port string) {
	if line, err := serial.Open(port); err == nil {
		_ = line.Reset(context.Background())
		_ = line.Close()
	}
}

// ReadID returns the id of the device on a port, as in GET /info. The chip tells it without its firmware, which
// starts again after that.
func ReadID(ctx context.Context, connect Connect, port string, log func(string)) (string, error) {
	chip, err := Open(ctx, connect, port, log)
	if err != nil {
		return "", err
	}
	chip.Close()
	return chip.ID, nil
}

// Check tells whether an image can be installed here. Nothing is changed. Call it before Erase.
func (c *Chip) Check(image *Image) error {
	if err := image.check(c.Model); err != nil {
		return err
	}
	if c.FlashSize == 0 {
		return &Error{Code: "flash_size_unknown", Message: "the size of the flash is not known, so nothing was written"}
	}
	if c.FlashSize < image.MinFlashSize {
		return &Error{
			Code:    "flash_too_small",
			Message: fmt.Sprintf("the firmware needs %d MB of flash, and this board has %s", image.MinFlashSize>>20, megabytes(c.FlashSize)),
		}
	}
	return nil
}

func megabytes(size int64) string {
	if size < 1<<20 {
		return fmt.Sprintf("%d KB", size>>10)
	}
	return fmt.Sprintf("%d MB", size>>20)
}

// Erase erases the whole flash.
func (c *Chip) Erase(ctx context.Context) error {
	_, err := do(ctx, c.port, func() (struct{}, error) { return struct{}{}, c.loader.EraseFlash(nil) })
	if err != nil {
		return c.failed(ctx, "the flash could not be erased", err)
	}
	return nil
}

// Write writes an image and compares what is in the flash then. progress gets the bytes that are written.
func (c *Chip) Write(ctx context.Context, image *Image, progress func(done int64)) error {
	if err := c.Check(image); err != nil {
		return err
	}
	// The library keeps these options, and there is no other way to change them once the chip is known. If it
	// ever used others, the comparison below would fail.
	c.options.FlashMode, c.options.FlashFreq, c.options.FlashSize = image.Mode, image.Freq, image.Size
	// After Ctrl-C the library can still be at work for a moment.
	var mu sync.Mutex
	ended := false
	defer func() {
		mu.Lock()
		defer mu.Unlock()
		ended = true
	}()
	before := int64(0)
	for _, part := range image.Parts {
		size := int64(len(part.Data))
		sum, err := do(ctx, c.port, func() (string, error) {
			written := before
			err := c.loader.FlashImage(part.Data, part.Offset, func(done, _ int) {
				mu.Lock()
				defer mu.Unlock()
				if !ended {
					progress(written + min(int64(done), size))
				}
			})
			if err != nil {
				return "", err
			}
			// The library compares too, but with what it has made of the file, and it goes on if it gets no
			// answer.
			return c.loader.GetFlashMD5(part.Offset, uint32(size), nil)
		})
		if err != nil {
			return c.failed(ctx, fmt.Sprintf("the %s could not be written", part.Kind), err)
		}
		if want := md5.Sum(part.Data); !strings.EqualFold(sum, hex.EncodeToString(want[:])) {
			return c.failed(ctx, fmt.Sprintf("the %s in the flash is not that of the release", part.Kind), nil)
		}
		before += size
	}
	return nil
}

func (c *Chip) failed(ctx context.Context, what string, err error) error {
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if err != nil {
		what += ": " + err.Error()
	}
	return &Error{Code: "flash_failed", Message: what}
}
