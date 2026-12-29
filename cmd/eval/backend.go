package main

import (
	"context"
	"fmt"
	"sync"
	"sync/atomic"
	"time"

	"github.com/keshon/gektor/internal/app"
	"github.com/keshon/gektor/internal/config"
	"github.com/keshon/gektor/internal/llm"
)

// countingClient records how many times the backend was actually reached.
//
// Step counts cannot answer that question: they come from OnStep, which
// planning reports zero steps having made two model calls. Scoring that
// as "never ran" excludes a real failure from the rate — the inversion of
// the bug the Errored flag exists to prevent.
type countingClient struct {
	inner llm.Client
	calls int64

	// peakPrompt is the largest prompt any call sent, across every agent
	// and worker in the run. It is the one number that says whether a
	// result is about the model or about the context filling up, and
	// without it that question costs a trawl through the raw trace.
	peakPrompt int64

	// floorPrompt is the smallest, which on the first call of a run is
	// essentially the fixed cost: system prompt plus tool schemas plus a
	// one-line task. Measured because that floor turned out to be most of
	// a small prompt — roughly 1,700 tokens of the ~2,000 a simple probe
	// uses — so the pair says how much of a result is the work and how
	// much is boilerplate the harness sends on every call.
	floorPrompt                                  int64
	promptTokens, cachedTokens, completionTokens int64
	mu                                           sync.Mutex
	timings                                      []requestTiming
}

func (c *countingClient) Chat(ctx context.Context, req llm.ChatRequest) (llm.ChatResponse, error) {
	started := time.Now()
	var first atomic.Int64
	progress := req.OnProgress
	req.OnProgress = func(p llm.Progress) {
		if p.CompletionTokens > 0 {
			first.CompareAndSwap(0, time.Since(started).Nanoseconds())
		}

		if progress != nil {
			progress(p)
		}
	}
	atomic.AddInt64(&c.calls, 1)
	resp, err := c.inner.Chat(ctx, req)
	timing := requestTiming{
		Seconds:           time.Since(started).Seconds(),
		FirstTokenSeconds: time.Duration(first.Load()).Seconds(),
		FinishReason:      resp.FinishReason,
		PromptTokens:      resp.Usage.PromptTokens,
		CompletionTokens:  resp.Usage.CompletionTokens,
	}
	if err != nil {
		timing.Error = firstLine(err.Error())
	}

	c.mu.Lock()
	c.timings = append(c.timings, timing)
	c.mu.Unlock()
	atomic.AddInt64(&c.promptTokens, int64(resp.Usage.PromptTokens))
	atomic.AddInt64(&c.cachedTokens, int64(resp.Usage.CachedTokens))
	atomic.AddInt64(&c.completionTokens, int64(resp.Usage.CompletionTokens))
	got := int64(resp.Usage.PromptTokens)

	for {
		peak := atomic.LoadInt64(&c.peakPrompt)
		if got <= peak || atomic.CompareAndSwapInt64(&c.peakPrompt, peak, got) {
			break
		}
	}

	for got > 0 {
		floor := atomic.LoadInt64(&c.floorPrompt)
		if (floor != 0 && got >= floor) || atomic.CompareAndSwapInt64(&c.floorPrompt, floor, got) {
			break
		}
	}

	return resp, err
}

func (c *countingClient) reached() bool { return atomic.LoadInt64(&c.calls) > 0 }

// overflowInjector fails its first Chat with a synthetic overflow, then
// delegates. Probe 18's way of scoring the recovery path: the injected
// error is indistinguishable from a backend 400-context-exceeded, so the
// run exercises the real compact-and-continue code in agent.run.
type overflowInjector struct {
	inner llm.Client
	fired int64
}

func (o *overflowInjector) Chat(ctx context.Context, req llm.ChatRequest) (llm.ChatResponse, error) {
	if atomic.CompareAndSwapInt64(&o.fired, 0, 1) {
		return llm.ChatResponse{}, &llm.APIError{
			Status:     400,
			StatusText: "bad request",
			Body:       "exceeds the context window",
			Overflow:   true,
		}
	}

	return o.inner.Chat(ctx, req)
}

func newBackend(ctx context.Context, kind, baseURL, model, apiKey, apiKeyEnv string) (*app.Backend, error) {
	return connectBackend(ctx, kind, baseURL, model, apiKey, apiKeyEnv, nil)
}

func loadSampling(path, kind string) (*llm.Sampling, error) {
	if path == "" {
		return nil, nil
	}
	profile, err := config.Load(path)
	if err != nil {
		return nil, err
	}
	if kind != "llama" || profile.Provider.Kind != "llama" {
		return nil, fmt.Errorf("-sampling-profile requires a llama profile and backend")
	}

	sampling := profile.Generation.Sampling
	if profile.Generation.Temperature > 0 {
		sampling.Temperature = &profile.Generation.Temperature
	}
	return &sampling, nil
}

func connectBackend(ctx context.Context, kind, baseURL, model, apiKey, apiKeyEnv string, sampling *llm.Sampling) (*app.Backend, error) {
	return app.NewBackend(ctx, app.BackendOptions{
		Sampling:  sampling,
		Kind:      kind,
		URL:       baseURL,
		Model:     model,
		APIKey:    apiKey,
		APIKeyEnv: apiKeyEnv,
	})
}
