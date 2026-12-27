package flash

import (
	"bytes"
	"crypto/md5"
	"encoding/binary"
	"fmt"
	"slices"

	"github.com/andyshinn/lumicore-cli/internal/release"
)

// Image is everything that is written to a chip.
type Image struct {
	MinFlashSize     int64
	Mode, Freq, Size string // for the headers, such as "dio", "40m" and "4MB"
	Parts            []Part
}

// Part is one file of an image.
type Part struct {
	Kind   string
	Offset uint32
	Data   []byte
}

// maxImage is more than any firmware needs: all parts are in memory at once.
const maxImage = 32 << 20

// NewImage puts together what a release has for a chip. read returns a file of the release, and is only called if
// the list of files is good. Chip.Check checks what is in them.
func NewImage(chip release.Chip, read func(release.File) ([]byte, error)) (*Image, error) {
	missing := map[string]bool{release.Bootloader: true, release.PartitionTable: true, release.OTAData: true, release.App: true}
	size := int64(0)
	for _, file := range chip.Files {
		if !missing[file.Kind] {
			return nil, bad("the part %q is not known or there twice", file.Kind)
		}
		delete(missing, file.Kind)
		size += file.Size
	}
	if len(missing) > 0 {
		return nil, bad("it does not have bootloader, partition-table, otadata and app")
	}
	if size > min(chip.MinFlashSize, maxImage) {
		return nil, bad("its files are larger than the flash")
	}
	image := &Image{MinFlashSize: chip.MinFlashSize, Mode: chip.FlashMode, Freq: chip.FlashFreq, Size: chip.FlashSize}
	for _, file := range chip.Files {
		data, err := read(file.File)
		if err != nil {
			return nil, err
		}
		image.Parts = append(image.Parts, Part{Kind: file.Kind, Offset: uint32(file.Offset), Data: data})
	}
	return image, nil
}

// Bytes is the size of all parts.
func (i *Image) Bytes() (size int64) {
	for _, p := range i.Parts {
		size += int64(len(p.Data))
	}
	return size
}

// What the ROM and the bootloader of a chip expect. These are only checks: what is written, and where, is
// what the release says.
var chips = map[string]struct {
	id         uint16 // in the header of an image
	bootloader int64
	freqs      map[string]byte // the codes in the header. The library knows no others
}{
	"esp32":   {0, 0x1000, map[string]byte{"40m": 0, "26m": 1, "20m": 2, "80m": 0xf}},
	"esp32s3": {9, 0, map[string]byte{"40m": 0, "20m": 2, "80m": 0xf}},
}

const tableOffset = 0x8000

// More codes in that header, which are the same for these chips.
var (
	modeCodes = map[string]byte{"qio": 0, "qout": 1, "dio": 2, "dout": 3}
	sizeCodes = map[string]byte{"1MB": 0, "2MB": 1, "4MB": 2, "8MB": 3, "16MB": 4, "32MB": 5, "64MB": 6, "128MB": 7}
)

func bad(format string, args ...any) error {
	return &Error{Code: "bad_release", Message: fmt.Sprintf("the release is damaged, so nothing was written: "+format, args...)}
}

// span is a piece of the flash, up to but without end.
type span struct {
	name       string
	start, end int64
}

func (s span) overlaps(other span) bool { return s.start < other.end && other.start < s.end }

func overlapping(spans []span) (a, b span, found bool) {
	sorted := slices.Clone(spans)
	slices.SortFunc(sorted, func(a, b span) int { return int(a.start - b.start) })
	for i := 1; i < len(sorted); i++ {
		if sorted[i-1].overlaps(sorted[i]) {
			return sorted[i-1], sorted[i], true
		}
	}
	return a, b, false
}

// check refuses an image that cannot start on a chip, or that would write over the settings and files of the
// user. It trusts nothing but the bytes of the parts.
func (i *Image) check(model string) error {
	chip, known := chips[model]
	if !known {
		return &Error{Code: "unsupported_chip", Message: fmt.Sprintf("this program cannot install firmware on the chip %s", model)}
	}
	mode, knownMode := modeCodes[i.Mode]
	freq, knownFreq := chip.freqs[i.Freq]
	size, knownSize := sizeCodes[i.Size]
	if !knownMode || !knownFreq || !knownSize {
		return bad("its flash settings are not valid for the %s: %q, %q, %q", model, i.Mode, i.Freq, i.Size)
	}
	if i.MinFlashSize < 1<<20<<size {
		return bad("it is made for %s of flash, but asks for less", i.Size)
	}

	parts := map[string]Part{}
	var written []span
	for _, p := range i.Parts {
		if _, again := parts[p.Kind]; again || len(p.Data) == 0 || p.Offset%sectorSize != 0 {
			return bad("the part %q at %#x is not valid", p.Kind, p.Offset)
		}
		switch p.Kind {
		case release.Bootloader, release.App:
			if err := checkHeader(p, chip.id, mode, size<<4|freq); err != nil {
				return err
			}
		case release.PartitionTable, release.OTAData:
		default:
			return bad("the part %q is not known", p.Kind)
		}
		parts[p.Kind] = p
		sectors := (int64(len(p.Data)) + sectorSize - 1) / sectorSize
		written = append(written, span{p.Kind, int64(p.Offset), int64(p.Offset) + sectors*sectorSize})
	}
	if len(parts) != 4 {
		return bad("it does not have bootloader, partition-table, otadata and app")
	}
	if a, b, found := overlapping(written); found {
		return bad("%s and %s overlap", a.name, b.name)
	}
	if int64(parts[release.Bootloader].Offset) != chip.bootloader || parts[release.PartitionTable].Offset != tableOffset {
		return bad("the chip would not find the bootloader or the partition table")
	}
	return i.checkPartitions(parts[release.PartitionTable].Data, written)
}

// checkHeader checks the header of a program for the chip. It must have the settings of the release, so the
// library has nothing to change in it.
func checkHeader(p Part, chip uint16, mode, sizeAndFreq byte) error {
	const magic, headerSize = 0xe9, 24
	d := p.Data
	if len(d) < headerSize || d[0] != magic {
		return bad("the %s is not a program", p.Kind)
	}
	if got := binary.LittleEndian.Uint16(d[12:]); got != chip {
		return bad("the %s is for another chip", p.Kind)
	}
	if d[2] != mode || d[3] != sizeAndFreq {
		return bad("the %s has other flash settings than the manifest", p.Kind)
	}
	return nil
}

// checkPartitions makes sure that each part only touches its own partition, and that all of them fit.
func (i *Image) checkPartitions(table []byte, written []span) error {
	partitions, err := readPartitions(table)
	if err != nil {
		return err
	}
	if a, b, found := overlapping(partitions); found {
		return bad("the partitions %s and %s overlap", a.name, b.name)
	}
	homes := map[string]string{release.OTAData: otaData, release.App: firstSlot}
	for _, home := range homes {
		if n := len(slices.DeleteFunc(slices.Clone(partitions), func(p span) bool { return p.name != home })); n != 1 {
			return bad("the partition table has %d partitions for %s", n, home)
		}
	}
	for _, p := range partitions {
		if p.end > i.MinFlashSize {
			return bad("the partition %s does not fit into the flash", p.name)
		}
		for _, w := range written {
			if homes[w.name] == p.name {
				if w.start != p.start || w.end > p.end {
					return bad("%s does not fit its partition", w.name)
				}
			} else if w.overlaps(p) {
				return bad("%s would write over the partition %s", w.name, p.name)
			}
		}
	}
	return nil
}

// Names for the partitions that get a part. The names in the table are only for people.
const (
	otaData   = "OTA data"
	firstSlot = "OTA slot 0"
)

// readPartitions reads a binary partition table of ESP-IDF.
func readPartitions(table []byte) ([]span, error) {
	const entrySize = 32
	var partitions []span
	for at := 0; at+entrySize <= len(table); at += entrySize {
		entry := table[at : at+entrySize]
		switch magic := binary.LittleEndian.Uint16(entry); magic {
		case 0x50aa:
		case 0xebeb:
			if sum := md5.Sum(table[:at]); !bytes.Equal(sum[:], entry[16:]) {
				return nil, bad("the checksum of the partition table is wrong")
			}
			continue
		case 0xffff:
			if len(partitions) == 0 {
				return nil, bad("the partition table is empty")
			}
			return partitions, nil
		default:
			return nil, bad("the partition table has an entry that is not valid")
		}
		start := int64(binary.LittleEndian.Uint32(entry[4:]))
		p := span{start: start, end: start + int64(binary.LittleEndian.Uint32(entry[8:]))}
		switch [2]byte{entry[2], entry[3]} {
		case [2]byte{1, 0}:
			p.name = otaData
		case [2]byte{0, 0x10}:
			p.name = firstSlot
		default:
			p.name = fmt.Sprintf("%q", bytes.TrimRight(entry[12:28], "\x00"))
		}
		if p.end == p.start {
			return nil, bad("the partition %s is empty", p.name)
		}
		partitions = append(partitions, p)
	}
	return nil, bad("the partition table has no end")
}
