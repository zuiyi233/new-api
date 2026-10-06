package model

import "sync"

// userMutexPool keeps one mutex per user while that user is being processed.
// Entries are removed automatically when no goroutine is using or waiting on them.
type userMutexPool struct {
	mu    sync.Mutex
	locks map[int]*userMutexRef
}

type userMutexRef struct {
	mu   sync.Mutex
	refs int
}

func newUserMutexPool() *userMutexPool {
	return &userMutexPool{
		locks: make(map[int]*userMutexRef),
	}
}

func (p *userMutexPool) lock(userID int) *userMutexRef {
	p.mu.Lock()
	ref, ok := p.locks[userID]
	if !ok {
		ref = &userMutexRef{}
		p.locks[userID] = ref
	}
	ref.refs++
	p.mu.Unlock()

	ref.mu.Lock()
	return ref
}

func (p *userMutexPool) unlock(userID int, ref *userMutexRef) {
	ref.mu.Unlock()

	p.mu.Lock()
	defer p.mu.Unlock()
	ref.refs--
	if ref.refs <= 0 {
		if current, ok := p.locks[userID]; ok && current == ref {
			delete(p.locks, userID)
		}
		ref.refs = 0
	}
}
