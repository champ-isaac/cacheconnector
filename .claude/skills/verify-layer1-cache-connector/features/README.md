# layer1-cache-connector verification map

The maintained source for verifying what a consumer of layer1-cache-connector sees. Read this index, then the matching feature file.

## Baseline preconditions

- Run from the repo root. Nothing else is needed: `inmemory` runs inside the driver process, so there is no server or Docker.
- `verify.sh doctor` passes.
- Use only keys with the prefix `verify-<run-id>:`.

## Driving conventions

- Use only the public API: `cache.FromFile`, `Open`, `FromConfig`, `FromEnv`, `Backends`, `Config.DriverName`, and the `Cache` methods.
- Open the backend from a YAML config file, the way a deployed program would.
- Compare errors with `errors.Is(err, cache.ErrNotFound)`, never by message.

## Proof and skip reporting

- Each check prints the value or error the caller received.
- Keep `transcript.txt` and `inmemory.yaml` in the run's evidence directory.

## Features

- [Get, Set and Delete](./get-set-delete.md) covers the core read/write/remove paths, the empty key and a cancelled context.
- [Expiry (TTL)](./ttl.md) covers entries that expire and entries that do not.
- [Choosing a backend](./registry.md) covers config files, DSNs, the environment and error messages.

The Redis, Valkey and Memcached backends live in the `layer2-cache-connector` module, which has its own verification.
