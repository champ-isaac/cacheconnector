# Changelog

All notable changes to this project are documented in this file.

The format is based on [Keep a Changelog](https://keepachangelog.com/en/1.1.0/).

## [1.0.0]

### Added

- A project skill, `formal-verify-ttl` (`.claude/skills/formal-verify-ttl`), checks the TTL promise on the real code. It tries every case in a stated bound for `memcached` expiry and for the `inmemory` client. It also checks that `inmemory.WithCleanupInterval` never leaves the interval at zero or less (the guard from [#19](https://github.com/champ-isaac/layer1-cache-connector/pull/19)), and that the background janitor sweeps and stops on `Close`. Added in [#18](https://github.com/champ-isaac/layer1-cache-connector/pull/18), synced with `develop` in [#22](https://github.com/champ-isaac/layer1-cache-connector/pull/22), and extended to the cleanup interval in [#23](https://github.com/champ-isaac/layer1-cache-connector/pull/23). Run it with `.claude/skills/formal-verify-ttl/scripts/verify.sh check`. It is repo tooling, so no change is needed in calling code.
- Memory limits and eviction policies. `cache.Config` gains `max_memory` and `eviction_policy`, also readable from the DSN (`?max_memory=64mb&eviction_policy=allkeys-lru`) and from `CACHE_MAX_MEMORY` and `CACHE_EVICTION_POLICY`. The eight Redis policies are supported: `noeviction`, `allkeys-lru`, `allkeys-lfu`, `allkeys-random`, `volatile-lru`, `volatile-lfu`, `volatile-random` and `volatile-ttl`. The default policy is `allkeys-lru` when the 256 MB default limit is in effect in the `inmemory` factory, so a full cache keeps accepting writes. With a `max_memory` you set and no policy the policy is `noeviction`. A policy you set is never replaced. A write that cannot fit returns an error that satisfies `errors.Is(err, cache.ErrOutOfMemory)`.
  - **Behaviour change.** An `inmemory` cache opened through the factory (`cache.Open`, `FromFile`, `FromConfig`, `FromEnv`) with no `max_memory` now has a default limit of 256 MB (268,435,456 bytes, the same as `max_memory: 256mb`), where it used to be unlimited. `max_memory: 0` still means unlimited. A program can change the default before it opens a cache with `cache.SetDefaultMaxMemory(n)`, and read it with `cache.DefaultMaxMemory()`. Redis, Valkey and Memcached are not given a default limit, and `inmemory.New()` stays unlimited unless you pass `inmemory.WithMaxMemory`.
  - A `volatile-*` policy only evicts keys that have a TTL. If no key has one, the write is rejected with `cache.ErrOutOfMemory`. It does not fall back to the matching `allkeys-*` policy.
  - `inmemory` enforces the limit itself (`inmemory.WithMaxMemory`, `inmemory.WithEvictionPolicy`, `Client.TrySet`). `Client.Set` keeps its signature and drops the error.
  - `redis` and `valkey` apply the limit to the server with `CONFIG SET` at connect time, which is server wide and lasts until the server restarts. `redis.WithMaxMemory` and `redis.WithEvictionPolicy` are the options for code that does not use a DSN. The server's `OOM command not allowed` reply is returned as `cache.ErrOutOfMemory`.
  - `memcached` returns an error when `max_memory` or `eviction_policy` is set, because it can only change them with the `-m` and `-M` start-up flags.
  - The YAML error for an unknown key now lists `max_memory` and `eviction_policy` as accepted keys.
- Generic helpers `cache.SetJSON` and `cache.GetJSON` (`json.go`) store a value as JSON through the `Cache` interface, so a struct, map or slice no longer needs its own `json.Marshal` and `json.Unmarshal` around `Set` and `Get`. `SetJSON(ctx, c, key, v, ttl)` marshals `v` with `encoding/json` and calls `c.Set` with the `ttl`. If the value cannot be encoded it returns the error and does not call `Set`. `GetJSON[T](ctx, c, key)` calls `c.Get` and unmarshals the bytes into a `T`. A miss is still `cache.ErrNotFound`, and bytes that are not valid JSON for `T` return the decode error and the zero value. They work the same on every backend. Added in [#35](https://github.com/champ-isaac/layer1-cache-connector/pull/35). The `Cache` interface and the backends are not changed, so no change is needed in calling code.

### Changed

- **Breaking.** Five exported identifiers are renamed in [#16](https://github.com/champ-isaac/layer1-cache-connector/pull/16) (`2602fd9`). The old names are removed, with no deprecated aliases, so code that uses them stops compiling until it switches to the new name. Behavior is unchanged.
  - `redis.WithEnableTls` → `redis.WithEnableTLS`. Replace the option name in your `redis.New(...)` calls.
  - `(*redis.Client).FlushDb` → `(*redis.Client).FlushDB`. Replace the method name at each call site.
  - `(*redis.Client).SMember` → `(*redis.Client).SMembers`. Replace the method name at each call site. It still wraps the Redis `SMEMBERS` command.
  - `(*redis.Client).HGetAllNScan` → `(*redis.Client).HGetAllScan`. Replace the method name at each call site.
  - `cache.Config.Resolved` → `cache.Config.DriverName`. Replace the method name, including on an embedded config such as `cfg.Cache.DriverName()`.
- The test `TestResolved` in `cache_test.go` is renamed to `TestDriverName` in [#16](https://github.com/champ-isaac/layer1-cache-connector/pull/16) (`2602fd9`), to follow the `Config.DriverName` rename above. It is a test, not exported API, so no change is needed in calling code.
- Requires Go 1.26.0 or newer. The `go` directive in `go.mod` was `go 1.26` and is now `go 1.26.0`, because `github.com/redis/go-redis/v9` v9.24.1 (updated from v9.18.0 in [#44](https://github.com/champ-isaac/layer1-cache-connector/pull/44)) and `golang.org/x/sys` v0.50.0 both declare `go 1.26.0`. Every released Go 1.26 toolchain meets it. A project whose `go.mod` says `go 1.26` has that line raised to `go 1.26.0` by `go get` or `go mod tidy`. No change is needed in calling code.

### Fixed

- `inmemory.WithCleanupInterval(0)` no longer crashes the process. A zero or negative interval made the background janitor call `time.NewTicker` with a non-positive duration, which panics on a goroutine the caller cannot recover from. The option now ignores a non-positive value and the default of one minute stays. Fixed in [#19](https://github.com/champ-isaac/layer1-cache-connector/pull/19). No change is needed in calling code.

[1.0.0]: https://github.com/champ-isaac/layer1-cache-connector/releases/tag/v1.0.0
