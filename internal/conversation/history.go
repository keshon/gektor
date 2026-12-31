package conversation

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"unicode/utf8"

	"github.com/keshon/gektor/internal/llm"
)

// HistoryRow is one bounded excerpt from the original archive.
type HistoryRow struct {
	ID         int              `json:"id"`
	Images     []llm.Attachment `json:"images,omitempty"`
	Role       llm.Role         `json:"role"`
	Text       string           `json:"text"`
	CallID     string           `json:"call_id,omitempty"`
	Status     string           `json:"status,omitempty"`
	Failed     *bool            `json:"failed,omitempty"`
	Reasoning  string           `json:"reasoning,omitempty"`
	ToolCalls  []HistoryCall    `json:"tool_calls,omitempty"`
	NextOffset int              `json:"next_offset,omitempty"`
	Offset     int              `json:"offset,omitempty"`
}

// HistoryCall keeps rejected arguments as display text, never executable JSON.
type HistoryCall struct {
	ID         string `json:"id"`
	Name       string `json:"name"`
	Args       string `json:"args"`
	InputError string `json:"input_error,omitempty"`
}

// Bounds shared by archive browsing and search.
const (
	historyDefaultCount   = 8
	historyMaxCount       = 10
	historyExcerptRunes   = 2000
	historyMatchLeadRunes = 200
	historyResponseBytes  = 24000
	historyQueryRunes     = 256
)

// ArchivedText includes the display-only parts omitted from wire messages.
func ArchivedText(m llm.Message) string {
	text := m.Content
	if len(m.Images) > 0 {
		text += "\nAttachment paths (pixels not loaded): " + strings.Join(m.Images, ", ")
	}
	if m.Reasoning != "" {
		text += "\nHistorical reasoning: " + m.Reasoning
	}
	for _, call := range m.ToolCalls {
		args := string(call.Arguments)
		if call.InputError != "" {
			args = call.RawArguments
		}
		text += "\nTool call " + call.ID + " " + call.Name + " " + args
	}
	return text
}

// PageHistory is shared by interactive recovery and archive browsing.
// Stable IDs index the original archive, never the compacted projection.
func PageHistory(s Snapshot, start, count, offset int) ([]HistoryRow, error) {
	return pageHistory(s, start, count, offset, false, nil)
}

// PageTranscript retains archive IDs while omitting internal prompts and recalled memory.
// A nil image index preserves the original text-only attachment labels.
func PageTranscript(ctx context.Context, s Snapshot, start, count, offset int, attachments bool) ([]HistoryRow, error) {
	var images map[string]llm.Attachment
	if attachments {
		ctx = llm.WithAttachments(ctx, s.History)
		images = make(map[string]llm.Attachment)
		for _, ref := range llm.Attachments(ctx) {
			path, err := llm.ResolveAttachment(ctx, ref.ID)
			if err != nil {
				return nil, err
			}
			images[path] = ref
		}
	}

	return pageHistory(s, start, count, offset, true, images)
}

func pageHistory(s Snapshot, start, count, offset int, structured bool, images map[string]llm.Attachment) ([]HistoryRow, error) {
	if count == 0 {
		count = historyDefaultCount
	}
	if start < 1 || start > len(s.History) || count < 1 || count > historyMaxCount || offset < 0 || (offset > 0 && count != 1) {
		return nil, fmt.Errorf("invalid history position: start 1–%d, count 1–%d; offsets require count=1", len(s.History), historyMaxCount)
	}
	var rows []HistoryRow
	size := 0
	for n := start - 1; n < min(start-1+count, len(s.History)); n++ {
		m := s.History[n]
		row := HistoryRow{ID: n + 1, Role: m.Role, CallID: m.ToolCallID, Failed: m.ToolFailed, Status: m.ToolStatus, Offset: offset}
		if structured {
			row.display(m, images)
		} else {
			row.Text = ArchivedText(m)
		}
		err := row.excerpt()
		if err != nil {
			return nil, err
		}
		data, _ := json.Marshal(row)
		if len(data) > historyResponseBytes {
			return nil, fmt.Errorf("history row %d exceeds metadata limit", row.ID)
		}
		if size+len(data) > historyResponseBytes {
			break
		}
		size += len(data)
		rows = append(rows, row)
	}
	return rows, nil
}

func (row *HistoryRow) display(m llm.Message, images map[string]llm.Attachment) {
	switch m.Role {
	case llm.RoleUser:
		if m.Runtime == llm.RuntimeRecalledMemory {
			return
		}
		if m.Harness != "" || strings.HasPrefix(m.Content, llm.HarnessPrefix) {
			row.Role = llm.RoleSystem
		}
		row.Text = DisplayInput(m.Content)
		if images == nil || row.Role != llm.RoleUser {
			row.Text += ImageSuffix(m.Images)
		} else if row.Offset == 0 {
			for _, path := range m.Images {
				row.Images = append(row.Images, images[path])
			}
		}
	case llm.RoleAssistant:
		row.Text, row.Reasoning = DisplayAssistant(m.Content, m.Reasoning)
		for _, c := range m.ToolCalls {
			args := string(c.Arguments)
			if c.InputError != "" {
				args = c.RawArguments
			}
			row.ToolCalls = append(row.ToolCalls, HistoryCall{ID: c.ID, Name: c.Name, Args: args, InputError: c.InputError})
		}
	case llm.RoleTool:
		row.Text = m.Content
	}
}

// One rune budget spans the entire row. Call slots stay stable across continuations.
func (row *HistoryRow) excerpt() error {
	position := 0
	end := row.Offset + historyExcerptRunes
	cut := func(text string) string {
		start := position
		position += utf8.RuneCountInString(text)
		if position <= row.Offset || start >= end {
			return ""
		}
		if start >= row.Offset && position <= end {
			return text
		}
		runes := []rune(text)
		return string(runes[max(0, row.Offset-start):min(len(runes), end-start)])
	}
	row.Text = cut(row.Text)
	row.Reasoning = cut(row.Reasoning)
	for i := range row.ToolCalls {
		c := &row.ToolCalls[i]
		c.Args = cut(c.Args)
		c.InputError = cut(c.InputError)
	}
	if row.Offset > position {
		return fmt.Errorf("offset exceeds message length")
	}
	if end < position {
		row.NextOffset = end
	}
	return nil
}

// SearchHistory returns bounded excerpts around literal matches, with stable
// archive IDs and offsets for recovering the complete original message.
func SearchHistory(s Snapshot, query string, start, count int) ([]HistoryRow, int, error) {
	if count == 0 {
		count = historyDefaultCount
	}
	if strings.TrimSpace(query) == "" || len([]rune(query)) > historyQueryRunes || start < 1 || start > len(s.History)+1 || count < 1 || count > historyMaxCount {
		return nil, 0, fmt.Errorf("invalid history search: nonblank query up to %d characters, start 1–%d, count 1–%d", historyQueryRunes, len(s.History)+1, historyMaxCount)
	}
	rows := make([]HistoryRow, 0, count)
	needle := strings.ToLower(query)
	size := 0
	for n := start - 1; n < len(s.History); n++ {
		text := ArchivedText(s.History[n])
		// Counting runes keeps offsets valid when Unicode case conversion changes
		// UTF-8 byte lengths (for example the Kelvin sign).
		lower := strings.ToLower(text)
		position := strings.Index(lower, needle)
		if position < 0 {
			continue
		}
		if len(rows) == count {
			return rows, n + 1, nil
		}
		match := utf8.RuneCountInString(lower[:position])
		page, err := PageHistory(s, n+1, 1, max(0, match-historyMatchLeadRunes))
		if err != nil {
			return nil, 0, err
		}
		data, _ := json.Marshal(page[0])
		if size+len(data) > historyResponseBytes {
			return rows, n + 1, nil
		}
		size += len(data)
		rows = append(rows, page[0])
	}
	return rows, 0, nil
}
