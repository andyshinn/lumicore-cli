//go:build !darwin

package serial

import (
	"strings"

	"go.bug.st/serial/enumerator" // needs cgo on macOS
)

func listPorts() ([]Port, error) {
	all, err := enumerator.GetDetailedPortsList()
	if err != nil {
		return nil, err
	}
	var ports []Port
	for _, p := range all {
		if p.IsUSB {
			ports = append(ports, Port{
				Name: p.Name, VID: strings.ToLower(p.VID), PID: strings.ToLower(p.PID), Product: p.Product, Serial: p.SerialNumber,
			})
		}
	}
	return ports, nil
}
