package inmemory

import (
	"testing"

	"github.com/stretchr/testify/require"

	cache "github.com/champ-isaac/layer1-cache-connector"
)

// The cache holds three entries. The queue below lists the least recently used
// key first.
//
//	set a b c            a b c
//	get a                b c a
//	set d                c a d     b is the least recent and goes
//	set c again          a d c     an overwrite counts as a use
//	set e                d c e     a goes
//	delete c, set f      d e f     there is room, nothing is evicted
//	set g                e f g     d goes
func TestLRUEvictsTheLeastRecentlyUsedKey(t *testing.T) {
	c, _ := newLimited(t, 3*unit, cache.LRU)
	put(t, c, "a", "a")
	put(t, c, "b", "a", "b")
	put(t, c, "c", "a", "b", "c")
	hits(c, "a")
	put(t, c, "d", "a", "c", "d")
	put(t, c, "c", "a", "c", "d")
	put(t, c, "e", "c", "d", "e")
	c.Delete("c")
	put(t, c, "f", "d", "e", "f")
	put(t, c, "g", "e", "f", "g")
	require.NoError(t, evictorBooks(c))
}

// It is exact. The sampled allkeys-lru may pick any of a few old keys. This
// one always picks the oldest, so a long run of reads never loses the key
// that was read last.
func TestLRUIsExactWhereTheSampledPolicyIsNot(t *testing.T) {
	c, _ := newLimited(t, 4*unit, cache.LRU)
	for _, k := range []string{"a", "b", "c", "d"} {
		set(t, c, k, "v", 0)
	}
	hits(c, "d", "c", "b", "a") // recency, oldest first: d c b a
	put(t, c, "e", "a", "b", "c", "e")
	put(t, c, "f", "a", "b", "e", "f")
	put(t, c, "g", "a", "e", "f", "g")
	require.NoError(t, evictorBooks(c))
}
