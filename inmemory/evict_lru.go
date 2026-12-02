package inmemory

import "sync"

// lruEv evicts the key that was read or written longest ago. It is exact,
// unlike the sampled allkeys-lru. A read moves its key to the front of the list,
// and reads share Client.mu, so the move takes the evictor's own lock. Two
// readers of a limited cache with this policy therefore wait for each other for
// the length of one pointer swap.
type lruEv struct {
	mu sync.Mutex // guards q against two hits at once. add, remove and victim hold Client.mu for writing.
	q  list
}

func (l *lruEv) add(e *entry) { l.q.pushFront(e) }

func (l *lruEv) hit(e *entry) {
	l.mu.Lock()
	l.q.moveToFront(e)
	l.mu.Unlock()
}

func (l *lruEv) remove(e *entry)           { l.q.remove(e) }
func (l *lruEv) victim(keep *entry) *entry { return l.q.oldestExcept(keep) }
