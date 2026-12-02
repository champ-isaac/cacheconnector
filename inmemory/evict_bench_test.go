package inmemory

import (
	"errors"
	"fmt"
	"math/rand/v2"
	"strings"
	"testing"
	"time"

	cache "github.com/champ-isaac/layer1-cache-connector"
)

const (
	benchCapacity = 1024
	benchKeySpace = 4 * benchCapacity
	benchValue    = 64
)

func BenchmarkEvict(b *testing.B) {
	for _, p := range cache.EvictionPolicies() {
		b.Run(string(p), func(b *testing.B) {
			b.Run("Set", func(b *testing.B) { benchEvictSet(b, p, time.Hour) })
			b.Run("Mixed", func(b *testing.B) { benchEvictMixed(b, p, time.Hour) })
			if p.Spec().Scope == cache.VolatileKeys {
				b.Run("SetNoTTL", func(b *testing.B) { benchEvictSet(b, p, 0) })
				b.Run("MixedNoTTL", func(b *testing.B) { benchEvictMixed(b, p, 0) })
			}
		})
	}
}

func benchEvictClient(b *testing.B, p cache.EvictionPolicy) (*Client, []string, []string) {
	b.Helper()
	keys := make([]string, benchKeySpace)
	vals := make([]string, benchKeySpace)
	for i := range keys {
		keys[i] = fmt.Sprintf("k%06d", i)
		vals[i] = keys[i] + strings.Repeat("v", benchValue-len(keys[i]))
	}
	size := int64(len(keys[0]) + benchValue + entryOverhead)
	c := New(WithCleanupInterval(time.Hour), WithMaxMemory(benchCapacity*size), WithEvictionPolicy(p))
	b.Cleanup(func() { _ = c.Close() })
	return c, keys, vals
}

func benchTrySet(b *testing.B, c *Client, key, value string, ttl time.Duration) bool {
	err := c.TrySet(key, value, ttl)
	if err != nil && !errors.Is(err, cache.ErrOutOfMemory) {
		b.Fatalf("TrySet(%q): %v, want nil or ErrOutOfMemory", key, err)
	}
	return err == nil
}

func benchVerify(b *testing.B, c *Client, keys, vals []string) {
	b.Helper()
	if err := invariants(c); err != nil {
		b.Fatal(err)
	}
	for i, k := range keys {
		if v, ok := c.Get(k); ok && v != vals[i] {
			b.Fatalf("Get(%q) = %q, want %q", k, v, vals[i])
		}
	}
}

func percent(n, of int) float64 {
	if of == 0 {
		return 0
	}
	return 100 * float64(n) / float64(of)
}

func benchEvictSet(b *testing.B, p cache.EvictionPolicy, ttl time.Duration) {
	c, keys, vals := benchEvictClient(b, p)
	errs := 0
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		k := i % len(keys)
		if !benchTrySet(b, c, keys[k], vals[k], ttl) {
			errs++
		}
	}
	b.StopTimer()
	b.ReportMetric(percent(errs, b.N), "err%")
	benchVerify(b, c, keys, vals)
}

func benchEvictMixed(b *testing.B, p cache.EvictionPolicy, ttl time.Duration) {
	c, keys, vals := benchEvictClient(b, p)
	r := rand.New(rand.NewPCG(1, 2))
	z := rand.NewZipf(r, 1.1, 1, benchKeySpace-1)
	hot := r.Perm(benchKeySpace)
	seq := make([]int, 1<<16)
	for i := range seq {
		seq[i] = hot[z.Uint64()]
	}
	for k := range keys {
		benchTrySet(b, c, keys[k], vals[k], ttl)
	}
	gets, hits, sets, errs := 0, 0, 0, 0
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		k := seq[i%len(seq)]
		if i%10 == 0 {
			sets++
			if !benchTrySet(b, c, keys[k], vals[k], ttl) {
				errs++
			}
			continue
		}
		gets++
		if v, ok := c.Get(keys[k]); ok {
			if v != vals[k] {
				b.Fatalf("Get(%q) = %q, want %q", keys[k], v, vals[k])
			}
			hits++
		}
	}
	b.StopTimer()
	b.ReportMetric(percent(hits, gets), "hit%")
	b.ReportMetric(percent(errs, sets), "err%")
	benchVerify(b, c, keys, vals)
}
