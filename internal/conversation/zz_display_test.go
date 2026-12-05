package conversation

import "testing"

func TestDisplayInputStripsOnlyAppendedReferences(t *testing.T) {
	original := "read @main.go"
	archived := original + ReferenceStart + "package main\n" + ReferenceEnd
	if got := DisplayInput(archived); got != original {
		t.Fatalf("DisplayInput = %q, want %q", got, original)
	}
	if got := DisplayInput(original); got != original {
		t.Fatalf("DisplayInput changed plain text: %q", got)
	}
	unterminated := original + ReferenceStart
	if got := DisplayInput(unterminated); got != unterminated {
		t.Fatalf("DisplayInput stripped an unterminated reference: %q", got)
	}
}
