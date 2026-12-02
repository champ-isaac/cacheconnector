# Choosing a backend

A program picks its backend by name at start-up, from a config file, a DSN or the environment. Importing a backend package registers it. This module has one, `inmemory`. Other modules register more backends into the same registry.

## Sub-features

- `reg-list` `cache.Backends()` lists the registered schemes, sorted. With only `inmemory` imported the list is `inmemory`.
- `reg-file` `cache.FromFile` opens the backend a YAML file names; `Config.DriverName()` returns its name.
- `reg-unknown` An unknown scheme is an error that lists the registered backends.
- `reg-mismatch` A `driver` and a `url` whose schemes disagree is an error.
- `reg-default` An empty `Config` opens `inmemory`.
- `reg-typo` An unknown key in the YAML file is an error that does not echo the file.
- `reg-env` `FromEnv` with `CACHE_BACKEND=inmemory` opens `inmemory`.

## How to get to it (user POV)

- `cache.FromFile(ctx, "cache.yaml")`, `cache.Open(ctx, dsn)`, `cache.FromConfig(ctx, cfg)`, `cache.FromEnv(ctx)`.

## Driving it with verify.sh

Preconditions: baseline from the README.

- **Registry section.** `verify.sh drive`. The `registry` section of the transcript shows six `[PASS]` lines, each with the list or error the caller got, such as `(registered: inmemory)`.
- **Config files.** `inmemory.yaml` in the evidence directory is the file the backend was opened from.

## Gotchas

- Backends that live in other modules are not verified here. A change to `Register` or `WithTLS` must also be checked against the module that registers them.
- The mismatch check uses a `driver` of `inmemory` and a `url` of `other://...`. It fails before any backend opens.
