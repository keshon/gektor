package files

import (
	"path/filepath"
	"runtime"
	"strings"
	"sync"
)

type pathLock struct {
	mu    sync.Mutex
	users int // Includes callers waiting to acquire mu.
}

// Entries live only while a caller owns or waits for the path lock.
var pathLocks = struct {
	mu sync.Mutex
	m  map[string]*pathLock
}{m: map[string]*pathLock{}}

// withPathLock takes a validated absolute workspace path.
func withPathLock(path string, fn func() (string, error)) (string, error) {
	key := mutationPathKey(path)
	pathLocks.mu.Lock()
	l, ok := pathLocks.m[key]
	if !ok {
		l = &pathLock{}
		pathLocks.m[key] = l
	}
	l.users++
	pathLocks.mu.Unlock()
	l.mu.Lock()
	defer func() {
		l.mu.Unlock()
		pathLocks.mu.Lock()
		l.users--
		if l.users == 0 {
			delete(pathLocks.m, key)
		}
		pathLocks.mu.Unlock()
	}()
	return fn()
}

func mutationPathKey(path string) string {
	if resolved, err := filepath.EvalSymlinks(path); err == nil {
		path = resolved
	} else if parent, err := filepath.EvalSymlinks(filepath.Dir(path)); err == nil {
		path = filepath.Join(parent, filepath.Base(path))
	}
	path = filepath.Clean(path)
	if runtime.GOOS == "windows" {
		path = strings.ToLower(path)
	}
	return path
}
