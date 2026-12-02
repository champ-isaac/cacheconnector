package redis

import (
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/alicebob/miniredis/v2/server"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	cache "github.com/champ-isaac/layer1-cache-connector"
)

type commandLog struct {
	mu   sync.Mutex
	cmds []string
}

func (l *commandLog) sent() []string {
	l.mu.Lock()
	defer l.mu.Unlock()
	var out []string
	for _, c := range l.cmds {
		switch strings.Fields(c)[0] {
		case "hello", "client", "auth", "select":
		default:
			out = append(out, c)
		}
	}
	return out
}

func recordingServer(t *testing.T, errs map[string]string) (*miniredis.Miniredis, *commandLog) {
	t.Helper()
	mr := miniredis.RunT(t)
	log := &commandLog{}
	mr.Server().SetPreHook(func(p *server.Peer, cmd string, args ...string) bool {
		log.mu.Lock()
		log.cmds = append(log.cmds, strings.ToLower(strings.Join(append([]string{cmd}, args...), " ")))
		log.mu.Unlock()
		if e, ok := errs[cmd]; ok {
			p.WriteError(e)
			return true
		}
		if cmd == "CONFIG" {
			p.WriteOK()
			return true
		}
		return false
	})
	return mr, log
}

func TestNewAppliesPolicyThenLimit(t *testing.T) {
	mr, log := recordingServer(t, nil)
	c, err := New(ctx, WithAddr(mr.Addr()), WithMaxMemory(64<<20), WithEvictionPolicy(cache.VolatileLRU))
	require.NoError(t, err)
	t.Cleanup(func() { _ = c.Close() })
	assert.Equal(t, []string{
		"ping",
		"config set maxmemory-policy volatile-lru",
		"config set maxmemory 67108864",
	}, log.sent(), "the policy goes first: the limit is what makes eviction start, so the new limit never runs under the old policy, and a refused policy leaves the limit untouched")
	assert.Positive(t, mr.CurrentConnectionCount())
}

func TestNewDefaultsPolicyToNoEviction(t *testing.T) {
	mr, log := recordingServer(t, nil)
	c, err := New(ctx, WithAddr(mr.Addr()), WithMaxMemory(1024))
	require.NoError(t, err)
	t.Cleanup(func() { _ = c.Close() })
	assert.Equal(t, []string{"ping", "config set maxmemory-policy noeviction", "config set maxmemory 1024"}, log.sent())
}

func TestNoLimitSendsNothing(t *testing.T) {
	for name, opts := range map[string][]Option{
		"no options":          nil,
		"policy only":         {WithEvictionPolicy(cache.AllKeysLRU)},
		"zero limit":          {WithMaxMemory(0), WithEvictionPolicy(cache.AllKeysLRU)},
		"negative limit":      {WithMaxMemory(-1)},
		"limit reset to zero": {WithMaxMemory(1024), WithMaxMemory(0)},
	} {
		mr, log := recordingServer(t, nil)
		c, err := New(ctx, append([]Option{WithAddr(mr.Addr())}, opts...)...)
		require.NoError(t, err, name)
		require.NoError(t, c.Close())
		assert.Equal(t, []string{"ping"}, log.sent(), name)
	}
	for _, q := range []string{"", "?eviction_policy=allkeys-lru", "?max_memory=0&eviction_policy=allkeys-lru", "?max_memory="} {
		mr, log := recordingServer(t, nil)
		c, err := cache.Open(ctx, "redis://"+mr.Addr()+q)
		require.NoError(t, err, q)
		require.NoError(t, c.Close())
		assert.Equal(t, []string{"ping"}, log.sent(), "a policy without a limit has no effect, so nothing reaches the server: %s", q)
	}
}

func TestRejectedConfigSetFailsAndCloses(t *testing.T) {
	mr, log := recordingServer(t, map[string]string{"CONFIG": "NOPERM this user has no permissions to run the 'config|set' command"})
	mr.RequireUserAuth("alice", "s3cret")
	dsn := "redis://alice:s3cret@" + mr.Addr() + "/0?max_memory=1mb&eviction_policy=allkeys-lru"

	_, err := cache.Open(ctx, dsn)
	require.Error(t, err)
	assert.ErrorContains(t, err, "could not apply the memory limit")
	assert.ErrorContains(t, err, "NOPERM this user has no permissions")
	assert.NotContains(t, err.Error(), "s3cret")
	assert.NotContains(t, err.Error(), dsn)
	assert.Equal(t, []string{"ping", "config set maxmemory-policy allkeys-lru"}, log.sent(), "a refused policy stops before the limit")
	assert.Eventually(t, func() bool { return mr.CurrentConnectionCount() == 0 }, 2*time.Second, 10*time.Millisecond, "the client is closed")

	mr2, _ := recordingServer(t, map[string]string{"CONFIG": "ERR unknown command 'CONFIG'"})
	_, err = New(ctx, WithAddr(mr2.Addr()), WithMaxMemory(1))
	assert.ErrorContains(t, err, "could not apply the memory limit (max_memory 1, eviction_policy noeviction): ERR unknown command 'CONFIG'")
}

func TestDSNLimits(t *testing.T) {
	sent := func(t *testing.T, dsn func(addr string) string) []string {
		mr, log := recordingServer(t, nil)
		t.Setenv("REDIS_ADDR", mr.Addr())
		c, err := cache.Open(ctx, dsn(mr.Addr()))
		require.NoError(t, err)
		require.NoError(t, c.Close())
		return log.sent()
	}
	want := func(policy, bytes string) []string {
		return []string{"ping", "config set maxmemory-policy " + policy, "config set maxmemory " + bytes}
	}

	t.Run("host form", func(t *testing.T) {
		got := sent(t, func(addr string) string { return "redis://" + addr + "/0?max_memory=2mb&eviction_policy=allkeys-lfu" })
		assert.Equal(t, want("allkeys-lfu", "2097152"), got)
	})

	t.Run("host-less form reads the address from the environment", func(t *testing.T) {
		got := sent(t, func(string) string { return "redis:?max_memory=3kb&eviction_policy=volatile-ttl" })
		assert.Equal(t, want("volatile-ttl", "3072"), got)
	})

	t.Run("each policy", func(t *testing.T) {
		for _, p := range []string{"noeviction", "allkeys-lru", "allkeys-lfu", "allkeys-random", "volatile-lru", "volatile-lfu", "volatile-random", "volatile-ttl"} {
			got := sent(t, func(addr string) string { return "redis://" + addr + "?max_memory=100&eviction_policy=" + p })
			assert.Equal(t, want(p, "100"), got, p)
		}
	})

	t.Run("bad values fail before connecting", func(t *testing.T) {
		for _, u := range []*url.URL{
			{Scheme: "redis", Host: "127.0.0.1:1", RawQuery: "max_memory=lots"},
			{Scheme: "redis", Host: "127.0.0.1:1", RawQuery: "max_memory=-1"},
			{Scheme: "redis", RawQuery: "max_memory=1.5gb"},
		} {
			_, err := OptionsFromURL(u, "REDIS", false)
			assert.ErrorContains(t, err, "max_memory", u.RawQuery)
		}
		for _, u := range []*url.URL{
			{Scheme: "redis", Host: "127.0.0.1:1", RawQuery: "max_memory=1mb&eviction_policy=lru"},
			{Scheme: "redis", RawQuery: "max_memory=1mb&eviction_policy=volatile"},
		} {
			_, err := OptionsFromURL(u, "REDIS", false)
			assert.ErrorContains(t, err, "eviction_policy", u.RawQuery)
		}
		_, err := cache.Open(ctx, "redis://127.0.0.1:1?max_memory=lots")
		assert.ErrorContains(t, err, "max_memory")
		assert.NotContains(t, err.Error(), "dial")
	})
}

func TestSetOutOfMemory(t *testing.T) {
	const oom = "OOM command not allowed when used memory > 'maxmemory'."

	t.Run("a volatile policy with no key that has a ttl is enforced by the server", func(t *testing.T) {
		mr, _ := recordingServer(t, map[string]string{"SET": oom})
		c, err := New(ctx, WithAddr(mr.Addr()), WithMaxMemory(1024), WithEvictionPolicy(cache.VolatileLRU))
		require.NoError(t, err)
		a := NewCache(c)
		t.Cleanup(func() { _ = a.Close() })

		err = a.Set(ctx, "k", []byte("v"), 0)
		assert.ErrorIs(t, err, cache.ErrOutOfMemory, "Redis and Valkey never evict a key without a ttl under volatile-*; the write that cannot fit gets OOM, and the client implements nothing")
		assert.ErrorContains(t, err, oom)
	})

	t.Run("other server errors are not out of memory", func(t *testing.T) {
		mr, _ := recordingServer(t, map[string]string{"SET": "READONLY You can't write against a read only replica."})
		c, err := New(ctx, WithAddr(mr.Addr()))
		require.NoError(t, err)
		a := NewCache(c)
		t.Cleanup(func() { _ = a.Close() })

		err = a.Set(ctx, "k", []byte("v"), 0)
		require.Error(t, err)
		assert.NotErrorIs(t, err, cache.ErrOutOfMemory)
	})
}
