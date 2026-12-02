package valkey

import (
	cache "github.com/champ-isaac/layer1-cache-connector"
	"github.com/champ-isaac/layer1-cache-connector/redis"
)

func init() {
	cache.Register("valkey", redis.Factory("VALKEY", false), cache.WithTLS("valkeys"))
	cache.Register("valkeys", redis.Factory("VALKEY", true))
}
