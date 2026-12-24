// Package audit records what the fixture's tools did, for its tests. It lives
// outside the tools/ tree, where a file exports only its own tool.
package audit

import "sync"

var (
	mu      sync.Mutex
	entries []string
)

// Record notes one thing a tool did.
func Record(entry string) {
	mu.Lock()
	entries = append(entries, entry)
	mu.Unlock()
}

// Entries returns everything recorded so far.
func Entries() []string {
	mu.Lock()
	defer mu.Unlock()
	return append([]string(nil), entries...)
}
