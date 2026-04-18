<!-- TODO: add project logo once branding is finalized -->
<p align="center">
  <img src="assets/logo.svg" alt="go-circuit-breaker" width="200">
</p>

<p align="center">
  <em>A generic circuit breaker for Go.</em>
</p>

<p align="center">
  <a href="#features">Features</a> ·
  <a href="#quick-start">Quick Start</a> ·
  <a href="#development">Development</a> ·
  <a href="#license">License</a>
</p>

---

## What is go-circuit-breaker?

`go-circuit-breaker` is a circuit breaker library for Go, designed and maintained by Loa. It exists so the behavior, API, and feature set remain under our control rather than inherited from a third-party dependency.

## Features

_Under active design. Features will be documented here as they land._

## Quick Start

```bash
go get github.com/loaapp/go-circuit-breaker
```

```go
import circuitbreaker "github.com/loaapp/go-circuit-breaker"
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
