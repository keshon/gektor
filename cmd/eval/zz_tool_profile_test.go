package main

import (
	"testing"

	"github.com/keshon/gektor/internal/tools"
	toolextension "github.com/keshon/gektor/internal/tools/extension"
)

func TestNativeToolExposure(t *testing.T) {
	baseline, err := nativeToolExposure("baseline")
	if err != nil || baseline != nil {
		t.Fatalf("baseline must preserve defaults: %v, %v", baseline, err)
	}
	lazy, err := nativeToolExposure("lazy-web")
	if err != nil || len(lazy) != 1 || lazy[tools.NativeWeb] != toolextension.Lazy {
		t.Fatalf("lazy-web must change only web exposure: %v, %v", lazy, err)
	}
	coding, err := nativeToolExposure("coding")
	if err != nil || len(coding) != 3 || coding["processes"] != toolextension.Lazy || coding["git"] != toolextension.Lazy || coding[tools.NativeWeb] != toolextension.Lazy {
		t.Fatalf("coding exposure: %v, %v", coding, err)
	}
	for _, invalid := range []string{"", "eager", "LAZY-WEB"} {
		if _, err := nativeToolExposure(invalid); err == nil {
			t.Errorf("accepted invalid profile %q", invalid)
		}
	}
}

func TestCodingCanRestoreAndEnableDeferredPackages(t *testing.T) {
	overrides, err := nativeToolExposure("coding")
	if err != nil {
		t.Fatal(err)
	}
	catalog := &toolextension.Capabilities{}
	registry, err := tools.Compose(tools.Dependencies{}, catalog, overrides)
	if err != nil {
		t.Fatal(err)
	}
	catalog.Registry = registry
	err = catalog.Restore(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"native_git", "native_processes", tools.NativeWeb} {
		_, err = catalog.Enable(t.Context(), id, nil)
		if err != nil {
			t.Fatalf("enable %s: %v", id, err)
		}
	}
}
