package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"image"
	"image/png"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/keshon/gektor/internal/workflow"
	"github.com/keshon/gektor/internal/workflow/store"
	"github.com/keshon/gektor/internal/workspace"
)

func workflowWorkspace(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	var b bytes.Buffer
	if err := png.Encode(&b, image.NewNRGBA(image.Rect(0, 0, 16, 12))); err != nil {
		t.Fatal(err)
	}
	files := map[string][]byte{
		"image.png":   b.Bytes(),
		"inputs.json": []byte(`{"source":"image.png"}`),
		"recipe.json": []byte(`{"version":4,"name":"CLI workflow","inputs":{"source":{"type":"string","required":true}},"steps":[{"id":"write","tool":"image_variants","args":{"paths":[{"$input":"source"}],"widths":[8],"out_dir":"output"}},{"id":"compare","tool":"image_compare","args":{"paths":[{"$input":"source"},{"$step":"write","pointer":"/items/0/output"}]}}]}`),
	}
	for name, data := range files {
		if err := os.WriteFile(filepath.Join(dir, name), data, 0600); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

func TestCollectionReportExampleRunsWithoutBackend(t *testing.T) {
	source, err := os.ReadFile(filepath.Join("..", "..", "examples", "workflows", "collection-report", "recipe.json"))
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	err = os.WriteFile(filepath.Join(dir, "recipe.json"), source, 0600)
	if err != nil {
		t.Fatal(err)
	}
	o, err := parseWorkflowOptions([]string{"run", "-workspace", dir, "-yes", "-allow", "workflow_run=*,script_transform=*", "recipe.json"}, io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	o.storeDir = t.TempDir()
	var out bytes.Buffer
	err = executeWorkflow(t.Context(), o, &out, nil)
	if err != nil {
		t.Fatal(out.String(), err)
	}
	var summary struct {
		Status  string
		Outputs struct {
			Report struct {
				Completed int
				Failed    int
				Values    []int
			}
		}
	}
	err = json.Unmarshal(out.Bytes(), &summary)
	if err != nil || summary.Status != "completed" || summary.Outputs.Report.Completed != 2 || summary.Outputs.Report.Failed != 1 {
		t.Fatal("incomplete report", out.String(), err)
	}
	values := summary.Outputs.Report.Values
	if len(values) != 2 || values[0] != 4 || values[1] != 6 {
		t.Fatal("wrong result ordering", values)
	}
}

func TestWorkflowCLIValidatesAndRunsWithoutBackend(t *testing.T) {
	dir := workflowWorkspace(t)
	before, err := os.ReadFile(filepath.Join(dir, "image.png"))
	if err != nil {
		t.Fatal(err)
	}
	for _, action := range []string{"validate", "run"} {
		o, err := parseWorkflowOptions([]string{action, "-workspace", dir, "-inputs", "inputs.json", "recipe.json"}, io.Discard)
		if err != nil {
			t.Fatal(err)
		}
		o.storeDir = t.TempDir()
		var out bytes.Buffer
		if err := executeWorkflow(t.Context(), o, &out, nil); err != nil {
			t.Fatal(err, out.String())
		}
		var result struct {
			ID     string `json:"run_id"`
			Valid  bool   `json:"valid"`
			Status string `json:"status"`
			Path   string `json:"database_path"`
		}
		if err := json.Unmarshal(out.Bytes(), &result); err != nil {
			t.Fatal(err)
		}
		if action == "validate" {
			if !result.Valid {
				t.Fatal(out.String())
			}
			if _, err := os.Stat(filepath.Join(dir, ".gektor")); !os.IsNotExist(err) {
				t.Fatal("validation wrote execution state")
			}
		} else {
			if result.Status != "completed" {
				t.Fatal(out.String())
			}
			if _, err := os.Stat(result.Path); err != nil {
				t.Fatal(err)
			}
			out.Reset()
			if err := workflowHistory(t.Context(), []string{"runs", "-workspace", dir}, &out, o.storeDir); err != nil || !strings.Contains(out.String(), result.ID) {
				t.Fatal(err, out.String())
			}
			out.Reset()
			if err := workflowHistory(t.Context(), []string{"inspect", "-workspace", dir, result.ID}, &out, o.storeDir); err != nil || !strings.Contains(out.String(), `"status":"completed"`) {
				t.Fatal(err, out.String())
			}
			if _, err := os.Stat(filepath.Join(dir, "output", "image-8w.png")); err != nil {
				t.Fatal(err)
			}
			out.Reset()
			if err := executeWorkflow(t.Context(), o, &out, nil); err == nil || !strings.Contains(out.String(), `"status":"failed"`) {
				t.Fatal("existing output was reused", err, out.String())
			}
		}
	}
	after, err := os.ReadFile(filepath.Join(dir, "image.png"))
	if err != nil || !bytes.Equal(before, after) {
		t.Fatal("source changed", err)
	}
}

func TestWorkflowCLIRegistersSchemasAndRequiresDurableStorage(t *testing.T) {
	dir := workflowWorkspace(t)
	base := t.TempDir()
	schema := `{"type":"object","properties":{"width":{"type":"integer"}},"required":["width"]}`
	if err := os.WriteFile(filepath.Join(dir, "assets.json"), []byte(schema), 0600); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	if err := workflowRegisterSchema(t.Context(), []string{"-workspace", dir, "assets", "assets.json"}, &out, base); err != nil {
		t.Fatal(err)
	}
	store, err := store.OpenStore(base, dir)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	if _, err := store.RecordSchema("assets"); err != nil {
		t.Fatal(err)
	}
	if err := workflowRegisterSchema(t.Context(), []string{"-workspace", dir, "assets", "../outside.json"}, io.Discard, base); err == nil {
		t.Fatal("read outside workspace")
	}
	broken := filepath.Join(base, "file")
	if err := os.WriteFile(broken, []byte("not a directory"), 0600); err != nil {
		t.Fatal(err)
	}
	o := workflowOptions{workspace: dir, recipe: "recipe.json", inputs: "inputs.json", storeDir: broken}
	if err := executeWorkflow(t.Context(), o, io.Discard, nil); err == nil {
		t.Fatal("ran without durable storage")
	}
	if _, err := os.Stat(filepath.Join(dir, "output")); !os.IsNotExist(err) {
		t.Fatal("storage failure had effects", err)
	}
}

func TestWorkflowCLIPermissions(t *testing.T) {
	for _, tc := range []struct {
		name, deny   string
		earlierWrite bool
	}{
		{"outer", "workflow_run=*", false},
		{"inputs", "read_file=inputs.json", false},
		{"generated filename", "image_variants=output/image-8w.png", false},
		{"resolved path", "image_compare=output/image-8w.png", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := workflowWorkspace(t)
			o, err := parseWorkflowOptions([]string{"run", "-workspace", dir, "-inputs", "inputs.json", "-deny", tc.deny, "recipe.json"}, io.Discard)
			if err != nil {
				t.Fatal(err)
			}
			o.storeDir = t.TempDir()
			var out bytes.Buffer
			if err := executeWorkflow(t.Context(), o, &out, nil); err == nil {
				t.Fatal("permission bypass", out.String())
			}
			_, err = os.Stat(filepath.Join(dir, "output", "image-8w.png"))
			if tc.earlierWrite && err != nil {
				t.Fatal("earlier authorized step did not finish", err)
			}
			if !tc.earlierWrite && !os.IsNotExist(err) {
				t.Fatal("denied write created output", err)
			}
		})
	}
}

func TestWorkflowCLIRejectsInvalidInputFiles(t *testing.T) {
	for _, body := range []string{"null", "[]", `{} {}`, `{"unexpected":1}`, `{"source":true}`, strings.Repeat(" ", 64<<10) + "{}"} {
		dir := workflowWorkspace(t)
		if err := os.WriteFile(filepath.Join(dir, "inputs.json"), []byte(body), 0600); err != nil {
			t.Fatal(err)
		}
		o := workflowOptions{workspace: dir, recipe: "recipe.json", inputs: "inputs.json"}
		if err := executeWorkflow(t.Context(), o, io.Discard, nil); err == nil {
			t.Fatalf("accepted inputs %.40q", body)
		}
		if _, err := os.Stat(filepath.Join(dir, ".gektor")); !os.IsNotExist(err) {
			t.Fatal("invalid inputs created a run")
		}
	}
	dir := workflowWorkspace(t)
	for _, path := range []string{"../inputs.json", "credentials.json"} {
		o := workflowOptions{workspace: dir, recipe: "recipe.json", inputs: path}
		if err := executeWorkflow(t.Context(), o, io.Discard, nil); err == nil {
			t.Fatal("read escaped permission/root checks")
		}
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if err := executeWorkflow(ctx, workflowOptions{workspace: dir, recipe: "recipe.json"}, io.Discard, nil); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
}

func TestWorkflowCommandParsing(t *testing.T) {
	for _, args := range [][]string{{}, {"unknown"}, {"run"}, {"run", "-run-timeout=-1s", "recipe.json"}, {"run", "recipe.json", "extra"}, {"run", "-backend", "http://localhost", "recipe.json"}} {
		if _, err := parseWorkflowOptions(args, io.Discard); err == nil {
			t.Fatalf("accepted %q", args)
		}
	}
	for _, args := range [][]string{{}, {"recipe.json"}, {"recipe.json", "-tui", "task"}, {"recipe.json", "-resume", "old", "task"}, {"recipe.json", "-mcp", "host=command", "task"}, {"recipe.json", "-context-report", "task"}} {
		if _, err := workflowDraftOptions(args); err == nil {
			t.Fatalf("accepted draft flags %q", args)
		}
	}
	o, err := workflowDraftOptions([]string{"recipe.json", "-workspace", "project", "-backend-kind", "llama", "prepare images"})
	if err != nil || o.workflowRecipe != "recipe.json" || o.workspace != "project" || o.task != "prepare images" {
		t.Fatal(o, err)
	}
}

func TestWorkflowCLIRecordsAcrossRuns(t *testing.T) {
	dir, base := t.TempDir(), t.TempDir()
	schema := `{"type":"object","required":["value"],"properties":{"value":{"type":"integer"}},"additionalProperties":false}`
	if err := os.WriteFile(filepath.Join(dir, "schema.json"), []byte(schema), 0600); err != nil {
		t.Fatal(err)
	}
	if err := workflowRegisterSchema(t.Context(), []string{"-workspace", dir, "notes", "schema.json"}, io.Discard, base); err != nil {
		t.Fatal(err)
	}
	recipe := `{"version":4,"name":"Store a note","steps":[{"id":"create","tool":"record_write","args":{"kind":"notes","id":"first","expected_revision":0,"data":{"value":42}}},{"id":"read","tool":"record_read","args":{"kind":"notes","id":{"$step":"create","pointer":"/id"}}}]}`
	if err := os.WriteFile(filepath.Join(dir, "recipe.json"), []byte(recipe), 0600); err != nil {
		t.Fatal(err)
	}
	o := workflowOptions{workspace: dir, recipe: "recipe.json", storeDir: base, allow: "record_write=notes/*"}
	var out bytes.Buffer
	if err := executeWorkflow(t.Context(), o, &out, nil); err != nil {
		t.Fatal(err, out.String())
	}
	out.Reset()
	if err := workflowHistory(t.Context(), []string{"record", "-workspace", dir, "notes", "first"}, &out, base); err != nil {
		t.Fatal(err)
	}
	var entry workflow.Entry
	if err := json.Unmarshal(out.Bytes(), &entry); err != nil || entry.Revision != 1 || string(entry.Data) != `{"value":42}` {
		t.Fatal(entry, err)
	}
	if err := executeWorkflow(t.Context(), o, io.Discard, nil); err == nil {
		t.Fatal("rerun overwrote record")
	}
	out.Reset()
	if err := workflowHistory(t.Context(), []string{"runs", "-workspace", dir}, &out, base); err != nil {
		t.Fatal(err)
	}
	var runs []store.RunSummary
	if err := json.Unmarshal(out.Bytes(), &runs); err != nil || len(runs) != 2 {
		t.Fatal(runs, err)
	}
	for _, run := range runs {
		out.Reset()
		if err := workflowHistory(t.Context(), []string{"inspect", "-workspace", dir, run.ID}, &out, base); err != nil {
			t.Fatal(err)
		}
		var state store.RunState
		if err := json.Unmarshal(out.Bytes(), &state); err != nil || state.Record.RecipeSource != recipe || state.Record.Finished == nil {
			t.Fatal(state, err)
		}
	}
}

func TestWorkflowValidationFailureReportsStructuredLocations(t *testing.T) {
	cases := []struct {
		name    string
		recipe  string
		pointer string
		stepID  string
	}{
		{name: "arguments", recipe: `{"version":4,"name":"Invalid","steps":[{"id":"transform","tool":"script_transform","args":{"input":1,"code":3}}]}`, pointer: "/args/code", stepID: "transform"},
		{name: "mapped arguments", recipe: `{"version":4,"name":"Invalid","steps":[{"id":"transform","tool":"script_transform","args":{},"for_each":[{"input":1,"code":"return input"},{"input":2,"code":3}]}]}`, pointer: "/for_each/1/code", stepID: "transform"},
		{name: "recipe shape", recipe: `{"version":4,"name":"Invalid","steps":[{"id":"transform","tool":"script_transform","args":{},"unknown":true}]}`, pointer: "/steps/0"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			directory := t.TempDir()
			err := os.WriteFile(filepath.Join(directory, "recipe.json"), []byte(tc.recipe), 0600)
			if err != nil {
				t.Fatal(err)
			}
			options, err := parseWorkflowOptions([]string{"validate", "-workspace", directory, "-yes", "recipe.json"}, io.Discard)
			if err != nil {
				t.Fatal(err)
			}
			options.storeDir = t.TempDir()
			var output bytes.Buffer
			err = executeWorkflow(t.Context(), options, &output, nil)
			if err == nil {
				t.Fatal("invalid recipe returned success")
			}
			var report struct {
				Valid       bool                  `json:"valid"`
				RecipePath  string                `json:"recipe_path"`
				Diagnostics []workflow.Diagnostic `json:"diagnostics"`
			}
			decodeErr := json.Unmarshal(output.Bytes(), &report)
			if decodeErr != nil {
				t.Fatal(output.String(), decodeErr)
			}
			if report.Valid || report.RecipePath != "recipe.json" || len(report.Diagnostics) == 0 {
				t.Fatal(report)
			}
			found := false
			for _, diagnostic := range report.Diagnostics {
				if diagnostic.StepID == tc.stepID && diagnostic.Pointer == tc.pointer {
					found = true
				}
			}
			if !found {
				t.Fatal(report.Diagnostics)
			}
			entries, readErr := os.ReadDir(options.storeDir)
			if readErr != nil || len(entries) != 0 {
				t.Fatal("validation created run storage", entries, readErr)
			}
		})
	}
}

func TestNestedWorkflowValidationIdentifiesFailingRecipe(t *testing.T) {
	for _, mode := range []string{"schema", "arguments", "missing"} {
		t.Run(mode, func(t *testing.T) {
			directory := t.TempDir()
			ws, err := workspace.New(directory)
			if err != nil {
				t.Fatal(err)
			}
			root := `{"version":4,"name":"Root","steps":[{"id":"shared","tool":"workflow_call","args":{"recipe_path":"middle.json"}}]}`
			middle := `{"version":4,"name":"Middle","steps":[{"id":"shared","tool":"workflow_call","args":{"recipe_path":"nested/child.json"}}],"outputs":{"value":{"$step":"shared"}}}`
			child := `{"version":4,"name":"Child","steps":[{"id":"shared","tool":"script_transform","args":{"input":1,"code":3}}],"outputs":{"value":{"$step":"shared"}}}`
			if mode == "schema" {
				child = `{"version":4,"name":"Child","steps":[{"id":"shared","tool":"script_transform","args":{},"unknown":true}]}`
			}
			files := map[string]string{"root.json": root, "middle.json": middle}
			if mode != "missing" {
				files["nested/child.json"] = child
			}
			err = ws.MkdirAll("nested", 0700)
			if err != nil {
				t.Fatal(err)
			}
			for path, source := range files {
				err = ws.WriteFile(path, []byte(source), 0600)
				if err != nil {
					t.Fatal(err)
				}
			}
			err = ws.Close()
			if err != nil {
				t.Fatal(err)
			}
			options, err := parseWorkflowOptions([]string{"validate", "-workspace", directory, "-yes", "root.json"}, io.Discard)
			if err != nil {
				t.Fatal(err)
			}
			options.storeDir = t.TempDir()
			var output bytes.Buffer
			err = executeWorkflow(t.Context(), options, &output, nil)
			if err == nil {
				t.Fatal("invalid nested recipe returned success")
			}
			var report struct {
				RecipePath  string                `json:"recipe_path"`
				Diagnostics []workflow.Diagnostic `json:"diagnostics"`
			}
			decodeErr := json.Unmarshal(output.Bytes(), &report)
			if decodeErr != nil {
				t.Fatal(output.String(), decodeErr)
			}
			if report.RecipePath != "root.json" || len(report.Diagnostics) == 0 {
				t.Fatal(report)
			}
			for _, diagnostic := range report.Diagnostics {
				if diagnostic.RecipePath != "nested/child.json" {
					t.Fatal("error attributed to caller", diagnostic)
				}
				if mode == "arguments" && (diagnostic.StepID != "shared" || diagnostic.Pointer != "/args/code") {
					t.Fatal(diagnostic)
				}
			}
			if mode == "missing" && !errors.Is(err, os.ErrNotExist) {
				t.Fatal("lost missing-file error identity", err)
			}
		})
	}
}

func TestWorkflowCLIInspectionViewsUseSavedAttempts(t *testing.T) {
	directory, base := t.TempDir(), t.TempDir()
	db, err := store.OpenStore(base, directory)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	writer, err := db.NewRun()
	if err != nil {
		t.Fatal(err)
	}
	run := workflow.Run{Status: "completed", Definition: workflow.Definition{Steps: []workflow.Step{{ID: "batch", Tool: "http_request"}}}, Steps: []workflow.StepResult{{ID: "batch", Status: "completed", Iterations: []workflow.StepResult{{ID: "batch[0]", Status: "completed", Output: `{"answer":42,"private":"large-payload-marker"}`, Attempts: []workflow.Attempt{{Number: 1, Error: "retry-marker"}, {Number: 2}}}}}}}
	err = writer.Save(run)
	if err != nil {
		t.Fatal(err)
	}
	err = writer.Close()
	if err != nil {
		t.Fatal(err)
	}
	for _, view := range []string{"invocations", "attempts", "step", "full"} {
		args := []string{"inspect", "-workspace", directory, "-view", view}
		if view == "attempts" || view == "step" {
			args = append(args, "-step-id", "batch[0]")
		}
		if view == "step" {
			args = append(args, "-pointer", "/answer")
		}
		if view == "invocations" {
			args = append(args, "-offset", "1", "-limit", "1")
		}
		args = append(args, writer.ID())
		var output bytes.Buffer
		err = workflowHistory(t.Context(), args, &output, base)
		if err != nil || !json.Valid(output.Bytes()) {
			t.Fatal(view, output.String(), err)
		}
		text := output.String()
		if view != "full" && strings.Contains(text, "large-payload-marker") {
			t.Fatal("compact view copied full output", view, text)
		}
		if view == "invocations" && (!strings.Contains(text, `"id":"batch[0]"`) || !strings.Contains(text, `"attempt_count":2`)) {
			t.Fatal(text)
		}
		if view == "attempts" && (!strings.Contains(text, `"number":2`) || !strings.Contains(text, "retry-marker")) {
			t.Fatal(text)
		}
		if view == "step" && !strings.Contains(text, `"value":42`) {
			t.Fatal(text)
		}
	}
}

func TestRecipePermissionPath(t *testing.T) {
	dir := t.TempDir()
	for _, operation := range []string{"workflow_run", "workflow_validate"} {
		for _, path := range []string{"./recipes/report.json", filepath.Join(dir, "recipes", "report.json")} {
			o := workflowOptions{workspace: dir, recipe: path, storeDir: t.TempDir(), validateOnly: operation == "workflow_validate", deny: operation + "=recipes/*.json"}
			err := executeWorkflow(t.Context(), o, io.Discard, nil)
			if err == nil || !strings.Contains(err.Error(), operation+" on recipes/report.json") {
				t.Fatalf("%s: %v", path, err)
			}
		}
	}
}

func TestWorkflowCLIValidateDraft(t *testing.T) {
	for _, args := range [][]string{{"run", "-draft", "r.json"}, {"validate", "-draft", "-inputs", "in.json", "r.json"}} {
		if _, err := parseWorkflowOptions(args, io.Discard); err == nil {
			t.Fatalf("accepted %v", args)
		}
	}
	dir := t.TempDir()
	t.Setenv("USERPROFILE", dir)
	t.Setenv("HOME", dir)
	source := `{"version":4,"name":"Offline","inputs":{"revision":{"type":"string","required":true}},"steps":[{"id":"backup","tool":"ssh_exec","args":{"connection":"vps-demo","connection_revision":{"$input":"revision"},"command":"backup"}}]}`
	if err := os.WriteFile(filepath.Join(dir, "r.json"), []byte(source), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "in.json"), []byte(`{"revision":"`+strings.Repeat("a", 64)+`"}`), 0600); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name  string
		flags []string
		want  string
	}{
		{"runtime", []string{"-inputs", "in.json"}, "SSH profiles unavailable"},
		{"draft", []string{"-draft"}, ""},
		{"read denied", []string{"-draft", "-deny", "read_file=r.json"}, "blocked by policy"},
		{"validate denied", []string{"-draft", "-deny", "workflow_validate=r.json"}, "blocked by policy"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			args := append([]string{"validate", "-workspace", dir}, tc.flags...)
			o, err := parseWorkflowOptions(append(args, "r.json"), io.Discard)
			if err != nil {
				t.Fatal(err)
			}
			var out bytes.Buffer
			err = executeWorkflow(t.Context(), o, &out, nil)
			if tc.want != "" {
				if err == nil || !strings.Contains(err.Error(), tc.want) {
					t.Fatalf("expected %s, got %v", tc.want, err)
				}
				return
			}
			if err != nil || !strings.Contains(out.String(), `"scope":"draft`) {
				t.Fatal(out.String(), err)
			}
		})
	}
}

func TestWorkflowHelp(t *testing.T) {
	for _, arg := range []string{"-h", "--help"} {
		if err := runWorkflow([]string{arg}); err != nil {
			t.Errorf("%s: %v", arg, err)
		}
	}
	if runWorkflow([]string{"unknown"}) == nil {
		t.Fatal("unknown workflow command accepted")
	}
}

func TestDesktopWorkflowContracts(t *testing.T) {
	schema, err := workflowSchema(t.Context(), json.RawMessage(`{"operations":["http_request"]}`))
	if err != nil || !json.Valid(schema) || !bytes.Contains(schema, []byte(`"status_code"`)) {
		t.Fatal(string(schema), err)
	}
	for _, test := range []struct {
		code  string
		valid bool
	}{{"return input;", true}, {"return (", false}} {
		recipe := json.RawMessage(`{"version":4,"name":"Editor","steps":[{"id":"calc","tool":"script_transform","args":{"code":"` + test.code + `","input":42}}]}`)
		result, err := validateWorkflowDraft(recipe)
		if err != nil {
			t.Fatal(err)
		}
		report := result.(map[string]any)
		if report["valid"] != test.valid {
			t.Fatal(report)
		}
		if !test.valid {
			diagnostics := report["diagnostics"].([]workflow.Diagnostic)
			if len(diagnostics) == 0 || diagnostics[0].StepID != "calc" || diagnostics[0].Pointer != "/args/code" {
				t.Fatal(report)
			}
		}
	}
}
