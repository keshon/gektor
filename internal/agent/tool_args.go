package agent

import (
	"encoding/json"
	"strings"
)

// toolArguments is the argument shape the shared pipeline understands. Tools
// that act on a path, a command, a program, or a URL are covered by using one
// of those fields, not by being registered here.
type toolArguments struct {
	raw     json.RawMessage
	valid   bool
	Path    string   `json:"path"`
	From    string   `json:"from"`
	To      string   `json:"to"`
	Command string   `json:"command"`
	Program string   `json:"program"`
	Args    []string `json:"args"`
	URL     string   `json:"url"`
}

func parseToolArguments(raw json.RawMessage) toolArguments {
	args := toolArguments{raw: raw}
	if json.Unmarshal(raw, &args) == nil {
		args.valid = true
	}
	return args
}

// permissionResource picks the string a permission rule matches against: the
// command for shell/background, the path for file tools, the url for
// check_url. The argument shape decides, so a new tool is covered by using the
// same fields instead of by adding a name here.
func (a toolArguments) permissionResource() string {
	if !a.valid {
		return ""
	}
	switch {
	case a.Path != "":
		return a.Path
	case a.From != "" || a.To != "":
		return a.From + "->" + a.To
	case a.Command != "":
		return a.Command
	case a.Program != "":
		return a.Program + " " + strings.Join(a.Args, " ")
	case a.URL != "":
		return a.URL
	}
	return string(a.raw)
}

// changedPaths pulls workspace paths out of a mutating call's arguments: path,
// or from/to for a rename. A call with none of them contributes nothing rather
// than guessing.
func (a toolArguments) changedPaths() []string {
	if !a.valid {
		return nil
	}
	var out []string
	for _, p := range []string{a.Path, a.From, a.To} {
		if p != "" {
			out = append(out, p)
		}
	}
	return out
}
