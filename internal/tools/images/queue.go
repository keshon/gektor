package images

import (
	"encoding/json"
	"sync"
)

// Queue hands images from a tool Run to the matching Attach call. A call may
// produce more than one view for the same arguments, so entries stay ordered.
type Queue struct {
	mu      sync.Mutex
	pending map[string][][]string
}

func (q *Queue) Add(args json.RawMessage, paths []string) {
	if len(paths) == 0 {
		return
	}
	q.mu.Lock()
	defer q.mu.Unlock()
	if q.pending == nil {
		q.pending = map[string][][]string{}
	}
	q.pending[string(args)] = append(q.pending[string(args)], paths)
}

func (q *Queue) Take(args json.RawMessage) []string {
	q.mu.Lock()
	defer q.mu.Unlock()
	queue := q.pending[string(args)]
	if len(queue) == 0 {
		return nil
	}
	paths := queue[0]
	if len(queue) == 1 {
		delete(q.pending, string(args))
	} else {
		q.pending[string(args)] = queue[1:]
	}
	return paths
}
