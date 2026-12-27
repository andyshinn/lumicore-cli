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

	unread int                          // looks that could not read what is there
	load   func(string) ([]byte, error) // nil: readScript
}

// A save can take a moment, in which the file is missing. After this many looks it is really gone.
const goneAfter = 20

// An editor can lock the file for a moment.
const unreadAfter = 5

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
// Without a file it returns errFileGone, once. A file that cannot be read is tried again, with its error once.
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
	if !settled {
		w.unread = 0
	}
	if !settled || sameFile(info, w.seen) {
		return nil, false, nil
	}
	load := w.load
	if load == nil {
		load = readScript
	}
	text, err = load(w.path)
	after, statErr := os.Stat(w.path)
	if statErr != nil || !sameFile(info, after) {
		w.last = nil // it is being written, so look again
		return nil, false, nil
	}
	if err != nil {
		if w.unread++; w.unread != unreadAfter {
			err = nil
		}
		return nil, false, err
	}
	w.seen, w.unread = info, 0
	return text, true, nil
}

func sameFile(a, b os.FileInfo) bool {
	return a != nil && b != nil && a.Size() == b.Size() && a.ModTime().Equal(b.ModTime()) && os.SameFile(a, b)
}
