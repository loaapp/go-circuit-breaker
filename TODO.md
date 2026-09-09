# LLM Proxy — Resilience Pipeline Implementation Spec

## Purpose

Build the core resilience pipeline for an LLM proxy in Go: composable policies (Fallback, Retry, Bulkhead, Breaker, Timeout) configured declaratively, with per-request decision tracking for cost attribution.

Design goals:
- **Composable** via decorator pattern; each policy implements a single interface.
- **Config-driven**: pipelines declared in YAML, built at startup, hot-reloadable.
- **Single-node now, multi-node ready**: local state is authoritative; propagation is an optional wrapper, not a required dependency.
- **Attribution-first**: every decision is recorded so "why did we spend X on provider Y?" is trivially answerable.

## Vocabulary

| Term | Meaning |
|---|---|
| **Policy** | A composable resilience primitive (Breaker, Retry, Fallback, etc.) that wraps a `next` policy. |
| **Pipeline** | A composed chain of policies terminating in the HTTP call to an LLM provider. |
| **Candidate** | A single (provider, model, api_key, region) tuple — something Fallback can try. |
| **ScopeKey** | The identity of a candidate, used to key breakers and bulkheads. |
| **Gauge** | State tracker for a single circuit breaker instance (one per ScopeKey). |
| **DecisionTrail** | Request-scoped log of all policy decisions and attempts. |

## Core Interfaces

### Policy

```go
type Policy interface {
    Execute(ctx context.Context, req *Request, trail *DecisionTrail) (*Response, error)
}
```

**Rules:**
- `ctx` carries cancellation, deadlines, and cross-cutting concerns (tracing, auth). Never used to smuggle domain state.
- `req` is the input (prompt, model requested, metadata).
- `trail` is the shared output log. Policies call `trail.Append(...)` when they make a noteworthy decision.
- Return value is either `(*Response, nil)` on success or `(nil, error)` on failure. Typed sentinel errors communicate *why* (see Error Taxonomy below).

### ScopeKey

```go
type ScopeKey struct {
    Provider string  // "openai", "anthropic", "bedrock"
    Model    string  // "gpt-5-mini", "claude-sonnet-4-7"
    APIKey   string  // hashed, never raw
    Region   string  // optional; empty string means unscoped
}

func (s ScopeKey) String() string  // stable, for logging / metric labels
func (s ScopeKey) Hash() uint64    // for map keys
```

Scoping is explicit from day one. Every Gauge and Bulkhead is keyed by a ScopeKey.

### Gauge (Circuit Breaker State)

```go
type Status int
const (
    Closed Status = iota
    Open
    HalfOpen
)

type Outcome int
const (
    Success Outcome = iota
    Failure
    Ignored  // don't count toward breaker state (e.g., 400s, bulkhead rejection)
)

type Gauge interface {
    // Hot path — must be allocation-free and fast.
    Allow() bool

    // Hot path — records outcome of an allowed call.
    Record(Outcome)

    // Cold path — introspection for metrics/admin APIs.
    State() State
}

type State struct {
    Status     Status
    FailRate   float64
    OpenedAt   time.Time
    RetryAfter time.Time  // honors provider Retry-After headers
}
```

**Rules:**
- `Allow()` is authoritative and local. It does not consult remote state.
- `Allow()` handles all state transitions itself. Returns `true` for Closed or HalfOpen-with-probe-budget.
- `Record()` feeds observed outcomes into the state machine.
- `State()` is for observability only, never for decision-making.

### GaugeRegistry

```go
type GaugeRegistry interface {
    For(ScopeKey) Gauge
}
```

Lazily constructs one Gauge per ScopeKey. Single-node: in-memory `sync.Map`. Multi-node (later): same interface, different implementation.

## Error Taxonomy

Typed sentinel errors form the vocabulary between policy layers.

```go
var (
    ErrCircuitOpen        = errors.New("circuit breaker open")
    ErrBulkheadFull       = errors.New("bulkhead capacity exceeded")
    ErrRetryExhausted     = errors.New("retry attempts exhausted")
    ErrFallbackExhausted  = errors.New("all fallback candidates exhausted")
    ErrTimeout            = errors.New("policy timeout exceeded")
    ErrBadRequest         = errors.New("client error — will not succeed on retry")
)
```

**Outcome classification (what the Breaker's Gauge should record):**

| Signal | Outcome |
|---|---|
| HTTP 2xx with complete stream | Success |
| HTTP 5xx | Failure |
| HTTP 408, 429 | Failure (also set `RetryAfter` if header present) |
| HTTP 4xx (400, 401, 403, 404, 422) | Ignored |
| Connection error, DNS error, TCP reset | Failure |
| `context.DeadlineExceeded` (from Timeout policy) | Failure |
| `context.Canceled` (caller gave up) | Ignored |
| `ErrBulkheadFull` | Ignored |
| Stream started (200 OK) then dropped mid-token | Failure |

The classifier is a pluggable function on the Breaker:

```go
type Classifier func(*Response, error) Outcome
```

A default classifier implements the table above. Providers with quirks get custom classifiers via config.

**Fallback's "try next candidate" rules:**

| Error | Try next? |
|---|---|
| `ErrCircuitOpen` | yes |
| `ErrBulkheadFull` | yes |
| `ErrRetryExhausted` | yes |
| `ErrBadRequest` | no (won't work elsewhere) |
| `context.Canceled` | no (caller gave up) |
| unknown error | yes |

## Policy Implementations

### Breaker

```go
type Breaker struct {
    registry    GaugeRegistry
    scopeFor    func(*Request) ScopeKey
    classify    Classifier
    next        Policy
}

func (b *Breaker) Execute(ctx context.Context, req *Request, trail *DecisionTrail) (*Response, error) {
    scope := b.scopeFor(req)
    gauge := b.registry.For(scope)

    if !gauge.Allow() {
        trail.Append(Attempt{
            ScopeKey:   scope,
            SkipReason: CircuitOpen,
        })
        return nil, ErrCircuitOpen
    }

    resp, err := b.next.Execute(ctx, req, trail)
    gauge.Record(b.classify(resp, err))
    return resp, err
}
```

**Rules:**
- Silent on allow (successful gating does not append to trail; the inner HTTP policy will record the attempt).
- Loud on deny (appends a `CircuitOpen` skip record).
- Does not retry. Does not fall back. Only gates.

### Bulkhead

```go
type Bulkhead struct {
    registry  BulkheadRegistry
    scopeFor  func(*Request) ScopeKey
    onFull    OnFullMode  // Reject | Wait
    waitFor   time.Duration
    next      Policy
}

// Per-scope semaphore:
type bulkhead struct {
    sem chan struct{}  // buffered channel
}
```

**Rules:**
- Acquire slot before calling `next`. Always release on return (defer).
- `Reject` mode: non-blocking acquire; `ErrBulkheadFull` if unavailable.
- `Wait` mode: bounded blocking acquire with `waitFor` timeout; `ErrBulkheadFull` on timeout.
- `ErrBulkheadFull` maps to `Outcome.Ignored` in the classifier — your capacity is not the provider's fault.

### Retry

```go
type Retry struct {
    maxAttempts int
    backoff     BackoffStrategy  // Exponential, Linear, Constant
    retryOn     func(error) bool
    next        Policy
}
```

**Rules:**
- Retries wrap the same candidate (same Breaker, same Bulkhead). Do not use Retry to try different candidates — that's Fallback's job.
- Respect `Retry-After` when present (either from header parsing in Classifier, or via an error type that carries the duration).
- Honor context cancellation between attempts. Never sleep past a deadline.
- On exhaustion, return `ErrRetryExhausted` wrapping the last underlying error.

### Fallback

```go
type Fallback struct {
    candidates []*Pipeline  // each candidate is a fully-composed inner pipeline
}

func (f *Fallback) Execute(ctx context.Context, req *Request, trail *DecisionTrail) (*Response, error) {
    for _, candidate := range f.candidates {
        resp, err := candidate.Execute(ctx, req, trail)
        if err == nil {
            return resp, nil
        }
        if !shouldTryNext(err) {
            return nil, err
        }
        // continue to next candidate
    }
    return nil, ErrFallbackExhausted
}
```

**Rules:**
- Tries candidates in static priority order. No scoring in v1.
- Each candidate is an independent pipeline (its own Breaker, Bulkhead, Retry). This is why Fallback is the outermost policy — it composes full inner stacks.
- Does not append to trail itself (the inner pipelines record their own attempts and skips). Fallback's selection *causality* is captured by the sequence of Attempts: if attempt N has `SkipReason` set and attempt N+1 succeeded, attempt N+1 was a fallback.

### Timeout

```go
type Timeout struct {
    duration time.Duration
    next     Policy
}

func (t *Timeout) Execute(ctx context.Context, req *Request, trail *DecisionTrail) (*Response, error) {
    ctx, cancel := context.WithTimeout(ctx, t.duration)
    defer cancel()
    return t.next.Execute(ctx, req, trail)
}
```

**Rules:**
- Manipulates `context.Context` (this is the one legitimate use of context modification).
- Downstream HTTP client must honor the context; verify the chosen client does.
- A triggered timeout surfaces as `context.DeadlineExceeded` — the classifier maps this to `Failure`.

### Terminal HTTP Policy

The innermost layer. Actually calls the provider.

```go
type ProviderCall struct {
    client     *http.Client
    adapter    ProviderAdapter  // translates Request → HTTP, parses response
}
```

**Rules:**
- Always appends an `Attempt` to the trail with full cost/token/latency data.
- This is the *only* policy that knows about HTTP specifics.
- Providers are plugged in via a `ProviderAdapter` interface (OpenAI, Anthropic, Bedrock, Vertex...). Adapters handle request translation, response parsing, streaming semantics, and error classification hints.

## DecisionTrail

```go
type DecisionTrail struct {
    RequestID string
    StartedAt time.Time
    mu        sync.Mutex
    attempts  []Attempt
}

func (t *DecisionTrail) Append(a Attempt) {
    t.mu.Lock()
    defer t.mu.Unlock()
    a.SequenceNum = len(t.attempts)
    a.RecordedAt = time.Now()
    t.attempts = append(t.attempts, a)
}

func (t *DecisionTrail) Attempts() []Attempt {
    t.mu.Lock()
    defer t.mu.Unlock()
    out := make([]Attempt, len(t.attempts))
    copy(out, t.attempts)
    return out
}
```

```go
type Attempt struct {
    SequenceNum  int
    RecordedAt   time.Time

    ScopeKey     ScopeKey
    Policy       string  // "breaker", "http", "retry"
    Outcome      Outcome

    // Selection / skip context
    SelectedBy   string       // "priority", "retry", "fallback-after-breaker-open"
    SkipReason   SkipReason   // only set if this attempt was skipped

    // Execution data (only populated for actual HTTP attempts)
    StartedAt    time.Time
    Duration     time.Duration
    HTTPStatus   int
    Error        string
    InputTokens  int
    OutputTokens int
    CostUSD      float64

    // Breaker context at time of decision
    BreakerState Status
}

type SkipReason int
const (
    NotSkipped SkipReason = iota
    CircuitOpen
    CircuitHalfOpenNoProbeBudget
    BulkheadFull
    RateLimitExceeded
    ModelUnsupported
)
```

**Rules:**
- Append-only, thread-safe (mutex wraps append because hedged requests may mutate concurrently).
- Mutex contention is low — a handful of appends per request, not per token.
- Flushed to the cost ledger at request end (sink-agnostic; SQLite for dev, Postgres/ClickHouse for prod).
- Also emitted as OpenTelemetry span attributes — same data, two sinks.

## Config

Each policy has a factory. Pipelines are declared in YAML.

### PolicyFactory

```go
type PolicyFactory interface {
    Name() string
    Build(config map[string]any, next Policy, deps Dependencies) (Policy, error)
}

type Dependencies struct {
    GaugeRegistry    GaugeRegistry
    BulkheadRegistry BulkheadRegistry
    HTTPClient       *http.Client
    // ...
}
```

Register built-ins at startup:

```go
registry := NewFactoryRegistry()
registry.Register(&FallbackFactory{})
registry.Register(&RetryFactory{})
registry.Register(&BulkheadFactory{})
registry.Register(&BreakerFactory{})
registry.Register(&TimeoutFactory{})
```

### YAML shape

```yaml
providers:
  openai-primary:
    type: openai
    base_url: https://api.openai.com/v1
    api_key_env: OPENAI_API_KEY_PRIMARY
  openai-secondary:
    type: openai
    base_url: https://api.openai.com/v1
    api_key_env: OPENAI_API_KEY_SECONDARY
  anthropic-primary:
    type: anthropic
    base_url: https://api.anthropic.com
    api_key_env: ANTHROPIC_API_KEY

pipelines:
  chat-completions:
    - fallback:
        candidates: [openai-primary, anthropic-primary, openai-secondary]
    - retry:
        max_attempts: 3
        backoff: exponential
        base: 100ms
        max: 2s
        retry_on: [timeout, 5xx, connection_error]
    - bulkhead:
        scope: [provider, model]
        max_concurrent: 100
        on_full: reject
    - breaker:
        scope: [provider, model, api_key]
        window: 30s
        failure_threshold: 0.5
        min_requests: 20
        cooldown: 15s
        half_open_probes: 3
    - timeout: 60s

routes:
  "/v1/chat/completions": chat-completions
  "/v1/messages":         chat-completions  # Anthropic-shape also uses this pipeline
```

### Pipeline construction

Fold the policy list right-to-left:

```go
func BuildPipeline(nodes []ConfigNode, terminal Policy, deps Dependencies, fr *FactoryRegistry) (Policy, error) {
    p := terminal
    for i := len(nodes) - 1; i >= 0; i-- {
        factory, ok := fr.Get(nodes[i].Type)
        if !ok {
            return nil, fmt.Errorf("unknown policy type: %s", nodes[i].Type)
        }
        built, err := factory.Build(nodes[i].Config, p, deps)
        if err != nil {
            return nil, fmt.Errorf("building %s at position %d: %w", nodes[i].Type, i, err)
        }
        p = built
    }
    return p, nil
}
```

**Rules:**
- Validate at startup; a bad config must fail the build, not surface at 3am.
- Pipelines are immutable. Hot reload = build new pipeline, swap `atomic.Pointer[Policy]`.
- In-flight requests finish on the old pipeline. New requests use the new one.
- Breaker state is keyed by ScopeKey (not by pipeline pointer), so state persists across reloads.

## Multi-Node Readiness (out of scope for v1, constraints for v1)

The v1 is single-node. These constraints preserve optionality:

1. **Counters use bucketed rolling windows, not EWMA.** Buckets merge across replicas trivially; EWMA doesn't.
2. **Gauge interface exposes no context parameter.** `Allow()` must stay synchronous and allocation-free. The multi-node version wraps the single-node one, never replaces it.
3. **Trip hooks, not trip methods.** LocalGauge has an `onTrip func(ScopeKey, State)` hook. Single-node: no-op. Multi-node: publishes to Redis/NATS.
4. **Publish channels derived from ScopeKey.String().** The Redis channel naming scheme is `scope:<provider>:<model>:<keyhash>:<region>`. Scope must be explicit from v1.
5. **Peer signals modulate thresholds, do not set state.** When multi-node arrives, hints from peers lower the local failure threshold; they never directly open a circuit. This is the critical property that prevents single-replica cascades.

## Testing Approach

Each policy is independently testable without mocking context values — the trail is a plain struct.

```go
func TestFallback_SkipsOpenCircuits(t *testing.T) {
    trail := &DecisionTrail{RequestID: "test-1"}
    // ... construct fallback with candidates whose breakers are pre-opened ...
    _, err := fallback.Execute(context.Background(), req, trail)

    assert.NoError(t, err)
    attempts := trail.Attempts()
    assert.Equal(t, 3, len(attempts))
    assert.Equal(t, CircuitOpen, attempts[0].SkipReason)
    assert.Equal(t, CircuitOpen, attempts[1].SkipReason)
    assert.Equal(t, Success, attempts[2].Outcome)
}
```

Test coverage targets:
- State transitions in Gauge (Closed ↔ Open ↔ HalfOpen).
- Classifier correctness against every error class in the taxonomy.
- Bulkhead behavior under both `Reject` and `Wait` modes.
- Retry respects context cancellation and `Retry-After`.
- Fallback respects `shouldTryNext` rules.
- Pipeline construction errors on malformed config.
- DecisionTrail append is safe under concurrent hedged requests.

## Recommended Libraries

| Concern | Library | Rationale |
|---|---|---|
| Breaker primitives | `mercari/go-circuitbreaker` or build native | Rate-based, context-aware. `sony/gobreaker` acceptable for MVP. |
| Config parsing | `knadh/koanf` or `spf13/viper` | Koanf is cleaner; viper is ubiquitous. |
| YAML | `goccy/go-yaml` | Better error messages than `gopkg.in/yaml.v3`. |
| HTTP client | `net/http` (stdlib) with tuned `http.Transport` | No third-party client needed. |
| Tracing | `go.opentelemetry.io/otel` | Standard. |
| Metrics | `prometheus/client_golang` | Standard. |

## Build Order

Implement in this order. Each step is independently testable.

1. **Core types**: `Request`, `Response`, `ScopeKey`, `DecisionTrail`, `Outcome`, error sentinels.
2. **Gauge** + `LocalGaugeRegistry` + classifier. Test state machine exhaustively.
3. **Breaker policy** wrapping a stub terminal. Verify skip/allow behavior and trail records.
4. **Bulkhead policy** + `BulkheadRegistry`. Both `Reject` and `Wait` modes.
5. **Timeout policy**. Verify context deadline propagation.
6. **Retry policy**. Backoff strategies, context respect, `Retry-After` handling.
7. **Terminal HTTP policy** + first `ProviderAdapter` (OpenAI, because it's the lingua franca).
8. **Fallback policy** composing full inner pipelines.
9. **Factory registry** + YAML config loader + pipeline builder.
10. **HTTP server** wiring + route-to-pipeline dispatch.
11. **Second provider adapter** (Anthropic). Confirm the adapter abstraction holds.
12. **Cost ledger sink** (SQLite v1) consuming `DecisionTrail` at request end.
13. **Metrics + OTEL spans** emitting the same trail data as structured telemetry.

## Out of Scope (for now)

- Scored / cost-aware fallback selection (v2 — requires telemetry to score on).
- Multi-node state sharing (v2 — design constraints above preserve this path).
- Semantic caching (v2 — separate concern, different layer).
- Hedged requests (v2 — trail is already mutex-safe for it).
- MCP gateway functionality (different product).
- Guardrails / PII redaction (different layer, likely pre-pipeline middleware).

## Non-Goals

- Not building another LiteLLM/Bifrost — focused on resilience + attribution, not provider breadth. Provider adapters are minimal; three adapters (OpenAI, Anthropic, Bedrock) cover 95% of real traffic.
- Not a reverse proxy for general HTTP — this is LLM-specific; streaming semantics and token accounting are first-class.
- Not replacing OpenTelemetry — emits OTEL spans alongside the trail; doesn't try to be a tracing system.