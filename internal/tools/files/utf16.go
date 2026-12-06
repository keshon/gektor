package files

import (
	"bufio"
	"encoding/binary"
	"fmt"
	"io"
	"unicode/utf16"
	"unicode/utf8"
)

// isUTF16 reports a BOM-prefixed UTF-16 file, which text patches refuse:
// byte-matching UTF-8 old_content against UTF-16 bytes never hits, and a
// silent re-encode would corrupt the file for its real consumer.
//
// Without this guard the model sees "old_content not found" forever and
// has no way to learn why: a live run circled for seven steps re-reading
// the same file, because every re-read came back as mojibake it could not
// match against the plain text it had just been shown.
func isUTF16(data []byte) bool {
	return len(data) >= 2 && ((data[0] == 0xFF && data[1] == 0xFE) ||
		(data[0] == 0xFE && data[1] == 0xFF))
}

// refuseUTF16 is the patch-side guard: name the encoding and the fix
// instead of letting the caller fail a match that can never succeed.
func refuseUTF16(tool, path string, data []byte) error {
	if !isUTF16(data) {
		return nil
	}
	enc := "utf-16le"
	if data[0] == 0xFE {
		enc = "utf-16be"
	}
	return fmt.Errorf("%s: %s is %s (BOM-prefixed, not UTF-8) — old_content can never match its bytes. "+
		"Convert it first (e.g. run_shell: python -c \"open('%s','rb').read().decode('utf-16').encode('utf-8')\" "+
		"written to the same path), then patch it", tool, path, enc, path)
}

// utf16Reader decodes incrementally; a huge UTF-16 file needs no full copy.
type utf16Reader struct {
	reader  *bufio.Reader
	little  bool
	pending []byte
	encoded [utf8.UTFMax]byte
	unit    uint16
	hasUnit bool
}

func (r *utf16Reader) next() (uint16, error) {
	if r.hasUnit {
		r.hasUnit = false
		return r.unit, nil
	}
	var data [2]byte
	if _, err := io.ReadFull(r.reader, data[:]); err != nil {
		return 0, err
	}
	if r.little {
		return binary.LittleEndian.Uint16(data[:]), nil
	}
	return binary.BigEndian.Uint16(data[:]), nil
}
func (r *utf16Reader) Read(p []byte) (int, error) {
	written := 0
	for written < len(p) {
		if len(r.pending) == 0 {
			unit, err := r.next()
			if err != nil {
				if err == io.EOF && written > 0 {
					return written, nil
				}
				return written, err
			}
			decoded := rune(unit)
			if unit >= 0xd800 && unit <= 0xdbff {
				low, err := r.next()
				if err == io.EOF {
					decoded = utf8.RuneError
				} else if err != nil {
					return written, err
				} else if low >= 0xdc00 && low <= 0xdfff {
					decoded = utf16.DecodeRune(rune(unit), rune(low))
				} else {
					decoded = utf8.RuneError
					r.unit = low
					r.hasUnit = true
				}
			} else if unit >= 0xdc00 && unit <= 0xdfff {
				decoded = utf8.RuneError
			}
			r.pending = utf8.AppendRune(r.encoded[:0], decoded)
		}
		n := copy(p[written:], r.pending)
		r.pending = r.pending[n:]
		written += n
	}
	return written, nil
}
