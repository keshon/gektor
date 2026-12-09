package workspace

import (
	"fmt"
	"slices"
	"strings"
	"unicode"
)

const skillIndexLimit = 3

// SkillIndex suggests matching guides using frontmatter from the current library.
func (w *Workspace) SkillIndex(task string) string {
	query := skillWords(task[:min(len(task), 4096)])
	if len(query) == 0 {
		return ""
	}
	entries, _ := w.Skills() // Discovery warnings remain available through system_info.
	queryText := " " + strings.Join(query, " ") + " "
	queryTerms := skillTerms(query)
	frequency := make(map[string]int)
	terms := make([]map[string]bool, len(entries))
	for i, entry := range entries {
		terms[i] = skillTerms(skillWords(entry.ID + " " + entry.Description))
		for term := range terms[i] {
			frequency[term]++
		}
	}

	type candidate struct {
		skill Skill
		score int
	}
	var matches []candidate
	for i, entry := range entries {
		if entry.Description == "" || len(entry.ID) > 64 || strings.ContainsAny(entry.ID, "\r\n") {
			continue
		}
		overlap, score := 0, 0
		for term := range queryTerms {
			if terms[i][term] {
				overlap++
				score++
				if frequency[term] <= max(2, len(entries)/6) {
					score++
				}
			}
		}
		rank := 0
		switch {
		case matchesSkillPhrase(queryText, []string{entry.ID}):
			rank = 8
		case matchesSkillPhrase(queryText, entry.keywords):
			rank = 6
		case overlap < 2 || score < 4:
			continue
		}
		matches = append(matches, candidate{skill: entry, score: rank + min(score, 5)})
	}
	if len(matches) == 0 {
		return ""
	}
	slices.SortStableFunc(matches, func(a, b candidate) int { return b.score - a.score })

	var index strings.Builder
	index.WriteString("Relevant skills (metadata only):\n")
	for _, match := range matches[:min(len(matches), skillIndexLimit)] {
		if match.score*2 < matches[0].score {
			break
		}
		fmt.Fprintf(&index, "- %s: %s\n", match.skill.ID, shortSkillDescription(match.skill.Description))
	}
	index.WriteString("If one fits the current task, call load_skill by ID before analyzing. Follow its resource routing and read only the matching resource.")
	return index.String()
}

func skillWords(text string) []string {
	return strings.FieldsFunc(strings.ToLower(text), func(r rune) bool {
		return !unicode.IsLetter(r) && !unicode.IsNumber(r)
	})
}

func skillTerms(words []string) map[string]bool {
	terms := make(map[string]bool)
	for _, word := range words {
		switch word {
		case "the", "and", "for", "with", "this", "that", "from", "can", "you", "how", "what",
			"one", "its", "use", "using", "read", "review", "check", "help", "make", "want", "need",
			"show", "give", "task", "please", "short", "only", "before", "after", "find",
			"как", "что", "для", "это", "мне", "его", "могу", "можно", "нужно", "пожалуйста":
			continue
		}
		if len([]rune(word)) >= 3 {
			terms[word] = true
		}
	}
	return terms
}

func matchesSkillPhrase(query string, phrases []string) bool {
	for _, phrase := range phrases {
		words := skillWords(phrase)
		if len(words) == 0 || (len(words) == 1 && len([]rune(words[0])) < 3) {
			continue
		}
		if strings.Contains(query, " "+strings.Join(words, " ")+" ") {
			return true
		}
	}
	return false
}
