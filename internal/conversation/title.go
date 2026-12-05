package conversation

import (
	"os"
	"path/filepath"
	"strings"

	"github.com/keshon/gektor/internal/llm"
)

// sessionTitleFile stores a session's display title inside its own
// dir (pi's session_info pattern): written once at creation, rewritten
// after automatic naming or a manual rename. It travels with the session:
// deleting a session removes its title, without a separate index.
const sessionTitleFile = "title"

// titleCap bounds titles: display-ready, one line.
const titleCap = 60

// TitleLine shapes raw text into a title: first line, trimmed, capped.
func TitleLine(text string) string {
	if i := strings.IndexByte(text, '\n'); i >= 0 {
		text = text[:i]
	}
	line := strings.TrimSpace(strings.ReplaceAll(text, "\r", ""))
	if r := []rune(line); len(r) > titleCap {
		line = string(r[:titleCap])
	}
	return line
}

// WriteSessionTitle stores the title (empty clears back to derived
// text). Best-effort: titles are display metadata, never load-bearing.
func WriteSessionTitle(dir, title string) error {
	path := filepath.Join(dir, sessionTitleFile)
	if title == "" {
		err := os.Remove(path)
		if os.IsNotExist(err) {
			return nil
		}
		return err
	}
	return os.WriteFile(path, []byte(title+"\n"), 0o644)
}

// ReadSessionTitle returns the stored title, "" when absent.
func ReadSessionTitle(dir string) string {
	raw, err := os.ReadFile(filepath.Join(dir, sessionTitleFile))
	if err != nil {
		return ""
	}
	return TitleLine(string(raw))
}

// TitleFor derives the default display title: the first user message,
// first line, trimmed and capped. Loop nudges ([harness] provenance)
// are history, not conversation, and never title.
func TitleFor(history []llm.Message) string {
	for _, msg := range history {
		if msg.Role != llm.RoleUser || strings.TrimSpace(msg.Content) == "" {
			continue
		}
		if strings.HasPrefix(msg.Content, llm.HarnessPrefix) {
			continue
		}
		return TitleLine(msg.Content)
	}
	return ""
}
