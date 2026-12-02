package inmemory

// s3Ev is S3-FIFO (Yang et al., SOSP 2023). It is three FIFO queues and no
// lock on a read. A new key enters the small queue, a tenth of max_memory. A
// key evicted from small leaves its name in a ghost queue. A key written again
// while it is a ghost enters the main queue directly.
//
// Every key has a count from 0 to 3 that a read raises with one atomic
// operation. Eviction works on the small queue while it is over its share, and
// otherwise on main.
//
//	small, oldest key: a count over 1 moves the key to main and it keeps its
//	  count. Otherwise the key is evicted and becomes a ghost.
//	main, oldest key: a count over 0 puts the key back at the front of main with
//	  one less. Otherwise the key is evicted, and no ghost is kept.
//
// The small queue holds at least one key even when a tenth of max_memory is
// less than that. The ghost queue holds up to as many names as the cache has keys.
type s3Ev struct {
	lim         *limiter
	small, main list
	smallSize   int64
	ghost       ghostQ
	pending     *entry // the key victim chose, so remove knows it is an eviction
}

const (
	segSmall uint8 = iota
	segMain
)

const s3MaxFreq = 3

func (s *s3Ev) add(e *entry) {
	e.freq.Store(0)
	if _, ghost := s.ghost.take(e.key); ghost {
		e.seg = segMain
		s.main.pushFront(e)
	} else {
		e.seg = segSmall
		s.small.pushFront(e)
		s.smallSize += e.size
	}
	s.ghost.trim(max(1, s.small.n+s.main.n))
}

func (s *s3Ev) hit(e *entry) {
	for {
		f := e.freq.Load()
		if f >= s3MaxFreq || e.freq.CompareAndSwap(f, f+1) {
			return
		}
	}
}

func (s *s3Ev) resized(e *entry, delta int64) {
	if e.seg == segSmall {
		s.smallSize += delta
	}
}

func (s *s3Ev) remove(e *entry) {
	if e.seg == segSmall {
		s.small.remove(e)
		s.smallSize -= e.size
	} else {
		s.main.remove(e)
	}
	if e == s.pending {
		s.pending = nil
		if e.seg == segSmall {
			s.ghost.push(e.key, e.size)
		}
	}
}

func (s *s3Ev) victim(keep *entry) *entry {
	n := s.small.n + s.main.n
	if n == 0 || n == 1 && keep != nil {
		return nil
	}
	// Each step moves a key or finds the victim. A key moves at most three
	// times in main and once from small, so this bound is never reached.
	for range 8*n + 8 {
		small := s.small.n > 1 && s.smallSize > s.lim.max/10 || s.main.n == 0
		v, moved := s.step(small, keep)
		if v == nil && !moved {
			v, moved = s.step(!small, keep)
		}
		if v != nil {
			s.pending = v
			return v
		}
		if !moved {
			return nil
		}
	}
	return nil
}

// step looks at the oldest key of small or main. It returns the victim, or
// moved when it only moved a key, or neither when that queue holds nothing but keep.
func (s *s3Ev) step(small bool, keep *entry) (victim *entry, moved bool) {
	if small {
		t := s.small.oldestExcept(keep)
		switch {
		case t == nil:
			return nil, false
		case t.freq.Load() > 1:
			s.small.remove(t)
			s.smallSize -= t.size
			t.seg = segMain
			s.main.pushFront(t)
			return nil, true
		}
		return t, false
	}
	t := s.main.oldestExcept(keep)
	switch {
	case t == nil:
		return nil, false
	case t.freq.Load() > 0:
		s.main.remove(t)
		t.freq.Store(t.freq.Load() - 1)
		s.main.pushFront(t)
		return nil, true
	}
	return t, false
}
