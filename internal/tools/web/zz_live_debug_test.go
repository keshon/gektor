package web

import (
	"context"
	"fmt"
	"net/http"
	"os"
	"strings"
	"testing"

	"github.com/keshon/gektor/internal/httptransport"
)

// TestBraveLiveResolve is a manual diagnostic (opt-in): it
// fetches a real /go/v1 interstitial and prints what unwrapBraveLink
// extracts. Run with:
//
//	GEKTOR_WEB_LIVE=1 go test ./internal/tools/web/ -run TestBraveLiveResolve -v -count=1
func TestBraveLiveResolve(t *testing.T) {
	if testing.Short() || os.Getenv("GEKTOR_WEB_LIVE") != "1" {
		t.Skip("set GEKTOR_WEB_LIVE=1 to contact Brave")
	}
	token := "AX8DeKJBNWFlaxhKyAHoOb9jJ_S-qRAYWc5idjKzgFm9RawyWUOyJnjF2RUywTWunfdACO5GAKUUcTdEEI-LiI71_oW-X0GHOJYBYZgJvlSKqvF-zr68BZobP0meUxl4YpBMVUyWbIuM9963J5vz1zF71tsNiLuxtGUwwNj3G88AUAa4PIyVPAVMW6L-tY9i0brpuh5suG0sCgOGloCIZYoALZWuBNSLc8Xpt9q0iE72FKrWxXF7nRIznhnfzQc"
	wrapped := "https://search.brave.com/go/v1/" + token

	client := httptransport.Client(false, nil)

	// First: what does the raw interstitial look like?
	req, _ := http.NewRequestWithContext(context.Background(), http.MethodGet, wrapped, nil)
	req.Header.Set("User-Agent", userAgent)
	req.Header.Set("Accept-Language", "en-US,en;q=0.9")
	resp, err := client.Do(req)
	if err != nil {
		t.Fatalf("fetch failed: %v", err)
	}
	body, _ := readLimited(resp.Body, 8192)
	resp.Body.Close()
	fmt.Printf("RAW STATUS: %d\nRAW BODY (first 1000): %.1000s\n\n", resp.StatusCode, string(body))

	// Second: what does unwrapBraveLink return?
	result := unwrapBraveLink(context.Background(), wrapped, client)
	fmt.Printf("UNWRAP INPUT:  %s\nUNWRAP OUTPUT: %s\nCHANGED: %v\n", wrapped[:60]+"...", result, result != wrapped)

	// Third: full searchBrave path — does resolveBraveLinks fire?
	results, err := searchBrave(context.Background(), "RTX 5060 Ti 8GB review")
	if err != nil {
		t.Fatalf("searchBrave failed: %v", err)
	}
	for i, r := range results {
		fmt.Printf("RESULT[%d]: url=%s resolved=%v\n", i, r.URL, !strings.HasPrefix(r.URL, "https://search.brave.com/go/"))
	}
}
