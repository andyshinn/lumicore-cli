package apitest

import (
	"bytes"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"net/http"
	"time"
)

// Firmware is what new firmware does. All but Works end in a return to the old one.
type Firmware int

// The kinds of new firmware.
const (
	Works        Firmware = iota // it is confirmed after 30 s
	Crashes                      // at once
	CrashesLater                 // after 10 s in which it answers
	NoWiFi                       // it never answers, and goes back after 10 minutes
	NoTrial                      // it answers, but is not confirmed, and goes back after 10 minutes
)

const (
	appSlotSize  = 0x180000
	confirmAfter = 30 * time.Second
	rollBack     = 10 * time.Minute
	bootTime     = 3 * time.Second // until it answers
)

// The device has its own clock, which only Advance moves. So tests do not wait for real.
type power struct {
	now, started time.Duration
	restartAt    time.Duration // 0: no restart is coming
	installed    []byte        // starts with the next restart
	previous     *Info         // to go back to, during the trial
	inUse        Config
}

func newPower(d *Device) power {
	now := 24 * time.Hour
	return power{now: now, started: now - time.Duration(d.Info.UptimeS)*time.Second, inUse: d.Config}
}

// Advance lets time pass on the device. It restarts, confirms firmware and goes back meanwhile.
func (d *Device) Advance(t time.Duration) {
	d.mu.Lock()
	defer d.mu.Unlock()
	const step = 50 * time.Millisecond
	for end := d.power.now + t; d.power.now < end; {
		d.power.now += min(step, end-d.power.now)
		d.tick()
	}
	d.Info.UptimeS = int((d.power.now - d.power.started) / time.Second)
}

// Restart is a power cut. It ends a trial. Call it within Update.
func (d *Device) Restart() {
	if d.power.previous != nil {
		d.goBack()
		return
	}
	d.start()
}

func (d *Device) start() {
	p := &d.power
	p.started, p.restartAt, p.inUse = p.now, 0, d.Config
	d.Info.UptimeS = 0
}

func (d *Device) goBack() {
	firmware := *d.power.previous
	d.Info.Version, d.Info.Firmware = firmware.Version, firmware.Firmware
	d.power.previous = nil
	d.start()
}

func (d *Device) tick() {
	p := &d.power
	if p.restartAt != 0 && p.now >= p.restartAt {
		d.start()
		if image := p.installed; image != nil {
			before := d.Info
			p.previous, p.installed = &before, nil
			version, _, _ := bytes.Cut(image[48:80], []byte{0})
			d.Info.Version = string(version)
			d.Info.Firmware.Build = hex.EncodeToString(image[176:184])
			d.Info.Firmware.Slot = map[string]string{"ota_0": "ota_1", "ota_1": "ota_0"}[before.Firmware.Slot]
			d.Info.Firmware.Confirmed = false
		}
	}
	if p.previous == nil {
		return
	}
	switch age := p.now - p.started; {
	case d.NewFirmware == Works && age >= bootTime+confirmAfter:
		d.Info.Firmware.Confirmed = true
		p.previous = nil
	case d.NewFirmware == Crashes, d.NewFirmware == CrashesLater && age >= bootTime+10*time.Second, age >= rollBack:
		d.goBack()
	}
}

// off tells whether the device does not answer.
func (d *Device) off() bool {
	return d.power.now-d.power.started < bootTime || (d.power.previous != nil && d.NewFirmware == NoWiFi)
}

// Lose lets the device do what the request says, but the answer does not arrive.
func (d *Device) Lose() Fault {
	return func(_ http.ResponseWriter, r Request) bool {
		d.answer(r, false)
		panic(http.ErrAbortHandler)
	}
}

func updateRoutes() []route {
	return []route{
		{method: http.MethodPost, path: "/restart", auth: true, handle: postRestart},
		{method: http.MethodPost, path: "/ota", auth: true, limit: 1 << 30, handle: postOTA},
	}
}

func (d *Device) mayRestart() *response {
	if !d.Info.Firmware.Confirmed {
		answer := failure(http.StatusServiceUnavailable, "not_confirmed", "the running firmware is still on trial, try again in 30 seconds")
		answer.header = http.Header{"Retry-After": {"30"}}
		return &answer
	}
	if d.power.restartAt != 0 {
		return refuse(failure(http.StatusConflict, "restarting", "the device is restarting"))
	}
	return nil
}

func postRestart(d *Device, _ Request) response {
	if bad := d.mayRestart(); bad != nil {
		return *bad
	}
	d.power.restartAt = d.power.now + time.Second
	return ok(struct {
		Restarting bool `json:"restarting"`
	}{true})
}

func postOTA(d *Device, r Request) response {
	image := r.Body
	bad := func(code, message string) response { return failure(http.StatusBadRequest, code, message) }
	if len(image) == 0 {
		return bad("empty_body", "send the image as the body")
	}
	if refused := d.mayRestart(); refused != nil {
		return *refused
	}
	chips := map[string]uint16{"esp32": 0, "esp32s3": 9}
	switch {
	case len(image) > appSlotSize:
		return failure(http.StatusRequestEntityTooLarge, "image_too_large", "image does not fit the app slot")
	case len(image) < 288 || image[0] != 0xe9:
		return bad("not_firmware", "body is not an ESP-IDF app image")
	case binary.LittleEndian.Uint16(image[12:]) != chips[d.Info.Chip.Model]:
		return bad("wrong_chip", "image cannot run on this chip")
	case !bytes.Equal(image[32:36], []byte{0x32, 0x54, 0xcd, 0xab}):
		return bad("not_firmware", "body is not an ESP-IDF app image")
	case !bytes.HasPrefix(image[80:112], []byte("lumicore\x00")):
		return bad("wrong_project", "image is not Lumicore firmware")
	}
	content := len(image) - sha256.Size
	if sum := sha256.Sum256(image[:content]); image[23] != 1 || !bytes.Equal(sum[:], image[content:]) {
		return bad("invalid_image", "image is damaged or incomplete")
	}
	d.power.installed = image
	d.power.restartAt = d.power.now + time.Second
	return ok(struct {
		Installed  bool `json:"installed"`
		Restarting bool `json:"restarting"`
	}{true, true})
}
