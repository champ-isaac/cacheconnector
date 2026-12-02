# layer1-cache-connector

layer1-cache-connector is a Go module that puts one small interface, `cache.Cache` (`Get`, `Set`, `Delete`, `Ping`, `Close`), in front of **Redis**, **Valkey**, **Memcached** and an **in-memory** store. You write your code once against the interface. A YAML file, a DSN or an environment variable picks the backend when the program starts.

## What it does for your project

- **Change backends without changing code.** Use the in-memory backend in tests and local development, and Redis or Valkey in production. Switching is a config edit and a restart, not a rebuild.
- **The same behaviour on every backend.** One contract suite runs against each of them, so a miss is always `cache.ErrNotFound`, deleting a missing key is never an error, and a slice you get back is yours to change.
- **A cache that cannot grow without a bound.** The in-memory backend has a default limit of 256 MB with the `allkeys-lru` policy. All eight Redis eviction policies are available through the same two settings, `max_memory` and `eviction_policy`. They are applied to a Redis or Valkey server, and Memcached refuses them with a clear error. A write that does not fit returns `cache.ErrOutOfMemory`.
- **One place for connection settings.** Other programs load them through this module and do not define their own.
- **Mistakes show up at start-up.** The config file is strict, so a typo or a bad value fails before the first request. Errors never contain the DSN, so a password does not reach your logs.
- **One TTL rule.** A positive ttl expires the value and a ttl of zero or less never does. The module handles Memcached's whole-second rounding and its 2038 limit for you.
- **A way out to Redis itself.** `redis.Client` gives you go-redis v9 for transactions, pipelines and any command.

Two things to know first. The in-memory backend is per process, so it is not for sharing between replicas. And switching drivers in a running system is a data migration, not a toggle (see [Before you switch drivers](#before-you-switch-drivers)).

Module path `github.com/champ-isaac/layer1-cache-connector`. Requires Go 1.26.0 or newer.

## Quick start

```go
import (
    "github.com/champ-isaac/layer1-cache-connector"
    _ "github.com/champ-isaac/layer1-cache-connector/all" // every backend, or import just one
)
```

Name the backend in a file:

```yaml
# cache.yaml
driver: inmemory   # inmemory | redis | valkey | memcached
```

Open it and use it:

```go
c, err := cache.FromFile(ctx, "cache.yaml")
if err != nil { return err }
defer c.Close()

err = c.Set(ctx, "user:42", []byte("ada"), time.Hour) // ttl 0 or less means no expiry
v, err := c.Get(ctx, "user:42")
if errors.Is(err, cache.ErrNotFound) { /* a miss */ }
fmt.Println(string(v)) // ada
```

To run on Redis, change the file to `driver: redis` and set `REDIS_ADDR`, or give a `url:`. Nothing else changes.

Jump to: [Packages](#packages) · [Use](#use) · [Config file](#choosing-the-driver-from-a-config-file) · [Memory limits](#memory-limits-and-eviction) · [Extending](#extending) · [Architecture](#architecture) · [Development](#development)

## Packages

| Package | What it does |
|---|---|
| `cache` (root) | The `Cache` interface (`Get`, `Set`, `Delete`, `Ping`, `Close`), `ErrNotFound`, and the registry: `FromFile(ctx, path)`, `ReadConfig(path)`, `FromConfig(ctx, Config)`, `Config.DriverName()`, `Open(ctx, dsn)`, `FromEnv(ctx)`, `Register`, `Backends`, and the memory limit types `Limits`, `EvictionPolicy`, `ErrOutOfMemory` |
| `inmemory` | Process-local map with TTL, swept in the background, with an optional memory limit and the eight eviction policies. Scheme `inmemory` |
| `redis` | Scheme `redis` / `rediss` (TLS). Also `redis.Client` with options, `FromEnv` and `OptionsFromEnv` |
| `valkey` | Scheme `valkey` / `valkeys` (TLS). Valkey speaks the Redis protocol, so it reuses the Redis client |
| `memcached` | Scheme `memcached`, on gomemcache |
| `all` | Blank-imports every backend above. Import it to get all drivers in one binary |
| `cachetest` | The behaviour every backend must have, run from each backend's tests |

The root package has no backend dependency. Each backend registers itself in `init`, like a `database/sql` driver. Import `all` to compile in every driver and choose one at run time:

```go
import (
    "github.com/champ-isaac/layer1-cache-connector"
    _ "github.com/champ-isaac/layer1-cache-connector/all"   // or just one: .../redis, .../valkey, ...
)
```

## Use

```go
c, err := cache.Open(ctx, "redis://:secret@127.0.0.1:6379/0")
// or let a config file decide (see above), or the environment:
c, err = cache.FromFile(ctx, "cache.yaml")
c, err = cache.FromEnv(ctx)
if err != nil { return err }
defer c.Close()

err = c.Set(ctx, "key", []byte("value"), time.Hour) // ttl 0 or less means no expiry
v, err := c.Get(ctx, "key")                         // cache.ErrNotFound on a miss, for every backend
fmt.Println(string(v))
err = c.Delete(ctx, "key")                          // deleting a missing key is not an error
```

To store a struct, map or slice, use `cache.SetJSON` and `cache.GetJSON`. They wrap `Set` and `Get` with `encoding/json`, on every backend:

```go
type User struct{ Name string `json:"name"` }

err = cache.SetJSON(ctx, c, "user:42", User{Name: "ada"}, time.Hour)
u, err := cache.GetJSON[User](ctx, c, "user:42") // cache.ErrNotFound on a miss, a JSON error if the stored bytes are not a User
fmt.Println(u.Name)
```

`SetJSON` returns the encoding error and does not call `Set` when the value cannot be encoded. `GetJSON` returns the zero value with any error.

Values are `[]byte`. A returned slice is yours to modify. Every backend passes the same tests (`cachetest`), so code written against `cache.Cache` behaves the same on all of them, with the exceptions in "Backend differences".

### DSNs

| Backend | DSN |
|---|---|
| in-memory | `inmemory:` or `inmemory:?cleanup_interval=30s` or `inmemory:?max_memory=64mb&eviction_policy=allkeys-lru` |
| Redis | `redis://[user]:[password]@host:6379/<db>`, optionally with `?max_memory=256mb&eviction_policy=allkeys-lru` (applied to the server, see Memory limits and eviction) |
| Redis with TLS | `rediss://host:6379?ca_cert=/path/ca.pem&servername=redis.internal` (`servername` defaults to the host) |
| Valkey | `valkey://...` and `valkeys://...`, same format as Redis |
| Memcached | `memcached://host:11211?server=host2:11211&timeout=200ms&max_idle_conns=8` |

An error from `Open` never contains the DSN, because it can hold a password.

### Environment

`cache.FromEnv` is the same lookup with the values taken from the environment instead of a file. It opens `CACHE_URL` if it is set. Otherwise it opens the backend named by `CACHE_BACKEND` (default `inmemory`), and that backend reads its own variables. Unset or empty keeps the default.

| Variable | Meaning | Default |
|---|---|---|
| `CACHE_URL` | a DSN; wins over `CACHE_BACKEND` | none |
| `CACHE_BACKEND` | `inmemory`, `redis`, `valkey` or `memcached` | `inmemory` |
| `REDIS_ADDR`, `REDIS_USERNAME`, `REDIS_PASSWORD`, `REDIS_DB` | Redis settings (`VALKEY_*` for Valkey) | `127.0.0.1:6379`, empty, empty, `0` |
| `MEMCACHED_ADDRS` | comma separated `host:port` list | `127.0.0.1:11211` |
| `CACHE_MAX_MEMORY` | memory limit, for example `64mb`; same meaning as `max_memory` in the config file | `256mb` on `inmemory`, none on the other backends |
| `CACHE_EVICTION_POLICY` | one of the eight policies; same meaning as `eviction_policy` | `allkeys-lru` with the default limit on `inmemory`, `noeviction` with a `max_memory` you set |

Values are trimmed. A bad `REDIS_DB` is reported by name, and an empty password means no authentication. Pool size, timeouts and TLS are not read from the environment: use a DSN, or the options `redis.WithPoolSize`, `WithReadTimeout`, `WithWriteTimeout`, `WithEnableTLS`, `WithCACertPath` and `WithServerName`.

### Backend differences

- **Memcached** counts TTL in whole seconds, so a ttl is rounded up (an entry can still live up to one second shorter than asked). Memcached stores the expiry as a 32-bit Unix time, so a ttl that would end after 19 January 2038 (Unix time 2147483647, 03:14:07 UTC) is clamped to that moment. Keys are at most 250 bytes with no spaces or control characters (`memcache.ErrMalformedKey`), and the empty key is rejected too: the server refuses it, and `Get`, `Set` and `Delete` return an error that is neither `cache.ErrNotFound` nor `memcache.ErrMalformedKey`. Valkey, Redis and in-memory accept the empty key like any other. The client has no context support: `ctx` is checked before each call, so a deadline that passes during a call does not cut it short, and `timeout` bounds a call.
- **Valkey and Redis** honour a call's context deadline. A call stuck on a slow or silent server returns an error that wraps `context.DeadlineExceeded` when the deadline passes, instead of waiting for the client's read timeout. Memcached does not do this (see above).
- **In-memory** is per process. It is for tests, local development and single-instance use, not for sharing between replicas. It is the one backend where this module enforces the memory limit and the eviction policy itself.
- **Memory limits** work differently on each backend: in-memory enforces them, Redis and Valkey have them applied to the server with `CONFIG SET`, and Memcached refuses them. See Memory limits and eviction.
- Anything beyond the five methods, such as Redis hashes, pipelines and transactions, is on `redis.Client`, below.

## Choosing the driver from a config file

The usual way to use the module. Compile with `all`, name the driver in a YAML file, and read it at start-up:

```yaml
# cache.yaml
driver: redis                          # inmemory | redis | valkey | memcached
url: "redis://:secret@10.0.0.5:6379/0"  # optional DSN. Its scheme must agree with driver
max_memory: 256mb                      # optional memory limit. 0 means no limit. Unset: 256mb on inmemory
eviction_policy: allkeys-lru           # optional. Unset: allkeys-lru with the default limit, noeviction with a max_memory you set. See Memory limits and eviction
```

Set `driver`, `url`, or both. A file that sets neither is an error. `max_memory` and `eviction_policy` are optional and are explained in [Memory limits and eviction](#memory-limits-and-eviction).

```go
c, err := cache.FromFile(ctx, "cache.yaml")
```

To use another driver, change `driver:` and restart the process. Nothing is recompiled, because every driver is already in the binary and `FromFile` only looks the name up in the registry.

### What the file may contain

- With only `driver:`, the backend reads its own settings from its environment variables (`REDIS_ADDR`, `MEMCACHED_ADDRS`, ...). With `url:`, the DSN carries them (see [DSNs](#dsns)).
- **Neither `driver` nor `url` is an error.** An empty file, a file with only comments, and blank values all fail with `cache: config <path> sets neither driver nor url`. Nothing silently falls back to `inmemory`.
- **`driver` and `url` must agree.** If both are set, the `url` scheme must be the driver name or its TLS variant. Each backend declares its own TLS pair when it registers (see "Adding a backend"): `redis` declares `rediss` and `valkey` declares `valkeys`, so `driver: redis` accepts `redis://` and `rediss://`, but a typo such as `driver: redi` with `url: redis://…` is an error. Anything else is an error too, for example `driver: redis` with `url: memcached://host:11211` fails with `cache: driver "redis" does not match the url scheme "memcached"`. The error never prints the URL.
- **One YAML document only.** A file with a second document that has content (after a `---` line) is rejected with `cache: config <path> has more than one YAML document`, so the second one is never ignored silently. Empty documents (nothing in them, or only a comment) are skipped wherever they are, so a stray `---` before the config or after it is accepted. A file that has only empty documents fails with the neither-`driver`-nor-`url` error above. A syntax error in a later document is reported as a syntax error (see "YAML errors" below).
- **Quote the DSN.** Some DSNs are not valid as plain YAML. For example `url: inmemory:` fails to parse with a YAML syntax error, so write `url: "inmemory:"`.

### When it fails

- Unknown keys are an error, so a typo such as `drivr:` fails at start-up instead of silently selecting a default. The error does not name the key (see "YAML errors" below).
- **Unknown driver error.** A name that is not registered fails with this text (the list is what the `all` package registers):

  ```
  cache: unknown backend "nope" (registered: inmemory, memcached, redis, rediss, valkey, valkeys); did you import its package?
  ```

  It names the driver you wrote and lists the registered drivers. It never echoes a DSN or URL: a value that is not a plain name, such as a DSN put in `driver:` by mistake, is shown as `(not a valid name)`, so a password in it does not reach logs. A DSN in `url:` with an unknown scheme is reported by its scheme only.
- **YAML errors name the file and the stage, never the parser's message**, because that message can quote text from the file, such as a password. The two forms are `cache: parse config <path>: YAML syntax error` (the file is not valid YAML) and:

  ```
  cache: parse config <path>: invalid YAML content (expected one mapping with only the keys "driver", "url", "max_memory" and "eviction_policy", each set once, and text values)
  ```

  The second form is valid YAML that this config does not accept. One message covers every such case: an unknown key (such as `drivr:`), a duplicate key (`driver:` twice), a document that is not a mapping (a plain scalar such as `inmemory`, or a list), and a value that is not text (such as `driver: [redis]`). To find the problem, check the file yourself; the error gives no line number.

### In your own program

- If your program already has its own config struct, embed `cache.Config` (it has the same `driver` and `url` yaml keys) and call `cache.FromConfig(ctx, cfg.Cache)`. The file is then read by your loader, not by this module. `FromConfig` checks that `driver` and `url` agree, as above. Only `FromFile` rejects a config that sets neither; `FromConfig` with both empty opens `inmemory`.
- **Which driver is running.** `Cache` has no name method, and `%T` cannot tell `redis` from `valkey` (both print `redis.adapter`). Read the resolved driver from the config instead. `Config.DriverName()` returns the backend name that `FromConfig` opens: the `url` scheme if `url` is set, else `driver`, else `inmemory`, in lower case. `FromFile` is `ReadConfig` followed by `FromConfig`, so to log the driver, call those two yourself:

  ```go
  cfg, err := cache.ReadConfig("cache.yaml")   // reads and checks the file, opens nothing
  if err != nil { ... }
  log.Printf("cache driver: %s", cfg.DriverName())
  c, err := cache.FromConfig(ctx, cfg)         // same as cache.FromFile(ctx, "cache.yaml")
  ```

  With an embedded `cache.Config`, call `cfg.Cache.DriverName()` the same way. This is better than logging `cfg.Driver`, which is empty when the default applies and is overridden by `url`. `DriverName` does not check that the backend is registered or that `url` and `driver` agree; `FromConfig` does that. It returns `""` when the value is not a plain name or `url` does not parse, so a DSN never ends up in a log line. The `Cache` interface is unchanged, and the value returned by `FromFile` and `FromConfig` is the backend's own type, not a wrapper.
- `FromEnv` does not use the agreement check: `CACHE_URL` still wins over `CACHE_BACKEND` (see Environment).

### The driver is fixed at start-up

- The driver is chosen once, when the program starts. Changing the file while the process runs has no effect.
- The tradeoff: the binary contains every client library (go-redis, gomemcache), so it is bigger than one that imports a single backend.

### Before you switch drivers

- **Switching is a data migration, not a toggle.** In a rolling restart, replicas on `inmemory` and replicas on `redis` do not share deletes, so reads can be stale for up to the TTL. The new driver also starts empty, so the origin of the data can see a burst of load, and this module has no protection against that. Try a rolling restart in staging first.
- **The drivers are not fully interchangeable.** Memcached rejects keys longer than 250 bytes or with spaces or control characters (`memcache.ErrMalformedKey`), and it rounds a TTL up to whole seconds. A switch to memcached can start fine and then fail at the first `Set` with such a key, not at start-up. Test the switch in staging. More in "Backend differences" below.

## Memory limits and eviction

A cache that only grows is a memory leak with a nice name. Two optional settings bound it. Both can be set in the config file, in the DSN (`?max_memory=...&eviction_policy=...`), or in the environment (`CACHE_MAX_MEMORY`, `CACHE_EVICTION_POLICY`).

```yaml
driver: inmemory
max_memory: 64mb              # bytes, or a whole number with b, kb, mb or gb (powers of 1024). 0: no limit. Unset: 256mb on inmemory
eviction_policy: allkeys-lru  # one of the eight policies below. Unset: allkeys-lru with the default limit, noeviction with a max_memory you set
```

- Set a value in one place only. A value in both the config and the `url` is an error, so the winner is never a guess.
- A bad size or an unknown policy name fails at start-up, before any backend is opened, and the error lists the valid names.
- With no `max_memory` the `inmemory` backend uses the default limit of 256 MB and the `allkeys-lru` policy (see below), so it is never unlimited unless you write `max_memory: 0`. For the other backends, no `max_memory` means this module sets no limit. With no limit at all, the policy has no effect (as in Redis).

| Policy | Behaviour when the limit is reached | Typical use |
|---|---|---|
| `noeviction` | Rejects the write. Reads and deletes still work | Persistent data |
| `allkeys-lru` | Evicts the least recently used key, from all keys | General-purpose cache |
| `allkeys-lfu` | Evicts the least frequently used key, from all keys | Frequently accessed data |
| `allkeys-random` | Evicts any key at random | Access pattern does not matter |
| `volatile-lru` | Evicts the least recently used key **that has a TTL** | Mixed persistent and cached data |
| `volatile-lfu` | Evicts the least frequently used key that has a TTL | Mixed workloads with hot cached keys |
| `volatile-random` | Evicts a random key that has a TTL | Simple TTL-based caching |
| `volatile-ttl` | Evicts the key with the shortest remaining TTL | Expiration-priority workloads |

A write the cache cannot make room for returns an error that satisfies `errors.Is(err, cache.ErrOutOfMemory)`. The old value of the key, if there was one, is kept.

### Volatile policies and keys without a TTL

A `volatile-*` policy only ever evicts a key that has a TTL. It does not look at the other keys. If a write needs room and **no key has a TTL**, the write is **rejected** with `ErrOutOfMemory`. It does **not** fall back to the matching `allkeys-*` policy, because that would evict the persistent keys the policy exists to protect, and the data loss would be silent. This is also what Redis and Valkey do. The error says that no key has a TTL, so the cause is visible. A key whose TTL has already passed does not count: it is removed before the write is rejected.

The rule is one pure function, `cache.PolicySpec.Evictable(hasTTL)`, so every backend that enforces a policy applies the same rule. If you want a full cache to always accept writes, use an `allkeys-*` policy, or give every key a TTL.

### The default limit

`inmemory` applies a default limit when `max_memory` is not set anywhere (config file, DSN or `CACHE_MAX_MEMORY`). The default is **256 MB, which is 256 × 1024 × 1024 = 268,435,456 bytes**, the same as writing `max_memory: 256mb`. It is a limit on the size counted for entries (see the backend table), not on process memory.

- A limit you set, in any of the three places, replaces the default. It can be smaller or larger. `max_memory: 0` still means no limit, so that is how a single cache opts out.
- The policy is `allkeys-lru` unless you set `eviction_policy`. When the 256 MB is full, the least recently used key is evicted and the write is accepted, so the cache keeps working. An evicted key then reads as a miss. To refuse writes instead, set `eviction_policy: noeviction`, and a full cache returns `ErrOutOfMemory`. A policy you set is never replaced. A limit you set yourself with `max_memory` and no policy keeps `noeviction`, as before: the `allkeys-lru` default goes with the default limit only.
- An `eviction_policy` with no `max_memory` now acts on the default limit.
- The default applies to `inmemory` only. Redis and Valkey keep the memory limit already set on the server, because applying a default would run `CONFIG SET` on every server the program connects to. Memcached refuses `max_memory`, so a default there would break every open. `inmemory.New()` called directly in Go code stays unlimited unless you pass `inmemory.WithMaxMemory`.

A program can change the default for every cache it creates after that. Call this once at start-up, before opening a cache:

```go
cache.SetDefaultMaxMemory(512 << 20) // 512 MB for caches that set no max_memory
cache.SetDefaultMaxMemory(0)         // no default: an unset max_memory is unlimited again
n := cache.DefaultMaxMemory()        // the current default, in bytes
```

`SetDefaultMaxMemory` panics on a negative value, as `Register` panics on a bad argument. It does not change a cache that is already open.

### What each backend does with these settings

| Backend | Limit and policy |
|---|---|
| `inmemory` | Enforced by this module, with a default limit of 256 MB and the `allkeys-lru` policy when `max_memory` is not set. The size counted for an entry is `len(key) + len(value) + 64` bytes, which is an estimate of what the cache holds and not the process's resident memory. The victim is chosen from a sample of up to 5 keys, as Redis does, so `lru`, `lfu` and `ttl` are approximate when more than 5 keys qualify. An expired key in the sample is always evicted first. `lfu` counts accesses and does not age them. An entry larger than the whole limit is rejected without evicting anything. Expired keys that the background sweep has not removed yet do not block a write. When no key can be evicted (`noeviction`, or a `volatile-*` policy with no other key to choose), the cache removes every expired key first and rejects the write only if that frees nothing |
| `redis`, `valkey` | The server owns memory and eviction. When `max_memory` is set, the client sends `CONFIG SET maxmemory` and `CONFIG SET maxmemory-policy` once, at connect time. This changes the **server**, for every client of it, until it restarts. It needs permission to run `CONFIG`, so managed services often refuse, and then opening the cache fails with an error that says the limit could not be applied. With no `max_memory`, nothing is sent: the 256 MB default is for `inmemory` only. The policy is sent first and the limit second, so a refusal stops at the first command and the limit stays as it was; if the policy is accepted and only the limit is refused, the server keeps the new policy with its old limit and nothing is rolled back. The server's `OOM command not allowed` reply is returned as `cache.ErrOutOfMemory` |
| `memcached` | Not available from the client. Memory and eviction are server start-up options (`-m`, and `-M` to refuse writes when full). Setting `max_memory` or `eviction_policy` is an error, not a silent no-op |

## Extending

### Adding a backend

Write a type that implements `cache.Cache` and register a factory in `init`:

```go
func init() { cache.Register("mystore", func(ctx context.Context, u *url.URL) (cache.Cache, error) { ... }) }
```

If the backend also has a TLS scheme, register that scheme too and name it with `cache.WithTLS` on the plain one:

```go
func init() {
    cache.Register("mystore", factory, cache.WithTLS("mystores")) // declares the pair
    cache.Register("mystores", tlsFactory)                        // the TLS scheme still needs its own Register
}
```

`WithTLS` only records that `mystores` is the TLS variant of `mystore`. With it, a config file with `driver: mystore` accepts `url: "mystores://…"` as well as `url: "mystore://…"`. Without it, a driver and a `url` with a different scheme are an error, because `driver` and `url` must agree. `Register` panics, and leaves the registry unchanged, if the `WithTLS` scheme is empty or the same as the scheme, or if the scheme is registered twice. A call with no option works as before. The `redis` and `valkey` packages declare their pairs this way (`cache.WithTLS("rediss")` and `cache.WithTLS("valkeys")`). The root package holds no TLS pair of its own. (It still names `inmemory`, as the default when nothing else is set.)

Then run it through `cachetest.Run(t, newCache, advance)` in its tests. That is what keeps the backends interchangeable.

### As a Redis client

`redis.FromEnv` always uses Redis and ignores `CACHE_BACKEND`. `Raw()` returns the go-redis client, which has transactions (`TxPipeline`, `Watch`) and any command through `Do`:

```go
c, err := redis.FromEnv(ctx)   // connects and pings; returns an error if Redis is unreachable
if err != nil { return err }
defer c.Close()
rdb := c.Raw()                  // *redis.Client from github.com/redis/go-redis/v9
err = rdb.Do(ctx, "WAITAOF", 1, 0, 100).Err()
```

Hashes, sets, pipelines and scan helpers are on `redis.Client` too. `Client.Pipe()` is one shared pipeliner and is not safe for concurrent use. Use `Raw().Pipeline()` per caller instead.

## Architecture

How the packages fit together. Backends depend on the root package, never the other way round, so the root stays free of backend code and a program can import one backend or all of them. With `all`, every backend is in the binary and the config file picks one by name when the program starts.

```mermaid
flowchart TB
    app["Your program"]

    subgraph core["cache (root package, no backend imports)"]
        iface["Cache interface<br/>Get / Set / Delete / Ping / Close"]
        reg["Registry<br/>FromFile / FromConfig / Open / FromEnv<br/>Register / Backends"]
        lim["Limits<br/>max_memory + eviction_policy<br/>PolicySpec = Scope x Rank<br/>Evictable(hasTTL)"]
    end

    subgraph backends["Backends: each registers its DSN scheme in init()"]
        mem["inmemory<br/>inmemory:<br/>bounded store, sampled eviction"]
        redis["redis<br/>redis:// and rediss://<br/>also redis.Client (go-redis)"]
        valkey["valkey<br/>valkey:// and valkeys://"]
        mc["memcached<br/>memcached://"]
    end

    all["all<br/>blank-imports every backend"]
    ct["cachetest<br/>shared contract suite"]
    ring["utils.HashRing<br/>consistent hashing, standalone"]

    heap[("process memory")]
    rs[("Redis server")]
    vs[("Valkey server")]
    ms[("Memcached server")]

    cfg[/"cache.yaml<br/>driver: redis"/]
    cfg -->|"read at start-up"| reg
    app -->|"cache.FromFile(path), Open(dsn) or FromEnv()"| reg
    app -.->|"or import _ all"| all
    all --> backends
    backends -->|"Register(scheme, factory)"| reg
    backends -->|"implement"| iface
    reg -->|"validates, then passes max_memory and eviction_policy as DSN query"| backends
    backends -->|"read with LimitsFromQuery"| lim
    valkey -->|"reuses client"| redis
    ct -.->|"run by each backend's tests"| backends

    mem -->|"enforces the limit"| heap
    redis -->|"CONFIG SET maxmemory, maxmemory-policy"| rs
    valkey --> vs
    mc -.->|"refuses: server start-up options"| ms
```

### Memory limits and eviction: design

One typed model sits in the root package (`limits.go`). Each of the eight policies is a row of a table, a `PolicySpec` with a **scope** (all keys, or only keys with a TTL) and a **rank** (none, least recently used, least frequently used, random, shortest TTL). There is no `switch` over policy names anywhere. The one rule that decides whether a key may be evicted is `PolicySpec.Evictable(hasTTL)`: a volatile scope only admits a key that has a TTL, and there is no fallback to the all-keys scope.

The settings cross two boundaries, and each is checked once. At the config boundary (`ReadConfig`, `FromConfig`, `FromEnv`) the text is parsed into typed `Limits`, a bad value fails before any backend is opened, and the values are merged into the DSN query, so the config file, the DSN and the environment all reach a backend the same way. At the backend boundary each factory reads `Limits` with `LimitsFromQuery` and acts on it. The root package never imports a backend.

The in-memory backend keeps its map and adds, only when a limit is set, two index slices (every entry, and the entries that have a TTL), a running byte count, and a per-entry access tick and counter. A write that does not fit evicts under the same write lock that already guards the map. `Get` still takes only the read lock: it updates the tick and counter with atomics. With `max_memory: 0` none of this exists, which keeps the unlimited path as it was. Without that setting, the default limit makes it exist.

## Development

### Tests

```
go test -race -coverpkg=./... -cover ./...                   # unit tests, 100% coverage
docker compose up -d redis && go test -tags integration ./redis/tests   # against the redis container on 127.0.0.1:6381
docker compose up -d valkey && go test -tags integration ./valkey/tests   # against the valkey container on 127.0.0.1:6380
docker compose up -d memcached && go test -tags integration ./memcached/tests   # against the memcached container on 127.0.0.1:11211
MEMCACHED_TEST_FLUSH=1 go test -tags integration ./memcached/tests   # same, when the memcached server already holds data (see below)
```

The valkey tests connect with password `user` and use database 1, which they flush before and after the run, so data in other databases is left alone. Both new packages also run the shared `cachetest` contract, and its TTL cases sleep for real.

Memcached has no databases, so the memcached tests flush the whole server before and after the run. To protect data they do not own, they first count the live items on `127.0.0.1:11211` and refuse to run if there are any, unless `MEMCACHED_TEST_FLUSH=1` is set. On an empty server (a fresh `memcached` container) the variable is not needed. If the server holds data, the tests need `MEMCACHED_TEST_FLUSH=1` to run, and it will be wiped. Run them only against the compose container.

Redis and Valkey run against miniredis, and Memcached against an in-process fake server, so the unit tests need no Docker. `-coverpkg=./...` counts the shared `cachetest` package, which the backends exercise.

`go.mod` is vendored locally (`vendor/` is not committed). Run `go mod vendor` after changing dependencies.

### Docker compose services

`docker-compose.yaml` starts a real server for each backend that needs one. `docker compose up -d` starts all of them; the unit tests above do not need any.

| Service | Image | Host port → container port | Authentication | Settings for this module |
|---|---|---|---|---|
| `redis` | `redis:latest` | `6381` → `6379` | `--requirepass user` | the integration tests connect to `127.0.0.1:6381` as user `default` with password `user` |
| `valkey` | `valkey/valkey:latest` | `6380` → `6379` | `--requirepass user` | `VALKEY_ADDR=127.0.0.1:6380 VALKEY_PASSWORD=user`, or the DSN `valkey://:user@127.0.0.1:6380/0` |
| `memcached` | `memcached:latest` | `11211` → `11211` | none | `MEMCACHED_ADDRS=127.0.0.1:11211`, or the DSN `memcached://127.0.0.1:11211` |
| `redis-ui` | `redis/redisinsight:latest` | `5540` → `5540` | n/a | RedisInsight web UI. It reaches `redis` with `RI_REDIS_HOST=redis`, `RI_REDIS_PORT=6379`, `RI_REDIS_USERNAME=default` and `RI_REDIS_PASSWORD=user` |

- **Why `redis` is on host port 6381.** Host port 6379 is held by Colima's SSH forwarder for another running container, so the `redis` service is published on host port 6381 and container port 6379. Inside the compose network `redis` is still on 6379, which is why `redis-ui` uses `RI_REDIS_PORT=6379`. The Redis integration test uses `127.0.0.1:6381` for this reason.
- **Why `valkey` is on host port 6380.** The container listens on 6379, and the host port is 6380, next to `redis` on 6381.
- **`memcached`** has no authentication. 11211 is the default the memcached backend uses.
- **`inmemory`** runs inside the Go process, so it has no container.

### Benchmarks

[Benchmark.md](Benchmark.md) reports a five-round comparison of the backends: method, environment, one table per operation, and a summary. To run one round against the compose services:

```
docker compose up -d redis valkey memcached
go test -tags integration -p 1 -run '^$' -bench . -benchmem -count=1 ./...   # one round; repeat for more rounds
```

The memcached benchmarks flush the whole server, with the same guard as the memcached tests above.
