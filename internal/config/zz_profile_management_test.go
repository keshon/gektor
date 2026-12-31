package config

import (
	"os"
	"path/filepath"
	"testing"
)

func TestNamedLaunchProfileKeepsItsReferenceAcrossRename(t *testing.T) {
	prefs := filepath.Join(t.TempDir(), "application.json")
	profile := DefaultProfile()
	path, err := CreateNamedLaunchProfile(prefs, "Coding", profile)
	if err != nil {
		t.Fatal(err)
	}
	_, err = CreateNamedLaunchProfile(prefs, "cOdInG", profile)
	if err == nil {
		t.Fatal("case-insensitive duplicate was accepted")
	}

	err = RenameNamedLaunchProfile(prefs, path, "Work")
	if err != nil {
		t.Fatal(err)
	}
	profile.Generation.Temperature = .7
	err = UpdateNamedLaunchProfile(prefs, path, profile)
	if err != nil {
		t.Fatal(err)
	}
	saved, err := LoadLaunchProfile(path, prefs)
	if err != nil || saved.LaunchLabel(path) != "Work" || saved.Generation.Temperature != .7 {
		t.Fatalf("same reference did not resolve the renamed and edited profile: %#v (%v)", saved, err)
	}
	err = DeleteNamedLaunchProfile(prefs, path)
	if err != nil {
		t.Fatal(err)
	}
	replacement, err := CreateNamedLaunchProfile(prefs, "Work", profile)
	if err != nil || replacement == path {
		t.Fatal("recreating a name reused the deleted session reference", replacement, err)
	}
	_, err = os.Stat(path)
	if !os.IsNotExist(err) {
		t.Fatal("the old reference still resolves", err)
	}
}

func TestNamedLaunchProfileCannotModifyPrivateOrExternalFiles(t *testing.T) {
	root := t.TempDir()
	prefs := filepath.Join(root, "application.json")
	profile := DefaultProfile()
	private, err := SaveCustom(profile, CustomLaunchProfileDirectory(prefs), "")
	if err != nil {
		t.Fatal(err)
	}
	outside := filepath.Join(root, "template.json")
	err = SaveCopy(profile, outside)
	if err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{private, outside} {
		if RenameNamedLaunchProfile(prefs, path, "Changed") == nil || UpdateNamedLaunchProfile(prefs, path, profile) == nil || DeleteNamedLaunchProfile(prefs, path) == nil {
			t.Fatal("profile management accepted a non-named file", path)
		}
		_, err = Load(path)
		if err != nil {
			t.Fatal(err)
		}
	}
}

func TestUpdateNamedLaunchProfileRejectsPartialRename(t *testing.T) {
	prefs := filepath.Join(t.TempDir(), "application.json")
	p := DefaultProfile()
	path, err := CreateNamedLaunchProfile(prefs, "Old", p)
	if err != nil {
		t.Fatal(err)
	}
	p.Name = "New"
	p.Generation.MaxTokens = -1
	if UpdateNamedLaunchProfile(prefs, path, p) == nil {
		t.Fatal("invalid update")
	}
	saved, err := LoadLaunchProfile(path, prefs)
	if err != nil || saved.Name != "Old" {
		t.Fatal(saved.Name, err)
	}
}
