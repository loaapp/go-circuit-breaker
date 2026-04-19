<!-- TODO: add project logo once branding is finalized -->
<p align="center">
  <img src="assets/logo.svg" alt="ice" width="200">
</p>

<p align="center">
  <em>Composable reliability primitives for Go.</em>
</p>

<p align="center">
  <a href="#features">Features</a> ·
  <a href="#quick-start">Quick Start</a> ·
  <a href="#development">Development</a> ·
  <a href="#license">License</a>
</p>

---

## What is ice?

`ice` is a set of composable reliability primitives for Go — retries, circuit breakers, bulkheads, fallbacks, and timeouts — that wrap risky operations. Designed and maintained by Loa so the behavior, API, and feature set stay under our control rather than inherited from a third-party dependency.

The name is a nod to ICE (Intrusion Countermeasures Electronics) from William Gibson's Sprawl trilogy: the defensive software wrapping valuable systems.

## Features

_Under active design. Components will be documented as they land._

Planned primitives, composable in any order:

- **Retry** — re-run transient failures with configurable backoff
- **Breaker** — trip open under sustained failure, reject fast
- **Bulkhead** — cap concurrency, reject fast when saturated
- **Fallback** — substitute a safe response or alternate path
- **Timeout** — bound latency per call

## Quick Start

```bash
go get github.com/loaapp/ice
```

```go
import "github.com/loaapp/ice"
```

## Development

```bash
# Prerequisites: Go 1.26+

# Test
go test ./...

# Vet
go vet ./...
```

## License

MIT — see [LICENSE.md](LICENSE.md).

---

<p align="center">
  Part of the <a href="https://github.com/loaapp">Loa</a> project.
</p>
