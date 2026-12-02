---
name: verify-layer1-cache-connector
description: Prove the layer1-cache-connector Go library works the way a consumer uses it. Opens the inmemory backend through the public API (cache.FromFile, Open, FromEnv, Get/Set/Delete/Ping) and captures a transcript. Needs no server and no Docker. Use after changing cache.go, registry.go, limits.go or the inmemory package, or to check a change end to end beyond unit tests.
---

# Verify layer1-cache-connector

Surface: a Go library, no app. "Driving" it means a small consumer program (`driver/main.go`) that imports only the root package and `inmemory`, builds the backend from a YAML config file, and prints what a caller sees. Primary target: `cache.go` (the `Cache` interface) and `registry.go` (Open, FromFile, FromConfig, FromEnv, Backends, Config.DriverName). The only backend in this module is `inmemory`, which runs inside the driver process. The Redis, Valkey and Memcached backends live in the `layer2-cache-connector` module and are verified there.

Fast path, from the repo root:

```
.claude/skills/verify-layer1-cache-connector/scripts/verify.sh all
```

That runs doctor, then drive, and exits non-zero if any check fails. Or step by step with `doctor` and `drive`. Set `RUN_ID=<name>` to name the run; the default is a timestamp, and later steps reuse the last run id.

## Launch

Nothing to launch. There is no server, no container and no port. The first `go run` after a `go.mod` change can be slow while Go builds.

## Doctor

`verify.sh doctor` opens `inmemory` from its YAML file, checks `Config.DriverName()` names the right driver, runs `Ping`, and does one Set/Get/Delete round trip. Run it first when anything looks off.

## Drive

`verify.sh drive` runs `go run ./.claude/skills/verify-layer1-cache-connector/driver -mode drive`. Go runs a directory under `.claude/` only when it is named explicitly, so `go test ./...` and `go vet ./...` never see the driver.

It checks the `registry` section once, then the backend: `Ping`, Get on a missing key (`cache.ErrNotFound`), Set then Get, overwrite, a binary value, a changed returned slice not changing the cache, Delete then Get, Delete of a missing key, an unusual-but-legal key, the empty key, a cancelled context, and a 2 second TTL expiring. Each line is `[PASS|FAIL] what -> what the caller saw`. Per-feature recipes and expected outcomes are in [features/](features/README.md). Read the matching file before changing the driver.

## Evidence

Everything goes to `.claude/verify-evidence/<run-id>/` (git-ignored):

- `transcript.txt`: every check with the value or error the caller got.
- `doctor.txt`: the last doctor run.
- `inmemory.yaml`: the exact config file the backend was opened from.

Proof standards:

- Use only the public API. The driver imports `inmemory` only to register it, never to call its internals.
- A PASS must show the observed value or error, not just "ok".
- A behaviour the docs do not describe is a finding: report it, do not hide it.

## Cleanup

Nothing to stop or remove. The evidence directory is never deleted by cleanup.

## Gotchas

- The TTL check uses 2 seconds, then reads at 3.2 seconds. One run takes about 4 seconds, most of it that wait.
- The driver does not exercise memory limits or eviction (`max_memory`, `eviction_policy`). The unit tests in `inmemory/` and the `formal-verify-ttl` skill cover those. Add a journey here if the config surface for them changes.
