package serial

import (
	"io/fs"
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

// Find returns what is known about a port. Without anything, only its name is set.
func Find(name string, ports func() ([]Port, error)) Port {
	all, _ := ports()
	if i := slices.IndexFunc(all, func(p Port) bool { return p.Name == name }); i >= 0 {
		return all[i]
	}
	return Port{Name: name}
}

// Check fails if another board has the port now, or none. It only can if the system tells the USB ID, and boards
// with the same USB chip often have no serial number, so they look the same.
func (p Port) Check(ports func() ([]Port, error)) error {
	if p.VID == "" {
		return nil
	}
	switch now := Find(p.Name, ports); {
	case now.VID == "":
		return Explain(p.Name, fs.ErrNotExist)
	case now != p:
		return Changed(p.Name)
	}
	return nil
}

// Changed is the error for another board on a port.
func Changed(port string) error {
	return &Error{Port: port, Code: "port_changed", Message: "another board is on the port " + port + " now"}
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
