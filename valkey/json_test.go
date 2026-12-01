package valkey

import (
	"context"
	"testing"

	"github.com/alicebob/miniredis/v2"
	"github.com/stretchr/testify/require"

	cache "github.com/champ-isaac/cacheconnector"
	"github.com/champ-isaac/cacheconnector/cachetest"
)

func TestJSONHelpers(t *testing.T) {
	mr := miniredis.RunT(t)
	cachetest.RunJSON(t, func(t *testing.T) cache.Cache {
		mr.FlushAll()
		c, err := cache.Open(context.Background(), "valkey://"+mr.Addr())
		require.NoError(t, err)
		return c
	}, mr.FastForward)
}
