package agent

import (
	"encoding/json"
	"testing"
)

// The permission resource is read from the argument shape, not the tool
// name, so a new tool is covered by using path, command or url rather than
// by being added to a switch here. These pin that shape.
func TestToolArgumentsPermissionResource(t *testing.T) {
	cases := []struct {
		name string
		args string
		want string
	}{
		{"file tool", `{"path":"a/b.go"}`, "a/b.go"},
		{"shell", `{"command":"go test ./..."}`, "go test ./..."},
		{"direct program", `{"program":"taskkill","args":["/IM","chrome.exe","/F"]}`, "taskkill /IM chrome.exe /F"},
		{"background shell", `{"command":"serve","name":"web"}`, "serve"},
		{"url", `{"url":"https://example.com/x"}`, "https://example.com/x"},
		{"rename shows both ends", `{"from":"old.txt","to":"new.txt"}`, "old.txt->new.txt"},
		{"path wins over command", `{"path":"a.go","command":"rm a.go"}`, "a.go"},
		{"unparseable arguments", `{`, ""},
		{"nothing recognisable", `{"depth":3}`, `{"depth":3}`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			args := parseToolArguments(json.RawMessage(tc.args))
			got := args.permissionResource()
			if got != tc.want {
				t.Fatalf("permissionResource(%s) = %q, want %q", tc.args, got, tc.want)
			}
		})
	}
}

func TestToolArgumentsChangedPaths(t *testing.T) {
	move := parseToolArguments(json.RawMessage(`{"from":"a","to":"b"}`))
	got := move.changedPaths()
	if len(got) != 2 || got[0] != "a" || got[1] != "b" {
		t.Fatalf("move args = %v, want [a b]", got)
	}

	pathless := parseToolArguments(json.RawMessage(`{"other":"x"}`))
	if got := pathless.changedPaths(); got != nil {
		t.Fatalf("pathless args = %v, want nil", got)
	}

	invalid := parseToolArguments(json.RawMessage(`not-json`))
	if got := invalid.changedPaths(); got != nil {
		t.Fatalf("invalid args = %v, want nil", got)
	}
}
