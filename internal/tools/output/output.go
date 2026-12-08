// Package output owns retained tool logs and session-scoped recovery references.
package output

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/keshon/gektor/internal/filelock"
	"github.com/keshon/gektor/internal/userdirs"
)

const outputFileLimit = 16 * 1024 * 1024
const outputSessionLimit = 128 * 1024 * 1024

type Store struct {
	dir     string
	session string
}
type contextKey struct{}

func New(session string) *Store {
	owner := session
	if session == "" {
		session = randomOutputID()
	}
	sum := sha256.Sum256([]byte(session))
	return &Store{dir: filepath.Join(userdirs.Sub("output"), hex.EncodeToString(sum[:12])), session: owner}
}
func (s *Store) Context(ctx context.Context) context.Context {
	return context.WithValue(ctx, contextKey{}, s)
}
func FromContext(ctx context.Context) *Store {
	s, _ := ctx.Value(contextKey{}).(*Store)
	return s
}
func randomOutputID() string { var b [16]byte; _, _ = rand.Read(b[:]); return hex.EncodeToString(b[:]) }

type Writer struct {
	id      string
	file    *os.File
	written int
	problem error
}

func (s *Store) Create() (*Writer, error) {
	if err := os.MkdirAll(s.dir, 0700); err != nil {
		return nil, err
	}
	var writer *Writer
	err := filelock.With(context.Background(), s.dir, func() error {
		var createErr error
		writer, createErr = s.create()
		return createErr
	})
	if err != nil && writer != nil {
		_ = writer.file.Close() // Drop the reservation if directory lock cleanup failed.
		_ = writer.Discard()
		writer = nil
	}
	return writer, err
}

func (s *Store) create() (*Writer, error) {
	entries, err := os.ReadDir(s.dir)
	if err != nil {
		return nil, err
	}
	var used int64
	for _, entry := range entries {
		if !entry.Type().IsRegular() || !strings.HasSuffix(entry.Name(), ".log") {
			continue
		}
		size, err := retainedBytes(filepath.Join(s.dir, entry.Name()))
		if err != nil {
			return nil, err
		}
		used += size
	}
	if used > outputSessionLimit-outputFileLimit {
		return nil, fmt.Errorf("session output quota reached; existing output was retained")
	}
	id := randomOutputID()
	f, err := os.OpenFile(filepath.Join(s.dir, id+".log"), os.O_CREATE|os.O_EXCL|os.O_RDWR, 0600)
	if err != nil {
		return nil, err
	}
	err = filelock.TryFile(f)
	if err != nil {
		return nil, errors.Join(err, f.Close(), os.Remove(f.Name()))
	}
	return &Writer{id: id, file: f}, nil
}

// An open writer reserves the full file limit. Closing it releases the
// reservation even after a crash, leaving only the retained bytes on disk.
func retainedBytes(path string) (int64, error) {
	f, err := os.OpenFile(path, os.O_RDWR, 0)
	if os.IsNotExist(err) {
		return 0, nil
	}
	if err != nil {
		return 0, err
	}
	err = filelock.TryFile(f)
	if errors.Is(err, filelock.ErrLocked) {
		return outputFileLimit, f.Close()
	}
	if err != nil {
		return 0, errors.Join(err, f.Close())
	}

	info, err := f.Stat()
	closeErr := f.Close()
	err = errors.Join(err, closeErr)
	if err != nil {
		return 0, err
	}
	if time.Since(info.ModTime()) > 7*24*time.Hour {
		err = os.Remove(path)
		if err == nil || os.IsNotExist(err) {
			return 0, nil
		}
	}
	return info.Size(), nil
}
func (f *Writer) Write(p []byte) (int, error) {
	n := len(p)
	if f.problem != nil {
		return n, nil
	}
	remaining := outputFileLimit - f.written
	if len(p) > remaining {
		p = p[:remaining]
		f.problem = fmt.Errorf("output retention limit %d bytes reached; later bytes were not saved", outputFileLimit)
	}
	written, err := f.file.Write(p)
	f.written += written
	if err != nil {
		f.problem = err
	}
	return n, nil
}
func (f *Writer) Finish() string {
	if err := f.file.Close(); err != nil && f.problem == nil {
		f.problem = err
	}
	note := fmt.Sprintf("Full output: read_output {\"id\":%q} (%d bytes retained; expires after 7 days). Add query to search.", f.id, f.written)
	if f.problem != nil {
		note += "\nOutput storage warning: " + f.problem.Error()
	}
	return note
}

// Limit uses the store bound to ctx for adapter-produced results.
func Limit(ctx context.Context, text string, limit int) string {
	return FromContext(ctx).Limit(text, limit)
}

// Limit retains oversized output and returns a bounded model-facing preview.
// A nil store returns a preview with an explicit unavailable-storage notice.
func (s *Store) Limit(text string, limit int) string {
	if len(text) <= limit {
		return text
	}
	note := "Full output unavailable: no session output store."
	if s != nil {
		if f, err := s.Create(); err == nil {
			_, _ = f.Write([]byte(text))
			note = f.Finish()
		} else {
			note = "Output storage warning: " + err.Error()
		}
	}
	return TruncateMiddle(text, max(1, limit-len(note)-2)) + "\n" + note
}

// Scope identifies output belonging to the same session, including reconstructed stores.
func (s *Store) Scope() string     { return s.dir }
func (s *Store) SessionID() string { return s.session }

// Failed reports retention or close errors, which are also included by Finish.
func (f *Writer) Failed() bool { return f.problem != nil }

// Discard removes a finished output that did not need a recovery reference.
func (f *Writer) Discard() error { return os.Remove(f.file.Name()) }

type Page struct {
	Text  string `json:"text"`
	Next  int    `json:"next_offset"`
	Total int64  `json:"total_bytes"`
	EOF   bool   `json:"eof"`
}

func (s *Store) Read(id string, offset, limit int) (Page, error) {
	if limit == 0 {
		limit = 8192
	}
	if limit < 1 || limit > 49152 {
		return Page{}, fmt.Errorf("limit must be 1–49152")
	}
	f, size, err := s.open(id, offset)
	if err != nil {
		return Page{}, err
	}
	defer f.Close()
	data, err := io.ReadAll(io.NewSectionReader(f, int64(offset), int64(limit)))
	if err != nil {
		return Page{}, err
	}
	if len(data) > 0 && !utf8.RuneStart(data[0]) {
		return Page{}, fmt.Errorf("offset is inside a UTF-8 character; use the returned next_offset")
	}
	if int64(offset+len(data)) < size && len(data) > 0 {
		last := len(data) - 1
		for last > 0 && !utf8.RuneStart(data[last]) {
			last--
		}
		if !utf8.FullRune(data[last:]) {
			data = data[:last]
		}
		if len(data) == 0 {
			return Page{}, fmt.Errorf("limit is too small for the next UTF-8 character; increase it")
		}
	}
	result := Page{string(data), offset + len(data), size, int64(offset+len(data)) == size}
	return result, nil
}

func (s *Store) open(id string, offset int) (*os.File, int64, error) {
	if len(id) != 32 || strings.Trim(id, "abcdef0123456789") != "" || offset < 0 {
		return nil, 0, fmt.Errorf("invalid output id or offset")
	}
	if s == nil {
		return nil, 0, fmt.Errorf("no session output store")
	}
	f, err := os.Open(filepath.Join(s.dir, id+".log"))
	if err != nil {
		return nil, 0, fmt.Errorf("output unavailable in this session (unknown id or expired): %w", err)
	}
	info, err := f.Stat()
	if err == nil {
		switch {
		case time.Since(info.ModTime()) > 7*24*time.Hour:
			err = fmt.Errorf("output expired after 7 days")
		case int64(offset) > info.Size():
			err = fmt.Errorf("offset exceeds output size %d", info.Size())
		}
	}
	if err != nil {
		_ = f.Close() // Preserve the error that made the log unreadable.
		return nil, 0, err
	}
	return f, info.Size(), nil
}

// TruncateMiddle shortens s to at most max bytes, keeping the start and end
// with " ... " in the middle. max <= 0 means no limit.
func TruncateMiddle(s string, max int) string {
	if max <= 0 || len(s) <= max {
		return s
	}
	const sep = " ... "
	sepLen := len(sep)
	if max <= sepLen+2 {
		if max <= 3 {
			return s[:max]
		}
		return s[:max-3] + "..."
	}
	side := (max - sepLen) / 2
	return s[:side] + sep + s[len(s)-side:]
}
