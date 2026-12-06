package responses

import (
	"encoding/json"
	"fmt"
	"net/http"

	"github.com/keshon/gektor/internal/llm"
)

func (c *Client) httpFailure(resp *http.Response, raw []byte) error {
	failure := responseFailure(resp.StatusCode, raw, resp.Header.Get("x-request-id"), c.apiKeyRoute)
	return withRetryHeaders(failure, resp.Header)
}

func withRetryHeaders(failure error, headers http.Header) error {
	api, ok := llm.AsAPIError(failure)
	if !ok {
		return failure
	}
	wait := llm.RetryAfterHeaders(headers)
	if api.Status == http.StatusTooManyRequests {
		wait = llm.RateLimitRetryAfter(headers)
	}
	api.RetryAfter = max(api.RetryAfter, wait)
	return failure
}

func responseFailure(status int, raw []byte, requestID string, apiKeyRoute bool) error {
	var detail struct {
		Code    string `json:"code"`
		Message string `json:"message"`
		Status  int    `json:"status"`
		Error   struct {
			Code    string `json:"code"`
			Message string `json:"message"`
			Status  int    `json:"status"`
		} `json:"error"`
	}
	_ = json.Unmarshal(raw, &detail)
	if detail.Error.Code != "" {
		detail.Code = detail.Error.Code
	}
	if detail.Error.Message != "" {
		detail.Message = detail.Error.Message
	}

	// Streaming events can report the failure without an HTTP error status.
	if status == 0 {
		status = detail.Error.Status
		if status == 0 {
			status = detail.Status
		}
	}
	permanent := llm.PermanentQuotaCode(detail.Code) || detail.Code == "subscription_sharing_usage_limit_exceeded"
	if status == 0 && (detail.Code == "rate_limit_exceeded" || permanent) {
		status = http.StatusTooManyRequests
	}
	wait := llm.RetryAfterMessage(detail.Message)
	if apiKeyRoute {
		message := detail.Message
		if message == "" {
			message = "OpenAI API request failed"
		}
		if detail.Code != "" {
			message += " (" + detail.Code + ")"
		}
		if status == 0 && detail.Code == "context_length_exceeded" {
			status = http.StatusBadRequest
		}
		if status == 0 {
			return fmt.Errorf("%s", message)
		}
		api := &llm.APIError{
			Status: status, Code: detail.Code, StatusText: http.StatusText(status), Body: message,
			Overflow: detail.Code == "context_length_exceeded", Permanent: permanent,
		}
		if status == http.StatusTooManyRequests {
			api.RetryAfter = wait
		}
		return api
	}

	message := "ChatGPT request failed"

	switch detail.Code {
	case "subscription_sharing_user_not_eligible":
		message = "ChatGPT plan usage is unavailable for this account or workspace"
	case "subscription_sharing_usage_limit_exceeded":
		message = "ChatGPT usage limit reached; check ChatGPT Settings > Usage before retrying"
	case "subscription_sharing_usage_unavailable":
		message = "ChatGPT usage availability could not be checked; retry later"
	case "context_length_exceeded":
		return &llm.APIError{
			Status:   400,
			Code:     detail.Code,
			Body:     "ChatGPT context length exceeded",
			Overflow: true,
		}
	default:
		if status == 401 {
			message = "ChatGPT authorization expired or was revoked; run: gektor auth login"
		}
	}

	if detail.Code != "" {
		message += " (" + detail.Code + ")"
	}

	if requestID != "" {
		message += "; request " + requestID
	}

	if permanent || status == http.StatusTooManyRequests {
		return &llm.APIError{Status: http.StatusTooManyRequests, Code: detail.Code, Body: message, Permanent: permanent, RetryAfter: wait}
	}
	if status == 400 || status >= 500 {
		return &llm.APIError{Status: status, Code: detail.Code, Body: message}
	}

	if status != 0 {
		message += fmt.Sprintf(" [HTTP %d]", status)
	}

	return fmt.Errorf("%s", message)
}
