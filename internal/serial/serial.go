// Package serial talks to a device over USB: ports, the log with the token, and Improv, which joins Wi-Fi.
// It follows §4.8 and §6 of the firmware's design.
package serial

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"regexp"
	"runtime"
	"strings"
	"syscall"
	"time"

	driver "go.bug.st/serial"
)

const (
	baudRate = 115200

	readTime   = 100 * time.Millisecond // how long a read waits, and so how fast Ctrl-C is
	resetTime  = 100 * time.Millisecond
	reopenTime = 10 * time.Second
	reopenWait = 250 * time.Millisecond
)

// Error is a port that cannot be used, or a device that does not answer on it.
type Error struct {
	Port    string
	Code    string // stable: port_not_found, port_busy, port_denied, port_failed, port_lost, port_changed, no_answer
	Message string
	Hint    string
}

func (e *Error) Error() string { return e.Message }

// Line is an open port. Read returns 0 bytes and no error if nothing comes for a moment.
type Line interface {
	Read([]byte) (int, error)
	Write([]byte) (int, error)
	SetDTR(on bool) error
	SetRTS(on bool) error
	Close() error
}

// Conn is a connection to the running firmware. It is not for several goroutines.
type Conn struct {
	port  string
	line  Line
	open  func(port string) (Line, error)
	split splitter
	queue []Event

	check   func() error // that it is still the same board, when the port was opened again
	station string       // from the log
}

// Open opens a port without resetting the board.
func Open(port string) (*Conn, error) { return OpenWith(port, openLine) }

// OpenWith is Open with another way to open the port, for tests.
func OpenWith(port string, open func(string) (Line, error)) (*Conn, error) {
	line, err := open(port)
	if err != nil {
		return nil, err
	}
	c := &Conn{port: port, line: line, open: open, check: func() error { return nil }}
	c.split.restart() // it can be in the middle of a line
	return c, nil
}

// Expect lets the connection fail if another board takes the port. It also checks now. Call it before sending
// anything secret.
func (c *Conn) Expect(board Port, ports func() ([]Port, error)) error {
	c.check = func() error { return board.Check(ports) }
	return c.check()
}

// Station is the id of the device, from the line of the log in which ESP-IDF tells its address in Wi-Fi. It is
// empty if that line was not seen, and must not be relied on to be there.
func (c *Conn) Station() string { return c.station }

// OpenAgain is open for a port that can be gone for some seconds, because the board has just started.
func OpenAgain(ctx context.Context, board Port, ports func() ([]Port, error), open func(string) (*Conn, error)) (*Conn, error) {
	for end := time.Now().Add(reopenTime); ; {
		conn, err := open(board.Name)
		if err == nil {
			if err = conn.Expect(board, ports); err == nil {
				return conn, nil
			}
			_ = conn.Close()
		}
		if isChanged(err) || time.Now().After(end) {
			return nil, err
		}
		if err := sleep(ctx, reopenWait); err != nil {
			return nil, err
		}
	}
}

func openLine(port string) (Line, error) {
	line, err := driver.Open(port, &driver.Mode{
		BaudRate: baudRate,
		// Systems open a port with both on. Turning both off at once does not reset a board, but one after
		// the other does.
		InitialStatusBits: &driver.ModemOutputBits{},
	})
	if err != nil {
		return nil, Explain(port, err)
	}
	if err := line.SetReadTimeout(readTime); err != nil {
		_ = line.Close()
		return nil, Explain(port, err)
	}
	return line, nil
}

// Close closes the port. The board goes on.
func (c *Conn) Close() error { return c.line.Close() }

// Port is the name of the port.
func (c *Conn) Port() string { return c.port }

// Reset restarts the board. What it sent before is dropped.
func (c *Conn) Reset(ctx context.Context) error {
	// DTR is GPIO0, which must be high, or the chip waits for new firmware. RTS holds the chip in reset. The
	// built-in USB port of an ESP32-S3 takes the same signals. It can be gone after the first, so errors of
	// the others only show when the port is read. (Not tried: no such board was available.)
	if err := errors.Join(c.line.SetDTR(false), c.line.SetRTS(true)); err != nil {
		if err := c.reopen(ctx, err); err != nil {
			return err
		}
		if err := errors.Join(c.line.SetDTR(false), c.line.SetRTS(true)); err != nil {
			return Explain(c.port, err)
		}
	}
	if err := sleep(ctx, resetTime); err != nil {
		_ = c.line.SetRTS(false) // do not leave it off
		return err
	}
	// Bytes that are still waiting are from before the reset.
	buffer := make([]byte, 4096)
	for range 16 {
		if n, err := c.line.Read(buffer); n == 0 || err != nil {
			break
		}
	}
	_ = c.line.SetRTS(false)
	c.queue = nil
	c.split.restart()
	return nil
}

// Next returns the next line or packet. It gives up after wait with a nil Event; 0 waits forever.
func (c *Conn) Next(ctx context.Context, wait time.Duration) (Event, error) {
	end := time.Now().Add(wait)
	buffer := make([]byte, 4096)
	for {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if len(c.queue) > 0 {
			event := c.queue[0]
			c.queue = c.queue[1:]
			if line, ok := event.(LogLine); ok {
				if found := stationFormat.FindStringSubmatch(line.raw); found != nil {
					c.station = strings.ReplaceAll(found[1], ":", "")
				}
			}
			return event, nil
		}
		if wait > 0 && time.Now().After(end) {
			return nil, nil
		}
		n, err := c.line.Read(buffer)
		if err != nil {
			if err := c.reopen(ctx, err); err != nil {
				return nil, err
			}
			c.split.restart()
			continue
		}
		c.queue = append(c.queue, c.split.push(buffer[:n], time.Now())...)
	}
}

// reopen waits for a port that is gone. A chip with built-in USB takes its port away when it restarts.
func (c *Conn) reopen(ctx context.Context, cause error) error {
	_ = c.line.Close()
	for end := time.Now().Add(reopenTime); time.Now().Before(end); {
		if err := sleep(ctx, reopenWait); err != nil {
			return err
		}
		line, err := c.open(c.port)
		if err != nil {
			continue
		}
		if err := c.check(); err != nil {
			_ = line.Close()
			if isChanged(err) {
				return err
			}
			continue
		}
		c.line = line
		return nil
	}
	return &Error{Port: c.port, Code: "port_lost", Message: fmt.Sprintf("the connection to %s is lost: %v", c.port, cause)}
}

// ESP-IDF 6.1: "I (1065) wifi:mode : sta (01:02:a3:04:0a:bc) + softAP (...)".
var stationFormat = regexp.MustCompile(`wifi:mode : .*\bsta \(([0-9a-f]{2}(?::[0-9a-f]{2}){5})\)`)

func isChanged(err error) bool {
	var e *Error
	return errors.As(err, &e) && e.Code == "port_changed"
}

func (c *Conn) write(data []byte) error {
	for len(data) > 0 {
		n, err := c.line.Write(data)
		if err != nil {
			return Explain(c.port, err)
		}
		if n == 0 {
			return Explain(c.port, errors.New("nothing can be sent"))
		}
		data = data[n:]
	}
	return nil
}

// Explain makes an Error from one of the serial library, or of the system.
func Explain(port string, err error) error {
	var known *Error
	if errors.As(err, &known) {
		return known
	}
	e := &Error{Port: port, Code: "port_failed", Message: fmt.Sprintf("cannot use the port %s: %v", port, err)}
	code := driver.PortErrorCode(-1)
	var failed *driver.PortError
	if errors.As(err, &failed) {
		code = failed.Code()
	}
	switch {
	case code == driver.PortNotFound || errors.Is(err, fs.ErrNotExist):
		e.Code, e.Message = "port_not_found", fmt.Sprintf("there is no port %s", port)
		e.Hint = "See them with: lumicore usb list"
	case code == driver.PortBusy || errors.Is(err, syscall.EBUSY):
		e.Code, e.Message = "port_busy", fmt.Sprintf("another program uses the port %s", port)
		e.Hint = "Close it, for example a serial monitor, and try again."
	case code == driver.PermissionDenied || errors.Is(err, fs.ErrPermission):
		e.Code, e.Message = "port_denied", fmt.Sprintf("you are not allowed to use the port %s", port)
		if runtime.GOOS == "linux" {
			e.Hint = "Add yourself to the group that owns it, dialout or uucp, and log in again: sudo usermod -aG dialout $USER"
		}
	}
	return e
}

func sleep(ctx context.Context, pause time.Duration) error {
	timer := time.NewTimer(pause)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}
