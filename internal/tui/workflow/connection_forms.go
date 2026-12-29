package workflow

import (
	"encoding/json"
	"fmt"
	"slices"
	"sort"
	"strconv"
	"strings"

	"github.com/keshon/gektor/internal/workflow"
	"github.com/keshon/gektor/pkg/tui/components/form"
	"github.com/keshon/gektor/pkg/tui/components/pane"
	"github.com/keshon/gektor/pkg/tui/components/schemaform"
	"github.com/keshon/gektor/pkg/tui/screen"
)

type workflowConnectionEdit struct {
	From, To, Field, Path, Draft string
	Pointer                      string
	FixedSource                  bool
	Old                          *Connection
	Remove                       bool
}

func (m *Model) queueConnection(edit workflowConnectionEdit) {
	b, _ := json.Marshal(edit)
	m.queueAction("connection-edit", string(b))
}

func (m *Model) connections() {
	links := m.editor.Connections(m.graph.Selected)
	if len(links) == 0 {
		m.setNotice(pane.NoticeInfo, "No connections for this node"+screen.Separator()+"C creates one")
		return
	}
	choices := make([]string, len(links))
	for i, c := range links {
		choices[i] = strconv.Itoa(i+1) + ". " + c.Label()
	}
	draft := m.editor.Source()
	m.openForm(screen.Form{
		Title:      "Connections / " + m.graph.Selected,
		Hint:       "Incoming and outgoing connections. Choose one to edit or remove.",
		ApplyLabel: "Next",
		Fields: []formField{
			{Key: "connection", Label: "Connection", Value: choices[0]},
			{Key: "action", Label: "Action", Value: "Edit"},
		},
		Choices: map[string][]string{"connection": choices, "action": {"Edit", "Remove"}},
	}, func(v map[string]string) error {
		if m.editor.Source() != draft {
			return fmt.Errorf("draft changed; reopen connections")
		}

		for i, label := range choices {
			if v["connection"] != label {
				continue
			}
			c := links[i]
			if v["action"] != "Edit" && v["action"] != "Remove" {
				return fmt.Errorf("choose Edit or Remove")
			}
			m.queueConnection(workflowConnectionEdit{From: c.From, To: c.To, Old: &c, Remove: v["action"] == "Remove", Draft: draft})
			return nil
		}
		return fmt.Errorf("choose a connection")
	})

}

func (m *Model) connectionTarget(from, to string, old *Connection) {
	if m.run != nil || m.busy {
		return
	}
	var dest workflow.Step
	var names []string
	for _, s := range m.editor.Definition.Steps {
		names = append(names, s.ID)
		if s.ID == to {
			dest = s
		}
	}
	if dest.ID == "" {
		return
	}
	paths, options := m.connectionDestinations(dest)
	selected := options[0]
	if old == nil {
		for _, label := range options {
			c := paths[label]
			if c.Field == "args" && connectionValue(m.editor.Definition, to, c.Field, c.Path) == "(unset)" {
				selected = label
				break
			}
		}
	}
	if old != nil {
		selected = "Current: " + old.Field + old.Path
		for _, label := range options {
			c := paths[label]
			if c.Field == old.Field && c.Path == old.Path {
				selected = label
				break
			}
		}
		if _, known := paths[selected]; !known {
			paths[selected] = *old
			options = append(options, selected)
		}
	}
	draft := m.editor.Source()
	m.openForm(screen.Form{
		Title:      "Connect to " + to,
		Hint:       "Choose the source and destination value. The next screen shows the current value.",
		ApplyLabel: "Next",
		Fields: []formField{
			{Key: "from", Label: "Source node", Value: from},
			{Key: "arg", Label: "Destination", Value: selected},
		},
		Choices: map[string][]string{"from": names, "arg": options},
	}, func(v map[string]string) error {
		if m.editor.Source() != draft {
			return fmt.Errorf("draft changed; reopen connections")
		}

		c, ok := paths[v["arg"]]
		if !ok {
			return fmt.Errorf("choose a destination argument")
		}

		found := false
		for _, name := range names {
			if name == v["from"] {
				found = true
			}
		}
		if !found || v["from"] == to {
			return fmt.Errorf("choose a different source node")
		}

		m.queueConnection(workflowConnectionEdit{From: v["from"], To: to, Field: c.Field, Path: c.Path, Old: old, Draft: draft})
		return nil
	})

}

func (m *Model) connectionDestinations(step workflow.Step) (map[string]Connection, []string) {
	order := "Run after (no data)"
	paths := map[string]Connection{order: {To: step.ID, Field: "depends_on"}}
	var arguments []string
	node, err := m.registry.Node(step.Tool)
	if err == nil {
		for name := range schemaform.Parse(node.InputSchema).Properties {
			label := "Argument: " + name
			arguments = append(arguments, label)
			paths[label] = Connection{To: step.ID, Field: "args", Path: "/" + escapePointer(name)}
		}
	}
	sort.Strings(arguments)
	return paths, append(arguments, order)
}

func connectionValue(d workflow.Definition, to, field, path string) string {
	for _, s := range d.Steps {
		if s.ID != to {
			continue
		}
		var raw json.RawMessage
		switch field {
		case "args":
			raw = s.Args
		case "when":
			raw = s.When
		case "for_each":
			raw = s.ForEach
		case "depends_on":
			b, _ := json.Marshal(s.DependsOn)
			return string(b)
		}
		if path != "" {
			for _, part := range strings.Split(strings.TrimPrefix(path, "/"), "/") {
				key := strings.ReplaceAll(strings.ReplaceAll(part, "~1", "/"), "~0", "~")
				var obj map[string]json.RawMessage
				if json.Unmarshal(raw, &obj) == nil && obj != nil {
					raw = obj[key]
					continue
				}
				var array []json.RawMessage
				index, err := strconv.Atoi(key)
				if json.Unmarshal(raw, &array) != nil || err != nil || index < 0 || index >= len(array) {
					return "(unset)"
				}
				raw = array[index]
			}
		}
		if len(raw) == 0 {
			return "(unset)"
		}
		return string(raw)
	}
	return "(missing node)"
}

// Output schemas offer hints only. Dynamic properties and array indices still
// use manual JSON pointers; schema fields do not prove a runtime value exists.
func workflowOutputPointers(raw json.RawMessage) []string {
	var out []string
	var walk func(json.RawMessage, string, int)
	walk = func(raw json.RawMessage, path string, depth int) {
		if depth > 8 || len(out) >= 128 {
			return
		}
		var schema struct {
			Properties map[string]json.RawMessage `json:"properties"`
		}
		if json.Unmarshal(raw, &schema) != nil {
			return
		}
		keys := make([]string, 0, len(schema.Properties))
		for key := range schema.Properties {
			keys = append(keys, key)
		}
		sort.Strings(keys)
		for _, key := range keys {
			if len(out) >= 128 {
				return
			}
			p := path + "/" + strings.NewReplacer("~", "~0", "/", "~1").Replace(key)
			out = append(out, p)
			walk(schema.Properties[key], p, depth+1)
		}
	}
	walk(raw, "", 0)
	return out
}

func (m *Model) connectionEdit(edit workflowConnectionEdit) {
	if m.busy || m.run != nil {
		return
	}
	if edit.Draft != m.editor.Source() {
		m.setNotice(pane.NoticeWarning, "Draft changed"+screen.Separator()+"reopen connections")
		return
	}
	if edit.Remove {
		if edit.Old == nil {
			return
		}
		c := *edit.Old
		current := connectionValue(m.editor.Definition, c.To, c.Field, c.Path)
		m.openForm(screen.Form{
			Title:         "Remove connection",
			Hint:          c.Label() + ". Required values remain missing until repaired.",
			ApplyLabel:    "Remove",
			Fields:        []formField{{Key: "current", Label: "Current destination value", Value: cleanText(current), ReadOnly: true, Multiline: true}},
			Destructive:   true,
			StartOnCancel: true,
		}, func(_ map[string]string) error {
			if m.editor.Source() != edit.Draft {
				return fmt.Errorf("draft changed; reopen connections")
			}
			changeErr := m.editor.ChangeConnection(&c, nil)
			if changeErr != nil {
				return changeErr
			}
			m.connectionChanged()
			return nil
		})
		return
	}
	if edit.Field == "" {
		m.connectionTarget(edit.From, edit.To, edit.Old)
		return
	}
	c := Connection{From: edit.From, To: edit.To, Field: edit.Field, Path: edit.Path}
	pointer := edit.Pointer
	if edit.Old != nil {
		pointer = edit.Old.Pointer
	}
	fields := []formField{}
	choices := map[string][]string{}
	if edit.FixedSource {
		fields = append(fields, formField{Key: "source", Label: "Source", Value: c.From + " / " + portLabelForDisplay(pointer), ReadOnly: true})
	} else if c.Field != "depends_on" {
		var hints []string
		for _, s := range m.editor.Definition.Steps {
			if s.ID == c.From {
				if node, err := m.registry.Node(s.Tool); err == nil {
					hints = workflowOutputPointers(node.OutputSchema)
				}
			}
		}
		selected := "Whole output"
		switch {
		case pointer != "" && slices.Contains(hints, pointer):
			selected = pointer
		case pointer != "":
			selected = "Manual JSON pointer"
		case edit.Old == nil && slices.Contains(hints, c.Path):
			selected = c.Path
		}
		fields = append(fields, formField{Key: "source_field", Label: "Source field", Value: selected})
		choices["source_field"] = append(append([]string{"Whole output"}, hints...), "Manual JSON pointer")
		fields = append(fields, formField{Key: "pointer", Label: "Manual JSON pointer (empty = whole output)", Value: pointer})
	}
	current := connectionValue(m.editor.Definition, c.To, c.Field, c.Path)
	if current != "(unset)" {
		fields = append([]formField{{Key: "current", Label: "Replacing " + c.Field + c.Path, Value: cleanText(current), ReadOnly: true, Multiline: true}}, fields...)
	}
	var showWhen map[string][]form.Condition
	if len(choices["source_field"]) > 0 {
		showWhen = map[string][]form.Condition{"pointer": {{Key: "source_field", Value: "Manual JSON pointer"}}}
	}
	m.openForm(screen.Form{
		Title:      "Map " + c.From + " → " + c.To,
		Hint:       "Destination: " + c.Field + c.Path + ". Check the source before applying.",
		ShowWhen:   showWhen,
		ApplyLabel: "Apply",
		Fields:     fields,
		Choices:    choices,
	}, func(v map[string]string) error {
		if m.editor.Source() != edit.Draft {
			return fmt.Errorf("draft changed; reopen connections")
		}

		c.Pointer = v["pointer"]
		if edit.FixedSource {
			c.Pointer = edit.Pointer
		}
		hint := v["source_field"]
		if hint != "" && hint != "Manual JSON pointer" {
			if !slices.Contains(choices["source_field"], hint) {
				return fmt.Errorf("choose a source field")
			}
			if hint == "Whole output" {
				c.Pointer = ""
			} else {
				c.Pointer = hint
			}
		}

		changeErr := m.editor.ChangeConnection(edit.Old, &c)
		if changeErr != nil {
			return changeErr
		}

		m.connectionChanged()
		return nil
	})

}

func portLabelForDisplay(pointer string) string {
	if pointer == "" {
		return "whole output"
	}
	return strings.TrimPrefix(pointer, "/")
}

func (m *Model) connectionChanged() {
	m.graph = m.buildGraph(m.graph)
	m.setNotice(pane.NoticeSuccess, "Connection changed"+screen.Separator()+"V validates the draft")
	// Required-argument errors are visible immediately, without running a node.
	for _, s := range m.editor.Definition.Steps {
		node, err := m.registry.Node(s.Tool)
		if err != nil {
			continue
		}
		if err := workflow.ValidateJSON(s.Args, workflow.TemplateSchema(node.InputSchema)); err != nil {
			m.setNotice(pane.NoticeError, s.ID+": "+err.Error())
			m.graph.Selected = s.ID
			return
		}
	}
}
