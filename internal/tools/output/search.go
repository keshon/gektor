package output

import (
	"bufio"
	"bytes"
	"context"
	"fmt"
	"io"
	"regexp"
	"strings"
	"unicode/utf8"
)

const (
	searchMatches     = 12
	searchQueryRunes  = 256
	matchContextBytes = 120
)

type Match struct {
	Offset int    `json:"offset"`
	Text   string `json:"text"`
}

type SearchPage struct {
	Matches []Match `json:"matches"`
	Next    int     `json:"next_offset"`
	Total   int64   `json:"total_bytes"`
	EOF     bool    `json:"eof"`
}

// Search reports the first occurrence on each matching line. Its next
// offset skips that line, even when the displayed excerpt was shortened.
func (s *Store) Search(ctx context.Context, id string, offset int, query string) (SearchPage, error) {
	if strings.TrimSpace(query) == "" || strings.ContainsAny(query, "\r\n") || utf8.RuneCountInString(query) > searchQueryRunes {
		return SearchPage{}, fmt.Errorf("query must be non-blank, single-line text up to %d characters", searchQueryRunes)
	}
	pattern, err := regexp.Compile("(?i)" + regexp.QuoteMeta(query))
	if err != nil {
		return SearchPage{}, err
	}
	f, size, err := s.open(id, offset)
	if err != nil {
		return SearchPage{}, err
	}
	defer f.Close()

	section := io.NewSectionReader(f, int64(offset), size-int64(offset))
	reader := bufio.NewReader(section)
	page := SearchPage{Matches: make([]Match, 0, searchMatches), Next: offset, Total: size}
	for len(page.Matches) < searchMatches && int64(page.Next) < size {
		err = ctx.Err()
		if err != nil {
			return SearchPage{}, err
		}
		line, readErr := reader.ReadBytes('\n')
		if readErr != nil && readErr != io.EOF {
			return SearchPage{}, readErr
		}
		if page.Next == offset && len(line) > 0 && !utf8.RuneStart(line[0]) {
			return SearchPage{}, fmt.Errorf("offset is inside a UTF-8 character; use the returned next_offset")
		}

		lineOffset := page.Next
		page.Next += len(line)
		line = bytes.TrimRight(line, "\r\n")
		match := pattern.FindIndex(line)
		if match != nil {
			text := matchExcerpt(line, match[0], match[1])
			page.Matches = append(page.Matches, Match{Offset: lineOffset + match[0], Text: text})
		}
		if readErr == io.EOF {
			break
		}
	}
	page.EOF = int64(page.Next) == size
	return page, nil
}

func matchExcerpt(line []byte, matchStart, matchEnd int) string {
	start := max(0, matchStart-matchContextBytes)
	end := min(len(line), matchEnd+matchContextBytes)
	for start < matchStart && !utf8.RuneStart(line[start]) {
		start++
	}
	for end < len(line) && end > matchEnd && !utf8.RuneStart(line[end]) {
		end--
	}

	text := string(line[start:end])
	if start > 0 {
		text = "…" + text
	}
	if end < len(line) {
		text += "…"
	}
	return text
}
