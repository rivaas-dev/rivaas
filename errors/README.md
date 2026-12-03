# Errors

[![Go Reference](https://pkg.go.dev/badge/rivaas.dev/errors.svg)](https://pkg.go.dev/rivaas.dev/errors)
[![Go Report Card](https://goreportcard.com/badge/rivaas.dev/errors)](https://goreportcard.com/report/rivaas.dev/errors)
[![Coverage](https://codecov.io/gh/rivaas-dev/rivaas/branch/main/graph/badge.svg?component=module_errors)](https://codecov.io/gh/rivaas-dev/rivaas)
[![Go Version](https://img.shields.io/badge/go-%3E%3D1.25-blue)](https://golang.org/dl/)
[![License](https://img.shields.io/badge/license-Apache%202.0-blue.svg)](../LICENSE)

Framework-agnostic error formatting for HTTP responses.

This package provides a clean, extensible way to format errors for HTTP APIs, supporting multiple response formats including RFC 9457 Problem Details, JSON:API, and simple JSON.

## Features

- **Multiple formats**: RFC 9457 Problem Details, JSON:API, Simple JSON
- **Content negotiation**: Choose format based on Accept header
- **Extensible**: Add custom formatters by implementing the `Formatter` interface
- **Framework-agnostic**: Works with any HTTP handler (net/http, Gin, Echo, etc.)
- **Type-safe**: Domain errors can implement optional interfaces to control formatting

## Installation

```bash
go get rivaas.dev/errors
```

Requires Go 1.25+

## Quick Start

```go
package main

import (
    "encoding/json"
    "fmt"
    "net/http"
    
    "rivaas.dev/errors"
)

func main() {
    http.HandleFunc("/api/users", handleGetUser)
    http.ListenAndServe(":8080", nil)
}

func handleGetUser(w http.ResponseWriter, req *http.Request) {
    // Your business logic
    user, err := getUser(req.URL.Query().Get("id"))
    if err != nil {
        // Create a formatter
        resolver := errors.DefaultStatusResolver{}
        formatter := errors.MustNew(errors.WithRFC9457("https://api.example.com/problems"))

        // Resolve the status, then format. The formatter does not choose it.
        status := resolver.Resolve(err)
        response := formatter.Format(req, status, err)

        // Write response (set headers before status)
        w.Header().Set("Content-Type", response.ContentType)
        w.WriteHeader(status)
        json.NewEncoder(w).Encode(response.Body)
        return
    }
    
    // Success response
    json.NewEncoder(w).Encode(user)
}

func getUser(id string) (*User, error) {
    if id == "" {
        return nil, fmt.Errorf("user ID is required")
    }
    // ... fetch user logic
    return &User{ID: id, Name: "John"}, nil
}

type User struct {
    ID   string `json:"id"`
    Name string `json:"name"`
}
```

## Formatters

### RFC 9457 Problem Details

RFC 9457 (formerly RFC 7807) provides a standardized way to represent errors in HTTP APIs.

```go
formatter := errors.MustNew(errors.WithRFC9457("https://api.example.com/problems"))
status := errors.DefaultStatusResolver{}.Resolve(err)
response := formatter.Format(req, status, err)
```

**Response format:**

```json
{
  "type": "https://api.example.com/problems/validation_error",
  "title": "Bad Request",
  "status": 400,
  "detail": "Validation failed",
  "instance": "/api/users",
  "error_id": "err-abc123",
  "code": "validation_error",
  "errors": [...]
}
```

**Customization:**

```go
formatter := &errors.RFC9457{
    BaseURL: "https://api.example.com/problems",

    // TypeResolver maps errors to problem type URIs.
    // If nil, uses the ErrorCode interface or defaults to "about:blank".
    // It does not choose the HTTP status.
    TypeResolver: func(err error) string {
        return "https://api.example.com/problems/custom-type"
    },

    // ErrorIDGenerator generates unique IDs for error tracking.
    // If nil, uses the default random ID.
    ErrorIDGenerator: func() string {
        return "custom-id-123"
    },

    // DisableErrorID disables automatic error ID generation.
    DisableErrorID: false,
}
```

Resolve the HTTP status separately. A custom resolver can map domain sentinels and delegate unknown errors to `DefaultStatusResolver`:

```go
import (
    stderrors "errors"
    "net/http"

    "rivaas.dev/errors"
)

var (
    ErrNotFound     = stderrors.New("not found")
    ErrUnauthorized = stderrors.New("unauthorized")
)

resolver := errors.StatusResolverFunc(func(err error) int {
    switch {
    case stderrors.Is(err, ErrNotFound):
        return http.StatusNotFound
    case stderrors.Is(err, ErrUnauthorized):
        return http.StatusUnauthorized
    default:
        return errors.DefaultStatusResolver{}.Resolve(err)
    }
})

status := resolver.Resolve(err)
response := formatter.Format(req, status, err)
```

### JSON:API

JSON:API compliant error responses. The formatter automatically generates unique error IDs for tracking and converts field paths to JSON Pointer format (`/data/attributes/...`).

```go
formatter := errors.MustNew(errors.WithJSONAPI())
status := errors.DefaultStatusResolver{}.Resolve(err)
response := formatter.Format(req, status, err)
```

**Response format:**

```json
{
  "errors": [
    {
      "id": "err-abc123",
      "status": "400",
      "code": "validation_error",
      "title": "Bad Request",
      "detail": "Validation failed",
      "source": {
        "pointer": "/data/attributes/email"
      }
    }
  ]
}
```

**Field Path Conversion:**

When errors implement `ErrorDetails` with field paths, they're automatically converted to JSON Pointer format:
- `"email"` → `"/data/attributes/email"`
- `"items.0.price"` → `"/data/attributes/items/0/price"`
- `"user.name"` → `"/data/attributes/user/name"`

JSON:API does not choose the status. Pass the status from `StatusResolver` into `Format`.

### Simple JSON

Simple, straightforward JSON error responses. The `code` and `details` fields are optional and only included if the error implements the respective interfaces.

```go
formatter := errors.MustNew(errors.WithSimple())
status := errors.DefaultStatusResolver{}.Resolve(err)
response := formatter.Format(req, status, err)
```

**Response format:**

```json
{
  "error": "Something went wrong",
  "code": "internal_error",
  "details": {...}
}
```

**Field presence:**
- `error`: Always present (from `error.Error()`)
- `code`: Only if error implements `ErrorCode` interface
- `details`: Only if error implements `ErrorDetails` interface

Simple does not choose the status. Pass the status from `StatusResolver` into `Format`. The JSON body has no status field.

## Domain Error Interfaces

Your domain errors can implement optional interfaces to control how they're formatted:

### ErrorType

Control the HTTP status code:

```go
type NotFoundError struct {
    Resource string
}

func (e NotFoundError) Error() string {
    return fmt.Sprintf("%s not found", e.Resource)
}

func (e NotFoundError) HTTPStatus() int {
    return http.StatusNotFound
}
```

### ErrorCode

Provide a machine-readable error code:

```go
type ValidationError struct {
    Fields []FieldError
}

func (e ValidationError) Code() string {
    return "validation_error"
}
```

### ErrorDetails

Provide structured details (e.g., field-level validation errors):

```go
type ValidationError struct {
    Fields []FieldError
}

func (e ValidationError) Details() any {
    return e.Fields
}
```

## Content Negotiation

Use multiple formatters with content negotiation:

```go
formatters := map[string]errors.Formatter{
    "application/problem+json": errors.MustNew(errors.WithRFC9457("https://api.example.com/problems")),
    "application/vnd.api+json": errors.MustNew(errors.WithJSONAPI()),
    "application/json":         errors.MustNew(errors.WithSimple()),
}

// Select formatter based on Accept header
accept := req.Header.Get("Accept")
formatter := formatters[accept] // Add fallback logic as needed
status := errors.DefaultStatusResolver{}.Resolve(err)
response := formatter.Format(req, status, err)
```

## Integration Examples

### With net/http

```go
func errorHandler(w http.ResponseWriter, req *http.Request, err error) {
    status := errors.DefaultStatusResolver{}.Resolve(err)
    formatter := errors.MustNew(errors.WithRFC9457("https://api.example.com/problems"))
    response := formatter.Format(req, status, err)

    // Set headers before writing status. The caller owns the status.
    w.Header().Set("Content-Type", response.ContentType)

    if response.Headers != nil {
        for key, values := range response.Headers {
            for _, value := range values {
                w.Header().Add(key, value)
            }
        }
    }

    w.WriteHeader(status)
    json.NewEncoder(w).Encode(response.Body)
}
```

### With Custom Framework

```go
type MyContext struct {
    Request  *http.Request
    Response http.ResponseWriter
}

func (c *MyContext) Error(err error) {
    status := errors.DefaultStatusResolver{}.Resolve(err)
    formatter := errors.MustNew(errors.WithRFC9457("https://api.example.com/problems"))
    response := formatter.Format(c.Request, status, err)

    c.Response.Header().Set("Content-Type", response.ContentType)
    c.Response.WriteHeader(status)
    json.NewEncoder(c.Response).Encode(response.Body)
}
```

## Custom Formatters

Create your own formatter by implementing the `Formatter` interface:

```go
type CustomFormatter struct {
    // Your configuration
}

func (f *CustomFormatter) Format(req *http.Request, status int, err error) errors.Response {
    headers := make(http.Header)
    headers.Set("X-Error-ID", generateID())
    headers.Set("X-Request-ID", req.Header.Get("X-Request-ID"))

    return errors.Response{
        ContentType: "application/json",
        Body:        map[string]string{"error": err.Error(), "status": http.StatusText(status)},
        Headers:     headers,
    }
}
```

### Response Structure

The `Response` struct returned by formatters contains:

- **ContentType** (string): Content-Type header value
- **Body** (any): Response body to be JSON-encoded
- **Headers** (http.Header): Optional additional headers to set

The HTTP status is not part of `Response`. The caller passes it to `Format` and writes it with `WriteHeader`.

Example:

```go
status := errors.DefaultStatusResolver{}.Resolve(err)
response := formatter.Format(req, status, err)

w.Header().Set("Content-Type", response.ContentType)
if response.Headers != nil {
    for key, values := range response.Headers {
        for _, value := range values {
            w.Header().Add(key, value)
        }
    }
}
w.WriteHeader(status)
json.NewEncoder(w).Encode(response.Body)
```

## Status resolution

`DefaultStatusResolver` returns the status from the first error in the chain that implements `ErrorType`. `WithStatus` wraps an error so it implements that interface. Unknown errors and a nil error resolve to 500. The resolver returns a declared status unchanged, including codes outside the 4xx and 5xx ranges.

This package does not validate that status, hide internal error text, or log the error. When you use the package without `rivaas.dev/app`, you own those steps.

`WithStatusResolver` and `WithProblemStatusResolver` have been removed. Put status mapping in a `StatusResolver`, not on the formatter.

## Testing

The package includes comprehensive tests. Run them with:

```bash
go test ./errors/...
```

## API Reference

For detailed API documentation, see [pkg.go.dev/rivaas.dev/errors](https://pkg.go.dev/rivaas.dev/errors).

## Contributing

Contributions are welcome! Please see the [main repository](../) for contribution guidelines.

## License

Apache License 2.0 - see [LICENSE](../LICENSE) for details.

---

Part of the [Rivaas](https://github.com/rivaas-dev/rivaas) web framework ecosystem.
