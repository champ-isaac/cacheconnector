---
name: formal-verify-ttl
description: Exhaustively checks the TTL promise of layer1-cache-connector, that a value stored with a positive ttl lives exactly that long and a value stored with ttl 0 or less never expires. Also checks that the inmemory cleanup interval can never be zero or negative, and that the background janitor sweeps and stops. Also checks the inmemory write under a memory limit, setLimited with its eviction policies and its reclaim of expired keys. Covers memcached.expiration and the inmemory Client (Set, TrySet, Get, Delete, sweep, WithCleanupInterval, janitor, Close, setLimited). Use after any change to memcached/client.go, inmemory/client.go, inmemory/evict.go, or how a ttl is passed to a backend, and before trusting a green unit test on expiry.
sync-commit: cd38cf82159caf72e49d8ebe00bf3018c6306058
---

# Formal check of the layer1-cache-connector TTL promise

## The promise and the harm

**Promise.** `Set(ctx, key, value, ttl)` with `ttl > 0` makes the value disappear when the ttl ends, rounded up to a whole second on memcached. With `ttl <= 0` the value never expires. This is the promise of a cache with no memory limit. With `inmemory.WithMaxMemory` a value can also disappear early or never be stored. Check 6 covers that path.

**Harm if broken.** A value that should expire lives forever, so users get stale sessions, tokens or prices. Or a value expires at once or early, so the cache never hits and the database takes the load. Neither shows up as an error.

`/verify-layer1-cache-connector` tests one 2 second ttl end to end. It never tries a ttl over 30 days, a sub-second ttl, a ttl past the year 2038, or a long run of Set, wait and sweep steps. This skill covers those.

## Tool and why

Plain `go test`, run on the real code through `go test -overlay`. `check` and `mutants` copy nothing into the repo and edit no product file. `fuzz` is the one exception: `go test -fuzz` needs the check file inside the package, so it copies `expiration_test.go` to `memcached/zz_formal_test.go` for the run and removes it on exit. A hard kill can leave that file behind, so delete it and never commit it.

- No formal verifier for Go is practical to install here. Gobra needs a separate Viper toolchain and annotations in the product code. A TLA+ model would be a hand-made copy of the code, and this promise is not about event order.
- So the check enumerates every case in a stated bound and compares the real code with a short independent spec. Inside the bound it covers every case. Outside it, it proves nothing.

## Run it

From the repo root:

```
.claude/skills/formal-verify-ttl/scripts/verify.sh check      # about 20 s, run on every change to a covered file
.claude/skills/formal-verify-ttl/scripts/verify.sh mutants    # about 2 min 15 s, proves the check can fail
.claude/skills/formal-verify-ttl/scripts/verify.sh fuzz 60s   # optional random search beyond the bound
.claude/skills/formal-verify-ttl/scripts/verify.sh drift      # which covered files changed since the sync commit
```

`check` prints `ok` for `memcached`, then `ok` for `inmemory` twice, when everything holds. The second `inmemory` line is check 5, which is built only under `go test -race` and so needs cgo and a C compiler. Any other output is a failure, and a missing compiler shows as a build error, not as a skipped check. Read it as below.

## What is checked

There are six checks. 1 and 2 cover the TTL promise. 3 and 4 cover the background cleanup that keeps memory bounded. 5 covers the locking between the cleanup and callers. 6 covers the write path under a memory limit.

**1. `memcached.expiration(ttl, now) int32`, in `memcached/client.go`.** The spec models what a memcached server does with the number: 0 is never, 1 to 2592000 (30 days) is seconds from now, anything bigger is a unix timestamp, and the value must fit an int32. For each case the check works out the moment memcached would drop the entry and compares it with `now + ceil(ttl)`.

- Rules checked: a ttl of 0 or less gives 0. A positive ttl never gives 0. The drop time equals `now + ceil(ttl)` exactly. A ttl so long that the timestamp would pass `MaxInt32` (19 Jan 2038) is cut to `MaxInt32`.
- Bound: every whole second from -5 to 3,000,000 (35 days), each with the extra amounts 0, 1 ns, 500 ms and 999,999,999 ns. That is repeated for seven clock values from 1970 to just before 2038. Plus +/-100 seconds around each switch point (30 days, the `MaxInt32` ceiling, 2^32, the largest ttl a Duration can hold), plus a coarse sweep up to the largest ttl, plus `MinInt64` and `MaxInt64`. About 84 million cases.
- Assumption: the clock is before 19 Jan 2038. See Known limits.

**2. `inmemory.Client`, in `inmemory/client.go`.** Every sequence of up to 6 operations over 13 operations: `Set` with ttl 0, 1s, 2s or -1s on one of two keys, `Delete` on one of two keys, advance the clock 1s or 2s, and run `sweep`. That is 5.2 million sequences. After every step, `Get` on both keys must match a plain reference: live until the ttl ends, never expired, never lost. After a `sweep`, no expired entry may stay in memory. The client is built with `New` and no `WithMaxMemory`, so nothing is evicted. `Set` calls `TrySet`, and the `ttl > 0` line that turns a ttl into a deadline, which the mutants patch, is in `TrySet`.

**3. The cleanup interval, `inmemory.WithCleanupInterval` and `New`, in `inmemory/client.go`.** The janitor calls `time.NewTicker(c.interval)`, which panics on an interval of zero or less, and the panic kills the whole process. The check applies every sequence of up to 3 `WithCleanupInterval` options over 13 durations (`MinInt64`, -1h, -1s, -1ns, 0, 1ns, 1s, 1h, `MaxInt64` and others). After each one the interval must equal the last positive value given, or the one minute default, and must never be zero or negative. It also starts `New()` and a real client for each of 11 durations, waits 50 ms so a crashing janitor would show, then checks `Set`, `Get` and `Close` still work. This is the guard added in #19 (`cd83051`).

**4. The janitor loop and `Close`, in `inmemory/client.go`.** A client with a 2 ms interval and a fake clock holds one entry that expires, one that has not, and one that never expires. Within 5 seconds the janitor must remove the expired one and only that one. Then the check stalls the janitor in the middle of a sweep, by making the fake clock block, and 8 callers run `Close` at once. While the janitor is stalled, none of them may return: a `Close` that does not wait for the janitor (`<-c.done` removed) returns at once and fails here. After the janitor is released, all 8 must return within 5 seconds, and the janitor goroutine must have stopped. The 8 callers also catch a missing `stopOnce`, which would close the stop channel twice and panic. Unlike checks 1 to 3, this one depends on real time, so it uses wide limits. If it fails on a loaded machine, rerun it once before suspecting a bug.

**5. `Get`, `Set` and `sweep` at the same time, in `inmemory/client.go`.** This check runs under `go test -race`, because a locking mistake in `sweep` is a data race, and the race detector reports it whenever the accesses overlap, where a plain run would see it only by luck. One goroutine runs `sweep` in a loop. 4 readers call `Get` on keys that never expire and on keys that expire, and 3 writers call `Set` and move the fake clock on, so `sweep` always has expired keys to delete. A key that never expires must always be found with its value, and a value that is found must be the one stored. After the goroutines stop, one more `sweep` must leave every never-expiring key and no expired key. The janitor stays idle (an interval of one hour), so the only `sweep` calls are the loop's. It takes about 0.5 s.

**6. `TrySet` under a memory limit, `setLimited` in `inmemory/evict.go`.** The client has a limit of 134 bytes and 2 keys of 2 bytes. An entry costs `len(key)+len(value)+64`, so a small value (1 byte) costs 67 and two of them fill the limit, and a big value (68 bytes) costs 134 and fills it alone. The check runs every sequence of up to 5 operations over 16 operations: `TrySet` of a small or big value with ttl 0, 1s or 2s on one of two keys, `Delete` on one of two keys, advance the clock 1s, and `sweep`. That is about 1.1 million sequences for each of three policies, one for each way a policy treats a key: `noeviction`, `allkeys-lru` and `volatile-lru`. After every step the check holds the code to a short spec:

- A write is accepted exactly when it fits once every key the policy may evict is gone. With `noeviction` that is no key, so it must fit next to every other live key. With `allkeys-lru` it is every key, so it is always accepted. With `volatile-lru` only keys with a ttl, so it must fit next to the other live keys with no ttl. A rejected write returns an error that wraps `cache.ErrOutOfMemory`, and a live key already there keeps its old value. Expired keys never count against a write, because a write that would otherwise be rejected removes them first.
- A key that is found must be live and hold the last value stored. A live key may be missing only when a write on the other key evicted it, and never under `noeviction`, never a key with no ttl under `volatile-lru`, and never the key being written.
- The bookkeeping must agree with the data: the byte count equals the sum of the entry sizes and never passes the limit, and the list of all keys and the list of keys with a ttl hold exactly the right entries at the right places. After a `sweep`, no expired entry stays in memory.
- The spec does not depend on the rank of a policy. It does not check which key a policy picks, only that it picks one it may. With 2 keys every key is a candidate, so the sampling of 5 candidates never leaves a key out. The check also builds a new limiter for each sequence, so the reclaim bound starts from its initial value.

## Reading a result

- **A counterexample from check 1** names the ttl, the clock, and when memcached would drop the entry against when it should. Check it by hand, then fix `expiration` or, if the promise changed on purpose, change `problem` in `checks/memcached/expiration_test.go`.
- **A failure from check 3 or 4** names the interval or the step. A `panic: non-positive interval for NewTicker` means the janitor was started with a bad interval, which is the #19 regression.
- **A failure from check 5** is `WARNING: DATA RACE` with two stacks, or a message that names a key and the wrong value. In a race report, a write in `sweep` against a read in `Get` means `sweep` deletes under a read lock, or does not lock at all. That is the mutant "sweep takes only a read lock".
- **A counterexample from check 2** is the shortest operation list the search finds at that length, for example `set(ttl=1s)(k0), tick1s: Get(k0) = "v0", true but the entry should be gone`. Replay it in a unit test.
- **A counterexample from check 6** names the policy and the shortest operation list, for example `noeviction: after set(k1, big, ttl=1s), tick1s, set(k0, small, ttl=0s): TrySet(k0) = ... full ..., but it fits once the keys the policy may evict are gone`, which is an expired key that was not reclaimed. A message about the lists or the byte count means the bookkeeping of `setLimited` or `unlink` broke. Replay it in a unit test with `WithMaxMemory(134)` and the same policy.
- **A bug in the check itself** is a real possibility. Before changing product code, ask whether the spec in `problem` or `compare` says what the doc says. Do not loosen the spec just to get a pass.
- `STALE`, `BROKEN` or `MISSED` from `mutants` mean the check no longer proves what it did. `STALE` means a covered line was reworded, so update the pattern in `scripts/verify.sh`. `MISSED` means a deliberate break got through, so the check has a hole.

## Coverage record

| Check | Code it describes |
| --- | --- |
| `checks/memcached/expiration_test.go` | `memcached/client.go`: `expiration`, `maxRelativeTTL`, and the ttl argument of `Client.Set` |
| `checks/inmemory/lifetime_test.go` | `inmemory/client.go`: `Client.Set`, `TrySet` (its no-limit branch), `Get`, `Delete`, `sweep`, `entry.expired` |
| `checks/inmemory/cleanup_test.go` | `inmemory/client.go`: `WithCleanupInterval`, `New` (the default interval), `janitor`, `Close` |
| `checks/inmemory/concurrent_test.go` (built only under `-race`) | `inmemory/client.go`: the locking in `Get`, `Set` and `sweep` (`Client.mu`), on a client with no limit |
| `checks/inmemory/limited_test.go` | `inmemory/evict.go`: `setLimited`, `reclaimExpired`, `limiter.victim` (through its scope), `limiter.unlink`; and `TrySet`, `Get`, `Delete` and `sweep` with a limit |

`inmemory/cache.go` is covered by reading, not by a check. The adapter's `Set` passes the ttl to `Client.TrySet` and returns its error, which wraps `cache.ErrOutOfMemory` when a memory limit is set and the write does not fit. Its `factory` rejects a `cleanup_interval` of zero or less before it reaches `WithCleanupInterval`, and passes `max_memory` and `eviction_policy` to `WithMaxMemory` and `WithEvictionPolicy`. Only the repo's unit tests cover those paths. `redis/cache.go` clamps a negative ttl to 0 and hands the rest to go-redis, so it is not covered.

**sync-commit** (the line in the frontmatter) is the commit at which the check was confirmed to describe the covered files. `verify.sh drift` lists covered files that changed after it. When it lists any, re-read the changed code against the table above, update the check or the mutants if needed, run `check` and `mutants`, and only then move `sync-commit` forward to the current commit. Never move it first.

## Known limits

- **After 19 Jan 2038** the memcached ttl is a 32-bit number, so `expiration` returns `MaxInt32` for every ttl over 30 days, a time already in the past. Those entries would expire at once. The check assumes a clock before that date and does not test it. Nothing today is affected.
- **Not covered:** the redis and valkey server side, memcached's own handling of the number, clock differences between this machine and the memcached server (an absolute timestamp for a ttl over 30 days shifts by the difference), concurrent callers beyond check 5 (that check runs `Get`, `Set` and `sweep` together on one client, but not `Delete`, and not `Close` against them), and exact janitor timing (check 4 uses wide limits and does not bound how often the janitor runs), and the `cleanup_interval` DSN parameter.
- **A cache with a memory limit is covered by check 6 only in part.** The check uses one thread, 2 keys, 3 policies and one clock step of 1s. It does not run the other five policies (`allkeys-lfu`, `allkeys-random`, `volatile-lfu`, `volatile-random` and `volatile-ttl`), which differ only in which key they pick and which no check looks at, nor the sampling of 5 candidates once the cache holds more than 5 keys, the default 256 MB limit through `cache.Open`, or `Get`, `TrySet` and `sweep` together on a limited client. The repo's unit tests in `inmemory/evict_test.go` cover the ranks and the sampling. An early loss under a policy is intended (README, "Memory limits and eviction", and the `TrySet` doc comment), so it is not a bug.
- **`Get` also writes when a limit is set.** It updates the entry's access tick and count with atomics under the read lock. Check 5 runs with no limit and check 6 uses one thread, so neither exercises that.
- A pass is a pass inside the bounds above, not a proof for every input.
