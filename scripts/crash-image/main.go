// Command crash-image changes an app image of the firmware so that it crashes at its first instruction, to
// test the rollback of a device. The image stays valid, so the device installs it:
//
//	go run ./scripts/crash-image <image> <new image>
package main

import (
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"fmt"
	"os"
)

func main() {
	if len(os.Args) != 3 {
		fmt.Fprintln(os.Stderr, "usage: crash-image <image> <new image>")
		os.Exit(2)
	}
	image, err := os.ReadFile(os.Args[1])
	if err == nil {
		err = crash(image)
	}
	if err == nil {
		err = os.WriteFile(os.Args[2], image, 0o600)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "error:", err)
		os.Exit(1)
	}
}

// crash follows esp_image_format.h of ESP-IDF: a header, segments with an address and a length, a checksum at
// the end of a block of 16 bytes, and the SHA-256 of all that.
func crash(image []byte) error {
	const header, segmentHeader = 24, 8
	bad := errors.New("this is not an app image with a SHA-256")
	if len(image) < header+sha256.Size || image[0] != 0xe9 || image[23] != 1 {
		return bad
	}
	content := image[:len(image)-sha256.Size]
	sum := sha256.Sum256(content)
	if [sha256.Size]byte(image[len(content):]) != sum {
		return bad
	}
	entry := binary.LittleEndian.Uint32(image[4:])
	checksum, found, at := byte(0xef), false, header
	for range image[1] {
		if at+segmentHeader > len(content) {
			return bad
		}
		address, size := binary.LittleEndian.Uint32(content[at:]), int(binary.LittleEndian.Uint32(content[at+4:]))
		at += segmentHeader
		if size > len(content)-at {
			return bad
		}
		segment := content[at : at+size]
		if entry >= address && int64(entry)+3 <= int64(address)+int64(size) {
			copy(segment[entry-address:], []byte{0, 0, 0}) // ILL, an illegal instruction of Xtensa
			found = true
		}
		for _, b := range segment {
			checksum ^= b
		}
		at += size
	}
	end := at | 15 // of the block
	if !found || end != len(content)-1 {
		return bad
	}
	content[end] = checksum
	sum = sha256.Sum256(content)
	copy(image[len(content):], sum[:])
	return nil
}
