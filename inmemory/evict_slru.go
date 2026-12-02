package inmemory

import "sync"

const (
	segProbation uint8 = iota
	segProtected
)

// slruEv is segmented LRU (Karedla et al.). A new key enters the probationary
// segment. A key that is read there moves to the protected segment, so only a
// key that was used twice is protected. Protected keys are kept to four fifths
// of max_memory. When that is passed, the least recent protected key falls back
// to the front of probation. Eviction takes the least recent probationary key
// and touches a protected key only when probation is empty.
//
// A read moves a key between lists, so a hit takes the evictor's own lock.
type slruEv struct {
	mu       sync.Mutex // guards the lists against two hits at once
	lim      *limiter
	prob     list
	prot     list
	protSize int64
}

func (s *slruEv) protCap() int64 { return s.lim.max / 5 * 4 }

func (s *slruEv) add(e *entry) {
	e.seg = segProbation
	s.prob.pushFront(e)
}

func (s *slruEv) hit(e *entry) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if e.seg == segProtected {
		s.prot.moveToFront(e)
		return
	}
	s.prob.remove(e)
	e.seg = segProtected
	s.prot.pushFront(e)
	s.protSize += e.size
	s.demote()
}

func (s *slruEv) demote() {
	for s.protSize > s.protCap() {
		v := s.prot.back
		if v == nil {
			return
		}
		s.prot.remove(v)
		s.protSize -= v.size
		v.seg = segProbation
		s.prob.pushFront(v)
	}
}

func (s *slruEv) resized(e *entry, delta int64) {
	if e.seg == segProtected {
		s.protSize += delta
		s.demote()
	}
}

func (s *slruEv) remove(e *entry) {
	if e.seg == segProtected {
		s.prot.remove(e)
		s.protSize -= e.size
		return
	}
	s.prob.remove(e)
}

func (s *slruEv) victim(keep *entry) *entry {
	if v := s.prob.oldestExcept(keep); v != nil {
		return v
	}
	return s.prot.oldestExcept(keep)
}
