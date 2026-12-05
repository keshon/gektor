package agent

import (
	"encoding/json"
	"strings"
)

// toolResource picks the string a permission rule matches against: the
// command for shell/background, the path for file tools, the url for
// check_url. It reads the argument shape rather than the tool name: every
// tool this project ships carries a path, a command or a url, and a new
// tool is covered by using one of those instead of by being registered here.
func toolResource(args json.RawMessage) string {
	var fields struct {
		Command string   `json:"command"`
		Program string   `json:"program"`
		Args    []string `json:"args"`
		Path    string   `json:"path"`
		From    string   `json:"from"`
		To      string   `json:"to"`
		URL     string   `json:"url"`
	}
	if json.Unmarshal(args, &fields) != nil {
		return ""
	}
	switch {
	case fields.Path != "":
		return fields.Path
	case fields.From != "" || fields.To != "":
		return fields.From + "->" + fields.To
	case fields.Command != "":
		return fields.Command
	case fields.Program != "":
		return fields.Program + " " + strings.Join(fields.Args, " ")
	case fields.URL != "":
		return fields.URL
	}
	return string(args)
}

// mutatedPathsFromCall pulls workspace paths out of a mutating tool
// call's arguments: path, or from/to for a rename. A call with none of
// them contributes nothing rather than guessing.
func mutatedPathsFromCall(args json.RawMessage) []string {
	var fields struct {
		Path string `json:"path"`
		From string `json:"from"`
		To   string `json:"to"`
	}
	if json.Unmarshal(args, &fields) != nil {
		return nil
	}
	var out []string
	for _, p := range []string{fields.Path, fields.From, fields.To} {
		if p != "" {
			out = append(out, p)
		}
	}
	return out
}
