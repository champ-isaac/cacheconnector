package inmemory

// sieveEv is SIEVE (Zhang et al., NSDI 2024). New keys go to the front of a
// queue. A hand starts at the back and walks toward the front. A key that was
// read since the hand last passed has its mark cleared and stays where it is.
// The first key without a mark is evicted, and the hand rests on the key in
// front of it. When the hand runs off the front it starts again at the back.
//
// A kept key is never moved, so one pass does not push the new keys behind the
// old ones, and a key that is read once and never again is gone after one lap.
// A read only sets an atomic mark, so it needs no lock.
type sieveEv struct {
	q    list
	hand *entry // nil means the back of the queue
}

func (s *sieveEv) add(e *entry) { s.q.pushFront(e) }

func (s *sieveEv) hit(e *entry) { e.visited.Store(true) }

func (s *sieveEv) remove(e *entry) {
	if s.hand == e {
		s.hand = e.prev
	}
	s.q.remove(e)
}

func (s *sieveEv) victim(keep *entry) *entry {
	if s.q.n == 0 || s.q.n == 1 && keep != nil {
		return nil
	}
	e := s.hand
	// One lap clears every mark, so the second lap ends at a key without one.
	for range 2*s.q.n + 1 {
		if e == nil {
			e = s.q.back
		}
		if e != keep {
			if !e.visited.Load() {
				s.hand = e
				return e
			}
			e.visited.Store(false)
		}
		e = e.prev
	}
	return nil
}
