package files

import (
	"fmt"
	"strings"
)

// unifiedDiff describes the single changed region using complete file lines.
// End-of-file markers matter: a final newline is not an extra empty line.
func unifiedDiff(path, before, after string) string {
	var b strings.Builder
	fmt.Fprintf(&b, "--- %s\n+++ %s\n", path, path)
	writeDiffHunk(&b, before, after, 0, 0)
	return b.String()
}

func (p patchPlan) diff(path string) string {
	var b strings.Builder
	fmt.Fprintf(&b, "--- %s\n+++ %s\n", path, path)
	var oldStart, newStart, oldLines, newLines, delta int
	for i, span := range p.spans[:len(p.spans)-1] {
		delta += len(span.replacement) - (span.end - span.start)
		gap := p.before[span.end:p.spans[i+1].start]
		parts := strings.SplitN(gap, "\n", 8)
		if len(parts) != 8 {
			continue
		}
		// Split within unchanged lines, leaving three context lines per hunk.
		oldEnd := span.end
		for _, line := range parts[:4] {
			oldEnd += len(line) + 1
		}
		newEnd := oldEnd + delta
		oldChunk, newChunk := p.before[oldStart:oldEnd], p.after[newStart:newEnd]
		writeDiffHunk(&b, oldChunk, newChunk, oldLines, newLines)
		oldLines += strings.Count(oldChunk, "\n")
		newLines += strings.Count(newChunk, "\n")
		oldStart, newStart = oldEnd, newEnd
	}
	writeDiffHunk(&b, p.before[oldStart:], p.after[newStart:], oldLines, newLines)
	return b.String()
}

func writeDiffHunk(b *strings.Builder, before, after string, oldOffset, newOffset int) {
	if before == after {
		return
	}
	split := func(s string) []string {
		if s == "" {
			return nil
		}
		return strings.Split(strings.TrimSuffix(s, "\n"), "\n")
	}
	oldLines, newLines := split(before), split(after)
	oldNL, newNL := strings.HasSuffix(before, "\n"), strings.HasSuffix(after, "\n")
	start := 0
	for start < min(len(oldLines), len(newLines)) && oldLines[start] == newLines[start] {
		start++
	}
	if start > 0 && ((start == len(oldLines) && !oldNL) || (start == len(newLines) && !newNL) || oldNL != newNL) {
		start--
	}
	oldEnd, newEnd := len(oldLines), len(newLines)
	for oldEnd > start && newEnd > start && oldLines[oldEnd-1] == newLines[newEnd-1] {
		if oldEnd == len(oldLines) && newEnd == len(newLines) && oldNL != newNL {
			break
		}
		oldEnd--
		newEnd--
	}
	cs, ce := max(start-3, 0), min(oldEnd+3, len(oldLines))
	oldCount, newCount := ce-cs, start-cs+(newEnd-start)+(ce-oldEnd)
	oldStart, newStart := cs+1, cs+1
	if oldCount == 0 {
		oldStart = cs
	}
	if newCount == 0 {
		newStart = cs
	}
	fmt.Fprintf(b, "@@ -%d,%d +%d,%d @@\n", oldStart+oldOffset, oldCount, newStart+newOffset, newCount)
	line := func(prefix string, lines []string, n int, finalNL bool) {
		b.WriteString(prefix + lines[n] + "\n")
		if n == len(lines)-1 && !finalNL {
			b.WriteString("\\ No newline at end of file\n")
		}
	}
	for n := cs; n < start; n++ {
		line(" ", oldLines, n, oldNL)
	}
	for n := start; n < oldEnd; n++ {
		line("-", oldLines, n, oldNL)
	}
	for n := start; n < newEnd; n++ {
		line("+", newLines, n, newNL)
	}
	for n := oldEnd; n < ce; n++ {
		line(" ", oldLines, n, oldNL)
	}
}
