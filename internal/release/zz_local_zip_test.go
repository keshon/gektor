package release

import (
	"archive/zip"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestPublishRefusesUnownedAndRestoresOwnedDistribution(t *testing.T) {
	root := t.TempDir()
	destination := filepath.Join(root, "windows-amd64")
	err := os.Mkdir(destination, 0755)
	if err != nil {
		t.Fatal(err)
	}
	payload := filepath.Join(destination, "existing.txt")
	err = os.WriteFile(payload, []byte("keep"), 0644)
	if err != nil {
		t.Fatal(err)
	}
	missing := filepath.Join(root, "missing")
	err = publishDirectory(missing, destination)
	if err == nil || !strings.Contains(err.Error(), "not a GEKTOR-owned distribution") {
		t.Fatalf("unowned destination error = %v", err)
	}

	err = os.WriteFile(filepath.Join(destination, distributionMarker), []byte(distributionOwner), 0644)
	if err != nil {
		t.Fatal(err)
	}
	err = publishDirectory(missing, destination)
	if err == nil {
		t.Fatal("publishing a missing payload succeeded")
	}
	got, err := os.ReadFile(payload)
	if err != nil || string(got) != "keep" {
		t.Fatalf("previous payload = %q, err = %v", got, err)
	}
}

func TestArchivePreservesPayloadAndEmptyDirectories(t *testing.T) {
	directory := t.TempDir()
	err := os.Mkdir(filepath.Join(directory, "data"), 0755)
	if err != nil {
		t.Fatal(err)
	}
	err = os.WriteFile(filepath.Join(directory, "start.sh"), []byte("#!/bin/sh\necho ready\n"), 0755)
	if err != nil {
		t.Fatal(err)
	}
	archive := filepath.Join(t.TempDir(), "fixture.zip")
	err = writeLocalZIP(directory, "fixture", archive)
	if err != nil {
		t.Fatal(err)
	}
	reader, err := zip.OpenReader(archive)
	if err != nil {
		t.Fatal(err)
	}
	defer reader.Close()
	for _, member := range reader.File {
		if member.Name == "fixture/start.sh" && member.Mode().Perm() != 0755 {
			t.Fatalf("launcher permissions = %v", member.Mode())
		}
	}
	digest, err := fileDigest(archive)
	if err != nil {
		t.Fatal(err)
	}
	checksum, err := os.ReadFile(archive + ".sha256")
	if err != nil {
		t.Fatal(err)
	}
	if string(checksum) != fmt.Sprintf("%x  fixture.zip\n", digest) {
		t.Fatalf("wrong checksum: %s", checksum)
	}
	err = os.WriteFile(filepath.Join(directory, "start.sh"), []byte("changed"), 0755)
	if err != nil {
		t.Fatal(err)
	}
	err = verifyLocalZIP(archive, directory, "fixture")
	if err == nil {
		t.Fatal("changed payload was not detected")
	}
}

func TestArchiveRejectsMissingDuplicateAndUnsafeMembers(t *testing.T) {
	for _, names := range [][]string{{}, {"fixture/file", "fixture/file"}, {"fixture/../outside"}} {
		t.Run(strings.Join(names, ","), func(t *testing.T) {
			directory := t.TempDir()
			err := os.WriteFile(filepath.Join(directory, "file"), []byte("payload"), 0644)
			if err != nil {
				t.Fatal(err)
			}
			archive := filepath.Join(t.TempDir(), "fixture.zip")
			file, err := os.Create(archive)
			if err != nil {
				t.Fatal(err)
			}
			writer := zip.NewWriter(file)
			for _, name := range names {
				member, createErr := writer.Create(name)
				if createErr != nil {
					t.Fatal(createErr)
				}
				_, err = member.Write([]byte("payload"))
				if err != nil {
					t.Fatal(err)
				}
			}
			err = writer.Close()
			if err != nil {
				t.Fatal(err)
			}
			err = file.Close()
			if err != nil {
				t.Fatal(err)
			}
			err = verifyLocalZIP(archive, directory, "fixture")
			if err == nil {
				t.Fatal("invalid archive accepted")
			}
		})
	}
}
