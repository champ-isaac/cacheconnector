package redis

import (
	"context"
	"testing"

	"github.com/alicebob/miniredis/v2"
	"github.com/stretchr/testify/require"

	cache "github.com/champ-isaac/layer1-cache-connector"
	"github.com/champ-isaac/layer1-cache-connector/cachetest"
)

func TestJSONHelpers(t *testing.T) {
	mr := miniredis.RunT(t)
	cachetest.RunJSON(t, func(t *testing.T) cache.Cache {
		mr.FlushAll()
		c, err := New(context.Background(), WithAddr(mr.Addr()))
		require.NoError(t, err)
		return NewCache(c)
	}, mr.FastForward)
}
