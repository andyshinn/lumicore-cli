package serial

import "testing"

func TestMacPorts(t *testing.T) {
	got := macPorts([]string{
		"/dev/cu.Bluetooth-Incoming-Port", "/dev/cu.debug-console", "/dev/cu.usbserial-410", "/dev/tty.usbserial-410",
		"/dev/cu.usbmodem5101", "/dev/cu.wchusbserial410", "/dev/cu.SLAB_USBtoUART",
	})
	if len(got) != 4 || got[0].Name != "/dev/cu.usbserial-410" {
		t.Errorf("got %v", got)
	}
}
