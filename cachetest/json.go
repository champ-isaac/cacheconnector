package cachetest

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	cache "github.com/champ-isaac/layer1-cache-connector"
)

type jsonUser struct {
	Name  string            `json:"name"`
	Age   int               `json:"age"`
	Tags  []string          `json:"tags"`
	Attrs map[string]string `json:"attrs"`
}

// RunJSON checks cache.SetJSON and cache.GetJSON on the cache that newCache
// returns, the way Run checks the Cache interface. advance moves the backend's
// clock, and nil means time.Sleep.
func RunJSON(t *testing.T, newCache func(t *testing.T) cache.Cache, advance Advance) {
	t.Helper()
	if advance == nil {
		advance = time.Sleep
	}
	ctx := context.Background()
	fresh := func(t *testing.T) (cache.Cache, string) {
		t.Helper()
		c := newCache(t)
		key := t.Name()
		t.Cleanup(func() {
			assert.NoError(t, c.Delete(context.Background(), key))
			assert.NoError(t, c.Close())
		})
		return c, key
	}

	t.Run("RoundTrip", func(t *testing.T) {
		c, key := fresh(t)
		want := jsonUser{Name: "ada", Age: 36, Tags: []string{"a", "b"}, Attrs: map[string]string{"k": "v"}}
		require.NoError(t, cache.SetJSON(ctx, c, key, want, 0))
		got, err := cache.GetJSON[jsonUser](ctx, c, key)
		require.NoError(t, err)
		assert.Equal(t, want, got)

		raw, err := c.Get(ctx, key)
		require.NoError(t, err)
		assert.JSONEq(t, `{"name":"ada","age":36,"tags":["a","b"],"attrs":{"k":"v"}}`, string(raw), "the stored bytes are the JSON of the value")
	})

	t.Run("PointerAndSlice", func(t *testing.T) {
		c, key := fresh(t)
		require.NoError(t, cache.SetJSON(ctx, c, key, &jsonUser{Name: "p"}, 0))
		got, err := cache.GetJSON[*jsonUser](ctx, c, key)
		require.NoError(t, err)
		require.NotNil(t, got)
		assert.Equal(t, "p", got.Name)

		require.NoError(t, cache.SetJSON(ctx, c, key, []int{1, 2, 3}, 0))
		nums, err := cache.GetJSON[[]int](ctx, c, key)
		require.NoError(t, err)
		assert.Equal(t, []int{1, 2, 3}, nums)
	})

	t.Run("Miss", func(t *testing.T) {
		c, key := fresh(t)
		got, err := cache.GetJSON[jsonUser](ctx, c, key)
		assert.ErrorIs(t, err, cache.ErrNotFound, "a miss is the error Get returns, not a decode error")
		assert.Equal(t, jsonUser{}, got)
	})

	t.Run("NotJSON", func(t *testing.T) {
		c, key := fresh(t)
		require.NoError(t, c.Set(ctx, key, []byte("{not json"), 0))
		got, err := cache.GetJSON[jsonUser](ctx, c, key)
		require.Error(t, err)
		assert.NotErrorIs(t, err, cache.ErrNotFound, "a decode failure is not a miss")
		var syn *json.SyntaxError
		assert.ErrorAs(t, err, &syn)
		assert.Equal(t, jsonUser{}, got)
	})

	t.Run("WrongShape", func(t *testing.T) {
		c, key := fresh(t)
		require.NoError(t, c.Set(ctx, key, []byte(`{"name":"ada","age":"old"}`), 0))
		got, err := cache.GetJSON[jsonUser](ctx, c, key)
		var typ *json.UnmarshalTypeError
		assert.ErrorAs(t, err, &typ)
		assert.Equal(t, jsonUser{}, got, "a partly decoded value is not returned")
	})

	t.Run("EncodeErrorDoesNotSet", func(t *testing.T) {
		c, key := fresh(t)
		require.NoError(t, cache.SetJSON(ctx, c, key, "old", 0))
		err := cache.SetJSON(ctx, c, key, make(chan int), 0)
		var unsup *json.UnsupportedTypeError
		assert.ErrorAs(t, err, &unsup)
		got, err := cache.GetJSON[string](ctx, c, key)
		require.NoError(t, err)
		assert.Equal(t, "old", got, "the failed encode left the old value alone")
	})

	t.Run("TTL", func(t *testing.T) {
		c, key := fresh(t)
		require.NoError(t, cache.SetJSON(ctx, c, key, "v", time.Second))
		_, err := cache.GetJSON[string](ctx, c, key)
		require.NoError(t, err)
		advance(2 * time.Second)
		_, err = cache.GetJSON[string](ctx, c, key)
		assert.ErrorIs(t, err, cache.ErrNotFound, "the ttl reached Set")
	})
}
