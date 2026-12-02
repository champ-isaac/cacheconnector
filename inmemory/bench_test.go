package inmemory

import (
	"testing"

	cache "github.com/champ-isaac/layer1-cache-connector"
	"github.com/champ-isaac/layer1-cache-connector/cachetest"
)

func BenchmarkCache(b *testing.B) {
	cachetest.Bench(b, func(b *testing.B) cache.Cache {
		c := NewCache(New())
		b.Cleanup(func() { _ = c.Close() })
		return c
	})
}
