package serial_test

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/andyshinn/lumicore-cli/internal/serial"
	"github.com/andyshinn/lumicore-cli/internal/usbtest"
)

func open(t *testing.T, b *usbtest.Board) *serial.Conn {
	t.Helper()
	conn, err := b.Open(usbtest.Port)
	if err != nil {
		t.Fatal(err)
	}
	return conn
}

// lines reads until nothing comes any more.
func lines(t *testing.T, conn *serial.Conn) (lines []serial.LogLine, packets []serial.Packet) {
	t.Helper()
	for {
		event, err := conn.Next(t.Context(), 30*time.Millisecond)
		if err != nil {
			t.Fatal(err)
		}
		switch event := event.(type) {
		case nil:
			return lines, packets
		case serial.LogLine:
			lines = append(lines, event)
		case serial.Packet:
			packets = append(packets, event)
		}
	}
}

func text(lines []serial.LogLine) string {
	var all []string
	for _, line := range lines {
		all = append(all, line.String())
	}
	return strings.Join(all, "|")
}

// Recorded from a Dig2Go, with another address.
const (
	recordedInfo  = "\nIMPROV\x01\x02\x01\x00\xe1\n\nIMPROV\x01\x04 \x03\x1e\bLumicore\x050.1.0\x05esp32\bLumicoreW\n"
	recordedState = "\nIMPROV\x01\x02\x01\x00\xe1\n\nIMPROV\x01\x01\x01\x04\xe4\n"
)

func TestRecordedPackets(t *testing.T) {
	b := usbtest.New()
	conn := open(t, b)
	b.Say("tail of a line\nI (1) a: one\r\n" + recordedInfo + "I (2) a: two\r\n" + recordedState + "I (3) a: no end yet")
	log, packets := lines(t, conn)
	if got := text(log); got != "I (1) a: one|I (2) a: two" {
		t.Errorf("lines: %q", got)
	}
	if len(packets) != 4 {
		t.Fatalf("packets: %v", packets)
	}
	command, texts, ok := packets[1].Texts()
	if want := []string{"Lumicore", "0.1.0", "esp32", "Lumicore"}; !ok || command != serial.CommandInfo || !reflect.DeepEqual(texts, want) {
		t.Errorf("info: %v %q %v", command, texts, ok)
	}
	if got := packets[3]; got.Type != serial.PacketState || string(got.Data) != "\x04" {
		t.Errorf("state: %v", got)
	}
	// Ours are made in the same way.
	if got := string(packets[1].Bytes()); !strings.Contains(recordedInfo, got) {
		t.Errorf("made %q", got)
	}
	b.Say("\r\n")
	if log, _ = lines(t, conn); text(log) != "I (3) a: no end yet" {
		t.Errorf("the last line: %q", text(log))
	}
}

func TestDamagedPackets(t *testing.T) {
	b := usbtest.New()
	conn := open(t, b)
	b.Say("\n" + strings.Replace(recordedInfo, "esp32", "esp3x", 1) + "after\n" + recordedState)
	log, packets := lines(t, conn)
	if text(log) != "after" || len(packets) != 3 {
		t.Errorf("got %q, %v", text(log), packets)
	}
	if testing.Short() {
		return
	}
	b.Say("IMPROV\x01\x04\xffcut\nafter\n") // its end never comes
	time.Sleep(1100 * time.Millisecond)
	if log, _ := lines(t, conn); len(log) != 0 {
		t.Errorf("too early: %q", text(log))
	}
	time.Sleep(1100 * time.Millisecond)
	if log, packets := lines(t, conn); text(log) != "after" || len(packets) != 0 {
		t.Errorf("got %q, %v", text(log), packets)
	}
}

func TestTokenIsHidden(t *testing.T) {
	long := strings.Repeat("x", 4090)
	for sent, want := range map[string]string{
		"I (8) main: API token: " + usbtest.Token:                   "I (8) main: API token: [hidden]",
		"I (8) main: API token: " + usbtest.Token[:20] + "\x80\x80": "I (8) main: API token: [hidden]",
		"I (8) main: API t\x80ken: " + usbtest.Token:                "I (8) main: API t\x80ken: [hidden]",
		"build 8ab94914597156d0":                                    "build 8ab94914597156d0",
		long + "API token: " + usbtest.Token:                        long + "API to",
	} {
		b := usbtest.New()
		conn := open(t, b)
		b.Say(usbtest.Token[5:] + "\r\n" + sent + "\r\n") // opened in the middle of that line
		log, _ := lines(t, conn)
		if text(log) != want {
			t.Errorf("%q: got %q", sent, text(log))
		}
		for _, line := range log {
			for _, format := range []string{"%v", "%s", "%+v", "%#v"} {
				if strings.Contains(fmt.Sprintf(format, line), usbtest.Token) {
					t.Errorf("%s shows the token", format)
				}
			}
		}
	}
}

func TestToken(t *testing.T) {
	b := usbtest.New()
	conn := open(t, b)
	b.Say("\nI (7) main: API token: ffff\r\nI (7) main: API token: " + strings.Repeat("0", 32) + "x\r\n") // damaged
	if err := conn.Reset(t.Context()); err != nil {
		t.Fatal(err)
	}
	token, err := conn.Token(t.Context(), time.Second)
	if err != nil || string(token) != usbtest.Token {
		t.Errorf("got another token, %v", err)
	}
	var e *serial.Error
	if _, err := conn.Token(t.Context(), 20*time.Millisecond); !errors.As(err, &e) || e.Code != "no_answer" {
		t.Errorf("got %v", err)
	}
}

func TestImprov(t *testing.T) {
	b := usbtest.New()
	conn := open(t, b)
	device, err := conn.Identify(t.Context(), time.Second)
	if want := (serial.Device{Firmware: "Lumicore", Version: "0.1.0", Chip: "esp32", Name: "Lumicore"}); err != nil || device != want {
		t.Errorf("got %+v, %v", device, err)
	}
	if address, err := conn.Address(t.Context(), 0); err != nil || address != "" {
		t.Errorf("got %q, %v", address, err)
	}
	networks, err := conn.Scan(t.Context())
	want := []serial.Network{{SSID: "Example", RSSI: -50, Secured: true}, {SSID: "Café \x1b[31m", RSSI: -70}, {SSID: "Far", RSSI: -80, Secured: true}}
	if err != nil || !reflect.DeepEqual(networks, want) {
		t.Errorf("got %+v, %v", networks, err)
	}
	if _, err := conn.Join(t.Context(), "Example", "wrong"); !errors.Is(err, serial.ErrNotJoined) {
		t.Errorf("got %v", err)
	}
	address, err := conn.Join(t.Context(), "Example", b.Password)
	if err != nil || address != "http://192.0.2.10/api/v1/info" {
		t.Errorf("got %q, %v", address, err)
	}
	if got, err := conn.Address(t.Context(), 0); err != nil || got != address {
		t.Errorf("got %q, %v", got, err)
	}
	var e *serial.Error
	for _, texts := range [][2]string{{strings.Repeat("x", 33), ""}, {"x", strings.Repeat("secret", 11)}, {"x", strings.Repeat("secret", 50)}} {
		if _, err := conn.Join(t.Context(), texts[0], texts[1]); !errors.As(err, &e) || e.Code != "too_long" || strings.Contains(err.Error(), "secret") {
			t.Errorf("got %v", err)
		}
	}
	if _, err := conn.Join(t.Context(), "", "x"); !errors.As(err, &e) || e.Code != "improv_error" {
		t.Errorf("got %v", err)
	}
	if got := b.Did(); got != "open, join Example, join Example" {
		t.Errorf("steps: %s", got)
	}
}

func TestPortIsBackAfterAReset(t *testing.T) {
	b := usbtest.New()
	conn := open(t, b)
	b.Unplug(1)
	if err := conn.Reset(t.Context()); err != nil {
		t.Fatal(err)
	}
	b.Unplug(1)
	if _, err := conn.Identify(t.Context(), time.Second); err != nil {
		t.Error(err)
	}
	if got := b.Did(); got != "open, reset, open" {
		t.Errorf("steps: %s", got)
	}
}

func TestIdentifyDoesNotReset(t *testing.T) {
	b := usbtest.New()
	b.Firmware = ""
	var e *serial.Error
	if _, err := open(t, b).Identify(t.Context(), 30*time.Millisecond); !errors.As(err, &e) || e.Code != "no_answer" || b.Did() != "open" {
		t.Errorf("got %v, %s", err, b.Did())
	}
}

func TestAnotherBoardTakesThePort(t *testing.T) {
	b := usbtest.New()
	b.USB = serial.Port{VID: "303a", PID: "1001", Serial: "A"}
	conn := open(t, b)
	if err := conn.Expect(serial.Find(usbtest.Port, b.Ports), b.Ports); err != nil {
		t.Fatal(err)
	}
	b.Unplug(1)
	if _, err := conn.Identify(t.Context(), time.Second); err != nil {
		t.Errorf("the same board is back: %v", err)
	}
	b.USB.Serial = "B"
	b.Unplug(1)
	var e *serial.Error
	if _, err := conn.Join(t.Context(), "Example", b.Password); !errors.As(err, &e) || e.Code != "port_changed" {
		t.Errorf("got %v", err)
	}
}

func TestStation(t *testing.T) {
	for line, want := range map[string]string{
		"I (1065) wifi:mode : sta (d0:ef:76:00:00:01)":                              "d0ef76000001",
		"I (1065) wifi:mode : sta (d0:ef:76:00:00:01) + softAP (d0:ef:76:00:00:02)": "d0ef76000001",
		"I (1065) wifi:mode : softAP (d0:ef:76:00:00:02)":                           "",
	} {
		b := usbtest.New()
		conn := open(t, b)
		b.Say("\n" + line + "\n")
		lines(t, conn)
		if got := conn.Station(); got != want {
			t.Errorf("%s: got %q", line, got)
		}
	}
}

func TestInterrupted(t *testing.T) {
	b := usbtest.New()
	conn := open(t, b)
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Millisecond)
	defer cancel()
	if _, err := conn.Next(ctx, 0); !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("got %v", err)
	}
}

func TestExplain(t *testing.T) {
	for cause, code := range map[error]string{fs.ErrNotExist: "port_not_found", fs.ErrPermission: "port_denied", errors.New("x"): "port_failed"} {
		var e *serial.Error
		if err := serial.Explain("p", fmt.Errorf("open: %w", cause)); !errors.As(err, &e) || e.Code != code {
			t.Errorf("%v: got %v", cause, err)
		}
	}
	_, err := serial.Open("/dev/lumicore-no-such-port")
	var e *serial.Error
	if !errors.As(err, &e) || e.Code != "port_not_found" {
		t.Errorf("got %v", err)
	}
}
