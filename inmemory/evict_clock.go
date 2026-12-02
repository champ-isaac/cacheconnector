package inmemory

// clockEv is the second-chance algorithm. The keys sit on a ring in the order
// they were stored, and a hand points at the next one to judge. A key that was
// read since the hand last passed gets its mark cleared and is skipped. The
// first key without a mark is the victim. A read only sets an atomic mark, so
// it needs no lock.
//
// A new key goes in just behind the hand, so it is the last one the hand
// reaches.
type clockEv struct {
	hand *entry
	n    int
}

func (c *clockEv) add(e *entry) {
	c.n++
	if c.hand == nil {
		e.prev, e.next, c.hand = e, e, e
		return
	}
	e.prev, e.next = c.hand.prev, c.hand
	c.hand.prev.next = e
	c.hand.prev = e
}

func (c *clockEv) hit(e *entry) { e.visited.Store(true) }

func (c *clockEv) remove(e *entry) {
	c.n--
	if c.n == 0 {
		c.hand = nil
	} else {
		e.prev.next, e.next.prev = e.next, e.prev
		if c.hand == e {
			c.hand = e.next
		}
	}
	e.prev, e.next = nil, nil
}

func (c *clockEv) victim(keep *entry) *entry {
	if c.n == 0 || c.n == 1 && keep != nil {
		return nil
	}
	// One lap clears every mark, so the second lap ends at a key without one.
	for range 2*c.n + 1 {
		e := c.hand
		if e != keep {
			if !e.visited.Load() {
				return e
			}
			e.visited.Store(false)
		}
		c.hand = e.next
	}
	return nil
}
