package workspace

import (
	"bufio"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"go.yaml.in/yaml/v3"
)

const skillGuideLimit = 256 * 1024
const skillMetadataLimit = 16 * 1024
const defaultSkillDescriptionLimit = 1024

func skillDescriptionLimitFromEnv() (int, error) {
	raw := strings.TrimSpace(os.Getenv("GEKTOR_SKILL_DESCRIPTION_LIMIT"))
	if raw == "" {
		return defaultSkillDescriptionLimit, nil
	}
	limit, err := strconv.Atoi(raw)
	if err != nil || limit <= 0 {
		return 0, fmt.Errorf("GEKTOR_SKILL_DESCRIPTION_LIMIT must be a positive integer (Unicode characters)")
	}
	return limit, nil
}

// Skill contains routing metadata; the guide is read only through LoadSkill.
type Skill struct {
	ID             string `json:"id"`
	Name           string `json:"name"`
	Path           string `json:"path"`
	Description    string `json:"description,omitempty"`
	BaseDir        string `json:"base_dir"`
	Source         string `json:"source"`
	root, relative string
	project        bool
	keywords       []string
}

// SourceKind groups a resolved skill by the kind of root it came from.
func (s Skill) SourceKind() string {
	switch {
	case s.Source == "builtin":
		return "builtin"
	case s.project:
		return "workspace"
	default:
		return "library"
	}
}

func DefaultSkillRoots() []string {
	home, err := os.UserHomeDir()
	if err != nil {
		return nil
	}
	return []string{filepath.Join(home, ".agents", "skills"), filepath.Join(home, ".gektor", "skills")}
}

// Skills discovers roots recursively without following directory symlinks.
// Later roots override earlier ones. Valid entries are returned even when other
// guides fail; the error aggregates discovery warnings for callers to display.
func (w *Workspace) Skills() ([]Skill, error) {
	type rootSpec struct {
		root, prefix, source string
		project              bool
	}
	var warnings []error
	roots := []rootSpec{}
	for _, root := range w.skillRoots {
		abs, err := filepath.Abs(root)
		if err != nil {
			warnings = append(warnings, err)
			continue
		}
		roots = append(roots, rootSpec{root: abs, prefix: ".", source: abs})
	}
	for _, prefix := range []string{"skills", ".agents/skills", ".gektor/skills"} {
		roots = append(roots, rootSpec{root: w.root, prefix: prefix, source: "project:" + prefix, project: true})
	}
	byID := map[string]Skill{
		"workflows":            workflowSkill(),
		"visual-investigation": bundledSkill("visual-investigation", visualGuide),
		"research-sources":     bundledSkill("research-sources", researchGuide),
	}
	for _, spec := range roots {
		var rooted *os.Root
		if spec.project {
			rooted = w.files
		} else {
			var err error
			rooted, err = os.OpenRoot(spec.root)
			if errors.Is(err, fs.ErrNotExist) {
				continue
			}
			if err != nil {
				warnings = append(warnings, fmt.Errorf("skill root %s: %w", spec.root, err))
				continue
			}
		}
		found := map[string]Skill{}
		ambiguous := map[string]bool{}
		err := fs.WalkDir(rooted.FS(), spec.prefix, func(name string, entry fs.DirEntry, err error) error {
			if err != nil {
				if name == spec.prefix && errors.Is(err, fs.ErrNotExist) {
					return nil
				}
				warnings = append(warnings, fmt.Errorf("skill %s: %w", filepath.Join(spec.root, filepath.FromSlash(name)), err))
				return nil
			}
			if entry.IsDir() {
				switch entry.Name() {
				case ".git", "node_modules", ".gektor":
					if name != spec.prefix {
						return fs.SkipDir
					}
				}
				return nil
			}
			if entry.Name() != "SKILL.md" || !entry.Type().IsRegular() {
				return nil
			}
			file, err := rooted.Open(name)
			if err != nil {
				warnings = append(warnings, fmt.Errorf("skill %s: %w", filepath.Join(spec.root, filepath.FromSlash(name)), err))
				return nil
			}
			meta, err := readSkillMetadataLimit(file, w.skillDescriptionLimit)
			file.Close()
			if err != nil {
				warnings = append(warnings, fmt.Errorf("skill %s: %w", filepath.Join(spec.root, filepath.FromSlash(name)), err))
				return nil
			}
			rel := strings.TrimPrefix(strings.TrimPrefix(name, spec.prefix), "/")
			if spec.prefix == "." {
				rel = name
			}
			id := meta.Name
			if id == "" {
				id = strings.TrimSuffix(rel, "/SKILL.md")
				if id == "SKILL.md" {
					id = filepath.Base(spec.root)
				}
			}
			if _, exists := found[id]; exists || ambiguous[id] {
				warnings = append(warnings, fmt.Errorf("duplicate skill ID %q in %s; skipped ambiguous entries", id, spec.source))
				delete(found, id)
				ambiguous[id] = true
				return nil
			}
			display := filepath.Join(spec.root, filepath.FromSlash(name))
			if spec.project {
				display = path.Clean(name)
			}
			found[id] = Skill{ID: id, Name: id, Path: display, Description: meta.Description, BaseDir: filepath.Dir(filepath.Join(spec.root, filepath.FromSlash(name))), Source: spec.source, root: spec.root, relative: name, project: spec.project, keywords: meta.keywords()}
			return nil
		})
		if !spec.project {
			rooted.Close()
		}
		if err != nil {
			warnings = append(warnings, fmt.Errorf("skill root %s: %w", spec.root, err))
			continue
		}
		for id, skill := range found {
			byID[id] = skill
		}
	}
	entries := make([]Skill, 0, len(byID))
	for _, skill := range byID {
		entries = append(entries, skill)
	}
	sort.Slice(entries, func(i, j int) bool { return entries[i].ID < entries[j].ID })
	return entries, errors.Join(warnings...)
}

type skillMetadata struct {
	Name        string    `yaml:"name"`
	Description string    `yaml:"description"`
	Keywords    yaml.Node `yaml:"keywords"`
}

func (meta skillMetadata) keywords() []string {
	if meta.Keywords.Kind != yaml.SequenceNode {
		return nil
	}
	var keywords []string
	for _, entry := range meta.Keywords.Content {
		if entry.Tag == "!!str" && len(entry.Value) <= 80 {
			keywords = append(keywords, entry.Value)
			if len(keywords) == 12 {
				break
			}
		}
	}
	return keywords
}

var skillName = regexp.MustCompile(`^[a-z0-9]+(-[a-z0-9]+)*$`)

func readSkillMetadataLimit(reader io.Reader, descriptionLimit int) (skillMetadata, error) {
	var meta skillMetadata
	scanner := bufio.NewScanner(io.LimitReader(reader, skillMetadataLimit+1))
	scanner.Buffer(make([]byte, 1024), skillMetadataLimit+1)
	if !scanner.Scan() {
		return meta, scanner.Err()
	}
	if strings.TrimSpace(strings.TrimPrefix(scanner.Text(), "\ufeff")) != "---" {
		return meta, nil
	}
	var front strings.Builder
	closed := false
	for scanner.Scan() {
		if strings.TrimSpace(scanner.Text()) == "---" {
			closed = true
			break
		}
		front.WriteString(scanner.Text())
		front.WriteByte('\n')
		if front.Len() > skillMetadataLimit {
			return meta, fmt.Errorf("frontmatter exceeds 16 KiB")
		}
	}
	if err := scanner.Err(); err != nil {
		return meta, err
	}
	if !closed {
		return meta, fmt.Errorf("unterminated or oversized skill frontmatter")
	}
	if err := yaml.Unmarshal([]byte(front.String()), &meta); err != nil {
		return meta, fmt.Errorf("frontmatter: %w", err)
	}
	if meta.Name != "" && (len(meta.Name) > 64 || !skillName.MatchString(meta.Name)) {
		return meta, fmt.Errorf("invalid skill name %q", meta.Name)
	}
	meta.Description = strings.TrimSpace(meta.Description)
	if len([]rune(meta.Description)) > descriptionLimit {
		return meta, fmt.Errorf("skill description exceeds %d characters", descriptionLimit)
	}
	return meta, nil
}

// LoadSkill confines access to a discovered library root, including symlinks.
func (w *Workspace) LoadSkill(id string) (Skill, string, string, error) {
	entries, discoveryErr := w.Skills()
	for _, skill := range entries {
		if skill.ID != id {
			continue
		}
		data, err := w.readSkillResource(skill, "SKILL.md")
		if err != nil {
			return skill, "", "", err
		}
		return skill, string(data), fmt.Sprintf("%x", sha256.Sum256(data)), nil
	}
	return Skill{}, "", "", errors.Join(fmt.Errorf("unknown skill %q; discover it with system_info group=skills", id), discoveryErr)
}

func (w *Workspace) LoadSkillResource(id, resource string) (Skill, string, error) {
	entries, discoveryErr := w.Skills()
	for _, skill := range entries {
		if skill.ID == id {
			data, err := w.readSkillResource(skill, resource)
			return skill, string(data), err
		}
	}
	return Skill{}, "", errors.Join(fmt.Errorf("unknown skill %q", id), discoveryErr)
}

func (w *Workspace) readSkillResource(skill Skill, resource string) ([]byte, error) {
	if skill.Source == "builtin" {
		if skill.ID == "workflows" && resource == "SKILL.md" {
			return []byte(WorkflowGuide), nil
		}
		if skill.ID == "visual-investigation" && resource == "SKILL.md" {
			return []byte(visualGuide), nil
		}
		if skill.ID == "research-sources" {
			if resource == "SKILL.md" {
				return []byte(researchGuide), nil
			}
			data, err := researchReferences.ReadFile("builtin/research-sources/" + resource)
			if err == nil {
				return data, nil
			}
		}
		return nil, fmt.Errorf("unknown bundled skill resource %q", resource)
	}
	if !filepath.IsLocal(resource) {
		return nil, fmt.Errorf("skill resource must remain within its package")
	}
	root := w.files
	if !skill.project {
		var err error
		root, err = os.OpenRoot(skill.root)
		if err != nil {
			return nil, err
		}
		defer root.Close()
	}
	pack, err := root.OpenRoot(filepath.Dir(filepath.FromSlash(skill.relative)))
	if err != nil {
		return nil, err
	}
	defer pack.Close()
	file, err := pack.Open(resource)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	data, err := io.ReadAll(io.LimitReader(file, skillGuideLimit+1))
	if err != nil {
		return nil, err
	}
	if len(data) > skillGuideLimit {
		return nil, fmt.Errorf("skill resource exceeds 256 KiB")
	}
	return data, nil
}

func (w *Workspace) skillCatalog() string {
	entries, err := w.Skills()
	warning := ""
	if err != nil {
		detail := []rune(strings.Join(strings.Fields(err.Error()), " "))
		if len(detail) > 400 {
			detail = append(detail[:397], '.', '.', '.')
		}
		warning = fmt.Sprintf("\n\nSkill discovery warnings (invalid entries skipped): %s. Query system_info group=skills for details.", string(detail))
	}
	if len(entries) == 0 {
		return "\n\nNo skills available. Query system_info group=skills after adding packages." + warning
	}
	header := "\n\nSkills by source. Discover with system_info group=skills, load with load_skill(id):\n"
	var b strings.Builder
	for _, skill := range entries {
		fmt.Fprintf(&b, "- %s [%s]", skill.ID, skill.SourceKind())
		if skill.Description != "" {
			fmt.Fprintf(&b, ": %s", shortSkillDescription(skill.Description))
		}
		b.WriteByte('\n')
	}
	const budget = 2048
	if len(header)+b.Len() <= budget {
		return header + b.String() + warning
	}

	// Keep IDs visible when descriptions no longer fit. Never split an ID.
	b.Reset()
	fmt.Fprintf(&b, "\n\n%d skills available. Use load_skill by ID when relevant. Search all descriptions with system_info group=skills.\n", len(entries))
	for _, skill := range entries {
		if b.Len()+len(skill.ID)+len(" ...") > budget {
			b.WriteString("...")
			break
		}
		b.WriteString(skill.ID)
		b.WriteByte(' ')
	}
	return strings.TrimSuffix(b.String(), " ") + warning
}

func shortSkillDescription(text string) string {
	description := []rune(strings.Join(strings.Fields(text), " "))
	if len(description) > 120 {
		description = append(description[:117], '.', '.', '.')
	}
	return string(description)
}
