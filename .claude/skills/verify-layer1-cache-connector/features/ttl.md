# Expiry (TTL)

A caller can give an entry a lifetime. After it passes, Get returns `cache.ErrNotFound`. A ttl of zero or less means the entry never expires.

## Sub-features

- `ttl-live` An entry with a 2 second ttl is readable right after Set.
- `ttl-expire` The same entry returns `ErrNotFound` after 3.2 seconds.
- `ttl-none` A value set with ttl 0 is still readable (covered by the binary-value check).

## How to get to it (user POV)

- `c.Set(ctx, key, value, 2*time.Second)` then `c.Get`.

## Driving it with verify.sh

Preconditions: baseline from the README.

- **Expiry.** `verify.sh drive`. The `backend inmemory` section ends with `Get right after Set with ttl 2s` showing `got "soon"` and `Get after the ttl has passed` showing `cache: key not found`.

## Gotchas

- `inmemory` expires an entry on read and sweeps expired entries in the background. The driver checks only the read path. The exhaustive check of the ttl rule is the `formal-verify-ttl` skill.
- The wait adds about 3.2 seconds to a run.
