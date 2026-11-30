package inmemory

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	cache "github.com/champ-isaac/cacheconnector"
	"github.com/champ-isaac/cacheconnector/cachetest"
)

func TestCacheContract(t *testing.T) {
	cachetest.Run(t, func(t *testing.T) cache.Cache {
		return NewCache(New(WithCleanupInterval(time.Hour)))
	}, nil)
}

func TestFactory(t *testing.T) {
	ctx := context.Background()

	c, err := cache.Open(ctx, "inmemory:")
	require.NoError(t, err)
	require.NoError(t, c.Set(ctx, "k", []byte("v"), 0))
	require.NoError(t, c.Close())

	c, err = cache.Open(ctx, "inmemory:?cleanup_interval=5s")
	require.NoError(t, err)
	require.NoError(t, c.Close())

	for _, bad := range []string{"inmemory:?cleanup_interval=soon", "inmemory:?cleanup_interval=-1s"} {
		_, err = cache.Open(ctx, bad)
		assert.Error(t, err, bad)
	}
}

func TestFactoryLimits(t *testing.T) {
	ctx := context.Background()

	c, err := cache.Open(ctx, "inmemory:?max_memory=64mb&eviction_policy=allkeys-lru")
	require.NoError(t, err)
	require.NoError(t, c.Close())

	c, err = cache.Open(ctx, "inmemory:?max_memory=201&eviction_policy=allkeys-lru")
	require.NoError(t, err)
	for i := range 4 {
		require.NoError(t, c.Set(ctx, fmt.Sprintf("k%d", i), []byte("x"), 0))
	}
	_, err = c.Get(ctx, "k0")
	assert.ErrorIs(t, err, cache.ErrNotFound)
	v, err := c.Get(ctx, "k3")
	require.NoError(t, err)
	assert.Equal(t, []byte("x"), v)
	require.NoError(t, c.Close())

	c, err = cache.Open(ctx, "inmemory:?max_memory=134")
	require.NoError(t, err)
	require.NoError(t, c.Set(ctx, "k0", []byte("x"), 0))
	require.NoError(t, c.Set(ctx, "k1", []byte("x"), 0))
	err = c.Set(ctx, "k2", []byte("x"), 0)
	assert.True(t, errors.Is(err, cache.ErrOutOfMemory), "Set over the limit returned %v, want ErrOutOfMemory", err)
	assert.ErrorIs(t, c.Set(ctx, "k0", make([]byte, 200), 0), cache.ErrOutOfMemory)
	v, err = c.Get(ctx, "k0")
	require.NoError(t, err)
	assert.Equal(t, []byte("x"), v)
	require.NoError(t, c.Close())

	for _, bad := range []string{
		"inmemory:?max_memory=lots",
		"inmemory:?max_memory=-1",
		"inmemory:?max_memory=64mb&eviction_policy=lru",
		"inmemory:?eviction_policy=sometimes",
	} {
		_, err = cache.Open(ctx, bad)
		assert.Error(t, err, bad)
	}
}

func TestCacheCanceledContext(t *testing.T) {
	c := NewCache(New())
	defer func() { assert.NoError(t, c.Close()) }()
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	assert.ErrorIs(t, c.Set(ctx, "k", []byte("v"), 0), context.Canceled)
	assert.ErrorIs(t, c.Delete(ctx, "k"), context.Canceled)
	assert.ErrorIs(t, c.Ping(ctx), context.Canceled)
}
