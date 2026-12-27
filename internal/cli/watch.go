package cli

import (
	"errors"
	"os"
)

// fileWatch notices when a file is saved. It looks at the file again and again instead of waiting for
// events of the system: that also sees editors that replace the file, needs no library, and works with
// network drives and mounted folders.
type fileWatch struct {
	path string
	seen os.FileInfo // what was read last
	last os.FileInfo // at the last look, nil if there was no file
	gone int         // looks without a file
}

// A save can take a moment, in which the file is missing. After this many looks it is really gone.
const goneAfter = 20

var errFileGone = errors.New("the file is gone")

// read reads the file for the first time.
func (w *fileWatch) read() ([]byte, error) {
	info, err := os.Stat(w.path)
	if err != nil {
		return nil, err
	}
	text, err := readScript(w.path)
	w.seen, w.last = info, info
	return text, err
}

// poll returns the text if the file was saved since the last one that was read. It waits until two
// looks in a row see the same, so that half a file is not read, and saves close together count as one.
// Without a file it returns errFileGone, once.
func (w *fileWatch) poll() (text []byte, saved bool, err error) {
	info, err := os.Stat(w.path)
	if err != nil {
		w.last = nil
		if w.gone++; w.gone == goneAfter {
			return nil, false, errFileGone
		}
		return nil, false, nil
	}
	w.gone = 0
	settled := sameFile(info, w.last)
	w.last = info
	if !settled || sameFile(info, w.seen) {
		return nil, false, nil
	}
	text, err = readScript(w.path)
	after, statErr := os.Stat(w.path)
	if statErr != nil || !sameFile(info, after) {
		w.last = nil // it is being written, so look again
		return nil, false, nil
	}
	w.seen = info
	return text, err == nil, err
}

func sameFile(a, b os.FileInfo) bool {
	return a != nil && b != nil && a.Size() == b.Size() && a.ModTime().Equal(b.ModTime()) && os.SameFile(a, b)
}
