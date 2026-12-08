package output

import (
	"os"
	"strings"
	"testing"
)

func TestOutputFileLimitIsExplicit(t *testing.T) {
	store := &Store{dir: t.TempDir()}
	file, err := store.Create()
	if err != nil {
		t.Fatal(err)
	}
	_, _ = file.Write([]byte(strings.Repeat("x", outputFileLimit+100)))
	note := file.Finish()
	if !strings.Contains(note, "later bytes were not saved") {
		t.Fatal(note)
	}
	info, err := os.Stat(file.file.Name())
	if err != nil || info.Size() != outputFileLimit {
		t.Fatal(info, err)
	}
}

func TestOutputQuotaSharedAcrossStores(t *testing.T) {
	dir := t.TempDir()
	first, second := &Store{dir: dir}, &Store{dir: dir}
	var writers []*Writer
	defer func() {
		for _, w := range writers {
			_ = w.file.Close()
		}
	}()
	for range outputSessionLimit / outputFileLimit {
		w, err := first.Create()
		if err != nil {
			t.Fatal(err)
		}
		writers = append(writers, w)
	}
	w, err := second.Create()
	if err == nil {
		w.Finish()
		t.Fatal("second store exceeded the directory quota")
	}
	writers[0].Finish()
	writers = writers[1:]
	w, err = second.Create()
	if err != nil {
		t.Fatalf("closed writer held its reservation: %v", err)
	}
	w.Finish()
}
