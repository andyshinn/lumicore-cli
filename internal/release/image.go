package release

import (
	"bytes"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
)

// Image is what the header of an app image says.
type Image struct {
	Chip    string // as chip.model of GET /info
	Project string // "lumicore"
	Build   string // as firmware.build of GET /info
}

// The names that the firmware gives to esp_chip_id_t.
var chipNames = map[uint16]string{
	0: "esp32", 2: "esp32s2", 5: "esp32c3", 9: "esp32s3", 12: "esp32c2", 13: "esp32c6", 16: "esp32h2",
	18: "esp32p4", 20: "esp32c61", 23: "esp32c5",
}

// ParseImage reads the start of an app image. It does not check the rest: a release has a checksum, and the
// device checks the SHA-256 that is in the image.
func ParseImage(data []byte) (Image, error) {
	// Offsets from esp_image_header_t and esp_app_desc_t, as in lc_ota/src/image_header.cpp of the firmware.
	const (
		chipID      = 12
		description = 32
		project     = description + 48
		elfHash     = description + 144
		end         = description + 256
	)
	if len(data) < end || data[0] != 0xe9 {
		return Image{}, errors.New("this is not an app image for an ESP32")
	}
	id := binary.LittleEndian.Uint16(data[chipID:])
	image := Image{Chip: chipNames[id]}
	if image.Chip == "" {
		image.Chip = fmt.Sprintf("with the number %d", id)
	}
	if !bytes.Equal(data[description:description+4], []byte{0x32, 0x54, 0xcd, 0xab}) {
		return image, errors.New("this is not an app image, but perhaps a bootloader")
	}
	name, _, _ := bytes.Cut(data[project:project+32], []byte{0})
	image.Project = string(name)
	image.Build = hex.EncodeToString(data[elfHash : elfHash+8])
	return image, nil
}
