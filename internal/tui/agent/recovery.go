package agent

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/keshon/gektor/internal/agent"
	"github.com/keshon/gektor/internal/llm"
)

// providerRetryDelay is only a cooldown for transient rate limits, not a quota gate.
func providerRetryDelay(err error, failedAt, now time.Time) time.Duration {
	api, ok := llm.AsAPIError(err)
	if !ok || api.Status != http.StatusTooManyRequests || !api.Retryable() || failedAt.IsZero() {
		return 0
	}
	return max(failedAt.Add(max(api.RetryAfter, llm.DefaultRetryPolicy().Initial)).Sub(now), 0)
}

func recoveryHint(err error, failedAt, now time.Time) string {
	if errors.Is(err, agent.ErrMaxSteps) {
		return "Narrow the remaining task or change /max-steps N, then /retry to continue from the saved checkpoint."
	}
	if errors.Is(err, agent.ErrRunBudget) {
		return "Send a narrower follow-up to continue the remaining work."
	}
	if errors.Is(err, context.Canceled) {
		return "Send a follow-up to continue; completed changes remain."
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return "Check the model server or tool, then /retry to continue from the saved checkpoint."
	}
	if api, ok := llm.AsAPIError(err); ok && api.Status == http.StatusTooManyRequests && !api.Overflow {
		if api.Code == "subscription_sharing_usage_limit_exceeded" {
			return "Check ChatGPT Settings > Usage before retrying."
		}
		if !api.Retryable() {
			return "Check the provider's quota, billing or spend limit before retrying."
		}
		if api.RetryAfter > 0 {
			wait := providerRetryDelay(err, failedAt, now)
			if wait <= 0 {
				return "The provider's suggested wait has elapsed. Use /retry to continue from the saved checkpoint."
			}
			return fmt.Sprintf("Provider rate limit. Use /retry to continue from the saved checkpoint after the %s cooldown.", wait.Round(time.Millisecond))
		}
		return "Provider rate limit. Wait a little, then use /retry to continue from the saved checkpoint."
	}
	if llm.IsOverflow(err) || strings.Contains(strings.ToLower(err.Error()), "insufficient") && strings.Contains(strings.ToLower(err.Error()), "context") {
		return "Try /compact; if it cannot free enough room, use a larger model-server context and restart with the saved session."
	}
	if api, ok := llm.AsAPIError(err); ok && !api.Retryable() {
		if api.Status == 401 || api.Status == 403 {
			return "Check backend credentials and access before retrying. Connection settings are shown under Model."
		}
		return "Check the backend model, endpoint and request settings before retrying. Connection settings are shown under Model."
	}
	if strings.Contains(strings.ToLower(err.Error()), "checkpoint") {
		return "Use /retry to try the summary again. If it keeps failing, start a new session with the remaining task."
	}
	return "After resolving the cause, /retry continues from the saved checkpoint. Existing workspace changes are not rolled back."
}
