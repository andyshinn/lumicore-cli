package serial

import driver "go.bug.st/serial"

func listPorts() ([]Port, error) {
	names, err := driver.GetPortsList()
	return macPorts(names), err
}
