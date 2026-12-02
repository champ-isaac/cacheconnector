package all

import (
	_ "github.com/champ-isaac/layer1-cache-connector/inmemory"
	_ "github.com/champ-isaac/layer1-cache-connector/memcached"
	_ "github.com/champ-isaac/layer1-cache-connector/redis"
	_ "github.com/champ-isaac/layer1-cache-connector/valkey"
)
