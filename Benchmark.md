# Cache backend benchmarks

This report compares the basic read and write operations of the `cache.Cache` interface (`cache.go`) on four backends: in-memory, Memcached, Redis and Valkey. A fifth series runs Memcached with a larger connection pool. It measures the client library plus one loopback round trip to a container. It is not a capacity test of the servers or of a whole service.

Numbers are in **ns/op** (nanoseconds per operation; 1,000,000 ns = 1 ms), **B/op** (bytes allocated per call) and **allocs/op** (allocations per call). Each figure is the **median of five rounds**, with the min–max across the rounds beside it.

## Summary

- **In-memory is far faster on every operation.** Its median is about 64× lower than the fastest network backend's at the smallest gap (`SetParallel/1KiB`) and about 69,000× lower at the largest (`Ping`), and its range does not overlap any other backend's on any operation. This is not a like-for-like comparison: the network backends include a round trip of about 0.15–0.21 ms (the raw p50) through the local port forwarder (see Environment), and in-memory is per process, so it cannot be shared between replicas.
- **Memcached was fastest on all ten operations, and Redis and Valkey are close to each other.** Memcached's min–max range does not overlap Redis's on any of the ten operations, or Valkey's on nine of them (`GetHit/64B` overlaps). Redis and Valkey overlap on nine of ten (`GetHit/1KiB` is the exception, where Valkey is faster: 202 against 214 µs). On the sequential operations the best and worst of the three medians differ by 13–23%, and on the two parallel cases by 40% and 48%. The coefficient of variation across rounds is 1–13% for the network series. The 2026-11-23 run found the three not distinguishable, with ranges wide enough to overlap everywhere, so the two runs disagree on this point. This run does not show whether the server or the client library causes the gap, and it did not look into that.
- **Memcached differs in allocations per call.** Its median allocs/op is lower than both Redis's and Valkey's on all ten operations, and its B/op is lower on nine of ten. On `GetHit/64KiB` it is 73,935 B against 73,928 B, 7 B more. For example, `GetMiss` is 1 allocation and 17 B on Memcached against 26 allocations and 448 B on Redis and Valkey, and `Set/64B` is 4 allocations and 101 B against 9 and 288 B. Redis and Valkey have the same allocs/op on every operation. For the sequential operations these counts are far steadier between rounds than the timings (see Results).
- **Treat the absolute network timings with care.** The network `Ping` medians are 0.17–0.21 ms, against a raw p50 of 0.15–0.21 ms through the same port forwarder with no Go client, so almost all of a `Ping` is the round trip. The raw floor moved by up to 28% at the median between the start and the end of the run, and the one-minute load average was 2.97–5.17 at the start of the rounds (see Conditions).

- **Memory limits and eviction (added 2026-11-29, re-run 2026-11-30, in-memory only).** There are two paths, measured separately on the current code. Without a limit (`inmemory.New()` with no `WithMaxMemory`, or `max_memory: 0`) the in-memory backend is as fast as before: allocations are identical, `SetParallel` is 18–20% faster in all three comparisons and `GetMiss` 3.8% faster (0.4 ns), and three other cases were 2–4% slower in one run that a repeat did not confirm. Through `cache.Open` with no configuration the cache now has the default 256 MB limit and the `allkeys-lru` policy, and that path is not as fast as `max_memory: 0`: `Set/64B` is 6% slower, `SetParallel` 23% slower and `GetHitParallel` 9% slower, with no significant change on the other seven cases and identical allocations. With a limit, a write that evicts costs about 259–280 ns at 64 B values and 1,024 entries, and the slowest policy is 8% above the fastest in speed, and they differ by up to 5.6 points in hit rate. Expired keys that the sweep has not removed yet are reclaimed before a write is rejected, and a guard skips needless scans, so the rejected path shows no measurable cost (+1.9%, p=0.24). See [Memory limits and eviction](#memory-limits-and-eviction). The network series above are from the current tree and were not run before the change.

- **Container memory limit (added 2026-11-30, network backends).** The memory limit on the server containers (from 256 to 4,096 MB) made no measurable latency difference. In all 24 series (p50 and p99 for three operations on Memcached, Redis, Valkey and the in-memory control), the 7-round min–max ranges of every limit overlap one another, so no limit is named best. The containers used at most 16.7 MiB, at most 6.5% of the smallest limit, and 96–99% of a call is the round trip. The sweep ran in the same VM and on the same day as the rounds above, with a round trip of about 172–186 µs. See [Container memory limit and latency](#container-memory-limit-and-latency).

## Environment

| Item | Value |
|---|---|
| Date | 2026-11-30, 22:46:16–22:53:10 local time (UTC−6), the five rounds. The times come from the driver's log. |
| Machine | Apple M5 Max, 18 cores, 64 GiB RAM, arm64 |
| OS | macOS 27.2.1 (build 26B8132) |
| Go | go1.26.0 `darwin/amd64`, GOMAXPROCS 18. The toolchain is x86_64 on an arm64 Mac, so the test binaries ran translated by Rosetta (the benchmark header prints `cpu: VirtualApple @ 2.50GHz`). Absolute times are for that setup |
| Servers | Redis 8.12.0, Valkey 9.2.0 and Memcached 1.6.45, started from `docker-compose.yaml` (`redis:latest`, `valkey/valkey:latest`, `memcached:latest`). The images are `linux/amd64`, so inside the arm64 VM the servers also run translated (a container reports `VirtualApple @ 2.50GHz`) |
| Where the servers run | Colima 0.10.3 (macOS Virtualization.framework, aarch64), Docker client 29.10.1 and engine 29.5.2, in an Ubuntu 24.04.4 VM (kernel 6.8.0-117-generic) with 2 CPUs and 1.914 GiB of memory. The VM had 4 GiB on 2026-11-23, so it was resized since the first run. Only the three benchmark containers were running when checked before the run |
| How the client reaches them | Host ports 6380 (Valkey), 6381 (Redis) and 11211 (Memcached) are all listened on by one `ssh` process, Colima's port forwarder. Every network call goes through it. |

## Method

- **Operations.** One shared benchmark suite, `cachetest.Bench` in `cachetest/bench.go`, runs ten cases against every backend through the `cache.Cache` interface: `Ping`, `Get` of a missing key, `Get` of an existing key at 64 B, 1 KiB and 64 KiB, `Set` at the same three sizes, and a parallel `Get` and `Set` at 1 KiB (16 callers, `b.RunParallel`).
- **Workload.** Each case rotates over 128 keys, so it does not hammer one key. Existing-key reads are preloaded. `Set` uses a ttl of one hour. The keys a case wrote are deleted afterwards. Every case opens its own client. Redis and Valkey connect when the client is created, and `Ping` and the cases that preload keys make untimed calls before timing starts. `GetMiss` and the `Set` cases make none, so on Memcached, which connects on the first call, the first connection's setup is inside the timed loop.
- **Correctness.** Every `Get` hit checks the length and the first byte of the value, and the sequential cases also check the last byte. `GetMiss` checks for `ErrNotFound`, and the sequential `Set` cases read a value back after the timed loop. A test in `cachetest/bench_test.go` confirms that the `Get`-hit checks and the sequential `Set` checks fail on a cache that truncates values.
- **Backends.** In-memory runs in the benchmark process. Redis is `127.0.0.1:6381`, database 0, and Valkey is `valkey://127.0.0.1:6380/1`; both use the client's default pool (10 connections, 3 kept idle) and the same client code. Memcached is `127.0.0.1:11211` with the client's default of 2 idle connections per server and a 2 s timeout. The fifth series, `memcached (16 idle)`, is the same with 16 idle connections, as many as the parallel cases have callers.
- **Rounds.** Five rounds ran one after another. Each round was a separate `go test -tags integration -p 1 -run '^$' -bench 'BenchmarkCache' -benchmem -count=1 ./...` over all backends (the 2026-11-23 run used `-bench .`, but `BenchmarkEvict` did not exist yet, and it has its own section), in the order in-memory, Memcached, Redis, Valkey, with Go's default benchtime of 1 s per case. `-p 1` stops Go from running packages in parallel, and `-tags integration` includes the real-server benchmarks. Running every backend in each round, instead of five runs of one backend in a row, spreads any drift in the machine across backends.
- **Server state.** Memcached held no items when checked just before the run started, and Valkey database 1 was empty. The Valkey and Memcached test setups flush Valkey database 1 and the whole Memcached server before and after the run. Redis database 0 holds other keys (1,650 of them before and after the run); the benchmark only deletes its own.
- **Statistics.** For each backend and operation, the median, the min–max, and the coefficient of variation (CV: the population standard deviation divided by the mean, in percent) across the five rounds. The numbers were aggregated by generator scripts that are not part of the repository; every table in this report is a script's output, pasted unchanged. In this report, two backends count as different only if their min–max ranges do not overlap.

## Conditions during the run

The runner waited up to 300 s for the one-minute load average to fall below 3 before starting. It waited 140 s and started at a load average of 2.97. The load averages at the start of the rounds were 2.97–5.17 on a machine with 18 cores, and they rose through the run. The benchmark, the servers and the VM add to the load average, so part of that load is the run itself. The busiest process at the start of a round was not the Virtualization.framework VM process this time (the table names it for each round).

| Round | Start | End | Load average at start (1 / 5 / 15 min) | Load average at end | Busiest process at start (CPU) | Speed index |
|---:|---|---|---|---|---|---:|
| 1 | 22:46:16 | 22:47:41 | 2.97 / 3.37 / 3.19 | 4.58 / 3.68 / 3.31 | WindowServer, 10.4% | 1.03 |
| 2 | 22:47:41 | 22:49:05 | 4.58 / 3.68 / 3.31 | 4.88 / 4.03 / 3.48 | com.apple.WebKit, 40.9% | 1.01 |
| 3 | 22:49:05 | 22:50:27 | 4.88 / 4.03 / 3.48 | 4.89 / 4.18 / 3.58 | kernel_task, 12.3% | 1.00 |
| 4 | 22:50:27 | 22:51:49 | 4.89 / 4.18 / 3.58 | 5.17 / 4.39 / 3.71 | com.apple.WebKit, 10.3% | 1.00 |
| 5 | 22:51:49 | 22:53:10 | 5.17 / 4.39 / 3.71 | 6.03 / 4.81 / 3.93 | com.apple.WebKit, 16.2% | 1.00 |

The speed index is, for each round, the median over the 40 network series of that round's ns/op divided by the series' own median across the rounds. Above 1.00 means slower than usual. In-memory series are left out.

Round 1 was the slowest (index 1.03) and the other four are within 0.7% of usual. Round 1 also had the lowest load at its start (2.97), so load does not explain it. A warm-up effect would look the same, and the data cannot separate the two. At 3% it is small against the gaps between backends below.

**Raw TCP round-trip floor.** Before the first round and after the last, a small script sent 400 requests on one TCP connection to each server (`version` for Memcached, `PING` for Redis and Valkey) with no Go client involved. It went through the same port forwarder. All 2,400 requests got the expected reply.

| Server | p50 before | p50 after | Change in p50 | p99 before | p99 after | min before | min after |
|---|---:|---:|---:|---:|---:|---:|---:|
| memcached | 209 µs | 150 µs | -28% | 416 µs | 182 µs | 141 µs | 118 µs |
| valkey | 192 µs | 171 µs | -11% | 335 µs | 308 µs | 151 µs | 148 µs |
| redis | 179 µs | 170 µs | -5% | 269 µs | 317 µs | 144 µs | 144 µs |

The floor was not measured in each round, only at the two ends. It moved by up to 28% at the median and by up to 2.3× at p99 between the two measurements, so the floor itself is not steady. For comparison, on a single operation the best and worst of the three backends' medians differ by 13–48% in the results below.

## Results

Each table has one row per backend. The five per-round values are in round order (round 1 to round 5), so the variation is visible. The rows are in the order in-memory, Memcached, Redis, Valkey, Memcached with 16 idle connections.

### Ping

One round trip to the server; the cheapest call there is.

| Backend | Median ns/op | Min–max | CV % | Per round, 1–5 (ns/op) | B/op | allocs/op | Iterations per run (median) |
|---|---:|---:|---:|---|---:|---:|---:|
| inmemory | 2.6 | 2.1–3.1 | 15 | 3.1 / 2.1 / 2.1 / 2.6 / 2.7 | 0 | 0 | 466,576,666 |
| memcached | 178,745 | 171,145–181,476 | 2 | 171,145 / 179,310 / 176,022 / 181,476 / 178,745 | 16 | 1 | 6,351 |
| redis | 208,826 | 195,854–235,250 | 7 | 235,250 / 216,204 / 195,854 / 200,968 / 208,826 | 172 | 6 | 5,949 |
| valkey | 191,046 | 187,441–206,962 | 4 | 206,962 / 187,441 / 192,073 / 191,046 / 189,049 | 172 | 6 | 5,916 |
| memcached (16 idle) | 173,353 | 171,231–181,425 | 2 | 173,353 / 171,231 / 173,088 / 181,425 / 178,278 | 16 | 1 | 7,010 |

### Get of a missing key (`GetMiss`)

The key does not exist, so the call returns `ErrNotFound`.

| Backend | Median ns/op | Min–max | CV % | Per round, 1–5 (ns/op) | B/op | allocs/op | Iterations per run (median) |
|---|---:|---:|---:|---|---:|---:|---:|
| inmemory | 11.4 | 11.0–11.9 | 3 | 11.0 / 11.2 / 11.4 / 11.4 / 11.9 | 0 | 0 | 100,000,000 |
| memcached | 175,457 | 170,217–176,766 | 2 | 175,457 / 176,766 / 171,250 / 170,217 / 175,663 | 17 | 1 | 6,633 |
| redis | 215,190 | 207,739–222,593 | 2 | 222,593 / 215,190 / 211,531 / 218,870 / 207,739 | 448 | 26 | 5,510 |
| valkey | 196,907 | 193,869–213,114 | 4 | 213,114 / 193,869 / 207,451 / 194,377 / 196,907 | 448 | 26 | 6,084 |
| memcached (16 idle) | 179,619 | 166,835–205,839 | 7 | 179,619 / 191,426 / 176,464 / 205,839 / 166,835 | 17 | 1 | 6,878 |

### Get hit, 64 B value (`GetHit/64B`)

| Backend | Median ns/op | Min–max | CV % | Per round, 1–5 (ns/op) | B/op | allocs/op | Iterations per run (median) |
|---|---:|---:|---:|---|---:|---:|---:|
| inmemory | 83.5 | 77.8–84.2 | 3 | 77.8 / 82.6 / 83.8 / 83.5 / 84.2 | 64 | 1 | 14,040,780 |
| memcached | 181,879 | 170,519–192,599 | 4 | 181,879 / 192,599 / 170,519 / 181,378 / 182,984 | 208 | 4 | 6,825 |
| redis | 210,907 | 204,589–217,351 | 2 | 208,822 / 204,589 / 216,986 / 210,907 / 217,351 | 280 | 7 | 5,899 |
| valkey | 199,095 | 187,832–208,395 | 3 | 208,395 / 199,095 / 199,496 / 195,154 / 187,832 | 280 | 7 | 6,105 |
| memcached (16 idle) | 183,036 | 173,446–201,012 | 5 | 177,976 / 186,638 / 183,036 / 201,012 / 173,446 | 224 | 4 | 6,123 |

### Get hit, 1 KiB value (`GetHit/1KiB`)

| Backend | Median ns/op | Min–max | CV % | Per round, 1–5 (ns/op) | B/op | allocs/op | Iterations per run (median) |
|---|---:|---:|---:|---|---:|---:|---:|
| inmemory | 191 | 186–197 | 2 | 196 / 191 / 197 / 186 / 188 | 1,024 | 1 | 6,077,449 |
| memcached | 183,059 | 171,622–186,891 | 3 | 183,059 / 186,891 / 177,301 / 171,622 / 186,531 | 1,295 (1,280–1,296) | 4 | 6,614 |
| redis | 213,699 | 210,379–234,089 | 4 | 234,089 / 211,255 / 217,563 / 210,379 / 213,699 | 1,352 | 7 | 5,716 |
| valkey | 201,840 | 197,984–204,495 | 1 | 202,000 / 199,699 / 197,984 / 201,840 / 204,495 | 1,352 | 7 | 5,834 |
| memcached (16 idle) | 182,319 | 170,403–208,829 | 7 | 178,234 / 186,559 / 208,829 / 182,319 / 170,403 | 1,296 | 4 | 6,742 |

### Get hit, 64 KiB value (`GetHit/64KiB`)

| Backend | Median ns/op | Min–max | CV % | Per round, 1–5 (ns/op) | B/op | allocs/op | Iterations per run (median) |
|---|---:|---:|---:|---|---:|---:|---:|
| inmemory | 3,559 | 3,424–3,711 | 3 | 3,711 / 3,601 / 3,518 / 3,559 / 3,424 | 65,536 | 1 | 333,314 |
| memcached | 335,992 | 331,042–358,675 | 3 | 331,042 / 340,042 / 335,992 / 358,675 / 335,797 | 73,935 (73,935–73,937) | 4 | 3,415 |
| redis | 384,215 | 375,840–474,096 | 9 | 474,096 / 386,503 / 375,840 / 384,215 / 380,217 | 73,928 | 7 | 3,166 |
| valkey | 366,846 | 358,997–376,849 | 2 | 376,849 / 370,698 / 363,466 / 366,846 / 358,997 | 73,928 | 7 | 3,499 |
| memcached (16 idle) | 350,376 | 329,516–390,087 | 6 | 350,376 / 390,087 / 370,772 / 337,512 / 329,516 | 73,938 (73,938–73,939) | 4 | 3,596 |

### Set, 64 B value (`Set/64B`)

The ttl is one hour.

| Backend | Median ns/op | Min–max | CV % | Per round, 1–5 (ns/op) | B/op | allocs/op | Iterations per run (median) |
|---|---:|---:|---:|---|---:|---:|---:|
| inmemory | 75.9 | 72.2–76.8 | 2 | 72.2 / 75.9 / 76.8 / 74.5 / 76.0 | 64 | 1 | 16,094,222 |
| memcached | 180,092 | 179,136–187,261 | 2 | 180,092 / 181,568 / 187,261 / 179,136 / 179,404 | 101 | 4 | 6,700 |
| redis | 214,416 | 203,802–238,472 | 5 | 238,472 / 212,228 / 214,416 / 203,802 / 215,629 | 288 | 9 | 5,640 |
| valkey | 198,433 | 194,289–206,939 | 2 | 206,939 / 198,433 / 202,158 / 194,289 / 197,205 | 288 | 9 | 5,862 |
| memcached (16 idle) | 183,435 | 171,051–206,169 | 7 | 196,578 / 206,169 / 173,933 / 183,435 / 171,051 | 101 (101–102) | 4 | 6,170 |

### Set, 1 KiB value (`Set/1KiB`)

The ttl is one hour.

| Backend | Median ns/op | Min–max | CV % | Per round, 1–5 (ns/op) | B/op | allocs/op | Iterations per run (median) |
|---|---:|---:|---:|---|---:|---:|---:|
| inmemory | 192 | 183–194 | 2 | 194 / 187 / 183 / 192 / 193 | 1,024 | 1 | 6,441,560 |
| memcached | 179,069 | 172,728–189,357 | 3 | 179,069 / 181,388 / 189,357 / 172,728 / 176,288 | 113 | 5 | 6,507 |
| redis | 213,455 | 202,046–224,383 | 4 | 224,383 / 202,046 / 213,455 / 202,560 / 214,471 | 288 | 9 | 5,504 |
| valkey | 201,406 | 190,670–205,508 | 3 | 205,508 / 205,227 / 197,094 / 190,670 / 201,406 | 288 | 9 | 6,177 |
| memcached (16 idle) | 181,060 | 170,516–189,635 | 3 | 189,635 / 182,863 / 179,082 / 181,060 / 170,516 | 113 | 5 | 6,835 |

### Set, 64 KiB value (`Set/64KiB`)

The ttl is one hour.

| Backend | Median ns/op | Min–max | CV % | Per round, 1–5 (ns/op) | B/op | allocs/op | Iterations per run (median) |
|---|---:|---:|---:|---|---:|---:|---:|
| inmemory | 3,187 | 3,116–3,320 | 2 | 3,320 / 3,202 / 3,140 / 3,187 / 3,116 | 65,536 | 1 | 365,218 |
| memcached | 300,698 | 287,280–319,308 | 4 | 311,479 / 319,308 / 300,698 / 300,208 / 287,280 | 114 | 5 | 3,889 |
| redis | 338,981 | 333,296–355,815 | 2 | 338,981 / 337,895 / 333,296 / 343,229 / 355,815 | 288 | 9 | 3,588 |
| valkey | 337,000 | 322,881–358,079 | 4 | 358,079 / 330,644 / 322,881 / 342,041 / 337,000 | 288 | 9 | 3,633 |
| memcached (16 idle) | 295,723 | 287,322–317,157 | 4 | 308,740 / 295,723 / 287,322 / 294,908 / 317,157 | 114 | 5 | 4,081 |

### Get hit, 1 KiB value, 16 parallel callers (`GetHitParallel/1KiB`)

Here ns/op is the time per operation across all 16 callers (the inverse of throughput), not the latency of one call.

| Backend | Median ns/op | Min–max | CV % | Per round, 1–5 (ns/op) | B/op | allocs/op | Iterations per run (median) |
|---|---:|---:|---:|---|---:|---:|---:|
| inmemory | 231 | 213–238 | 4 | 232 / 238 / 231 / 213 / 225 | 1,024 | 1 | 5,568,134 |
| memcached | 26,134 | 24,007–28,949 | 6 | 25,089 / 28,949 / 26,134 / 26,324 / 24,007 | 1,358 (1,353–1,361) | 4 | 45,762 |
| redis | 36,585 | 36,273–37,463 | 1 | 37,460 / 37,463 / 36,585 / 36,550 / 36,273 | 1,370 (1,370–1,372) | 7 | 32,001 |
| valkey | 36,250 | 34,715–37,688 | 3 | 37,688 / 34,715 / 36,250 / 34,904 / 36,494 | 1,369 (1,369–1,371) | 7 | 33,936 |
| memcached (16 idle) | 24,567 | 23,101–30,878 | 11 | 30,878 / 24,567 / 23,101 / 24,557 / 27,928 | 1,318 (1,316–1,318) | 4 | 49,454 |

### Set, 1 KiB value, 16 parallel callers (`SetParallel/1KiB`)

The ttl is one hour. Here ns/op is the time per operation across all 16 callers, not the latency of one call.

| Backend | Median ns/op | Min–max | CV % | Per round, 1–5 (ns/op) | B/op | allocs/op | Iterations per run (median) |
|---|---:|---:|---:|---|---:|---:|---:|
| inmemory | 393 | 385–399 | 1 | 393 / 394 / 399 / 387 / 385 | 1,024 | 1 | 2,975,168 |
| memcached | 25,183 | 24,205–27,916 | 5 | 24,490 / 27,916 / 26,687 / 25,183 / 24,205 | 243 (235–247) | 5 | 45,235 |
| redis | 37,232 | 36,561–39,964 | 3 | 39,964 / 36,561 / 37,775 / 36,680 / 37,232 | 303 (302–304) | 9 | 32,566 |
| valkey | 37,151 | 35,185–43,002 | 7 | 43,002 / 37,753 / 35,988 / 35,185 / 37,151 | 302 (302–305) | 9 | 34,129 |
| memcached (16 idle) | 24,831 | 23,733–33,127 | 13 | 33,127 / 24,183 / 24,831 / 23,733 / 26,397 | 116 (115–117) | 5 | 46,977 |

## Reading the results

**In-memory against the fastest network backend** (median of the fastest of Memcached, Redis and Valkey, divided by in-memory's median, rounded to two significant figures):

| Operation | Fastest network median (ns/op) | In-memory median (ns/op) | Ratio |
|---|---:|---:|---:|
| Ping | 178,745 (memcached) | 2.6 | about 69,000× |
| Get of a missing key | 175,457 (memcached) | 11.4 | about 15,000× |
| Get hit, 64 B value | 181,879 (memcached) | 83.5 | about 2,200× |
| Get hit, 1 KiB value | 183,059 (memcached) | 191 | about 960× |
| Get hit, 64 KiB value | 335,992 (memcached) | 3,559 | about 94× |
| Set, 64 B value | 180,092 (memcached) | 75.9 | about 2,400× |
| Set, 1 KiB value | 179,069 (memcached) | 192 | about 930× |
| Set, 64 KiB value | 300,698 (memcached) | 3,187 | about 94× |
| Get hit, 1 KiB value, 16 parallel callers | 26,134 (memcached) | 231 | about 110× |
| Set, 1 KiB value, 16 parallel callers | 25,183 (memcached) | 393 | about 64× |

**Allocations per call** (median B/op and allocs/op, written `B / allocs`). A range in brackets means the value varied across rounds:

| Operation | inmemory | memcached | redis | valkey | memcached (16 idle) |
|---|---:|---:|---:|---:|---:|
| Ping | 0 / 0 | 16 / 1 | 172 / 6 | 172 / 6 | 16 / 1 |
| Get of a missing key | 0 / 0 | 17 / 1 | 448 / 26 | 448 / 26 | 17 / 1 |
| Get hit, 64 B value | 64 / 1 | 208 / 4 | 280 / 7 | 280 / 7 | 224 / 4 |
| Get hit, 1 KiB value | 1,024 / 1 | 1,295 (1,280–1,296) / 4 | 1,352 / 7 | 1,352 / 7 | 1,296 / 4 |
| Get hit, 64 KiB value | 65,536 / 1 | 73,935 (73,935–73,937) / 4 | 73,928 / 7 | 73,928 / 7 | 73,938 (73,938–73,939) / 4 |
| Set, 64 B value | 64 / 1 | 101 / 4 | 288 / 9 | 288 / 9 | 101 (101–102) / 4 |
| Set, 1 KiB value | 1,024 / 1 | 113 / 5 | 288 / 9 | 288 / 9 | 113 / 5 |
| Set, 64 KiB value | 65,536 / 1 | 114 / 5 | 288 / 9 | 288 / 9 | 114 / 5 |
| Get hit, 1 KiB value, 16 parallel callers | 1,024 / 1 | 1,358 (1,353–1,361) / 4 | 1,370 (1,370–1,372) / 7 | 1,369 (1,369–1,371) / 7 | 1,318 (1,316–1,318) / 4 |
| Set, 1 KiB value, 16 parallel callers | 1,024 / 1 | 243 (235–247) / 5 | 303 (302–304) / 9 | 302 (302–305) / 9 | 116 (115–117) / 5 |

For the sequential operations, B/op varied by at most 16 B across the rounds and allocs/op did not vary. The parallel operations varied more, by up to 12 B in B/op for the network backends (4.9% of that series' median). For the sequential operations, latency varied much more than allocations: the CV of the network timings is 1–9%.

**Memcached with 2 against 16 idle connections.** On every operation the two series' ranges overlap, so the run shows no latency difference between them. In the parallel `Set` case the larger pool allocated fewer bytes per call (116 B, against 243 B for the default) and the same number of allocations (5). This report did not look into why.

## Memory limits and eviction

Added 2026-11-29, re-run on 2026-11-30. This section covers only the in-memory backend. It ran on the same machine and day as the tables above, but with no network, so its numbers are in-process timings. The in-memory rows above come from the same build as the "current tree" columns here, with a 1 s benchtime against 300 ms.

### Environment and method

| Item | Value |
|---|---|
| Machine | Apple M5 Max, 18 cores, 64 GiB RAM, macOS 27.2.1 |
| Go | go1.26.0 `darwin/amd64`, GOMAXPROCS 18. The toolchain is x86_64 on an arm64 Mac, so the test binaries ran translated by Rosetta (the benchmark header prints `cpu: VirtualApple @ 2.50GHz`). Absolute times are for that setup |
| Code compared | `develop` at `7337e48` (before the feature), the branch at `537a56a` (the first version of the feature) and the current tree at `27953ba`. Between `4fb7913` and `27953ba` the only non-test files changed in `inmemory/` are `cache.go` and `evict.go` (the default limit and policy, and the expired-key reclaim, merged in #31). `inmemory/client.go`, the file behind the unlimited path, is identical in `537a56a` and `27953ba`. Each binary was built with `go test -c ./inmemory` from a `git archive` copy of its commit, outside the working tree |
| Load | `uptime` one-minute load average at the start of each batch: 1.43, 2.66, 2.83, 2.89, 2.26, 2.60, 2.72 (current tree against `develop`, `537a56a` against `develop`, default path, eviction, control, repeat, reclaim). Each batch waited, up to 300 s, for the load to fall below 3. The machine was in normal use, and the control below shows how much noise is left |

- **Unlimited path, before and after.** The existing `BenchmarkCache` suite (the ten cases above) ran 6 times on each build, `-benchtime=300ms`, interleaved in the order A B B A A B B A A B B A, so drift in machine load falls on both sides. Medians and the p-values come from `benchstat` (Mann-Whitney U, n=6 per side). The `develop` against current tree comparison ran twice, and `develop` against `537a56a` once.
- **Control.** The `7337e48` binary ran on both sides in the same interleaved order, so any difference there is noise. 0 of 10 cases came out significant, and the largest gap between two medians was 3.6%.
- **Eviction.** A new `BenchmarkEvict` (`inmemory/evict_bench_test.go`) runs every policy with a limit of 1,024 entries of 64 B values (key space of 4,096, four times the capacity), 5 rounds, `-benchtime=300ms`. `Set` stores keys in a repeating sequence, so almost every write must make room. `Mixed` is 90% `Get` and 10% `Set` over a Zipf distribution (s=1.1) of the same 4,096 keys, with a fixed seed, and reports `hit%` (the share of reads that found the key) and `err%` (the share of writes rejected with `ErrOutOfMemory`). Each volatile policy runs twice: every key written with a one hour TTL, and no key written with a TTL (`SetNoTTL`, `MixedNoTTL`). Every read is checked against the value that was stored, and the cache's byte count and indexes are checked after each run.

### The unlimited path did not get slower

Develop at `7337e48` against the current tree at `27953ba` (the first run, and a repeat of the same comparison):

| Case | develop ns/op (median) | current tree ns/op (median) | Change | Repeat run |
|---|---|---|---|---|
| Ping | 2.819 | 2.109 | none significant (p=0.699). Noise is ±72% and ±169% at this size | none significant (p=0.240). Noise is ±76% and ±44% at this size |
| GetMiss | 11.45 | 11.01 | 3.8% faster (p=0.041) | 3.8% faster (p=0.002) |
| GetHit/64B | 83.23 | 80.92 | none significant (p=0.180) | none significant (p=0.240) |
| GetHit/1KiB | 195.2 | 198.8 | none significant (p=0.333) | none significant (p=0.848) |
| GetHit/64KiB | 3,492 | 3,566 | 2.1% slower (p=0.002) | none significant (p=0.818) |
| Set/64B | 73.56 | 73.67 | none significant (p=0.818) | none significant (p=0.485) |
| Set/1KiB | 184.0 | 191.8 | 4.2% slower (p=0.009) | none significant (p=0.589) |
| Set/64KiB | 3,232 | 3,316 | 2.6% slower (p=0.026) | none significant (p=0.082) |
| GetHitParallel/1KiB | 217.6 | 220.6 | none significant (p=0.818) | none significant (p=0.132) |
| SetParallel/1KiB | 502.0 | 407.4 | 18.9% faster (p=0.009) | 17.6% faster (p=0.002) |

Two changes appeared in both runs. `SetParallel` is 18.9% and 17.6% faster, and `GetMiss` is 3.8% faster in both (about 0.4 ns of 11.4 ns). `GetHit/64KiB` (+2.1%), `Set/1KiB` (+4.2%), `Set/64KiB` (+2.6%) came out slower in the first run only and did not repeat (p=0.82, 0.59 and 0.08 in the repeat), so I read them as noise. The control, with the same binary on both sides, flagged none of ten cases:

| Case | A ns/op (median) | B ns/op (median) | Change |
|---|---|---|---|
| Ping | 2.327 | 2.375 | none significant (p=0.699). Noise is ±35% and ±52% at this size |
| GetMiss | 11.42 | 11.41 | none significant (p=0.554) |
| GetHit/64B | 81.25 | 82.61 | none significant (p=0.093) |
| GetHit/1KiB | 191.1 | 194.3 | none significant (p=0.240) |
| GetHit/64KiB | 3,484 | 3,500 | none significant (p=0.818) |
| Set/64B | 71.47 | 72.08 | none significant (p=0.165) |
| Set/1KiB | 183.9 | 181.6 | none significant (p=0.132) |
| Set/64KiB | 3,266 | 3,243 | none significant (p=0.589) |
| GetHitParallel/1KiB | 214.9 | 222.7 | none significant (p=0.132) |
| SetParallel/1KiB | 479.4 | 484.4 | none significant (p=0.310) |

Develop at `7337e48` against the first version of the feature at `537a56a`:

| Case | develop ns/op (median) | branch ns/op (median) | Change |
|---|---|---|---|
| Ping | 2.887 | 2.338 | none significant (p=0.065). Noise is ±43% and ±10% at this size |
| GetMiss | 11.45 | 11.03 | 3.7% faster (p=0.002) |
| GetHit/64B | 84.00 | 81.42 | none significant (p=0.093) |
| GetHit/1KiB | 188.8 | 187.2 | none significant (p=0.331) |
| GetHit/64KiB | 3,442 | 3,415 | none significant (p=0.260) |
| Set/64B | 73.64 | 73.93 | none significant (p=0.818) |
| Set/1KiB | 179.1 | 182.6 | none significant (p=0.065) |
| Set/64KiB | 3,152 | 3,141 | none significant (p=1.000) |
| GetHitParallel/1KiB | 212.4 | 223.3 | 5.1% slower (p=0.009) |
| SetParallel/1KiB | 487.6 | 391.1 | 19.8% faster (p=0.002) |

This comparison flagged `GetMiss` (3.7% faster), `SetParallel` (19.8% faster) and `GetHitParallel/1KiB` (5.1% slower). The first two match the other comparisons. `GetHitParallel` did not come out in either run against the current tree.

B/op and allocs/op are identical on all ten cases in every comparison (0 allocations for `Ping` and `GetMiss`, 1 for the others).

`SetParallel` rewrites keys that are already stored. In a CPU profile of both builds taken on 2026-11-29 and not repeated, about 85–90% of the samples are goroutines sleeping and waking on the write lock, so this case measures lock contention. A shorter time inside the lock is consistent with the 18–20% gain: an overwrite is now a lookup and two field writes, where it was a full map assignment. I did not isolate that cause. The result is not a regression either way.

### The default path through `cache.Open`

`inmemory.New()` stays unlimited, but a cache opened with no configuration (`cache.Open(ctx, "inmemory:")`, or a config with no `max_memory`) now has the default 256 MB limit and the `allkeys-lru` policy. That path was compared with `cache.Open(ctx, "inmemory:?max_memory=0")` on the same build, using the same ten cases, 6 runs each, interleaved in the order N D D N N D D N N D D N.

| Case | `max_memory=0` ns/op (median) | default limit ns/op (median) | Change |
|---|---|---|---|
| Ping | 2.428 | 2.583 | none significant (p=0.937). Noise is ±29% and ±138% at this size |
| GetMiss | 11.07 | 11.04 | none significant (p=0.974). Noise is ±47% and ±27% at this size |
| GetHit/64B | 80.50 | 80.88 | none significant (p=0.485) |
| GetHit/1KiB | 192.1 | 187.6 | none significant (p=0.394) |
| GetHit/64KiB | 3,556 | 3,406 | none significant (p=0.065) |
| Set/64B | 73.06 | 77.48 | 6.0% slower (p=0.002) |
| Set/1KiB | 185.9 | 185.6 | none significant (p=0.937) |
| Set/64KiB | 3,230 | 3,212 | none significant (p=0.937) |
| GetHitParallel/1KiB | 220.4 | 240.4 | 9.0% slower (p=0.002) |
| SetParallel/1KiB | 397.6 | 487.6 | 22.6% slower (p=0.002) |

B/op and allocs/op are identical on all ten cases in every run.

The writes pay for the limiter: each new key is added to the index slices and the byte count is kept, and an overwrite also updates the entry's size and access tick under the write lock. That is an inference from the code, not a profile. The sequential reads show no significant change. The parallel read case shows a cost, 9.0% (p=0.002); on 2026-11-29 it was 7.7%, not significant at p=0.061. It is consistent with every `Get` under `allkeys-lru` updating a shared access counter, but that is also an inference from the code. For scale, the default path's `SetParallel` median (488 ns) is close to the `develop` median before this feature (478–502 ns across the four batches above). Those come from separate batches and were not tested against each other.

The comparison used a throwaway benchmark that opens the DSN in an environment variable and passes it to `cachetest.Bench`. It is not in the repository.

### Cost of each policy with a limit

Writes that evict, every key with a TTL (median of 5 rounds on the current tree, min–max in brackets). On 2026-11-29 the same cases measured 275–305 ns for `Set` and 63–64 ns for `Mixed`, which is 4–9% above the numbers below. The two batches were not interleaved and the load differed, so I read the gap as drift and not as a code effect:

| Policy | `Set` ns/op | `Mixed` ns/op | `Mixed` hit% | `Set` err% | `Mixed` err% |
|---|---|---|---|---:|---:|
| allkeys-lfu | 280 (278–281) | 61.2 (60.8–63.4) | 87.8 | 0.0 | 0.0 |
| allkeys-lru | 276 (274–278) | 61.3 (60.5–62.5) | 86.7 | 0.0 | 0.0 |
| allkeys-random | 262 (256–267) | 60.7 (60.2–63.0) | 82.2 | 0.0 | 0.0 |
| volatile-lfu | 278 (272–283) | 61.4 (61.0–63.4) | 87.8 | 0.0 | 0.0 |
| volatile-lru | 276 (271–279) | 61.5 (60.5–62.7) | 86.7 | 0.0 | 0.0 |
| volatile-random | 259 (258–264) | 60.6 (60.4–62.0) | 82.2 | 0.0 | 0.0 |
| volatile-ttl | 280 (278–282) | 61.3 (60.3–63.4) | 85.0 | 0.0 | 0.0 |

No write was rejected in any of these (`err%` 0). The `volatile-*` rows match their `allkeys-*` twins in hit rate (within 0.1 point for `random`, whose sampling is not seeded) and in speed within the noise, as they should when every key has a TTL: keeping the second index of TTL keys costs nothing measurable.

Writes that are rejected (`noeviction`, and each `volatile-*` policy when no key has a TTL):

| Policy and variant | `Set` ns/op | `Set` err% | `Mixed` ns/op | `Mixed` hit% | `Mixed` err% |
|---|---|---:|---|---:|---:|
| noeviction | 206 (205–214) | 75.0 | 53.6 (53.1–54.6) | 45.9 | 54.0 |
| volatile-lfu, no TTL | 173 (171–176) | 75.0 | 50.5 (50.0–51.3) | 45.9 | 54.0 |
| volatile-lru, no TTL | 173 (172–181) | 75.0 | 50.6 (48.7–52.1) | 45.9 | 54.0 |
| volatile-random, no TTL | 171 (170–177) | 75.0 | 50.4 (50.2–53.3) | 45.9 | 54.0 |
| volatile-ttl, no TTL | 172 (171–174) | 75.0 | 50.2 (50.1–51.0) | 45.9 | 54.0 |

### Expired keys and rejected writes

When a write does not fit and no key can be evicted (`noeviction`, or a `volatile-*` policy with nothing to choose from), the cache first removes every expired entry, other than the key being written, and rejects the write only if that frees nothing. Before this, a key that had expired but was not yet swept kept its place and could block writes until the next sweep. The benchmarks above never contain an expired key, so they time only the case where nothing is reclaimed. Reclaiming has no timed case of its own, and the unit tests cover it.

The first version of this scanned every key with a TTL on each rejected write. Measured on 2026-11-29 with 1,024 live TTL keys, the `noeviction` `Set` case went from 206 ns to 1,598 ns (+673%) and `Mixed` from 55 ns to 161 ns. That version no longer exists in git, so those two figures were not measured again. The cache now remembers a lower bound on the earliest expiry and skips the scan until the clock passes it. A write with an earlier expiry lowers the bound, and a stale bound causes an extra scan, never a missed one. On 2026-11-30 the same two cases, with the bound, were measured against `537a56a`, which has no reclaim at all, in 6 interleaved runs each:

| Case | `537a56a` (no reclaim) ns/op (median) | current tree ns/op (median) | Change |
|---|---|---|---|
| noeviction/Set | 198.5 | 202.2 | none significant (p=0.240) |
| noeviction/Mixed | 52.80 | 53.58 | none significant (p=0.240) |

Neither difference is significant, so the bound's cost on the rejected path is not measurable here. The first measurement, on 2026-11-29, found +2.2% (p=0.004) on `Set`. With no TTL key at all there is nothing to scan. The unlimited path does not reach this code.

### Reading these numbers

- **The volatile rule shows up as rejections.** With no TTL on any key, every `volatile-*` policy behaves exactly like `noeviction`: the same 75.0% of `Set` writes and 54.0% of `Mixed` writes are rejected, and the same 45.9% of reads hit. It does not fall back to an `allkeys-*` policy, which would have given the 82–88% hit rates above. Three of four `Set` writes fail because the cache holds 1,024 of 4,096 keys, so only one write in four is for a key that is already stored.
- **A rejected write is faster than an evicting one but not free.** It does no store, yet it takes 171–206 ns, against 74 ns for an overwrite with no limit, because it builds the error message (2–3 allocations). Callers that retry in a loop pay that each time.
- **An evicting write costs about 185–206 ns more than an overwrite.** It samples up to five keys, removes the winner, and stores a new entry (one allocation of about 96 B). That is an inference from comparing this table with `Set/64B` above, not a separate measurement.
- **The policies differ little in speed and more in hit rate.** `random` is about 5–6% faster than `lru` and `lfu` because it compares nothing, and it pays with a hit rate 4.5 to 5.6 points lower. These hit rates come from one Zipf shape, one key-space-to-capacity ratio (4 to 1) and one seed. They show that the policies behave as designed. They do not show which one suits another workload.
- **`lru`, `lfu` and `volatile-ttl` are approximate.** They choose from a sample of five keys, as Redis does, so they can evict a key that is not the exact least recently used, least frequently used, or soonest to expire.

### Not measured

- **The network backends were not measured before and after this change.** The network tables above are from the current tree. Redis and Valkey send two `CONFIG SET` commands once, at connect time, and nothing per operation. The one change on their per-call path is a check on the `Set` error for an out-of-memory reply, which is a nil check when there is no error. That is read from the code, not measured, and the report has no network run of the code before the change to compare with. Memcached refuses the settings and its path is unchanged.
- **No benchmark runs eviction on a real Redis or Valkey,** because the server owns eviction there and this module only sets the policy.
- **Concurrent eviction throughput.** `BenchmarkEvict` is single-threaded. Concurrency with a limit is covered by tests under `-race`, not by a benchmark.

## Container memory limit and latency

Added 2026-11-30. This section asks whether the memory limit on a backend's container (`mem_limit` in `docker-compose.yaml`) changes latency. It is not the library's own `max_memory` limit, which "Memory limits and eviction" covers. Its servers ran in the same VM and on the same day as the rounds above, so the two can be read side by side. The rounds report Go's mean time per call, and this section reports the p50 and p99 of single calls.

**The memory limit made no measurable latency difference.** In all 24 series (four backends, three operations, p50 and p99), the 7-round min–max range of every limit overlaps the range of every other limit. So no limit can be called faster, and this report names no best limit for any backend.

### Environment and method

| Item | Value |
|---|---|
| Date | 2026-11-30, 23:26:20–23:36:51 local time (UTC−6), the seven rounds |
| Machine | Apple M5 Max, 18 cores, 64 GiB RAM, macOS 27.2.1. Go go1.26.0 `darwin/amd64` (translated by Rosetta), one goroutine |
| Servers | Redis 8.12.0, Valkey 9.2.0 and Memcached 1.6.45, the same images as `docker-compose.yaml` |
| Where the servers run | Colima 0.10.3, Docker client 29.10.1 and engine 29.5.2, in an Ubuntu 24.04.4 VM (kernel 6.8.0-117) with 2 CPUs and 1.914 GiB of memory. The VM had 4 GiB on 2026-11-23, so it was resized since the first run. The three servers that `docker-compose.yaml` started were idle in the same VM, next to the scratch containers |
| Load | one-minute load average at the start of rounds 1 to 7: 2.00, 3.04, 3.04, 3.20, 2.90, 2.70, 2.61. The round-speed check below shows the rounds did not drift |

- **Limits.** 256, 512, 1,024, 2,048 and 4,096 MB (Docker reads `256m` as 256 MiB), set as `--memory` and `--memory-swap` on three scratch containers (the same two limits that `mem_limit` and `memswap_limit` set in a compose file): same images and commands as the three server services in `docker-compose.yaml`, no volumes, other names and host ports. `docker compose` was not available on the benchmark machine on this run, so they were started with `docker run`. Every cell started a fresh set of containers, and the harness checked each container's cgroup `memory.max` before timing. A sixth run with no limit was part of the sweep and is left out of the tables. Its range overlaps the ranges of all five limits in every series.
- **Workload.** The same shape as `cachetest.Bench`: 128 rotating keys, 1 KiB values, ttl one hour, run as `GetMiss`, `GetHit/1KiB` and `Set/1KiB`. Calls are sequential. After 300 untimed warm-up calls, 5,000 calls per operation were timed one by one, and p50 and p99 are the nearest-rank values of those 5,000. A bare request on one TCP connection (`PING`, or `version` for Memcached) measured the round trip with no Go client.
- **Rounds.** 7 rounds, each running the six limits in an order rotated by one place from the round before (round 7 repeats round 1's order), so drift in the machine's load falls on every limit. That is 42 cells of 15 series each, 630 in all.
- **Correctness.** Every `Get` hit checked the length and the first and last byte, every miss checked for `ErrNotFound`, and a value was read back after the `Set` cases. The sweep made 2,520,000 timed calls and 315,000 bare round trips with 0 errors. Redis and Valkey used database 15, the harness deleted its own keys, and nothing was flushed.
- **`inmemory` is a control.** It has no container, so the limit cannot apply to it. It ran the same code on the same machine to show how far the figures move when no limit is involved. Its p50 is 0.04 to 0.21 µs, close to the clock's smallest step (about 42 ns), so its figures show clock resolution, not the cache's speed.
- The harness and the commands that started the scratch containers are not in the repository.

### Results

**Get hit, 1 KiB value, p50 in µs** (median of 7 rounds, min–max in brackets):

| Limit | inmemory (control) | memcached | redis | valkey |
|---:|---:|---:|---:|---:|
| 256 MB | 0.17 (0.12–0.17) | 176.8 (169.5–178.5) | 191.2 (182.8–194.9) | 192.3 (190.5–198.8) |
| 512 MB | 0.17 (0.12–0.21) | 171.7 (167.8–177.0) | 189.3 (187.8–193.9) | 192.4 (186.5–198.2) |
| 1024 MB | 0.17 (0.12–0.17) | 170.6 (169.2–177.8) | 190.8 (185.8–194.3) | 195.0 (189.9–198.7) |
| 2048 MB | 0.17 (0.12–0.17) | 171.6 (169.0–176.7) | 186.9 (184.5–193.2) | 193.8 (189.2–198.8) |
| 4096 MB | 0.17 (0.12–0.21) | 172.9 (169.1–177.2) | 192.6 (191.0–194.4) | 197.4 (196.2–198.8) |

**Get hit, 1 KiB value, p99 in µs** (median of 7 rounds, min–max in brackets):

| Limit | inmemory (control) | memcached | redis | valkey |
|---:|---:|---:|---:|---:|
| 256 MB | 2.00 (1.21–2.67) | 240.0 (212.4–325.8) | 287.8 (272.5–344.0) | 319.5 (247.6–363.3) |
| 512 MB | 1.92 (1.25–2.58) | 223.0 (213.4–297.3) | 325.4 (260.9–381.3) | 319.8 (278.4–325.5) |
| 1024 MB | 1.79 (1.25–2.54) | 235.3 (231.1–382.2) | 281.1 (262.8–355.8) | 289.2 (264.8–398.3) |
| 2048 MB | 1.71 (1.29–2.58) | 229.3 (202.7–254.2) | 320.8 (256.7–336.8) | 311.0 (243.1–335.0) |
| 4096 MB | 2.17 (1.29–2.75) | 230.4 (211.0–284.0) | 319.4 (283.2–367.8) | 333.7 (275.9–431.5) |

The other two operations show the same pattern. This table compares, for every series, how far apart the limits are with how much one limit moves between rounds. "Best to worst" is the gap between the lowest and the highest of the five medians. "Typical round-to-round range" is the median over the five limits of (max − min) ÷ median. The last column counts limits whose whole 7-round range lies above the best limit's range.

| Backend | Operation | p50: best to worst limit | p50: typical round-to-round range | p99: best to worst limit | p99: typical round-to-round range | Limits clear of the best limit's range |
|---|---|---:|---:|---:|---:|---:|
| inmemory | GetMiss | 0.0% | 2% | 0.0% | 50% | 0 |
| inmemory | GetHit/1KiB | 0.0% | 25% | 26.9% | 72% | 0 |
| inmemory | Set/1KiB | 0.0% | 25% | 57.7% | 91% | 0 |
| memcached | GetMiss | 4.1% | 6% | 7.9% | 20% | 0 |
| memcached | GetHit/1KiB | 3.6% | 5% | 7.6% | 38% | 0 |
| memcached | Set/1KiB | 2.4% | 5% | 24.0% | 40% | 0 |
| redis | GetMiss | 3.6% | 6% | 16.3% | 32% | 0 |
| redis | GetHit/1KiB | 3.0% | 4% | 15.7% | 26% | 0 |
| redis | Set/1KiB | 2.2% | 5% | 17.9% | 36% | 0 |
| valkey | GetMiss | 3.6% | 4% | 20.8% | 52% | 0 |
| valkey | GetHit/1KiB | 2.6% | 4% | 15.4% | 36% | 0 |
| valkey | Set/1KiB | 3.5% | 5% | 8.0% | 32% | 0 |

**Bare round trip (no Go client), p50 in µs over all 42 cells** (every limit, including the run with no limit, and all 7 rounds):

| Server | p50 over all cells (µs) | min of cell p50s | max of cell p50s |
|---|---:|---:|---:|
| memcached | 172.0 | 163.7 | 174.7 |
| redis | 186.4 | 177.8 | 188.5 |
| valkey | 186.3 | 181.1 | 193.8 |

### Reading these numbers

- **No limit separates from the others.** The last column is 0 in all 24 series, and no pair among the five limits has non-overlapping ranges (0 of 240 pairs, and 0 of 120 against the run with no limit). For the network backends the p50 gap between the best and worst limit is 2.2–4.1%, against a round-to-round range of 4–6%. The p99 gaps are 8–24%, against ranges of 20–52%. The `inmemory` control moves by 0–58% between limits with no limit involved, which is the noise floor of a timer with a 42 ns step.
- **The limit was never reached.** The highest memory use of any container during a cell (cgroup `memory.peak`) was 16.7 MiB for Redis, 14.2 MiB for Valkey and 7.7 MiB for Memcached, at most 6.5% of the smallest limit. A container cap changes behaviour only when usage reaches it, and the container is then killed, not slowed. Redis and Valkey ran with `maxmemory 0`. Memcached's cache size comes from its own `-m` default (64 MB, `limit_maxbytes 67108864`), which `mem_limit` does not change. The 2,048 and 4,096 MB limits are above the VM's 1.914 GiB of memory, so they cannot bind and behave like no limit.
- **The round trip sets the latency.** The median Get-hit p50 against the bare round trip's p50 is 173.2 against 172.0 µs for Memcached, 190.9 against 186.4 µs for Redis and 194.6 against 186.3 µs for Valkey. The client and the server add 0.7–4.5% of a call, which is 1–8 µs for a limit to affect. The bare round trip is 172–186 µs here, against 1.5–1.9 ms on 2026-11-23, so the port forwarder is much faster in this setup.
- **A permutation test agrees.** The limit labels were shuffled within each round 4,000 times (fixed seed), for 30 series: the 24 above and the 6 bare round trip series (p50 and p99 of three servers). The statistic was the gap between the highest and lowest of the five limits' mean values. One series gave p<0.05: Redis `GetHit/1KiB` p50, p=0.043. Chance alone predicts about 1.5 in 30. That series' best-to-worst gap in the table is 3.0%, inside its round-to-round range of 4%, and none of the bare round trip series gave p<0.05, so I read it as noise.
- **The rounds did not drift.** For each round, the median over the network series of that round's p50 divided by the series' median over all rounds was between 0.992 and 1.006, including round 4, which started at the highest load average (3.20). The position of a limit within a round moved p50 by at most 0.4%.

### Not measured

- **A working set near the limit.** Here the working set was 128 keys of 1 KiB, far below every limit. A working set at or above a container's cap would behave differently, because the container can be killed or the server can evict or reject writes. A cap can only add latency or errors there. This sweep did not test that.
- **Other sizes and parallel callers.** Only 1 KiB values (64 B and 64 KiB were not run), one caller and the default pool sizes.
- **Small effects.** With 7 rounds and a round-to-round range of 4–6% at p50, an effect of a few percent cannot be ruled out.
- **Percentiles elsewhere.** This is the only section with p50 and p99. The rest of the report gives the mean, as "Limitations" says.

## Limitations

- **Five rounds only.** The ranges come from five values per series, and a different set of five could give different medians. The "Memory limits and eviction" section uses six runs per side for the before and after comparison and five rounds for the eviction cases. The "Container memory limit and latency" section uses seven rounds.
- **The network path dominates the network timings.** Every call goes through an `ssh` port forwarder. The raw floor through it had a p50 of 150–209 µs and a minimum of 118–151 µs in this run. On 2026-11-23, in a 4 GiB VM, the p50 was 1.5–1.9 ms and the minimum 1.0–1.4 ms, so the floor depends on the setup, and a real network would be different. The results do not show the speed of the servers themselves.
- **The machine was nearly quiet, not idle.** The load average was 2.97–5.17 at the start of each round and reached 6.0 at the end of the last one, partly because the benchmark itself adds to it. The in-memory batches started at 1.4–2.9. The servers shared a 2-CPU VM with no other containers running. The 2026-11-23 run was much noisier (load 4.4–6.5, six other containers in the VM).
- **Mean time per operation, with one exception.** Go benchmarks report an average, not p50, p99 or p99.9, and tail latency matters for a cache. The tables above give no percentiles. Only "Container memory limit and latency" reports p50 and p99, for three operations with one caller and 1 KiB values. No p99.9 was measured anywhere.
- **The parallel cases are not a capacity test.** With 16 callers the three network backends ran 5.4–7.1 times as many operations per second as one caller on the same operation (the ratio of the sequential to the parallel median at 1 KiB), not 16 times. Whether the forwarder, the 2-CPU VM or the server set that limit was not tested.
- **Everything x86_64 runs translated.** The Go test binaries and the server images are x86_64 on an arm64 Mac and an arm64 VM, so both run under Rosetta. The absolute numbers are for that setup, and the ratios between backends could differ on native builds.
- **In-memory is not a like-for-like comparison.** It has no network, and it is per process. Its numbers show the library's own cost, which the network backends add to.
- **One configuration.** One value pattern, three value sizes, one key-set size, one ttl, default pool sizes (apart from the Memcached variant) and one hit ratio per case (all hits or all misses).

## Reproducing

```sh
# memory limits and eviction (in-memory only, no server needed)
go test -run '^$' -bench 'BenchmarkCache|BenchmarkEvict' -benchmem -benchtime=300ms -count=5 ./inmemory

# network backends
docker compose up -d redis valkey memcached
go test -tags integration -p 1 -run '^$' -bench 'BenchmarkCache' -benchmem -count=1 ./...   # one round; repeat for more rounds
```

The Memcached test setup refuses to run if the server already holds items, unless `MEMCACHED_TEST_FLUSH=1` is set, and it flushes the whole server. Run it only against the compose container. The `inmemory` benchmark needs no server and runs without `-tags integration`.

The `develop` against current tree comparisons ran test binaries built with `go test -c ./inmemory` from `git archive` copies of each commit, 6 runs per side interleaved in the order A B B A A B B A A B B A, compared with `benchstat`. The default path comparison used a throwaway benchmark that opens the DSN in an environment variable.

The container memory limit sweep used a throwaway harness and three scratch containers that are not in the repository, so no command here reproduces it. To redo it, start fresh containers of the three server images for each limit with `--memory` and `--memory-swap` set (or `mem_limit` and `memswap_limit` in a copy of `docker-compose.yaml`), check each container's `/sys/fs/cgroup/memory.max`, and time every call on its own to get p50 and p99.

On 2026-11-30 `docker compose` was not available on the benchmark machine: its CLI plugin pointed to a Docker.app that is no longer installed. The network rounds used the three servers that were already running from `docker-compose.yaml`, and the sweep started its scratch containers with `docker run`.
