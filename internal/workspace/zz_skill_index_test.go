package workspace

import (
	"fmt"
	"strings"
	"testing"
)

func TestSkillIndexRanksMetadataFromLargeCatalog(t *testing.T) {
	root, library := t.TempDir(), t.TempDir()
	putSkill(t, library, "design-audit/SKILL.md", "---\nname: design-audit\ndescription: OVERRIDDEN\nkeywords: [library only]\n---")
	putSkill(t, root, "skills/design-audit/SKILL.md", "---\nname: design-audit\ndescription: Stress-test game concepts, save states and progression.\nkeywords: [detective game, механики игры]\n---\nFULL_GUIDE_BODY")
	for i := range 120 {
		id := fmt.Sprintf("guide-%03d", i)
		content := "---\nname: " + id + "\ndescription: Catalog unrelated inventory hardware.\nkeywords: [detective game]\n---\nFULL_GUIDE_BODY"
		putSkill(t, root, "skills/"+id+"/SKILL.md", content)
	}
	putSkill(t, root, "skills/history/SKILL.md", "---\nname: archive-guide\ndescription: Collect census records and archives.\nkeywords: unspecified\n---")

	ws, err := NewWithSkillRoots(root, []string{library})
	if err != nil {
		t.Fatal(err)
	}
	defer ws.Close()
	index := ws.SkillIndex("Stress-test a detective game with fragile save states and progression.")
	lines := strings.Split(index, "\n")
	if len(lines) != 5 || !strings.HasPrefix(lines[1], "- design-audit:") {
		t.Fatalf("wanted the matching design guide first in a three-entry index: %q", index)
	}
	if strings.Contains(index, "FULL_GUIDE_BODY") || strings.Contains(index, "detective game") {
		t.Fatalf("index exposed bodies or search aliases: %q", index)
	}
	alias := ws.SkillIndex("Проверь механики игры, пожалуйста.")
	if !strings.Contains(alias, "- design-audit:") || strings.Contains(alias, "guide-") {
		t.Fatalf("phrase did not route to the guide: %q", alias)
	}
	if got := ws.SkillIndex("library only"); got != "" {
		t.Fatalf("overridden library keyword still matched: %q", got)
	}
	if got := ws.SkillIndex("Please tell me a joke about carrots."); got != "" {
		t.Fatalf("unrelated task received an index: %q", got)
	}
	if got := ws.SkillIndex("Find census archives."); !strings.Contains(got, "archive-guide") {
		t.Fatalf("untagged metadata did not match: %q", got)
	}
}
