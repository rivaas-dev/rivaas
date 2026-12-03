// Copyright 2025 The Rivaas Authors
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//     http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.

// Package app provides a batteries-included, cloud-native web framework built on top
// of the Rivaas router. It features high-performance routing, comprehensive request
// binding & validation, automatic OpenAPI generation, and OpenTelemetry-native observability,
// along with lifecycle management and sensible defaults for building production-ready web applications.
//
// # Overview
//
// The app package wraps the router package with additional features:
//
//   - Integrated observability (metrics, tracing, logging)
//   - Lifecycle hooks (OnStart, OnReady, OnShutdown, OnStop)
//   - Graceful shutdown handling
//   - Server configuration management
//   - Request binding and validation
//   - Error responses that hide 5xx details unless [WithExposeInternalErrors] is set
//   - OpenAPI/Swagger documentation with ETag-based caching
//   - Health check endpoints
//   - Development and production modes
//
// # When to Use
//
// Use the app package when:
//
//   - Building a complete web application with batteries included
//   - You want integrated observability configured out of the box
//   - You need development with sensible defaults
//   - Building REST APIs with common middleware patterns
//   - You prefer convention over configuration
//
// Use the router package directly when:
//
//   - Building a library or framework that needs full control
//   - You have custom observability setup already configured
//   - You need complete flexibility without any opinions
//   - Integrating into existing systems with established patterns
//
// # Constructor Pattern
//
// The app package follows the functional options pattern used throughout Rivaas:
//
//   - Options apply to an internal config struct (not the App type directly)
//
//   - New() validates the config and builds the App from the validated config
//
//   - New() returns (*App, error) because app initialization can fail.
//     The app initializes external resources (metrics, tracing, logging) that may fail
//     to connect to backends, validate configurations, or allocate resources.
//
//   - MustNew() is provided as a convenience wrapper that panics on error.
//     This follows the standard Go idiom (like regexp.MustCompile, template.Must)
//     and is useful for initialization in main() functions where errors should abort startup.
//
//   - All configuration options use the "With" prefix for consistency.
//
//   - Grouping options (e.g., WithServer, WithRouter) accept sub-options
//     to organize related settings and reduce API surface.
//
// # Option Validation
//
// Options must not be nil. Passing a nil option to New(), MustNew(), or methods
// that accept options (e.g., Test) returns a validation error, not a panic.
// This applies to both top-level options (e.g., WithServer) and nested options
// (e.g., WithReadTimeout inside WithServer).
//
// # Quick Start
//
// Simple application with defaults:
//
//	app, err := app.New()
//	if err != nil {
//	    log.Fatal(err)
//	}
//
//	app.GET("/", func(c *app.Context) {
//	    c.JSON(http.StatusOK, map[string]string{"message": "Hello"})
//	})
//
//	if err := app.Start(context.Background()); err != nil {
//	    log.Fatal(err)
//	}
//
// Full-featured application with observability, health, and debug endpoints:
//
//	app, err := app.New(
//	    app.WithServiceName("my-api"),
//	    app.WithServiceVersion("v1.0.0"),
//	    app.WithEnvironment("production"),
//	    // Observability: all three pillars in one place
//	    app.WithObservability(
//	        app.WithLogging(logging.WithJSONHandler()),
//	        app.WithMetrics(), // Prometheus is default
//	        app.WithTracing(tracing.WithOTLP("localhost:4317")),
//	    ),
//	    // Health endpoints: /livez and /readyz
//	    app.WithHealthEndpoints(
//	        app.WithLivenessCheck("process", func(ctx context.Context) error {
//	            return nil
//	        }),
//	        app.WithReadinessCheck("database", func(ctx context.Context) error {
//	            return db.PingContext(ctx)
//	        }),
//	    ),
//	    // Debug endpoints: /debug/pprof/* (conditionally enabled)
//	    app.WithDebugEndpoints(
//	        app.WithPprofIf(os.Getenv("PPROF_ENABLED") == "true"),
//	    ),
//	    app.WithServer(
//	        app.WithReadTimeout(15 * time.Second),
//	        app.WithWriteTimeout(15 * time.Second),
//	    ),
//	)
//	if err != nil {
//	    log.Fatal(err)
//	}
//
// Or using MustNew for initialization that panics on error:
//
//	app := app.MustNew(
//	    app.WithServiceName("my-service"),
//	    app.WithObservability(
//	        app.WithMetrics(), // Prometheus is default
//	    ),
//	)
//
// # Observability
//
// The app package integrates three pillars of observability:
//
//   - Metrics: Prometheus-compatible metrics with automatic HTTP request instrumentation
//   - Tracing: OpenTelemetry tracing with request context propagation
//   - Logging: Structured logging with slog, including request-scoped fields
//
// Request spans use the same semantics as the tracing package: W3C trace context
// extraction, sampling (e.g. WithSampleRate), and standard HTTP attributes
// (http.method, http.url, http.route, http.status_code, service.name, etc.).
//
// From handlers, use [Context.SetSpanAttribute] and [Context.AddSpanEvent] on the
// current span. For child spans (e.g. "db-query", "call-service"), use
// [Context.StartSpan] and [Context.FinishSpan] for success, or [Context.FinishSpanWithHTTPStatus]
// when you have an HTTP status, or [Context.FinishSpanWithError] when the span fails.
// Use [Context.RecordError] to record an error on the request span without ending it.
// Use [Context.CopyTraceContext] to get a context for goroutines that share the same trace.
// Use [Context.WithSpan] to run a function under a span that is finished from the returned error:
//
//	ctx, span := c.StartSpan("db-query")
//	defer c.FinishSpan(span)
//	// or: defer func() { if err != nil { c.FinishSpanWithError(span, err) } else { c.FinishSpan(span) } }()
//	// or: err := c.WithSpan("fetch-user", func(ctx context.Context) error { ... })
//
// Use [Context.Tracer] only when you need to pass the tracer to another library
// (e.g. DB driver, HTTP client) or use tracer-specific options (inject/extract).
//
// For custom metrics from handlers, use [Context.RecordHistogram],
// [Context.IncrementCounter], [Context.AddCounter], and [Context.SetGauge]:
//
//	c.IncrementCounter("requests_total")
//	c.AddCounter("bytes_processed", 1024, attribute.String("type", "upload"))
//	c.RecordHistogram("duration_seconds", 0.5)
//	c.SetGauge("queue_size", 10)
//
// All observability features are optional and can be enabled independently:
//
//	app.New(
//	    app.WithObservability(
//	        app.WithMetrics(), // Prometheus is default; use metrics.WithOTLP() for OTLP
//	        app.WithTracing(tracing.WithOTLP("localhost:4317")),
//	        app.WithLogging(logging.WithJSONHandler()),
//	    ),
//	)
//
// # Lifecycle Hooks
//
// The app provides lifecycle hooks for application events:
//
//   - OnStart: Called before server starts (sequential, stops on first error)
//   - OnReady: Called when server is ready to accept connections (async, non-blocking)
//   - OnShutdown: Called during graceful shutdown (LIFO order)
//   - OnStop: Called after shutdown completes (best-effort)
//
// Example:
//
//	if err := app.OnStart(func(ctx context.Context) error {
//	    return db.Connect(ctx)
//	}); err != nil {
//	    log.Fatal(err)
//	}
//
//	if err := app.OnReady(func() {
//	    log.Println("Server is ready!")
//	}); err != nil {
//	    log.Fatal(err)
//	}
//
//	if err := app.OnShutdown(func(ctx context.Context) {
//	    db.Close()
//	}); err != nil {
//	    log.Fatal(err)
//	}
//
// # Request Handling
//
// Handlers receive an app.Context that extends router.Context with app-level features:
//
//   - Request binding (JSON, form, query parameters)
//   - Request validation
//   - Access to observability (metrics, tracing, logging)
//
// The app package defines its own handler type, [HandlerFunc] (func(*[Context])), rather
// than using [router.HandlerFunc] directly. This is a deliberate design trade-off:
// [Context] extends [router.Context] with binding, validation, and observability helpers
// that cannot be provided through [router.Context] alone. The conversion surface is
// bounded to a single method — [App.WrapHandler] — which adapts an app.HandlerFunc to a
// [router.HandlerFunc] with context pooling. Middleware written at the router level
// (using [router.HandlerFunc]) works without wrapping; app.HandlerFunc is only needed
// when handlers require [Context] features.
//
// Example:
//
//	app.POST("/users", func(c *app.Context) {
//	    var req CreateUserRequest
//	    if err := c.Bind(&req); err != nil {
//	        c.Fail(err)
//	        return
//	    }
//
//	    // Process request...
//	    c.JSON(http.StatusCreated, user)
//	})
//
// Or return a typed value with the generic API:
//
//	app.POST("/users", func(c *app.Context) {
//	    req, ok := c.MustBindAs[CreateUserRequest]()
//	    if !ok {
//	        return // Error already written
//	    }
//
//	    // Process request...
//	    c.JSON(http.StatusCreated, user)
//	})
//
// # Request Binding and Validation
//
// The app package provides a unified API for binding and validation:
//
//   - [Context.Bind]: Binds and validates request data (default behavior)
//   - [Context.MustBind]: Bind and validate, write error on failure
//   - [Context.BindOnly]: Bind without validation (for advanced use)
//   - [Context.Validate]: Validate only (after BindOnly); accepts [ValidateOption] for app-scoped options
//
// Generic methods return a typed value. The type argument is explicit.
// [Context.Bind] still writes into an existing value. Both use the same
// binding and validation.
//
//   - [Context.BindAs]: Bind and validate, returning a typed value
//   - [Context.MustBindAs]: Bind and validate, write the error on failure
//   - [Context.BindOnlyAs]: Bind without validation, returning a typed value
//
// [Bind], [MustBind], and [BindOnly] are deprecated package-level wrappers.
// They still work. New code should call the Context methods.
//
// Options for customization. Bind and Validate options must not be nil; passing a nil option returns an error.
//
//   - [WithStrict]: Reject unknown JSON fields (Bind)
//   - [WithPartial]: Partial validation for PATCH requests (Bind)
//   - [WithoutValidation]: Skip validation step
//   - [WithBindingOptions]: Pass options to binding package
//   - [WithValidationOptions]: Pass options to validation package (Bind)
//   - [WithValidatePartial], [WithValidateStrict], [WithValidateOptions]: Options for [Context.Validate]
//   - [WithValidationEngine]: Use a custom validation engine for Bind/Validate (e.g. for redaction or test isolation)
//
// Example with options:
//
//	app.PATCH("/users/:id", func(c *app.Context) {
//	    req, ok := c.MustBindAs[UpdateUserRequest](app.WithPartial())
//	    if !ok {
//	        return
//	    }
//	    // Only provided fields are validated
//	})
//
// # Server Configuration
//
// Configure server address and timeouts using functional options:
//
//	app.New(
//	    app.WithPort(3000),                 // Listen on port 3000
//	    app.WithHost("127.0.0.1"),          // Bind to localhost only
//	    app.WithServer(
//	        app.WithReadTimeout(10 * time.Second),
//	        app.WithWriteTimeout(10 * time.Second),
//	        app.WithIdleTimeout(60 * time.Second),
//	        app.WithShutdownTimeout(30 * time.Second),
//	    ),
//	)
//
// For HTTPS use WithTLS(certFile, keyFile); for mTLS use WithMTLS(serverCert, ...MTLSOption). Then call Start(ctx).
// Default port is 8080 for HTTP and 8443 for TLS/mTLS; override with WithPort or RIVAAS_PORT.
// Configuration is automatically validated to catch common misconfigurations.
//
// # Environment Variables
//
// The app package supports configuration via environment variables using [WithEnv]:
//
//	app.New(
//	    app.WithServiceName("orders-api"),
//	    app.WithEnv(),  // Enable RIVAAS_* environment variable overrides
//	)
//
// Environment variables override programmatic configuration. Supported variables:
//
//	Core:
//	  RIVAAS_ENV                    - Environment mode: "development" or "production"
//	  RIVAAS_SERVICE_NAME           - Service name for observability
//	  RIVAAS_SERVICE_VERSION        - Service version
//
//	Server:
//	  RIVAAS_PORT                   - Server port (default 8080 for HTTP, 8443 for TLS/mTLS; e.g., "8080", "443")
//	  RIVAAS_HOST                   - HTTP server host/interface (e.g., "127.0.0.1")
//	  RIVAAS_READ_TIMEOUT           - Request read timeout (e.g., "10s")
//	  RIVAAS_WRITE_TIMEOUT          - Response write timeout (e.g., "10s")
//	  RIVAAS_SHUTDOWN_TIMEOUT       - Graceful shutdown timeout (e.g., "30s")
//
//	Logging:
//	  RIVAAS_LOG_LEVEL              - Log level: "debug", "info", "warn", "error"
//	  RIVAAS_LOG_FORMAT             - Log format: "json", "text", or "console"
//
//	Observability:
//	  RIVAAS_METRICS_EXPORTER       - Metrics exporter: "prometheus", "otlp", or "stdout"
//	  RIVAAS_METRICS_ADDR           - Prometheus address (default: ":9090")
//	  RIVAAS_METRICS_PATH           - Prometheus path (default: "/metrics")
//	  RIVAAS_METRICS_ENDPOINT       - OTLP metrics endpoint (e.g., "http://localhost:4318")
//	  RIVAAS_TRACING_EXPORTER       - Tracing exporter: "otlp", "otlp-http", or "stdout"
//	  RIVAAS_TRACING_ENDPOINT       - OTLP tracing endpoint (e.g., "localhost:4317")
//
//	Debug:
//	  RIVAAS_PPROF_ENABLED          - Enable pprof: "true" or "false"
//
// Use [WithEnvPrefix] for a custom prefix:
//
//	app.New(
//	    app.WithEnvPrefix("MYAPP_"),  // Use MYAPP_* instead of RIVAAS_*
//	)
//
// Invalid environment values cause [New] to return an error (fail-fast).
//
// # Examples
//
// See the examples directory for complete working examples:
//
//   - examples/01-quick-start: Minimal setup to get started (basic routing, JSON responses)
//   - examples/02-blog: Real-world blog API with configuration, validation, OpenAPI docs, observability, and testing
//
// # Architecture
//
// The app package is built on top of the router package:
//
//	┌─────────────────────────────────────────┐
//	│           Application Layer             │
//	│  (app package - this package)           │
//	│                                         │
//	│  • Configuration Management             │
//	│  • Lifecycle Hooks                      │
//	│  • Observability Integration            │
//	│  • Server Management                    │
//	│  • Request Binding/Validation           │
//	└──────────────┬──────────────────────────┘
//	               │
//	               ▼
//	┌─────────────────────────────────────────┐
//	│           Router Layer                  │
//	│  (router package)                       │
//	│                                         │
//	│  • HTTP Routing                         │
//	│  • Middleware Chain                     │
//	│  • Request Context                      │
//	│  • Path Parameters                      │
//	└──────────────┬──────────────────────────┘
//	               │
//	               ▼
//	┌─────────────────────────────────────────┐
//	│        Standard Library                 │
//	│  (net/http)                             │
//	└─────────────────────────────────────────┘
package app
