package inmemory

import "sync"

const (
	segT1 uint8 = iota // keys used once
	segT2              // keys used at least twice
)

// arcEv is ARC (Megiddo and Modha). Two LRU lists hold the keys, T1 for keys
// seen once and T2 for keys seen at least twice. Two ghost lists, B1 and B2,
// remember the names of keys evicted from each. A target p, in bytes, says how
// much of the cache T1 should use.
//
// A write of a key that is a ghost in B1 shows that T1 was too small, so p
// grows. A write of a ghost in B2 shows that T2 was too small, so p shrinks.
// Either way the key re-enters in T2. A new key enters T1.
//
// Eviction takes the least recent key of T1 when T1 is over p, or is exactly at
// p while the key being written is a ghost in B2. Otherwise it takes the least
// recent key of T2. An evicted key becomes a ghost in the matching list. The
// ghosts are trimmed so that T1 and B1 together never hold more keys than the
// cache, and all four lists never hold more than twice as many.
//
// A read moves a key from T1 to T2 or to the front of T2, so a hit takes the
// evictor's own lock.
type arcEv struct {
	mu      sync.Mutex // guards the lists against two hits at once
	lim     *limiter
	t1, t2  list
	t1Size  int64
	b1, b2  ghostQ
	p       int64
	inB2    bool   // the key being written is a ghost in B2, set by announce
	pending *entry // the key victim chose, so remove knows it is an eviction
}

func (a *arcEv) announce(key string) {
	a.inB2 = false
	if sz, ok := a.b1.size(key); ok {
		a.p = min(a.lim.max, a.p+int64(max(a.b2.len()/a.b1.len(), 1))*sz)
	} else if sz, ok := a.b2.size(key); ok {
		a.p = max(0, a.p-int64(max(a.b1.len()/a.b2.len(), 1))*sz)
		a.inB2 = true
	}
}

func (a *arcEv) add(e *entry) {
	a.inB2 = false
	_, g1 := a.b1.take(e.key)
	_, g2 := a.b2.take(e.key)
	if g1 || g2 {
		e.seg = segT2
		a.t2.pushFront(e)
	} else {
		e.seg = segT1
		a.t1.pushFront(e)
		a.t1Size += e.size
	}
	n := a.t1.n + a.t2.n
	a.b1.trim(n - a.t1.n)
	for n+a.b1.len()+a.b2.len() > 2*n {
		if a.b2.len() > 0 {
			a.b2.dropOldest()
		} else {
			a.b1.dropOldest()
		}
	}
}

func (a *arcEv) hit(e *entry) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if e.seg == segT1 {
		a.t1.remove(e)
		a.t1Size -= e.size
		e.seg = segT2
		a.t2.pushFront(e)
		return
	}
	a.t2.moveToFront(e)
}

func (a *arcEv) resized(e *entry, delta int64) {
	if e.seg == segT1 {
		a.t1Size += delta
	}
}

func (a *arcEv) remove(e *entry) {
	if e.seg == segT1 {
		a.t1.remove(e)
		a.t1Size -= e.size
	} else {
		a.t2.remove(e)
	}
	if e == a.pending {
		a.pending = nil
		if e.seg == segT1 {
			a.b1.push(e.key, e.size)
		} else {
			a.b2.push(e.key, e.size)
		}
	}
}

func (a *arcEv) victim(keep *entry) *entry {
	var v *entry
	if a.t1.n >= 1 && (a.inB2 && a.t1Size == a.p || a.t1Size > a.p) {
		if v = a.t1.oldestExcept(keep); v == nil {
			v = a.t2.oldestExcept(keep)
		}
	} else {
		if v = a.t2.oldestExcept(keep); v == nil {
			v = a.t1.oldestExcept(keep)
		}
	}
	a.pending = v
	return v
}
