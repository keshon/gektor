package conversation

import (
	"path/filepath"
	"strings"

	"github.com/keshon/gektor/internal/llm"
)

// ReferenceStart and ReferenceEnd bracket workspace-file snapshots appended
// to an archived prompt.
const ReferenceStart = "\n\n<attached_workspace_files>\n"
const ReferenceEnd = "\n</attached_workspace_files>"

// DisplayInput removes the appended file snapshots from an archived user prompt.
func DisplayInput(text string) string {
	if strings.HasSuffix(text, ReferenceEnd) {
		if original, _, ok := strings.Cut(text, ReferenceStart); ok {
			return original
		}
	}
	return text
}

// ImageSuffix labels saved attachments without opening the original files.
func ImageSuffix(images []string) string {
	if len(images) == 0 {
		return ""
	}
	var b strings.Builder
	for _, p := range images {
		b.WriteString("\n[image: " + filepath.Base(p) + "]")
	}
	return b.String()
}

// DisplayAssistant separates provider and inline reasoning from visible prose.
func DisplayAssistant(content, reasoning string) (string, string) {
	var answer strings.Builder
	thoughts := []string{}
	if strings.TrimSpace(reasoning) != "" {
		thoughts = append(thoughts, reasoning)
	}
	prev := 0
	regions := llm.ThinkRegions(content)
	for _, region := range regions {
		answer.WriteString(content[prev:region[0]])
		thought := content[region[0]:region[1]]
		thought = strings.TrimPrefix(thought, "<think>")
		thought = strings.TrimSuffix(thought, "</think>")
		thought = strings.TrimSpace(thought)
		if thought != "" {
			thoughts = append(thoughts, thought)
		}
		prev = region[1]
	}
	answer.WriteString(content[prev:])
	text := answer.String()
	if len(regions) > 0 {
		text = strings.TrimSpace(text)
	}
	return text, strings.Join(thoughts, "\n\n")
}
