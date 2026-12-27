package serial

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"time"

	"github.com/andyshinn/lumicore-cli/internal/api"
)

// Improv Wi-Fi over serial, https://www.improv-wifi.com/serial/. Its last byte is the version.
const improvHeader = "IMPROV\x01"

// Types of packets.
const (
	PacketState  byte = 1
	PacketError  byte = 2
	PacketRPC    byte = 3
	PacketResult byte = 4
)

// Commands.
const (
	CommandJoin  byte = 1
	CommandState byte = 2
	CommandInfo  byte = 3
	CommandScan  byte = 4
)

// States and errors.
const (
	StateReady        byte = 2
	StateProvisioning byte = 3
	StateProvisioned  byte = 4

	ErrorNone            byte = 0
	ErrorInvalidRPC      byte = 1
	ErrorUnknownRPC      byte = 2
	ErrorUnableToConnect byte = 3
)

const (
	answerTime = 1500 * time.Millisecond // the device forgets a broken request after 1 s
	scanTime   = 20 * time.Second
	joinTime   = 60 * time.Second // the device gives up after 45 s
)

// ErrNotJoined means that the device could not join the network. It keeps the one it had.
var ErrNotJoined = errors.New("the device could not connect to the network")

// Bytes makes the packet as it is sent.
func (p Packet) Bytes() []byte {
	raw := append([]byte(improvHeader), p.Type, byte(len(p.Data)))
	raw = append(raw, p.Data...)
	return append(raw, checksum(raw))
}

func checksum(raw []byte) (sum byte) {
	for _, b := range raw {
		sum += b
	}
	return sum
}

// ParsePacket reads the packet at the start of raw. size is 0 if it is not complete, and the packet is nil
// if it is not complete or damaged.
func ParsePacket(raw []byte) (packet *Packet, size int) {
	const data = len(improvHeader) + 2
	if len(raw) < data || len(raw) < data+int(raw[data-1])+1 {
		return nil, 0
	}
	size = data + int(raw[data-1]) + 1
	if checksum(raw[:size-1]) != raw[size-1] {
		return nil, size
	}
	return &Packet{Type: raw[data-2], Data: slices.Clone(raw[data : size-1])}, size
}

// Request makes a request. ok is false if the texts do not fit.
func Request(command byte, texts ...string) (packet Packet, ok bool) {
	data := []byte{command, 0}
	for _, text := range texts {
		if len(text) > 255 {
			return Packet{}, false
		}
		data = append(append(data, byte(len(text))), text...)
	}
	if len(data) > 255 {
		return Packet{}, false
	}
	data[1] = byte(len(data) - 2)
	return Packet{PacketRPC, data}, true
}

// Texts reads the command and the texts of a request or an answer.
func (p Packet) Texts() (command byte, texts []string, ok bool) {
	if len(p.Data) < 2 || int(p.Data[1]) != len(p.Data)-2 {
		return 0, nil, false
	}
	for rest := p.Data[2:]; len(rest) > 0; {
		end := 1 + int(rest[0])
		if end > len(rest) {
			return 0, nil, false
		}
		texts = append(texts, string(rest[1:end]))
		rest = rest[end:]
	}
	return p.Data[0], texts, true
}

// Device is what the firmware says about itself over Improv.
type Device struct{ Firmware, Version, Chip, Name string }

// Network is a Wi-Fi network that the device sees.
type Network struct {
	SSID    string `json:"ssid"`
	RSSI    int    `json:"rssi"`
	Secured bool   `json:"secured"`
}

// Identify asks what runs on the board, until it answers or wait is over. It does not reset the board.
func (c *Conn) Identify(ctx context.Context, wait time.Duration) (Device, error) {
	for end := time.Now().Add(wait); ; {
		texts, _, err := c.ask(ctx, CommandInfo, min(answerTime, wait))
		if err != nil {
			return Device{}, err
		}
		if len(texts) >= 4 {
			return Device{texts[0], texts[1], texts[2], texts[3]}, nil
		}
		if !time.Now().Before(end) {
			return Device{}, c.silent()
		}
	}
}

func (c *Conn) silent() error {
	return &Error{
		Port: c.port, Code: "no_answer", Message: fmt.Sprintf("no Lumicore firmware answers on %s", c.port),
		Hint: "Install it with: lumicore usb flash",
	}
}

// ask sends a request without texts and waits for the first answer. texts is nil if none comes.
func (c *Conn) ask(ctx context.Context, command byte, wait time.Duration) (texts []string, state byte, err error) {
	request, _ := Request(command)
	if err := c.write(request.Bytes()); err != nil {
		return nil, 0, err
	}
	for end := time.Now().Add(wait); ; {
		packet, err := c.packet(ctx, end)
		if packet == nil || err != nil {
			return nil, state, err
		}
		switch packet.Type {
		case PacketState:
			if len(packet.Data) == 1 {
				state = packet.Data[0]
			}
			if command == CommandState && state != StateProvisioned {
				return nil, state, nil // only then does an address follow
			}
		case PacketResult:
			if got, texts, ok := packet.Texts(); ok && got == command {
				return texts, state, nil
			}
		}
	}
}

// packet returns the next packet, or nil at the time end. It reads over the log.
func (c *Conn) packet(ctx context.Context, end time.Time) (*Packet, error) {
	for {
		left := time.Until(end)
		if left <= 0 {
			return nil, nil
		}
		event, err := c.Next(ctx, left)
		if event == nil || err != nil {
			return nil, err
		}
		if packet, ok := event.(Packet); ok {
			return &packet, nil
		}
	}
}

// Address is the URL at which the device is, or "" if it is not in a network. It waits up to wait for one.
func (c *Conn) Address(ctx context.Context, wait time.Duration) (string, error) {
	answered := false
	for end := time.Now().Add(wait); ; {
		texts, state, err := c.ask(ctx, CommandState, answerTime)
		if err != nil {
			return "", err
		}
		if len(texts) > 0 {
			return texts[0], nil
		}
		answered = answered || state != 0
		if !time.Now().Before(end) {
			if !answered {
				return "", c.silent()
			}
			return "", nil
		}
		if err := sleep(ctx, 500*time.Millisecond); err != nil {
			return "", err
		}
	}
}

// Scan lists the networks, the strongest first and each name once.
func (c *Conn) Scan(ctx context.Context) ([]Network, error) {
	request, _ := Request(CommandScan)
	for range 3 { // it fails while the device joins a network
		if err := c.write(request.Bytes()); err != nil {
			return nil, err
		}
		found, done, err := c.scanned(ctx)
		if done || err != nil {
			return found, err
		}
	}
	return nil, &Error{Port: c.port, Code: "scan_failed", Message: "the device could not look for Wi-Fi networks"}
}

func (c *Conn) scanned(ctx context.Context) (found []Network, done bool, err error) {
	end := time.Now().Add(scanTime)
	for {
		packet, err := c.packet(ctx, end)
		if packet == nil || err != nil {
			return nil, false, err
		}
		if packet.Type == PacketError && len(packet.Data) == 1 && packet.Data[0] != ErrorNone {
			return nil, false, nil
		}
		command, texts, ok := packet.Texts()
		if packet.Type != PacketResult || !ok || command != CommandScan {
			continue
		}
		if len(texts) == 0 {
			break
		}
		if len(texts) < 3 || texts[0] == "" {
			continue // a hidden network
		}
		rssi, _ := strconv.Atoi(texts[1])
		found = append(found, Network{SSID: texts[0], RSSI: rssi, Secured: texts[2] != "NO"})
	}
	slices.SortStableFunc(found, func(a, b Network) int { return b.RSSI - a.RSSI })
	seen := map[string]bool{}
	found = slices.DeleteFunc(found, func(n Network) bool {
		again := seen[n.SSID]
		seen[n.SSID] = true
		return again
	})
	return found, true, nil
}

// CheckNetwork refuses a name or password that does not fit into a request. It needs no device.
func CheckNetwork(ssid, password string) error {
	if len(ssid) > 32 || len(password) > 64 {
		return &Error{Code: "too_long", Message: "the name of a network has at most 32 bytes, and its password at most 64"}
	}
	return nil
}

// Join connects the device to a network and returns the URL at which it is then. The error is ErrNotJoined if the
// device tried and failed. No error contains the password.
func (c *Conn) Join(ctx context.Context, ssid, password string) (string, error) {
	if err := CheckNetwork(ssid, password); err != nil {
		return "", err
	}
	request, _ := Request(CommandJoin, ssid, password)
	if err := c.write(request.Bytes()); err != nil {
		return "", err
	}
	end := time.Now().Add(joinTime)
	for {
		packet, err := c.packet(ctx, end)
		if err != nil {
			return "", err
		}
		if packet == nil {
			return "", &Error{Port: c.port, Code: "no_answer", Message: "the device did not say whether it could connect to the network"}
		}
		switch packet.Type {
		case PacketError:
			if len(packet.Data) != 1 || packet.Data[0] == ErrorNone {
				continue
			}
			if packet.Data[0] == ErrorUnableToConnect {
				return "", ErrNotJoined
			}
			return "", &Error{
				Port: c.port, Code: "improv_error",
				Message: fmt.Sprintf("the device refused the name or the password of the network (Improv error %d)", packet.Data[0]),
			}
		case PacketResult:
			if command, texts, ok := packet.Texts(); ok && command == CommandJoin && len(texts) > 0 {
				return texts[0], nil
			}
		}
	}
}

// Token waits for the line with the token. It comes at the start, 10 s later, and after a long press of the
// button.
func (c *Conn) Token(ctx context.Context, wait time.Duration) (api.Token, error) {
	for end := time.Now().Add(wait); ; {
		left := time.Until(end)
		if left <= 0 {
			return "", &Error{Port: c.port, Code: "no_answer", Message: fmt.Sprintf("the device on %s did not show its token", c.port)}
		}
		event, err := c.Next(ctx, left)
		if err != nil {
			return "", err
		}
		if line, ok := event.(LogLine); ok {
			if token, ok := line.Token(); ok {
				return token, nil
			}
		}
	}
}
