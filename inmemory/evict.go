package inmemory

import (
	"fmt"
	"math"
	"math/rand/v2"
	"time"

	cache "github.com/champ-isaac/layer1-cache-connector"
)

const (
	entryOverhead = 64
	samples       = 5
)

var never = time.Date(9999, 1, 1, 0, 0, 0, 0, time.UTC)

type limiter struct {
	max      int64
	used     int64
	spec     cache.PolicySpec
	all      []*entry
	volatile []*entry
	intn     func(int) int

	nextExpiry time.Time
}

// WithMaxMemory caps the accounted size of all entries at n bytes. An entry
// counts len(key) + len(value) + 64 bytes. That is an estimate of the size the
// cache accounts for, not of the process RSS. A zero or negative n is ignored
// and memory stays unlimited, the default of New. The factory behind
// cache.Open applies cache.DefaultMaxMemory instead. With a limit and no
// WithEvictionPolicy the policy is noeviction, as in Redis.
func WithMaxMemory(n int64) Option {
	return func(c *Client) {
		if n > 0 {
			c.limiter().max = n
		}
	}
}

// WithEvictionPolicy sets how keys are evicted when a write does not fit under
// WithMaxMemory, and has no effect without it. An invalid policy is ignored.
// Victims are sampled as in Redis: up to five candidates, all of them when the
// pool has five or fewer, and the best one by the policy's rank. An expired
// candidate always goes first. LFU counts every Get and write of a key and
// never ages the count. A volatile policy evicts only keys that have a ttl,
// never falls back to the others, and rejects the write when no key has one.
func WithEvictionPolicy(p cache.EvictionPolicy) Option {
	return func(c *Client) {
		if p.Valid() {
			c.limiter().spec = p.Spec()
		}
	}
}

func (c *Client) limiter() *limiter {
	if c.lim == nil {
		c.lim = &limiter{spec: cache.NoEviction.Spec(), intn: rand.IntN} // #nosec G404 -- eviction sampling, not security
	}
	return c.lim
}

func (c *Client) setLimited(key, value string, expires time.Time) error {
	l := c.lim
	size := int64(len(key)+len(value)) + entryOverhead
	if size > l.max {
		return fmt.Errorf("inmemory: an entry of %d bytes is larger than max_memory of %d bytes: %w", size, l.max, cache.ErrOutOfMemory)
	}
	e := c.data[key]
	var old int64
	if e != nil {
		old = e.size
	}
	for l.used-old+size > l.max {
		now := c.now()
		v := l.victim(now, e)
		if v == nil && e != nil && e.expired(now) {
			delete(c.data, key)
			l.unlink(e)
			e, old = nil, 0
			continue
		}
		if v == nil && c.reclaimExpired(now, e) {
			continue
		}
		if v == nil {
			why := "no other key has a ttl, which a volatile policy needs to evict"
			if !l.spec.Evictable(true) {
				why = "the policy is noeviction"
			}
			return fmt.Errorf("inmemory: max_memory of %d bytes is full and %s: %w", l.max, why, cache.ErrOutOfMemory)
		}
		delete(c.data, v.key)
		l.unlink(v)
	}
	if e == nil {
		e = &entry{key: key, pos: len(l.all)}
		l.all = append(l.all, e)
		c.data[key] = e
	}
	had, has := !e.expires.IsZero(), !expires.IsZero()
	switch {
	case has && !had:
		e.vpos = len(l.volatile)
		l.volatile = append(l.volatile, e)
	case had && !has:
		l.volatile = swapDelete(l.volatile, e.vpos, vposOf)
	}
	l.used += size - old
	e.value, e.expires, e.size = value, expires, size
	if has && expires.Before(l.nextExpiry) {
		l.nextExpiry = expires
	}
	c.touch(e)
	return nil
}

func (c *Client) reclaimExpired(now time.Time, keep *entry) bool {
	l := c.lim
	if now.Before(l.nextExpiry) {
		return false
	}
	freed := false
	next := never
	for i := len(l.volatile) - 1; i >= 0; i-- {
		e := l.volatile[i]
		if e != keep && e.expired(now) {
			delete(c.data, e.key)
			l.unlink(e)
			freed = true
		} else if e.expires.Before(next) {
			next = e.expires
		}
	}
	l.nextExpiry = next
	return freed
}

func (l *limiter) victim(now time.Time, keep *entry) *entry {
	pool := l.all
	if !l.spec.Evictable(false) {
		pool = l.volatile
	}
	n := len(pool)
	if n == 0 || !l.spec.Evictable(true) {
		return nil
	}
	off := l.intn(n)
	var best *entry
	for i := range min(n, samples) {
		j := (off + i) % n
		if n > samples {
			j = l.intn(n)
			if pool[j] == keep {
				j = (j + 1) % n
			}
		}
		e := pool[j]
		switch {
		case e == keep:
		case e.expired(now):
			return e
		case best == nil || l.better(e, best):
			best = e
		}
	}
	return best
}

func (l *limiter) better(a, b *entry) bool {
	switch l.spec.Rank {
	case cache.RankLRU:
		return a.last.Load() < b.last.Load()
	case cache.RankLFU:
		fa, fb := a.freq.Load(), b.freq.Load()
		return fa < fb || fa == fb && a.last.Load() < b.last.Load()
	case cache.RankTTL:
		return a.expires.Before(b.expires)
	}
	return false
}

func (c *Client) touch(e *entry) {
	switch c.lim.spec.Rank {
	case cache.RankLFU:
		if f := e.freq.Load(); f < math.MaxUint32 {
			e.freq.CompareAndSwap(f, f+1)
		}
		fallthrough
	case cache.RankLRU:
		e.last.Store(c.tick.Add(1))
	}
}

func (l *limiter) unlink(e *entry) {
	if e == nil {
		return
	}
	l.used -= e.size
	l.all = swapDelete(l.all, e.pos, posOf)
	if !e.expires.IsZero() {
		l.volatile = swapDelete(l.volatile, e.vpos, vposOf)
	}
}

func swapDelete(s []*entry, i int, at func(*entry) *int) []*entry {
	last := len(s) - 1
	s[i] = s[last]
	*at(s[i]) = i
	s[last] = nil
	return s[:last]
}

func posOf(e *entry) *int  { return &e.pos }
func vposOf(e *entry) *int { return &e.vpos }
