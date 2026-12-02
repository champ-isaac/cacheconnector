package memcached

import (
	"testing"
	"time"

	cache "github.com/champ-isaac/layer1-cache-connector"
	"github.com/champ-isaac/layer1-cache-connector/cachetest"
)

func TestJSONHelpers(t *testing.T) {
	srv := newFakeServer(t)
	cachetest.RunJSON(t, func(t *testing.T) cache.Cache {
		srv.mu.Lock()
		srv.data = map[string]fakeItem{}
		srv.mu.Unlock()
		return New([]string{srv.Addr()}, WithTimeout(2*time.Second))
	}, srv.advance)
}
