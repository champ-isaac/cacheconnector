package inmemory

import (
	"testing"
	"time"

	cache "github.com/champ-isaac/layer1-cache-connector"
	"github.com/champ-isaac/layer1-cache-connector/cachetest"
)

func TestJSONHelpers(t *testing.T) {
	cachetest.RunJSON(t, func(t *testing.T) cache.Cache {
		return NewCache(New(WithCleanupInterval(time.Hour)))
	}, nil)
}
