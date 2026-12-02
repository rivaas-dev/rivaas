# App

[![Go Reference](https://pkg.go.dev/badge/rivaas.dev/app.svg)](https://pkg.go.dev/rivaas.dev/app)
[![Go Report Card](https://goreportcard.com/badge/rivaas.dev/app)](https://goreportcard.com/report/rivaas.dev/app)
[![Coverage](https://codecov.io/gh/rivaas-dev/rivaas/branch/main/graph/badge.svg?component=module_app)](https://codecov.io/gh/rivaas-dev/rivaas)
[![Go Version](https://img.shields.io/badge/go-%3E%3D1.27-blue)](https://golang.org/dl/)
[![License](https://img.shields.io/badge/license-Apache%202.0-blue.svg)](../LICENSE)

A batteries-included web framework built on the Rivaas router with integrated observability, lifecycle management, and sensible defaults for building production-ready applications.

## 📚 Documentation

**[📖 Full Documentation](https://rivaas.dev/docs/guides/app/)** | **[🔧 Installation](https://rivaas.dev/docs/guides/app/installation/)** | **[📘 User Guide](https://rivaas.dev/docs/guides/app/basic-usage/)** | **[📑 API Reference](https://rivaas.dev/docs/reference/packages/app/)** | **[💡 Examples](https://rivaas.dev/docs/guides/app/examples/)** | **[🐛 Troubleshooting](https://rivaas.dev/docs/reference/packages/app/troubleshooting/)**

## Features

- **Batteries-Included** - Pre-configured with sensible defaults for rapid development
- **Integrated Observability** - Built-in metrics (Prometheus/OTLP), tracing (OpenTelemetry), and structured logging (slog)
- **Request Binding & Validation** – Automatic request parsing with comprehensive validation strategies
- **OpenAPI Generation** – Automatic OpenAPI spec generation with Swagger UI
- **Lifecycle Hooks** - OnStart, OnReady, OnShutdown, OnStop for initialization and cleanup
- **Health Endpoints** - Kubernetes-compatible liveness and readiness probes
- **Graceful Shutdown** – Proper server shutdown with configurable timeouts
- **Environment-Aware** - Development and production modes with appropriate defaults

## Error responses

`Fail` and the status helpers log the original error. By default, a 5xx response uses the standard HTTP status message and does not include the original error text, code, or details. A 4xx response keeps that information.

`WithExposeInternalErrors(true)` sends the original 5xx error to the client. The default is off in every environment. `WithErrorStatusResolver` maps errors to statuses for `Fail`. `FailStatus` and helpers such as `InternalError` use the status you pass and do not call the resolver.

## Installation

```bash
go get rivaas.dev/app
```

Requires Go 1.27 or later. The binding method signatures are unchanged. Users on Go 1.25 or 1.26 must upgrade their toolchain before using this module. Other Rivaas modules still build with Go 1.25 or later.

## Quick Start

```go
package main

import (
    "context"
    "log"
    "net/http"

    "rivaas.dev/app"
)

func main() {
    a, err := app.New()
    if err != nil {
        log.Fatal(err)
    }

    a.GET("/", func(c *app.Context) {
        c.JSON(http.StatusOK, map[string]string{
            "message": "Hello from Rivaas App!",
        })
    })

    if err := a.Start(context.Background()); err != nil {
        log.Fatal(err)
    }
}
```

For HTTPS or mTLS, configure at construction with [WithTLS](https://pkg.go.dev/rivaas.dev/app#WithTLS) or [WithMTLS](https://pkg.go.dev/rivaas.dev/app#WithMTLS), then call `Start(ctx)`. The default port is 8080 for HTTP and 8443 for TLS/mTLS (override with [WithPort](https://pkg.go.dev/rivaas.dev/app#WithPort)).

**Custom tracing:** In handlers use `c.SetSpanAttribute`, `c.AddSpanEvent`, and for child spans `c.StartSpan("name")` with `defer c.FinishSpan(span, statusCode)`. Use `c.Tracer()` only for advanced use (e.g., passing the tracer to another library). Request spans support W3C propagation and sampling.

**Custom metrics:** Use `c.IncrementCounter`, `c.AddCounter`, `c.RecordHistogram`, and `c.SetGauge` on `app.Context`.

## Learn More

- **[Installation Guide](https://rivaas.dev/docs/guides/app/installation/)** – Set up the app package
- **[Basic Usage](https://rivaas.dev/docs/guides/app/basic-usage/)** – Learn the fundamentals
- **[Configuration](https://rivaas.dev/docs/guides/app/configuration/)** - Configure your application
- **[Observability](https://rivaas.dev/docs/guides/app/observability/)** – Integrate metrics, tracing, and logging
- **[Context](https://rivaas.dev/docs/guides/app/context/)** - Request binding and validation
- **[Lifecycle](https://rivaas.dev/docs/guides/app/lifecycle/)** – Use lifecycle hooks
- **[Health Endpoints](https://rivaas.dev/docs/guides/app/health-endpoints/)** – Configure health checks
- **[Examples](https://rivaas.dev/docs/guides/app/examples/)** – Complete working examples
- **[Migration Guide](https://rivaas.dev/docs/guides/app/migration/)** – Migrate from router package

## API Reference

See [pkg.go.dev/rivaas.dev/app](https://pkg.go.dev/rivaas.dev/app) for complete API documentation.

## Contributing

Contributions are welcome! Please see the [main repository](..) for contribution guidelines.

## License

Apache License 2.0 – see [LICENSE](../LICENSE) for details.

---

Part of the [Rivaas](https://github.com/rivaas-dev/rivaas) web framework ecosystem.
