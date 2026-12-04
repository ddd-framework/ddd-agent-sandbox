package main

// keyedLocks serialises calls per key (a tenant's workspace key on create, a sandbox id on PATCH and token). An entry
// lives only while someone holds or waits for it, so the map never grows with the keys a process has seen; waiting
// ends with the caller's context.

import (
	"context"
	"sync"
)

type keyedLock struct {
	slot  chan struct{}
	users int
}

type keyedLocks struct {
	mutex   sync.Mutex
	entries map[string]*keyedLock
}

func newKeyedLocks() *keyedLocks {
	return &keyedLocks{entries: map[string]*keyedLock{}}
}

// acquire waits for the key's lock; it answers the release function, or the context's error when the caller left.
func (locks *keyedLocks) acquire(ctx context.Context, key string) (func(), error) {
	locks.mutex.Lock()
	entry := locks.entries[key]
	if entry == nil {
		entry = &keyedLock{slot: make(chan struct{}, 1)}
		locks.entries[key] = entry
	}
	entry.users++
	locks.mutex.Unlock()
	select {
	case entry.slot <- struct{}{}:
		var once sync.Once
		return func() {
			once.Do(func() {
				<-entry.slot
				locks.leave(key, entry)
			})
		}, nil
	case <-ctx.Done():
		locks.leave(key, entry)
		return nil, ctx.Err()
	}
}

func (locks *keyedLocks) leave(key string, entry *keyedLock) {
	locks.mutex.Lock()
	defer locks.mutex.Unlock()
	entry.users--
	if entry.users == 0 {
		delete(locks.entries, key)
	}
}

// size answers the number of keys held or waited for.
func (locks *keyedLocks) size() int {
	locks.mutex.Lock()
	defer locks.mutex.Unlock()
	return len(locks.entries)
}
