package tools

import (
	"encoding/json"
	"path/filepath"
	"slices"
	"strings"

	"github.com/keshon/gektor/internal/capabilities/documents"
	doccontract "github.com/keshon/gektor/internal/capabilities/documents/contract"
	"github.com/keshon/gektor/internal/capabilities/files"
	filecontract "github.com/keshon/gektor/internal/capabilities/files/contract"
	imagecontract "github.com/keshon/gektor/internal/capabilities/images/contract"
	"github.com/keshon/gektor/internal/capabilities/media"
	mediacontract "github.com/keshon/gektor/internal/capabilities/media/contract"
	socialcontract "github.com/keshon/gektor/internal/capabilities/social/contract"
	"github.com/keshon/gektor/internal/llm"
	toolimages "github.com/keshon/gektor/internal/tools/images"
	workflow "github.com/keshon/gektor/internal/workflow/agenttools"
	"github.com/keshon/gektor/internal/workflow/records"
	"github.com/keshon/gektor/internal/workspace"
)

// WorkspacePaths interprets tool path arguments for workspace access and scoped guidance.
type WorkspacePaths struct{ WS *workspace.Workspace }

// Resources gives permissions the same relative paths used by filesystem
// access. In particular, an absolute spelling cannot bypass a relative rule,
// and a move must be authorized for its destination as well as its source.
func (p WorkspacePaths) Resources(tool string, args json.RawMessage) ([]string, error) {
	paths, found, err := socialResources(tool, args)
	if found {
		return paths, err
	}

	ws := p.WS
	if ws == nil {
		return nil, nil
	}

	paths, found, err = capabilityResources(tool, args, ws)
	if found {
		return paths, err
	}

	if tool == "image_view" {
		return imageViewResources(ws, args)
	}

	kind, isImage := imageOperationKind(tool)
	if isImage {
		operation := toolimages.NewOperation(ws, kind)
		paths, err = operation.Resources(args)
		if err != nil {
			return nil, err
		}

		return relativeResources(ws, tool, paths, true)
	}

	paths, err = nativeResources(tool, args)
	if err != nil {
		return nil, err
	}

	return relativeResources(ws, tool, paths, false)
}

func socialResources(tool string, args json.RawMessage) ([]string, bool, error) {
	if tool == socialcontract.AgentName {
		operation := socialcontract.Operation{}
		paths, err := operation.Resources(args)
		return paths, true, err
	}

	for _, kind := range socialcontract.PageKinds() {
		operation := socialcontract.PageOperation{Kind: kind}
		if tool == operation.AgentName() {
			paths, err := operation.Resources(args)
			return paths, true, err
		}
	}

	return nil, false, nil
}

func capabilityResources(tool string, args json.RawMessage, ws *workspace.Workspace) ([]string, bool, error) {
	// Capability contracts own both membership and canonical resource extraction.
	switch {
	case slices.Contains(mediacontract.Names(), tool):
		operation := mediacontract.Operation{Service: &media.Service{WS: ws}, Kind: tool}
		paths, err := operation.Resources(args)
		return paths, true, err
	case slices.Contains(doccontract.Names(), tool):
		operation := doccontract.Operation{Service: documents.Service{WS: ws}, Kind: tool}
		paths, err := operation.Resources(args)
		return paths, true, err
	case slices.Contains(filecontract.Names(), tool):
		operation := filecontract.Operation{Service: files.Service{WS: ws}, Kind: tool}
		paths, err := operation.Resources(args)
		return paths, true, err
	}

	return nil, false, nil
}

func imageOperationKind(tool string) (string, bool) {
	kind, hasPrefix := strings.CutPrefix(tool, "image_")
	if !hasPrefix || !slices.Contains(imagecontract.Names(), kind) {
		return "", false
	}

	return kind, true
}

func imageViewResources(ws *workspace.Workspace, args json.RawMessage) ([]string, error) {
	var in struct {
		Path string `json:"path"`
	}
	err := json.Unmarshal(args, &in)
	if err != nil {
		return nil, err
	}

	if llm.IsAttachment(in.Path) {
		return []string{in.Path}, nil
	}

	return relativeResources(ws, "image_view", []string{in.Path}, false)
}

func nativeResources(tool string, args json.RawMessage) ([]string, error) {
	switch tool {
	case "workflow_schema":
		var in struct {
			Kind string `json:"record_kind"`
		}
		err := json.Unmarshal(args, &in)
		if err != nil {
			return nil, err
		}
		return []string{in.Kind}, nil
	case "record_read", "record_write":
		return records.Resources(args)
	case "workflow_test", "workflow_capture":
		var in struct {
			Recipe  string `json:"recipe_path"`
			Fixture string `json:"fixture_path"`
		}
		if err := json.Unmarshal(args, &in); err != nil {
			return nil, err
		}
		if tool == "workflow_capture" {
			return []string{in.Fixture}, nil
		}
		return []string{in.Recipe, in.Fixture}, nil
	case "workflow_inspect":
		var in struct {
			ID string `json:"run_id"`
		}
		err := json.Unmarshal(args, &in)
		if err != nil {
			return nil, err
		}
		return []string{in.ID}, nil
	case "workflow_schedule":
		return workflow.ScheduleResources(args)
	case "workflow_run", "workflow_validate":
		return workflow.Resources(args)
	}

	var in struct{ Path, From, To string }
	switch tool {
	case "read_file", "write_file", "patch_file", "list_files", "grep_files", "git", "git_add":
		err := json.Unmarshal(args, &in)
		if err != nil {
			return nil, err
		}
		return []string{in.Path}, nil
	case "move_file":
		err := json.Unmarshal(args, &in)
		if err != nil {
			return nil, err
		}
		return []string{in.From, in.To}, nil
	}

	return nil, nil
}

func relativeResources(ws *workspace.Workspace, tool string, paths []string, skipAttachments bool) ([]string, error) {
	for i, path := range paths {
		// Image attachments are references, not workspace paths.
		if skipAttachments && llm.IsAttachment(path) {
			continue
		}
		// Reads and listings authorize reference-scope paths by absolute form.
		if (tool == "read_file" || tool == "list_files") && ws.ReadScope(path) != ws {
			paths[i] = filepath.ToSlash(filepath.Clean(path))
			continue
		}

		relative, err := ws.Relative(path)
		if err != nil {
			return nil, err
		}
		paths[i] = filepath.ToSlash(relative)
	}

	return paths, nil
}

// Instructions loads distinct scoped guides for path, source, and destination.
// Attachment references have no workspace scope. Invalid arguments are left to
// tool validation and contribute no guidance here.
func (p WorkspacePaths) Instructions(args json.RawMessage) (string, error) {
	var in struct {
		Path, From, To string
		LocalPath      string `json:"local_path"`
	}
	if json.Unmarshal(args, &in) != nil || p.WS == nil {
		return "", nil
	}
	var parts []string
	for _, path := range []string{in.Path, in.From, in.To, in.LocalPath} {
		if path == "" || llm.IsAttachment(path) {
			continue
		}
		if p.WS.ReadScope(path) != p.WS {
			continue
		}
		text, err := p.WS.ScopedInstructions(path)
		if err != nil {
			return "", err
		}
		if text != "" && !slices.Contains(parts, text) {
			parts = append(parts, text)
		}
	}
	return strings.Join(parts, "\n"), nil
}
