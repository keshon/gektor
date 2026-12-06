package chatcompletions

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"

	"github.com/keshon/gektor/internal/llm"
)

func responseError(resp *http.Response) error {
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 2048))
	snippet := string(raw)
	if len(snippet) > 500 {
		snippet = snippet[:500] + "...(truncated)"
	}
	api := &llm.APIError{Status: resp.StatusCode, StatusText: resp.Status, Body: snippet}
	var failure struct {
		Error struct {
			Code    string `json:"code"`
			Message string `json:"message"`
		} `json:"error"`
	}
	if json.Unmarshal(raw, &failure) == nil {
		api.Code = failure.Error.Code
		api.Permanent = llm.PermanentQuotaCode(api.Code)
	}
	api.RetryAfter = llm.RetryAfterHeaders(resp.Header)
	if api.Status == http.StatusTooManyRequests {
		api.RetryAfter = max(llm.RateLimitRetryAfter(resp.Header), llm.RetryAfterMessage(failure.Error.Message))
	}
	if resp.StatusCode == http.StatusBadRequest && llm.IsOverflow(fmt.Errorf("%s", snippet)) {
		api.Overflow = true
	}
	return api
}
