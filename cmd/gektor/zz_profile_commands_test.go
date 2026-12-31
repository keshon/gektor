package main

import (
	"bytes"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
)

func TestDiscoverDraftModels(t *testing.T) {
	t.Setenv("GEKTOR_TEST_MODEL_KEY", "test-value")
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "GET" || r.URL.Path != "/v1/models" || r.Header.Get("Authorization") != "Bearer test-value" {
			http.Error(w, "unexpected model request", http.StatusBadRequest)
			return
		}
		fmt.Fprint(w, `{"data":[{"id":"local/alpha"},{"id":"beta.gguf"}]}`)
	}))
	defer server.Close()

	input := fmt.Sprintf(`{"action":"models","sections":{"model":{"kind":"llama","endpoint":%q,"auth":"environment","key-env":"GEKTOR_TEST_MODEL_KEY"}}}`, server.URL)
	var out bytes.Buffer
	err := manageProfiles(filepath.Join(t.TempDir(), "application.json"), "", strings.NewReader(input), &out)
	if err != nil {
		t.Fatal(err)
	}
	if strings.TrimSpace(out.String()) != `["local/alpha","beta.gguf"]` {
		t.Fatal(out.String())
	}
}
