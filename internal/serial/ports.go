package serial

import (
	"slices"
	"strings"
)

// Port is a serial port on USB.
type Port struct {
	Name    string `json:"name"`
	VID     string `json:"vid,omitempty"` // of the USB device, 4 hex digits. Not known on macOS
	PID     string `json:"pid,omitempty"`
	Product string `json:"product,omitempty"`
	Serial  string `json:"-"` // to recognize it again
}

// Ports lists the ports that can be a board, sorted by name.
func Ports() ([]Port, error) {
	ports, err := listPorts()
	slices.SortFunc(ports, func(a, b Port) int { return strings.Compare(a.Name, b.Name) })
	return ports, err
}

// macPorts chooses from the names in /dev. Without cgo, macOS tells nothing else about them.
func macPorts(names []string) []Port {
	var ports []Port
	for _, name := range names {
		// Each device also has a tty name, which waits for a modem's signal when it is opened.
		rest, found := strings.CutPrefix(name, "/dev/cu.")
		if !found {
			continue
		}
		for _, prefix := range []string{"usbserial", "usbmodem", "wchusbserial", "SLAB_USBtoUART"} {
			if strings.HasPrefix(rest, prefix) {
				ports = append(ports, Port{Name: name})
				break
			}
		}
	}
	return ports
}
