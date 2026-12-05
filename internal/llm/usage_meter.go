package llm

import "sync"

// UsageMeter accumulates the totals a client reports for one process lifetime.
type UsageMeter struct {
	mu        sync.Mutex
	prompt    int
	generated int
	cached    int
	calls     int
}

func (m *UsageMeter) Record(prompt, generated, cached int) {
	m.mu.Lock()
	defer m.mu.Unlock()

	m.prompt += prompt
	m.generated += generated
	m.cached += cached
	m.calls++
}

func (m *UsageMeter) UsageTotals() (prompt, generated, calls int) {
	m.mu.Lock()
	defer m.mu.Unlock()

	return m.prompt, m.generated, m.calls
}

func (m *UsageMeter) CachedTotal() int {
	m.mu.Lock()
	defer m.mu.Unlock()

	return m.cached
}
