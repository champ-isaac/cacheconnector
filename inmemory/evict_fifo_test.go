package inmemory

import (
	"testing"

	"github.com/stretchr/testify/require"

	cache "github.com/champ-isaac/layer1-cache-connector"
)

// The cache holds three entries. The queue below lists the oldest key first.
//
//	set a b c            a b c
//	get a, set a again   a b c     a keeps its place, a read and an overwrite change nothing
//	set d                b c d     a is the oldest and goes
//	set e                c d e     b goes
//	delete d, set f      c e f     there is room, nothing is evicted
//	set g                e f g     c goes
func TestFIFOEvictsInTheOrderKeysWereStored(t *testing.T) {
	c, _ := newLimited(t, 3*unit, cache.FIFO)
	put(t, c, "a", "a")
	put(t, c, "b", "a", "b")
	put(t, c, "c", "a", "b", "c")
	hits(c, "a")
	put(t, c, "a", "a", "b", "c")
	put(t, c, "d", "b", "c", "d")
	put(t, c, "e", "c", "d", "e")
	c.Delete("d")
	put(t, c, "f", "c", "e", "f")
	put(t, c, "g", "e", "f", "g")
	require.NoError(t, evictorBooks(c))
}
