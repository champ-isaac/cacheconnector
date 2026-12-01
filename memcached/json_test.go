package memcached

import (
	"testing"
	"time"

	cache "github.com/champ-isaac/cacheconnector"
	"github.com/champ-isaac/cacheconnector/cachetest"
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
