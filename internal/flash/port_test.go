package flash

import (
	"errors"
	"testing"
	"time"

	driver "go.bug.st/serial"
	"tinygo.org/x/espflasher/pkg/espflasher"

	"github.com/andyshinn/lumicore-cli/internal/serial"
)

// silent is a port on which nothing answers.
type silent struct{ driver.Port }

func (silent) Read([]byte) (int, error)           { time.Sleep(time.Millisecond); return 0, nil }
func (silent) Write(data []byte) (int, error)     { return len(data), nil }
func (silent) Drain() error                       { return nil }
func (silent) ResetInputBuffer() error            { return nil }
func (silent) SetDTR(bool) error                  { return nil }
func (silent) SetRTS(bool) error                  { return nil }
func (silent) SetMode(*driver.Mode) error         { return nil }
func (silent) SetReadTimeout(time.Duration) error { return nil }
func (silent) SetDTRAndRTS(bool, bool) error      { return nil }
func (silent) Close() error                       { return nil }

var (
	chosen = serial.Port{Name: "ttyACM0", VID: "303a", PID: "4001", Serial: "A"}
	other  = serial.Port{Name: "ttyACM1", VID: "303a", PID: "1001", Serial: "B"}
)

func fakePort(ports *[]serial.Port, dialed *[]string) *openPort {
	o := &openPort{
		name:  chosen.Name,
		ports: func() ([]serial.Port, error) { return *ports, nil },
		dial: func(name string, _ *driver.Mode) (driver.Port, error) {
			*dialed = append(*dialed, name)
			return silent{}, nil
		},
	}
	o.board = serial.Find(o.name, o.ports)
	return o
}

// The library restarts a board with USB-OTG and takes the first USB Serial/JTAG port that it sees then. That can be
// another board, which was there all the time.
func TestLibraryNeverTakesAnotherPort(t *testing.T) {
	ports, dialed := []serial.Port{chosen, other}, []string{}
	o := fakePort(&ports, &dialed)
	options := espflasher.DefaultOptions()
	options.ConnectAttempts = 1
	options.SerialOpener, options.ListUSBPorts = o.open, o.usbPorts
	if _, err := Library(chosen.Name, options); err == nil {
		t.Error("no error")
	}
	for _, name := range dialed {
		if name != chosen.Name {
			t.Errorf("opened %s", name)
		}
	}
	if len(dialed) == 0 {
		t.Error("nothing was opened")
	}
}

func TestPortMustStayTheSameBoard(t *testing.T) {
	ports, dialed := []serial.Port{chosen, other}, []string{}
	o := fakePort(&ports, &dialed)
	open := func(name string) string {
		_, err := o.open(name, nil)
		var e *serial.Error
		if errors.As(err, &e) {
			return e.Code
		}
		return ""
	}
	if got := open(other.Name); got != "port_changed" {
		t.Errorf("another name: %q", got)
	}
	if got := open(chosen.Name) + open(chosen.Name); got != "" {
		t.Errorf("the same board: %q", got)
	}
	ports = []serial.Port{other}
	if got := open(chosen.Name); got != "port_not_found" {
		t.Errorf("the board is gone: %q", got)
	}
	ports = []serial.Port{{Name: chosen.Name, VID: "303a", PID: "4001", Serial: "B"}}
	if got := open(chosen.Name); got != "port_changed" {
		t.Errorf("another board has its name: %q", got)
	}
	if len(dialed) != 2 {
		t.Errorf("opened %v", dialed)
	}
}
