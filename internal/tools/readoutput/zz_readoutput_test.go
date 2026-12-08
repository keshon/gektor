package readoutput

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	tooloutput "github.com/keshon/gektor/internal/tools/output"
)

func TestOutputCanBePagedOnlyByItsSession(t *testing.T) {
	store := tooloutput.New(t.TempDir())
	ctx := store.Context(t.Context())
	original := strings.Repeat("head\n", 5000) + "UNIQUE MIDDLE\n" + strings.Repeat("tail\n", 5000)
	preview := tooloutput.Limit(ctx, original, 2048)
	if !strings.Contains(preview, "read_output") || len(preview) > 2048 {
		t.Fatal("missing bounded output handle", len(preview))
	}
	logs, err := filepath.Glob(filepath.Join(store.Scope(), "*.log"))
	if err != nil || len(logs) != 1 {
		t.Fatal(logs, err)
	}
	id := strings.TrimSuffix(filepath.Base(logs[0]), ".log")
	offset := 0
	var full strings.Builder
	for {
		args, _ := json.Marshal(map[string]any{"id": id, "offset": offset, "limit": 1001})
		out, err := (Tool{}).Run(ctx, args)
		if err != nil {
			t.Fatal(err)
		}
		var row struct {
			Text string
			Next int `json:"next_offset"`
			EOF  bool
		}
		if err := json.Unmarshal([]byte(out), &row); err != nil {
			t.Fatal(err)
		}
		full.WriteString(row.Text)
		offset = row.Next
		if row.EOF {
			break
		}
	}
	if full.String() != original {
		t.Fatal("paged output lost data")
	}
	other := (tooloutput.New(t.TempDir())).Context(t.Context())
	args, _ := json.Marshal(map[string]any{"id": id})
	if _, err := (Tool{}).Run(other, args); err == nil {
		t.Fatal("cross-session read allowed")
	}
}

func TestSearchFindsHiddenFailuresAndResumes(t *testing.T) {
	store := tooloutput.New(t.TempDir())
	ctx := store.Context(t.Context())
	preamble := strings.Repeat("ordinary output\r\n", 5000) + strings.Repeat("界", 30000)
	log := preamble + " FAIL [db]: connection refused\r\n" +
		strings.Repeat("fail [db]: retry failed\r\n", 13) +
		strings.Repeat("ordinary output\r\n", 100)
	preview := tooloutput.Limit(ctx, log, 1024)
	if strings.Contains(preview, "connection refused") {
		t.Fatal("the regression must search beyond the visible preview")
	}

	logs, err := filepath.Glob(filepath.Join(store.Scope(), "*.log"))
	if err != nil || len(logs) != 1 {
		t.Fatalf("expected one saved log: %v, %v", logs, err)
	}
	path := logs[0]
	t.Cleanup(func() {
		err := os.Remove(path)
		if err != nil {
			t.Error(err)
		}
	})
	id := strings.TrimSuffix(filepath.Base(path), ".log")
	args := struct {
		ID     string `json:"id"`
		Offset int    `json:"offset"`
		Query  string `json:"query"`
	}{ID: id, Query: "fail [DB]"}
	search := func() tooloutput.SearchPage {
		t.Helper()
		raw, err := json.Marshal(args)
		if err != nil {
			t.Fatal(err)
		}
		out, err := (Tool{}).Run(ctx, raw)
		if err != nil {
			t.Fatal(err)
		}
		var page tooloutput.SearchPage
		err = json.Unmarshal([]byte(out), &page)
		if err != nil {
			t.Fatal(err)
		}
		return page
	}

	first := search()
	if first.EOF || len(first.Matches) != 12 {
		t.Fatalf("unexpected first page: %+v", first)
	}
	match := first.Matches[0]
	if match.Offset != len(preamble)+1 || len(match.Text) > 200 ||
		!strings.Contains(match.Text, "FAIL [db]: connection refused") || strings.Contains(match.Text, "\r") {
		t.Fatalf("unexpected match: %+v", match)
	}
	read, err := store.Read(id, match.Offset, 64)
	if err != nil || !strings.HasPrefix(read.Text, "FAIL [db]: connection refused") {
		t.Fatalf("match offset could not be read: %+v, %v", read, err)
	}
	args.Offset = first.Next
	second := search()
	if !second.EOF || second.Next != len(log) || len(second.Matches) != 2 || second.Matches[0].Offset != first.Next {
		t.Fatalf("unexpected second page: %+v", second)
	}
	args.Query = "no such text"
	args.Offset = 0
	empty := search()
	if !empty.EOF || empty.Matches == nil || len(empty.Matches) != 0 {
		t.Fatalf("unexpected no-match response: %+v", empty)
	}

	other := tooloutput.New(t.TempDir()).Context(t.Context())
	raw, err := json.Marshal(args)
	if err != nil {
		t.Fatal(err)
	}
	_, err = (Tool{}).Run(other, raw)
	if err == nil {
		t.Fatal("cross-session search allowed")
	}
}
