package cache

import (
	"context"
	"net/url"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestParseSize(t *testing.T) {
	for in, want := range map[string]int64{
		"0":       0,
		"1":       1,
		"1048576": 1 << 20,
		"10b":     10,
		"1kb":     1 << 10,
		"64MB":    64 << 20,
		" 2 gb ":  2 << 30,
		"0mb":     0,
	} {
		got, err := ParseSize(in)
		require.NoError(t, err, in)
		assert.Equal(t, want, got, in)
	}
	for _, in := range []string{"", "mb", "-1", "-1mb", "1.5mb", "1tb", "abc", "1 2", "9223372036854775807kb", "99999999999999999999"} {
		_, err := ParseSize(in)
		assert.Error(t, err, in)
	}
	got, err := ParseSize("8191gb")
	require.NoError(t, err)
	assert.Equal(t, int64(8191)<<30, got)
	_, err = ParseSize("9223372036854775807b")
	require.NoError(t, err)
	_, err = ParseSize("8589934592gb")
	assert.Error(t, err, "a size past MaxInt64 bytes is rejected, not wrapped")
}

func TestParseEvictionPolicy(t *testing.T) {
	for _, p := range EvictionPolicies() {
		got, err := ParseEvictionPolicy(string(p))
		require.NoError(t, err)
		assert.Equal(t, p, got)
	}
	got, err := ParseEvictionPolicy("  ALLKEYS-LRU ")
	require.NoError(t, err)
	assert.Equal(t, AllKeysLRU, got, "case and spaces are ignored")
	for _, in := range []string{"", "lru", "allkeys", "volatile-lrux", "allkeys_lru"} {
		_, err := ParseEvictionPolicy(in)
		require.Error(t, err, in)
		assert.Contains(t, err.Error(), "volatile-ttl", "the error lists the valid names")
	}
}

func TestEvictionPoliciesAreTheEightOfRedis(t *testing.T) {
	want := []EvictionPolicy{
		"allkeys-lfu", "allkeys-lru", "allkeys-random", "noeviction",
		"volatile-lfu", "volatile-lru", "volatile-random", "volatile-ttl",
	}
	assert.Equal(t, want, EvictionPolicies())
}

func TestEvictableRule(t *testing.T) {
	type row struct{ withTTL, withoutTTL bool }
	want := map[EvictionPolicy]row{
		NoEviction:     {false, false},
		AllKeysLRU:     {true, true},
		AllKeysLFU:     {true, true},
		AllKeysRandom:  {true, true},
		VolatileLRU:    {true, false},
		VolatileLFU:    {true, false},
		VolatileRandom: {true, false},
		VolatileTTL:    {true, false},
	}
	require.Len(t, want, len(EvictionPolicies()), "every policy has a row")
	for p, w := range want {
		assert.Equal(t, w.withTTL, p.Spec().Evictable(true), "%s, key with a ttl", p)
		assert.Equal(t, w.withoutTTL, p.Spec().Evictable(false), "%s, key without a ttl", p)
	}
}

func TestPolicySpecTable(t *testing.T) {
	assert.Equal(t, PolicySpec{AllKeys, RankLRU}, AllKeysLRU.Spec())
	assert.Equal(t, PolicySpec{VolatileKeys, RankTTL}, VolatileTTL.Spec())
	assert.False(t, EvictionPolicy("nope").Valid())
	assert.False(t, EvictionPolicy("nope").Spec().Evictable(true), "an unknown policy evicts nothing")
}

func TestLimitsFromConfig(t *testing.T) {
	l, err := Config{}.Limits()
	require.NoError(t, err)
	assert.Equal(t, Limits{Policy: NoEviction}, l, "no config means no limit")
	assert.False(t, l.Enabled())

	l, err = Config{MaxMemory: "64mb"}.Limits()
	require.NoError(t, err)
	assert.Equal(t, Limits{MaxMemory: 64 << 20, Policy: NoEviction}, l, "a limit without a policy defaults to noeviction")
	assert.True(t, l.Enabled())

	l, err = Config{MaxMemory: "1gb", EvictionPolicy: "volatile-ttl"}.Limits()
	require.NoError(t, err)
	assert.Equal(t, Limits{MaxMemory: 1 << 30, Policy: VolatileTTL}, l)

	l, err = Config{EvictionPolicy: "allkeys-lru"}.Limits()
	require.NoError(t, err)
	assert.False(t, l.Enabled(), "a policy without a limit does nothing")

	_, err = Config{MaxMemory: "lots"}.Limits()
	assert.ErrorContains(t, err, "max_memory")
	_, err = Config{EvictionPolicy: "lru"}.Limits()
	assert.ErrorContains(t, err, "eviction_policy")
}

func TestFromConfigPassesLimitsToTheBackend(t *testing.T) {
	resetRegistry(t)
	Register("fake", stubFactory)

	t.Run("driver only", func(t *testing.T) {
		c, err := FromConfig(ctx, Config{Driver: "fake", MaxMemory: "64mb", EvictionPolicy: "allkeys-lfu"})
		require.NoError(t, err)
		q := c.(stub).u.Query()
		assert.Equal(t, "64mb", q.Get("max_memory"))
		assert.Equal(t, "allkeys-lfu", q.Get("eviction_policy"))
	})
	t.Run("url keeps its own parameters", func(t *testing.T) {
		c, err := FromConfig(ctx, Config{URL: "fake://host:1?timeout=1s", EvictionPolicy: "volatile-lru", MaxMemory: "1kb"})
		require.NoError(t, err)
		u := c.(stub).u
		assert.Equal(t, "host:1", u.Host)
		assert.Equal(t, "1s", u.Query().Get("timeout"))
		assert.Equal(t, "volatile-lru", u.Query().Get("eviction_policy"))
		assert.Equal(t, "1kb", u.Query().Get("max_memory"))
	})
	t.Run("a url with the limits already in it works as before", func(t *testing.T) {
		c, err := Open(ctx, "fake:?max_memory=1mb&eviction_policy=noeviction")
		require.NoError(t, err)
		assert.Equal(t, "1mb", c.(stub).u.Query().Get("max_memory"))
	})
	t.Run("no limits leaves the url alone", func(t *testing.T) {
		c, err := FromConfig(ctx, Config{URL: "fake://host:1?timeout=1s"})
		require.NoError(t, err)
		assert.Equal(t, "fake://host:1?timeout=1s", c.(stub).u.String())
	})
	t.Run("set in both places is an error", func(t *testing.T) {
		_, err := FromConfig(ctx, Config{URL: "fake:?max_memory=1mb", MaxMemory: "2mb"})
		assert.ErrorContains(t, err, "max_memory is set in both")
		_, err = FromConfig(ctx, Config{URL: "fake:?eviction_policy=noeviction", EvictionPolicy: "allkeys-lru"})
		assert.ErrorContains(t, err, "eviction_policy is set in both")
	})
	t.Run("a bad value never reaches the backend", func(t *testing.T) {
		called := false
		Register("probe", func(_ context.Context, u *url.URL) (Cache, error) { called = true; return stub{u}, nil })
		_, err := FromConfig(ctx, Config{Driver: "probe", MaxMemory: "-5"})
		assert.Error(t, err)
		_, err = FromConfig(ctx, Config{Driver: "probe", EvictionPolicy: "nonsense"})
		assert.Error(t, err)
		assert.False(t, called)
	})
}

func TestFromEnvReadsTheLimits(t *testing.T) {
	resetRegistry(t)
	Register("fake", stubFactory)
	t.Setenv(EnvBackend, "fake")
	t.Setenv(EnvMaxMemory, "8mb")
	t.Setenv(EnvEvictionPolicy, "volatile-random")
	c, err := FromEnv(ctx)
	require.NoError(t, err)
	q := c.(stub).u.Query()
	assert.Equal(t, "8mb", q.Get("max_memory"))
	assert.Equal(t, "volatile-random", q.Get("eviction_policy"))

	t.Setenv(EnvMaxMemory, "huge")
	_, err = FromEnv(ctx)
	assert.ErrorContains(t, err, "max_memory")
}

func TestFromFileReadsTheLimits(t *testing.T) {
	resetRegistry(t)
	Register("fake", stubFactory)

	c, err := FromFile(ctx, writeConfig(t, "driver: fake\nmax_memory: 64mb\neviction_policy: allkeys-lru\n"))
	require.NoError(t, err)
	q := c.(stub).u.Query()
	assert.Equal(t, "64mb", q.Get("max_memory"))
	assert.Equal(t, "allkeys-lru", q.Get("eviction_policy"))

	c, err = FromFile(ctx, writeConfig(t, "driver: fake\nmax_memory: 1048576\n"))
	require.NoError(t, err, "a plain number is a byte count")
	assert.Equal(t, "1048576", c.(stub).u.Query().Get("max_memory"))

	_, err = FromFile(ctx, writeConfig(t, "driver: fake\nmax_memory: lots\n"))
	require.Error(t, err)
	assert.Contains(t, err.Error(), "max_memory")
	assert.Contains(t, err.Error(), "cache.yaml", "the error names the file")

	_, err = FromFile(ctx, writeConfig(t, "driver: fake\neviction_policy: lru\n"))
	assert.ErrorContains(t, err, "eviction_policy")

	cfg, err := ReadConfig(writeConfig(t, "driver: fake\nmax_memory: 2gb\n"))
	require.NoError(t, err)
	assert.Equal(t, "2gb", cfg.MaxMemory)
}

func TestFromFileUnknownKeyMessageNamesTheLimitKeys(t *testing.T) {
	resetRegistry(t)
	Register("fake", stubFactory)
	_, err := FromFile(ctx, writeConfig(t, "driver: fake\nmax_memry: 1mb\n"))
	require.Error(t, err)
	assert.Contains(t, err.Error(), "max_memory")
	assert.Contains(t, err.Error(), "eviction_policy")
	assert.NotContains(t, err.Error(), "max_memry")
}
