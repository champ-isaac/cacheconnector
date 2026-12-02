package valkey

import (
	"context"
	"strings"
	"sync"
	"testing"

	"github.com/alicebob/miniredis/v2"
	"github.com/alicebob/miniredis/v2/server"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	cache "github.com/champ-isaac/layer1-cache-connector"
	"github.com/champ-isaac/layer1-cache-connector/cachetest"
)

func TestCacheContract(t *testing.T) {
	ctx := context.Background()
	mr := miniredis.RunT(t)
	cachetest.Run(t, func(t *testing.T) cache.Cache {
		mr.FlushAll()
		c, err := cache.Open(ctx, "valkey://"+mr.Addr())
		require.NoError(t, err)
		return c
	}, mr.FastForward)
}

func TestRegistered(t *testing.T) {
	assert.Subset(t, cache.Backends(), []string{"valkey", "valkeys"})
}

func TestFromEnvUsesValkeyVariables(t *testing.T) {
	ctx := context.Background()
	mr := miniredis.RunT(t)
	t.Setenv("VALKEY_ADDR", mr.Addr())
	t.Setenv("REDIS_ADDR", "127.0.0.1:1")
	t.Setenv(cache.EnvBackend, "valkey")
	t.Setenv(cache.EnvURL, "")

	c, err := cache.FromEnv(ctx)
	require.NoError(t, err)
	assert.NoError(t, c.Ping(ctx))
	require.NoError(t, c.Close())
}

func TestDSNLimitsAreApplied(t *testing.T) {
	ctx := context.Background()
	mr := miniredis.RunT(t)
	var mu sync.Mutex
	var config []string
	mr.Server().SetPreHook(func(p *server.Peer, cmd string, args ...string) bool {
		if cmd != "CONFIG" {
			return false
		}
		mu.Lock()
		config = append(config, strings.ToLower(strings.Join(args, " ")))
		mu.Unlock()
		p.WriteOK()
		return true
	})

	c, err := cache.Open(ctx, "valkey://"+mr.Addr()+"?max_memory=1mb&eviction_policy=allkeys-lru")
	require.NoError(t, err)
	require.NoError(t, c.Close())
	mu.Lock()
	defer mu.Unlock()
	assert.Equal(t, []string{"set maxmemory-policy allkeys-lru", "set maxmemory 1048576"}, config)
}
