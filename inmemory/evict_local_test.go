package inmemory

import (
	"fmt"
	"math/rand/v2"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	cache "github.com/champ-isaac/layer1-cache-connector"
)

var localPolicies = []cache.EvictionPolicy{cache.FIFO, cache.LRU, cache.Clock, cache.Sieve}

// resident lists the keys in the cache, sorted. It does not call Get, because a
// Get is a hit and would change what the policy does next.
func resident(c *Client) []string {
	c.mu.RLock()
	defer c.mu.RUnlock()
	keys := make([]string, 0, len(c.data))
	for k := range c.data {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	return keys
}

// put stores key with the value "v", then checks which keys are left. In a trace
// the key that is no longer there is the one the policy evicted.
func put(t *testing.T, c *Client, key string, want ...string) {
	t.Helper()
	set(t, c, key, "v", 0)
	assert.Equal(t, want, resident(c), "after set %s", key)
}

func hits(c *Client, keys ...string) {
	for _, k := range keys {
		c.Get(k)
	}
}

func walkList(q *list) ([]*entry, error) {
	var out []*entry
	var prev *entry
	for e := q.front; e != nil; e = e.next {
		if e.prev != prev {
			return nil, fmt.Errorf("%q.prev is not the key in front of it", e.key)
		}
		out = append(out, e)
		prev = e
		if len(out) > q.n {
			return nil, fmt.Errorf("the list holds more than its count of %d, it has a cycle", q.n)
		}
	}
	switch {
	case q.back != prev:
		return nil, fmt.Errorf("back is not the last key of the list")
	case len(out) != q.n:
		return nil, fmt.Errorf("the list holds %d keys, its count is %d", len(out), q.n)
	}
	return out, nil
}

func walkRing(r *clockEv) ([]*entry, error) {
	if r.n == 0 {
		if r.hand != nil {
			return nil, fmt.Errorf("an empty ring has a hand")
		}
		return nil, nil
	}
	var out []*entry
	e := r.hand
	for range r.n {
		if e == nil || e.next == nil || e.next.prev != e {
			return nil, fmt.Errorf("the ring is broken after %d keys", len(out))
		}
		out = append(out, e)
		e = e.next
	}
	if e != r.hand {
		return nil, fmt.Errorf("the ring does not close after %d keys", r.n)
	}
	return out, nil
}

// evictorBooks checks that the policy's own structure holds exactly the keys
// in the map, each once, and that its pointers are sound.
func evictorBooks(c *Client) error {
	c.mu.RLock()
	defer c.mu.RUnlock()
	var got []*entry
	var err error
	switch ev := c.lim.ev.(type) {
	case *fifoEv:
		got, err = walkList(&ev.q)
	case *lruEv:
		got, err = walkList(&ev.q)
	case *clockEv:
		got, err = walkRing(ev)
	case *sieveEv:
		got, err = walkList(&ev.q)
		if err == nil && ev.hand != nil && !slices.Contains(got, ev.hand) {
			err = fmt.Errorf("the sieve hand points at a key that is not in the queue")
		}
	default:
		return fmt.Errorf("the limiter has no local evictor: %T", ev)
	}
	if err != nil {
		return err
	}
	seen := map[*entry]bool{}
	for _, e := range got {
		if seen[e] {
			return fmt.Errorf("%q is listed twice", e.key)
		}
		seen[e] = true
		if c.data[e.key] != e {
			return fmt.Errorf("%q is listed but is not in the map", e.key)
		}
	}
	if len(got) != len(c.data) {
		return fmt.Errorf("the policy lists %d keys, the map holds %d", len(got), len(c.data))
	}
	return nil
}

func TestLocalPoliciesAreLocalAndExact(t *testing.T) {
	for _, p := range localPolicies {
		c, _ := newLimited(t, 3*unit, p)
		assert.True(t, p.Local(), p)
		assert.NotNil(t, c.lim.ev, "%s runs through an evictor", p)
	}
	for _, p := range evicting {
		c, _ := newLimited(t, 3*unit, p)
		assert.Nil(t, c.lim.ev, "%s keeps the sampled path", p)
	}
}

// Every local policy keeps the same books under any mix of writes, reads,
// deletes, sweeps and clock steps: the policy lists the keys in the map and
// nothing else, the byte count is exact, and a write is refused only when it is
// bigger than the whole limit, since every key may be evicted.
func TestLocalPoliciesKeepTheirBooksUnderRandomOperations(t *testing.T) {
	ttls := []time.Duration{0, -time.Second, time.Second, 5 * time.Second, time.Hour}
	const max = 8 * unit
	for i, p := range localPolicies {
		t.Run(string(p), func(t *testing.T) {
			r := rand.New(rand.NewPCG(uint64(i), 11))
			c, clk := newLimited(t, max, p)
			for step := range 4000 {
				key := fmt.Sprintf("k%d", r.IntN(12))
				switch op := r.IntN(10); {
				case op < 5:
					value := strings.Repeat("v", r.IntN(3*unit))
					before, had := c.Get(key)
					err := c.TrySet(key, value, ttls[r.IntN(len(ttls))])
					if int64(len(key)+len(value))+entryOverhead > max {
						require.ErrorIs(t, err, cache.ErrOutOfMemory, "step %d: an entry over the limit", step)
						after, ok := c.Get(key)
						require.Equal(t, had, ok, "step %d: a refused write changed %s", step, key)
						require.Equal(t, before, after, "step %d: a refused write changed %s", step, key)
						break
					}
					require.NoError(t, err, "step %d: every key may be evicted, so an entry that fits alone is taken", step)
					got, ok := c.Get(key)
					require.True(t, ok, "step %d: %s missing after a TrySet", step, key)
					require.Equal(t, value, got)
				case op < 7:
					c.Get(key)
				case op < 8:
					c.Delete(key)
					_, ok := c.Get(key)
					require.False(t, ok)
				case op < 9:
					c.sweep()
				default:
					clk.t = clk.t.Add(time.Duration(r.IntN(3)) * time.Second)
				}
				require.NoError(t, invariants(c), "step %d", step)
				require.NoError(t, evictorBooks(c), "step %d", step)
			}
		})
	}
}

// A write that replaces a key needs room for the new value, and it may evict
// any other key. It must not evict the key it is replacing, even when that key
// is the one the policy would pick first. In all four policies a is the first
// pick here, so b is the one that goes.
func TestLocalPoliciesNeverEvictTheKeyBeingOverwritten(t *testing.T) {
	for _, p := range localPolicies {
		t.Run(string(p), func(t *testing.T) {
			c, _ := newLimited(t, 3*unit, p)
			put(t, c, "a", "a")
			put(t, c, "b", "a", "b")
			put(t, c, "c", "a", "b", "c")
			big := strings.Repeat("w", 66) // 1+66+64 = 131 bytes, so one other key has to go
			set(t, c, "a", big, 0)
			assert.Equal(t, []string{"a", "c"}, resident(c), "b went, a stayed")
			v, ok := c.Get("a")
			assert.True(t, ok)
			assert.Equal(t, big, v)
			require.NoError(t, evictorBooks(c))
		})
	}
}

// An expired key is dead weight. A write that needs room takes it before it
// evicts a live key, whatever the policy would have picked.
func TestLocalPoliciesReclaimExpiredKeysBeforeEvictingLiveOnes(t *testing.T) {
	for _, p := range localPolicies {
		t.Run(string(p), func(t *testing.T) {
			c, clk := newLimited(t, 3*unit, p)
			set(t, c, "a", "v", 0)
			set(t, c, "b", "v", time.Second)
			set(t, c, "c", "v", 0)
			clk.t = clk.t.Add(2 * time.Second)
			put(t, c, "d", "a", "c", "d")
			require.NoError(t, evictorBooks(c))
		})
	}
}

// Every local policy accepts a Delete of a key at any position and goes on.
func TestLocalPoliciesSurviveDeletingAnyKey(t *testing.T) {
	keys := []string{"a", "b", "c"}
	for _, p := range localPolicies {
		for _, gone := range keys {
			t.Run(string(p)+"/delete-"+gone, func(t *testing.T) {
				c, _ := newLimited(t, 3*unit, p)
				for _, k := range keys {
					set(t, c, k, "v", 0)
				}
				hits(c, "a", "c")
				c.Delete(gone)
				require.NoError(t, evictorBooks(c))
				set(t, c, "x", "v", 0)
				set(t, c, "y", "v", 0)
				assert.Len(t, resident(c), 3)
				require.NoError(t, evictorBooks(c))
				require.NoError(t, invariants(c))
			})
		}
	}
}

// The race detector turns a data race on the policy's lists or marks into a
// failure, so this test is meant for go test -race. Readers, writers, deleters
// and the sweep run together, and the books must still balance at the end.
func TestLocalPoliciesConcurrentAccess(t *testing.T) {
	for _, p := range localPolicies {
		t.Run(string(p), func(t *testing.T) {
			c, _ := newLimited(t, 6*unit, p)
			var wg sync.WaitGroup
			for w := range 4 {
				wg.Add(1)
				go func() {
					defer wg.Done()
					r := rand.New(rand.NewPCG(uint64(w), 3))
					for range 2000 {
						k := fmt.Sprintf("k%d", r.IntN(10))
						if r.IntN(4) == 0 {
							c.Delete(k)
							continue
						}
						ttl := time.Duration(r.IntN(2)) * time.Hour
						_ = c.TrySet(k, strings.Repeat("v", r.IntN(unit)), ttl)
					}
				}()
			}
			for rd := range 4 {
				wg.Add(1)
				go func() {
					defer wg.Done()
					r := rand.New(rand.NewPCG(uint64(rd), 5))
					for range 4000 {
						c.Get(fmt.Sprintf("k%d", r.IntN(10)))
					}
				}()
			}
			wg.Add(1)
			go func() {
				defer wg.Done()
				for range 200 {
					c.sweep()
				}
			}()
			wg.Wait()
			require.NoError(t, invariants(c))
			require.NoError(t, evictorBooks(c))
		})
	}
}
