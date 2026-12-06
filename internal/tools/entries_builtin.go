package tools

import (
	"context"
	"encoding/json"

	"github.com/keshon/gektor/internal/capabilities/documents"
	doccontract "github.com/keshon/gektor/internal/capabilities/documents/contract"
	"github.com/keshon/gektor/internal/capabilities/files"
	filecontract "github.com/keshon/gektor/internal/capabilities/files/contract"
	imagecontract "github.com/keshon/gektor/internal/capabilities/images/contract"
	mediacontract "github.com/keshon/gektor/internal/capabilities/media/contract"
	"github.com/keshon/gektor/internal/capabilities/ssh"
	sshcontract "github.com/keshon/gektor/internal/capabilities/ssh/contract"
	"github.com/keshon/gektor/internal/credentials"
	"github.com/keshon/gektor/internal/permission"
	toolbrowser "github.com/keshon/gektor/internal/tools/browser"
	tooldocuments "github.com/keshon/gektor/internal/tools/documents"
	toolextension "github.com/keshon/gektor/internal/tools/extension"
	toolfiles "github.com/keshon/gektor/internal/tools/files"
	toolhost "github.com/keshon/gektor/internal/tools/host"
	toolimages "github.com/keshon/gektor/internal/tools/images"
	toolmedia "github.com/keshon/gektor/internal/tools/media"
	toolssh "github.com/keshon/gektor/internal/tools/ssh"
	"github.com/keshon/gektor/internal/userdirs"
)

func hostTool(d Dependencies) toolhost.Tool {
	info := toolhost.Tool{WS: d.WS, BrowserTools: toolbrowser.BrowserToolNames(d.Extra)}
	for _, tool := range d.Extra {
		if discovery, ok := tool.(toolextension.DiscoverCapabilities); ok && discovery.Catalog != nil {
			info.Capabilities = discovery.Catalog
		}
	}

	return info
}

func sshEntries(d Dependencies) []toolEntry {
	service := ssh.New(ssh.Config{
		Workspace:    d.WS,
		ProfilesPath: userdirs.Sub("ssh.json"),
		Credentials:  credentials.Store{Directory: userdirs.Sub("credentials", "ssh")},
	})
	authorize := func(ctx context.Context, action, path string) error {
		args, err := json.Marshal(struct {
			Path string `json:"path"`
		}{Path: path})
		if err != nil {
			return err
		}

		return permission.Authorize(ctx, d.Policy, d.Gate, action, path, args)
	}

	entries := []toolEntry{{toolssh.Connections{Service: service}, true}}
	operations := operationEntries(sshcontract.Names(), func(name string) toolEntry {
		operation := sshcontract.Operation{Service: service, Kind: name, AuthorizeFile: authorize}
		tool := toolssh.Operation{Operation: operation}
		return toolEntry{tool, operation.ReadOnly()}
	})
	return append(entries, operations...)
}

func imageEntries(d Dependencies) []toolEntry {
	authorize := authorizeOutputPath(d.WS, d.Policy, d.Gate)

	entries := []toolEntry{
		{toolimages.Attachments{}, true},
		{&toolimages.View{WS: d.WS, Vision: d.Vision}, true},
		{&toolimages.Download{Vision: d.Vision}, true},
	}
	operations := operationEntries(imagecontract.Names(), func(name string) toolEntry {
		tool := toolimages.NewOperation(d.WS, name)
		tool.AuthorizeOutput = authorize
		return toolEntry{tool, tool.ReadOnly()}
	})

	return append(entries, operations...)
}

func fileEntries(d Dependencies) []toolEntry {
	authorize := func(ctx context.Context, name, resource string, args json.RawMessage) error {
		return permission.Authorize(ctx, d.Policy, d.Gate, name, resource, args)
	}

	return operationEntries(filecontract.Names(), func(name string) toolEntry {
		operation := filecontract.Operation{Service: files.Service{WS: d.WS}, Kind: name, AuthorizeOutput: authorize}
		tool := &toolfiles.Operation{Operation: operation}
		return toolEntry{tool, operation.ReadOnly()}
	})
}

func mediaEntries(d Dependencies) []toolEntry {
	return operationEntries(mediacontract.Names(), func(name string) toolEntry {
		operation := mediacontract.Operation{Service: d.Media, Kind: name}
		tool := &toolmedia.Operation{Operation: operation}
		return toolEntry{tool, operation.ReadOnly()}
	})
}

func documentEntries(d Dependencies) []toolEntry {
	return operationEntries(doccontract.Names(), func(name string) toolEntry {
		operation := doccontract.Operation{Service: documents.Service{WS: d.WS}, Kind: name}
		tool := &tooldocuments.Operation{Operation: operation}
		return toolEntry{tool, operation.ReadOnly()}
	})
}

func operationEntries(names []string, build func(string) toolEntry) []toolEntry {
	entries := make([]toolEntry, 0, len(names))
	for _, name := range names {
		entries = append(entries, build(name))
	}

	return entries
}
