package files

import "strings"

// normalizeContent strips a BOM and converts CRLF to LF for matching.
// Returns the normalized text and the file's original line ending.
func normalizeContent(data []byte) (text, ending string) {
	s := string(data)
	s = strings.TrimPrefix(s, "\xef\xbb\xbf")
	ending = "\n"
	if strings.Contains(s, "\r\n") {
		ending = "\r\n"
	}
	return strings.ReplaceAll(s, "\r\n", "\n"), ending
}

// denormalize converts LF back to the file's original line ending.
func denormalize(s, ending string) string {
	if ending == "\r\n" {
		return strings.ReplaceAll(s, "\n", "\r\n")
	}
	return s
}
