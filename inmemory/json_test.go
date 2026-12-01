package inmemory

import (
	"testing"
	"time"

	cache "github.com/champ-isaac/cacheconnector"
	"github.com/champ-isaac/cacheconnector/cachetest"
)

func TestJSONHelpers(t *testing.T) {
	cachetest.RunJSON(t, func(t *testing.T) cache.Cache {
		return NewCache(New(WithCleanupInterval(time.Hour)))
	}, nil)
}
