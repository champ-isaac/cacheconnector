package inmemory

import "sync"

const (
	segIn uint8 = iota // A1in, the FIFO a new key enters
	segAm              // Am, the LRU of keys that came back
)

// twoQEv is 2Q (Johnson and Shasha). A new key enters A1in, a FIFO, and a read
// there changes nothing, so a burst of reads right after a write does not make
// a key popular. A key evicted from A1in leaves its name in A1out, a short list
// of ghosts. A key that is written again while it is a ghost has come back after
// a gap, so it enters Am, an LRU, and is kept longer.
//
// A1in holds a quarter of max_memory, and at least one key. While it is over
// that, eviction takes its oldest key and records a ghost. Otherwise eviction
// takes the least recent key of Am, and records none. A1out holds up to half
// as many names as there are keys in the cache.
//
// A read of a key in Am moves it, so a hit takes the evictor's own lock.
type twoQEv struct {
	mu      sync.Mutex // guards Am against two hits at once
	lim     *limiter
	in, am  list
	inSize  int64
	out     ghostQ
	pending *entry // the key victim chose, so remove knows it is an eviction
}

func (q *twoQEv) add(e *entry) {
	if _, ghost := q.out.take(e.key); ghost {
		e.seg = segAm
		q.am.pushFront(e)
	} else {
		e.seg = segIn
		q.in.pushFront(e)
		q.inSize += e.size
	}
	q.out.trim(max(1, (q.in.n+q.am.n)/2))
}

func (q *twoQEv) hit(e *entry) {
	if e.seg != segAm {
		return
	}
	q.mu.Lock()
	q.am.moveToFront(e)
	q.mu.Unlock()
}

func (q *twoQEv) resized(e *entry, delta int64) {
	if e.seg == segIn {
		q.inSize += delta
	}
}

func (q *twoQEv) remove(e *entry) {
	if e.seg == segIn {
		q.in.remove(e)
		q.inSize -= e.size
	} else {
		q.am.remove(e)
	}
	if e == q.pending {
		q.pending = nil
		if e.seg == segIn {
			q.out.push(e.key, e.size)
		}
	}
}

func (q *twoQEv) victim(keep *entry) *entry {
	fromIn := q.in.n > 1 && q.inSize > q.lim.max/4 || q.am.n == 0
	var v *entry
	if fromIn {
		if v = q.in.oldestExcept(keep); v == nil {
			v = q.am.oldestExcept(keep)
		}
	} else {
		if v = q.am.oldestExcept(keep); v == nil {
			v = q.in.oldestExcept(keep)
		}
	}
	q.pending = v
	return v
}
