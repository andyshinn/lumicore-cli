// Package usbtest is a fake board on a serial port, with the firmware's log and Improv, and with the loader
// that writes the flash. It follows §4.8 and §6 of the firmware's design and components/lc_net/src/improv_serial.cpp there.
package usbtest

import (
	"bytes"
	"crypto/md5"
	"crypto/sha256"
	_ "embed" // for the log
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/andyshinn/lumicore-cli/internal/flash"
	"github.com/andyshinn/lumicore-cli/internal/serial"
)

const (
	// Port is the port of each board. No computer has it.
	Port = "/dev/cu.usbserial-lumicore-test"
	// Token is the token of a new Board. It is made up.
	Token = "8899aabbccddeeff0011223344556677"
	// ID is that of the fake device in apitest too.
	ID = "0102a3040abc"

	flashSize = 4 << 20
	readTime  = time.Millisecond
)

//go:embed boot.log
var bootLog string // recorded, with another token

// Board is a fake board. Change its fields before it is used.
type Board struct {
	mu sync.Mutex

	Token    string // empty: the log has none
	Firmware string // empty: nothing runs, as on a new chip
	Networks []serial.Network
	Password string // of all networks that need one
	SSID     string // the network it is in, empty if none
	Host     string // its address in a network

	ChipName string
	JEDEC    uint16
	Flash    []byte
	// Fail stops the loader: "connect", "mac", "erase", "write" or "compare".
	Fail string
	// Block holds the loader up in the step Fail until the channel is closed.
	Block chan struct{}

	USB   serial.Port // what the system tells about it. Its name is always Port
	After serial.Port // the same after the loader has started the firmware, if it is set
	ID    string      // that the firmware shows in the log

	Gone int // so many times the port cannot be opened after the loader has started the firmware
	Deaf int // so many requests get no answer

	// Steps are what was done to it: "open", "reset", "loader", "erase", "write <offset>", "start", "join <ssid>".
	Steps []string

	out    []byte // to the computer
	in     []byte
	held   bool // in reset
	gpio0  bool // is low, so a reset ends in the loader
	broken int  // the next reads that fail

	started bool // by the loader
}

// New makes a board with a running firmware that is in no network.
func New() *Board {
	return &Board{
		Token: Token, ID: ID, Firmware: "Lumicore", Host: "192.0.2.10", Password: "correct horse",
		Networks: []serial.Network{
			{SSID: "Far", RSSI: -80, Secured: true}, {SSID: "Example", RSSI: -60, Secured: true},
			{SSID: "", RSSI: -40, Secured: true}, {SSID: "Example", RSSI: -50, Secured: true},
			{SSID: "Caf\u00e9 \x1b[31m", RSSI: -70},
		},
		ChipName: "ESP32", JEDEC: 0x4016, Flash: bytes.Repeat([]byte{0x55}, flashSize),
	}
}

// Did returns the steps as one text.
func (b *Board) Did() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return strings.Join(b.Steps, ", ")
}

// Say adds to what the board sends.
func (b *Board) Say(text string) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.out = append(b.out, text...)
}

// Unplug lets the next reads fail.
func (b *Board) Unplug(reads int) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.broken = reads
}

// Ports lists the port of the board.
func (b *Board) Ports() ([]serial.Port, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	port := b.USB
	if b.started && b.After != (serial.Port{}) {
		port = b.After
	}
	port.Name = Port
	return []serial.Port{port}, nil
}

// Open opens its port, as serial.Open.
func (b *Board) Open(port string) (*serial.Conn, error) { return serial.OpenWith(port, b.open) }

func (b *Board) open(port string) (serial.Line, error) {
	if port != Port {
		return nil, serial.Explain(port, os.ErrNotExist)
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.started && b.Gone > 0 {
		b.Gone--
		return nil, serial.Explain(port, os.ErrNotExist)
	}
	b.Steps = append(b.Steps, "open")
	return (*line)(b), nil
}

func (b *Board) did(step string) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.Steps = append(b.Steps, step)
}

// start is what happens after a reset. b is locked.
func (b *Board) start() {
	b.in, b.out = nil, []byte("\x80x\xf8") // as recorded: what a chip sends while it starts
	if b.Firmware != "" && !b.gpio0 {
		text := bootLog
		if b.Token == "" {
			text = strings.ReplaceAll(text, "API token: TOKEN", "no token")
		}
		text = strings.ReplaceAll(text, "TOKEN", b.Token)
		mac, _ := hex.DecodeString(b.ID)
		text = strings.ReplaceAll(text, "STATION", net.HardwareAddr(mac).String())
		b.out = append(b.out, strings.ReplaceAll(text, "\n", "\r\n")...)
	}
}

// line is the port.
type line Board

func (l *line) Read(data []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.broken > 0 {
		l.broken--
		return 0, errors.New("device not configured")
	}
	if len(l.out) == 0 {
		l.mu.Unlock()
		time.Sleep(readTime)
		l.mu.Lock()
	}
	// In small pieces, so that packets and lines are cut.
	n := copy(data[:min(len(data), 13)], l.out)
	l.out = l.out[n:]
	return n, nil
}

func (l *line) Write(data []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	n := min(len(data), 7)
	l.in = append(l.in, data[:n]...)
	if packet, size := serial.ParsePacket(l.in); size > 0 {
		l.in = l.in[size:]
		if packet != nil && l.Firmware != "" {
			(*Board)(l).answer(packet)
		}
	}
	return n, nil
}

func (l *line) SetDTR(on bool) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.gpio0 = on
	return nil
}

func (l *line) SetRTS(on bool) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.held && !on {
		l.Steps = append(l.Steps, "reset")
		(*Board)(l).start()
	}
	l.held = on
	return nil
}

func (l *line) Close() error { return nil }

func (b *Board) send(kind byte, data ...byte) {
	b.out = append(b.out, '\n')
	b.out = append(b.out, serial.Packet{Type: kind, Data: data}.Bytes()...)
	b.out = append(b.out, '\n')
}

func (b *Board) result(command byte, texts ...string) {
	packet, _ := serial.Request(command, texts...)
	b.send(serial.PacketResult, packet.Data...)
}

func (b *Board) state() byte {
	if b.SSID != "" {
		return serial.StateProvisioned
	}
	return serial.StateReady
}

func (b *Board) url() string { return "http://" + b.Host + "/api/v1/info" }

func (b *Board) answer(packet *serial.Packet) {
	command, texts, ok := packet.Texts()
	if packet.Type != serial.PacketRPC || !ok {
		b.send(serial.PacketError, serial.ErrorInvalidRPC)
		return
	}
	if b.Deaf > 0 {
		b.Deaf--
		return
	}
	b.send(serial.PacketError, serial.ErrorNone)
	switch command {
	case serial.CommandInfo:
		b.result(command, b.Firmware, "0.1.0", "esp32", "Lumicore")
	case serial.CommandState:
		b.send(serial.PacketState, b.state())
		if b.SSID != "" {
			b.result(command, b.url())
		}
	case serial.CommandScan:
		for _, n := range b.Networks {
			secured := "NO"
			if n.Secured {
				secured = "YES"
			}
			b.result(command, n.SSID, strconv.Itoa(n.RSSI), secured)
		}
		b.result(command)
	case serial.CommandJoin:
		b.join(texts)
	default:
		b.send(serial.PacketError, serial.ErrorUnknownRPC)
	}
}

func (b *Board) join(texts []string) {
	if len(texts) != 2 || texts[0] == "" {
		b.send(serial.PacketError, serial.ErrorInvalidRPC)
		return
	}
	b.Steps = append(b.Steps, "join "+texts[0])
	b.send(serial.PacketState, serial.StateProvisioning)
	b.out = append(b.out, "I (100) improv: Connecting to a network\r\n"...)
	for _, n := range b.Networks {
		if n.SSID == texts[0] && (texts[1] == b.Password) == n.Secured {
			b.SSID = n.SSID
			b.send(serial.PacketState, serial.StateProvisioned)
			b.result(serial.CommandJoin, b.url())
			return
		}
	}
	b.send(serial.PacketError, serial.ErrorUnableToConnect)
	b.send(serial.PacketState, b.state())
}

// Loader is a flash.Connect.
func (b *Board) Loader(port string, options *flash.Options) (flash.Loader, error) {
	if port != Port {
		return nil, serial.Explain(port, os.ErrNotExist)
	}
	if options.Logger != nil {
		options.Logger.Logf("Connecting to %s...", port)
	}
	b.did("loader")
	if err := b.fail("connect"); err != nil {
		return nil, err
	}
	return &loader{b, options}, nil
}

func (b *Board) fail(step string) error {
	if b.Fail != step {
		return nil
	}
	if b.Block != nil {
		<-b.Block
	}
	return errors.New("no valid response")
}

type loader struct {
	b       *Board
	options *flash.Options
}

func (l *loader) ChipName() string { return l.b.ChipName }

func (l *loader) MAC() (net.HardwareAddr, error) {
	mac, _ := hex.DecodeString(ID)
	return mac, l.b.fail("mac")
}

func (l *loader) FlashID() (uint8, uint16, error) { return 0, l.b.JEDEC, nil }

func (l *loader) EraseFlash(flash.Progress) error {
	l.b.did("erase")
	if err := l.b.fail("erase"); err != nil {
		return err
	}
	for i := range l.b.Flash {
		l.b.Flash[i] = 0xff
	}
	return nil
}

func (l *loader) FlashImage(data []byte, offset uint32, progress flash.Progress) error {
	o := l.options
	l.b.did("write 0x" + hex.EncodeToString([]byte{byte(offset >> 16), byte(offset >> 8), byte(offset)}) +
		" " + o.FlashMode + " " + o.FlashFreq + " " + o.FlashSize)
	progress(len(data)/2, len(data))
	if err := l.b.fail("write"); err != nil {
		return err
	}
	copy(l.b.Flash[offset:], data)
	l.b.Firmware = "Lumicore"
	progress(len(data), len(data))
	return nil
}

func (l *loader) GetFlashMD5(offset, size uint32, _ flash.Progress) (string, error) {
	sum := md5.Sum(l.b.Flash[offset : offset+size])
	if l.b.Fail == "compare" {
		sum[0]++
	}
	return hex.EncodeToString(sum[:]), nil
}

func (l *loader) Reset() {
	l.b.did("start")
	l.b.mu.Lock()
	defer l.b.mu.Unlock()
	l.b.started = true
	l.b.start()
}

func (l *loader) Close() error { return nil }

// content makes a part with what the CLI checks in it: the header of a program, or a partition table.
func content(chip, kind string, size int) []byte {
	data := bytes.Repeat([]byte(chip+kind), size)[:size]
	switch kind {
	case "bootloader", "app":
		copy(data, []byte{0xe9, 3, 2, 0x20, 0x3c, 6, 8, 0x40, 0xee, 0, 0, 0, 0, 0})
		if chip == "esp32s3" {
			data[3], data[12] = 0x3f, 9
		}
	case "partition-table":
		slot, storage := uint32(0x180000), uint32(0xe0000)
		if chip == "esp32s3" {
			slot, storage = 0x280000, 0x2e0000
		}
		return Table(
			Partition{1, 2, 0x9000, 0x6000, "nvs"}, Partition{1, 1, 0xf000, 0x1000, "phy_init"},
			Partition{1, 0, 0x10000, 0x2000, "otadata"}, Partition{0, 0x10, 0x20000, slot, "ota_0"},
			Partition{0, 0x11, 0x20000 + slot, slot, "ota_1"}, Partition{1, 0x83, 0x20000 + 2*slot, storage, "storage"},
		)
	}
	return data
}

// Partition is an entry of a partition table.
type Partition struct {
	Type, Subtype byte
	Offset, Size  uint32
	Name          string
}

// Table makes a binary partition table, as ESP-IDF does.
func Table(partitions ...Partition) []byte {
	var table []byte
	for _, p := range partitions {
		entry := []byte{0xaa, 0x50, p.Type, p.Subtype}
		entry = binary.LittleEndian.AppendUint32(entry, p.Offset)
		entry = binary.LittleEndian.AppendUint32(entry, p.Size)
		entry = append(append(entry, p.Name...), make([]byte, 20-len(p.Name))...)
		table = append(table, entry...)
	}
	sum := md5.Sum(table)
	table = append(append(table, 0xeb, 0xeb), bytes.Repeat([]byte{0xff}, 14)...)
	table = append(table, sum[:]...)
	return append(table, bytes.Repeat([]byte{0xff}, 3072-len(table))...)
}

// Release writes the files of a small release for a classic ESP32 and an ESP32-S3. change can change the
// manifest before it is written.
func Release(t testing.TB, change func(manifest map[string]any)) string {
	t.Helper()
	folder := t.TempDir()
	chip := func(name string, bootloader, megabytes int, freq string) map[string]any {
		var files []any
		for _, part := range []struct {
			kind         string
			offset, size int
		}{
			{"bootloader", bootloader, 5000}, {"partition-table", 0x8000, 3072}, {"otadata", 0x10000, 8192}, {"app", 0x20000, 100001},
		} {
			data := content(name, part.kind, part.size)
			sum := sha256.Sum256(data)
			file := "lumicore-" + name + "-" + part.kind + ".bin"
			if err := os.WriteFile(filepath.Join(folder, file), data, 0o644); err != nil {
				t.Fatal(err)
			}
			files = append(files, map[string]any{
				"kind": part.kind, "name": file, "offset": part.offset, "size": part.size, "sha256": hex.EncodeToString(sum[:]),
			})
		}
		return map[string]any{
			"min_flash_size": megabytes << 20, "flash_mode": "dio", "flash_freq": freq,
			"flash_size": string(rune('0'+megabytes)) + "MB", "files": files,
		}
	}
	manifest := map[string]any{
		"version": "0.1.0",
		"chips":   map[string]any{"esp32": chip("esp32", 0x1000, 4, "40m"), "esp32s3": chip("esp32s3", 0, 8, "80m")},
		"files":   []any{},
	}
	if change != nil {
		change(manifest)
	}
	text, err := json.Marshal(manifest)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(folder, "manifest.json"), text, 0o644); err != nil {
		t.Fatal(err)
	}
	return folder
}
