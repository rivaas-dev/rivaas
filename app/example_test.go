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

//go:build !integration

package app_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"net/http/httptest"
	"strings"

	"go.opentelemetry.io/otel/attribute"

	"rivaas.dev/app"
	"rivaas.dev/metrics"
	"rivaas.dev/tracing"

	riverrors "rivaas.dev/errors"
)

// Example demonstrates basic app usage.
func Example() {
	a := app.MustNew()

	a.GET("/", func(c *app.Context) {
		if jsonErr := c.JSON(http.StatusOK, map[string]string{
			"message": "Hello, World!",
		}); jsonErr != nil {
			log.Printf("Failed to write response: %v", jsonErr)
		}
	})

	fmt.Println("App created successfully")
	// Output: App created successfully
}

// Example_withObservability demonstrates full observability setup.
func Example_withObservability() {
	a := app.MustNew(
		app.WithServiceName("example-api"),
		app.WithServiceVersion("v1.0.0"),
		app.WithObservability(
			app.WithMetrics(metrics.WithPrometheus(":9090", "/metrics")),
			app.WithTracing(tracing.WithNoop()),
		),
	)

	fmt.Printf("Service: %s\n", a.ServiceName())
	fmt.Printf("Metrics: enabled\n")
	// Output:
	// Service: example-api
	// Metrics: enabled
}

// Example_testing demonstrates testing patterns.
func Example_testing() {
	a := app.MustNew()

	a.GET("/health", func(c *app.Context) {
		if err := c.String(http.StatusOK, "ok"); err != nil {
			log.Printf("Failed to write response: %v", err)
		}
	})

	req := httptest.NewRequest(http.MethodGet, "/health", nil)
	resp, err := a.Test(context.Background(), req)
	if err != nil {
		log.Fatal(err)
	}

	fmt.Printf("Status: %d\n", resp.StatusCode)
	//nolint:errcheck // example code, we don't care about the error here
	resp.Body.Close()
	// Output: Status: 200
}

// Example_routing demonstrates route registration.
func Example_routing() {
	a := app.MustNew()

	a.GET("/users", func(c *app.Context) {
		if err := c.JSON(http.StatusOK, map[string]string{"users": "list"}); err != nil {
			log.Printf("Failed to write response: %v", err)
		}
	})

	a.POST("/users", func(c *app.Context) {
		if err := c.JSON(http.StatusCreated, map[string]string{"user": "created"}); err != nil {
			log.Printf("Failed to write response: %v", err)
		}
	})

	fmt.Println("Routes registered")
	// Output: Routes registered
}

// Example_middleware demonstrates middleware usage.
func Example_middleware() {
	a := app.MustNew()

	a.Use(func(c *app.Context) {
		// Add custom header
		c.Header("X-Custom", "value")
		c.Next()
	})

	a.GET("/test", func(c *app.Context) {
		if err := c.String(http.StatusOK, "ok"); err != nil {
			log.Printf("Failed to write response: %v", err)
		}
	})

	fmt.Println("Middleware registered")
	// Output: Middleware registered
}

// ExampleContext_Bind demonstrates basic request binding and validation.
func ExampleContext_Bind() {
	a := app.MustNew()

	type CreateUserRequest struct {
		Name  string `json:"name" validate:"required,min=3"`
		Email string `json:"email" validate:"required,email"`
	}

	a.POST("/users", func(c *app.Context) {
		var req CreateUserRequest
		if err := c.Bind(&req); err != nil {
			c.Fail(err)
			return
		}

		if err := c.JSON(http.StatusCreated, map[string]string{
			"message": "User created",
			"name":    req.Name,
		}); err != nil {
			log.Printf("Failed to write response: %v", err)
		}
	})

	fmt.Println("Handler with binding and validation registered")
	// Output: Handler with binding and validation registered
}

// ExampleContext_Bind_withOptions demonstrates binding with options.
func ExampleContext_Bind_withOptions() {
	a := app.MustNew()

	type CreateUserRequest struct {
		Name  string `json:"name" validate:"required,min=3"`
		Email string `json:"email" validate:"required,email"`
	}

	a.POST("/users", func(c *app.Context) {
		var req CreateUserRequest
		if err := c.Bind(&req, app.WithStrict()); err != nil {
			c.Fail(err)
			return
		}

		if err := c.JSON(http.StatusCreated, map[string]string{
			"message": "User created",
		}); err != nil {
			log.Printf("Failed to write response: %v", err)
		}
	})

	fmt.Println("Handler with strict binding registered")
	// Output: Handler with strict binding registered
}

// ExampleContext_MustBind demonstrates the Must pattern for binding.
func ExampleContext_MustBind() {
	a := app.MustNew()

	type CreateUserRequest struct {
		Name  string `json:"name" validate:"required,min=3"`
		Email string `json:"email" validate:"required,email"`
	}

	a.POST("/users", func(c *app.Context) {
		var req CreateUserRequest
		if !c.MustBind(&req) {
			return // Error already written
		}

		if err := c.JSON(http.StatusCreated, map[string]string{
			"message": "User created",
			"name":    req.Name,
		}); err != nil {
			log.Printf("Failed to write response: %v", err)
		}
	})

	fmt.Println("Handler with MustBind registered")
	// Output: Handler with MustBind registered
}

// ExampleContext_BindAs demonstrates type-safe binding that returns a value.
func ExampleContext_BindAs() {
	a := app.MustNew()

	type CreateUserRequest struct {
		Name  string `json:"name" validate:"required,min=3"`
		Email string `json:"email" validate:"required,email"`
	}

	a.POST("/users", func(c *app.Context) {
		req, err := c.BindAs[CreateUserRequest]()
		if err != nil {
			c.Fail(err)
			return
		}

		if jsonErr := c.JSON(http.StatusCreated, map[string]string{
			"message": "User created",
			"name":    req.Name,
		}); jsonErr != nil {
			log.Printf("Failed to write response: %v", jsonErr)
		}
	})

	fmt.Println("Handler with generic Bind registered")
	// Output: Handler with generic Bind registered
}

// ExampleContext_MustBindAs demonstrates the typed Must pattern.
func ExampleContext_MustBindAs() {
	a := app.MustNew()

	type CreateUserRequest struct {
		Name  string `json:"name" validate:"required,min=3"`
		Email string `json:"email" validate:"required,email"`
	}

	a.POST("/users", func(c *app.Context) {
		req, ok := c.MustBindAs[CreateUserRequest]()
		if !ok {
			return // Error already written
		}

		if err := c.JSON(http.StatusCreated, map[string]string{
			"message": "User created",
			"name":    req.Name,
		}); err != nil {
			log.Printf("Failed to write response: %v", err)
		}
	})

	fmt.Println("Handler with MustBind registered")
	// Output: Handler with MustBind registered
}

// Example_partialValidation demonstrates partial validation for PATCH endpoints using Bind with WithPartial.
func Example_partialValidation() {
	a := app.MustNew()

	type UpdateUserRequest struct {
		Name  *string `json:"name" validate:"omitempty,min=3"`
		Email *string `json:"email" validate:"omitempty,email"`
	}

	a.PATCH("/users/:id", func(c *app.Context) {
		req, err := c.BindAs[UpdateUserRequest](app.WithPartial())
		if err != nil {
			c.Fail(err)
			return
		}

		userID := c.Param("id")
		if jsonErr := c.JSON(http.StatusOK, map[string]string{
			"message": "User updated",
			"id":      userID,
		}); jsonErr != nil {
			log.Printf("Failed to write response: %v", jsonErr)
		}

		_ = req // Use req for update logic
	})

	fmt.Println("PATCH handler with partial validation registered")
	// Output: PATCH handler with partial validation registered
}

// Example_strictBinding demonstrates strict mode for typo detection using Bind with WithStrict.
func Example_strictBinding() {
	a := app.MustNew()

	type CreateUserRequest struct {
		Name  string `json:"name" validate:"required,min=3"`
		Email string `json:"email" validate:"required,email"`
	}

	a.POST("/users", func(c *app.Context) {
		req, err := c.BindAs[CreateUserRequest](app.WithStrict())
		if err != nil {
			c.Fail(err)
			return
		}

		if jsonErr := c.JSON(http.StatusCreated, map[string]string{
			"message": "User created",
			"name":    req.Name,
		}); jsonErr != nil {
			log.Printf("Failed to write response: %v", jsonErr)
		}
	})

	fmt.Println("Handler with strict binding registered")
	// Output: Handler with strict binding registered
}

// ExampleContext_BindOnly demonstrates binding without validation.
func ExampleContext_BindOnly() {
	a := app.MustNew()

	type CreateUserRequest struct {
		Name  string `json:"name"`
		Email string `json:"email"`
	}

	a.POST("/users", func(c *app.Context) {
		var req CreateUserRequest
		if err := c.BindOnly(&req); err != nil {
			c.Fail(err)
			return
		}

		// Custom processing before validation
		req.Email = normalizeEmail(req.Email)

		// Validate separately
		if err := c.Validate(&req); err != nil {
			c.Fail(err)
			return
		}

		if err := c.JSON(http.StatusCreated, map[string]string{
			"message": "User created",
		}); err != nil {
			log.Printf("Failed to write response: %v", err)
		}
	})

	fmt.Println("Handler with separate bind and validate registered")
	// Output: Handler with separate bind and validate registered
}

// ExampleContext_BindOnlyAs demonstrates typed binding without validation.
func ExampleContext_BindOnlyAs() {
	a := app.MustNew()

	type CreateUserRequest struct {
		Name  string `json:"name"`
		Email string `json:"email"`
	}

	a.POST("/users", func(c *app.Context) {
		req, err := c.BindOnlyAs[CreateUserRequest]()
		if err != nil {
			c.Fail(err)
			return
		}

		req.Email = normalizeEmail(req.Email)

		if validateErr := c.Validate(&req); validateErr != nil {
			c.Fail(validateErr)
			return
		}

		if jsonErr := c.JSON(http.StatusCreated, map[string]string{
			"message": "User created",
		}); jsonErr != nil {
			log.Printf("Failed to write response: %v", jsonErr)
		}
	})

	fmt.Println("Handler with typed bind and separate validate registered")
	// Output: Handler with typed bind and separate validate registered
}

func normalizeEmail(email string) string {
	// Example normalization
	return email
}

// Example_healthEndpoints demonstrates health check endpoint configuration.
func Example_healthEndpoints() {
	a := app.MustNew(
		app.WithServiceName("example-api"),
		app.WithHealthEndpoints(
			app.WithLivenessCheck("process", func(ctx context.Context) error {
				// Process is alive
				return nil
			}),
			app.WithReadinessCheck("database", func(ctx context.Context) error {
				// Check database connection
				// return db.PingContext(ctx)
				return nil
			}),
		),
	)

	fmt.Printf("Health endpoints configured: %s\n", a.ServiceName())
	// Output: Health endpoints configured: example-api
}

// Example_lifecycleHooks demonstrates lifecycle hook registration.
func Example_lifecycleHooks() {
	a := app.MustNew()

	if err := a.OnStart(func(ctx context.Context) error {
		// Initialize database, run migrations, etc.
		fmt.Println("OnStart: Initializing...")
		return nil
	}); err != nil {
		log.Fatal(err)
	}

	if err := a.OnReady(func() {
		// Register with service discovery, warmup caches, etc.
		fmt.Println("OnReady: Server is ready")
	}); err != nil {
		log.Fatal(err)
	}

	if err := a.OnShutdown(func(ctx context.Context) {
		// Close connections, flush buffers, etc.
		fmt.Println("OnShutdown: Cleaning up...")
	}); err != nil {
		log.Fatal(err)
	}

	fmt.Println("Lifecycle hooks registered")
	// Output: Lifecycle hooks registered
}

// ExampleContext_StartSpan demonstrates creating a child span from a handler.
// Use StartSpan and defer FinishSpan for custom spans (e.g. db-query, external call).
func ExampleContext_StartSpan() {
	a := app.MustNew(
		app.WithObservability(app.WithTracing(tracing.WithNoop())),
	)

	a.GET("/users", func(c *app.Context) {
		ctx, span := c.StartSpan("db-query")
		defer c.FinishSpan(span)
		span.SetAttributes(attribute.String("db.operation", "list"))
		_ = ctx // use ctx for DB call so the span is the parent
		if err := c.JSON(http.StatusOK, map[string]string{"users": "list"}); err != nil {
			log.Printf("Failed to write response: %v", err)
		}
	})

	req := httptest.NewRequest(http.MethodGet, "/users", nil)
	resp, err := a.Test(context.Background(), req)
	if err != nil {
		log.Fatal(err)
	}
	fmt.Printf("Status: %d\n", resp.StatusCode)
	//nolint:errcheck // example cleanup
	resp.Body.Close()
	// Output: Status: 200
}

// ExampleContext_FinishSpan demonstrates ending a child span with success.
func ExampleContext_FinishSpan() {
	a := app.MustNew(
		app.WithObservability(app.WithTracing(tracing.WithNoop())),
	)
	a.GET("/ping", func(c *app.Context) {
		_, span := c.StartSpan("check")
		defer c.FinishSpan(span)
		if err := c.JSON(http.StatusOK, map[string]string{"ok": "true"}); err != nil {
			log.Printf("Failed to write response: %v", err)
		}
	})
	req := httptest.NewRequest(http.MethodGet, "/ping", nil)
	resp, err := a.Test(context.Background(), req)
	if err != nil {
		log.Fatal(err)
	}
	fmt.Printf("Status: %d\n", resp.StatusCode)
	//nolint:errcheck // example cleanup
	resp.Body.Close()
	// Output: Status: 200
}

// ExampleContext_FinishSpanWithError demonstrates ending a span with an error.
func ExampleContext_FinishSpanWithError() {
	a := app.MustNew(
		app.WithObservability(app.WithTracing(tracing.WithNoop())),
	)
	a.GET("/fail", func(c *app.Context) {
		_, span := c.StartSpan("op")
		err := errors.New("something failed")
		c.FinishSpanWithError(span, err)
		if werr := c.JSON(http.StatusInternalServerError, map[string]string{"error": err.Error()}); werr != nil {
			log.Printf("Failed to write response: %v", werr)
		}
	})
	req := httptest.NewRequest(http.MethodGet, "/fail", nil)
	resp, err := a.Test(context.Background(), req)
	if err != nil {
		log.Fatal(err)
	}
	fmt.Printf("Status: %d\n", resp.StatusCode)
	//nolint:errcheck // example cleanup
	resp.Body.Close()
	// Output: Status: 500
}

// ExampleContext_WithSpan demonstrates running a function under a span.
func ExampleContext_WithSpan() {
	a := app.MustNew(
		app.WithObservability(app.WithTracing(tracing.WithNoop())),
	)
	a.GET("/user/:id", func(c *app.Context) {
		id := c.Param("id")
		err := c.WithSpan("fetch-user", func(ctx context.Context) error {
			_ = ctx
			_ = id
			return nil
		})
		if err != nil {
			if werr := c.JSON(http.StatusInternalServerError, map[string]string{"error": err.Error()}); werr != nil {
				log.Printf("Failed to write response: %v", werr)
			}
			return
		}
		if werr := c.JSON(http.StatusOK, map[string]string{"id": id}); werr != nil {
			log.Printf("Failed to write response: %v", werr)
		}
	})
	req := httptest.NewRequest(http.MethodGet, "/user/123", nil)
	resp, err := a.Test(context.Background(), req)
	if err != nil {
		log.Fatal(err)
	}
	fmt.Printf("Status: %d\n", resp.StatusCode)
	//nolint:errcheck // example cleanup
	resp.Body.Close()
	// Output: Status: 200
}

// ExampleContext_AddCounter demonstrates adding to a counter by an arbitrary amount.
func ExampleContext_AddCounter() {
	a := app.MustNew(
		app.WithObservability(app.WithMetrics(metrics.WithStdout())),
	)

	a.POST("/upload", func(c *app.Context) {
		// Simulate processing N bytes
		bytesProcessed := int64(1024)
		c.AddCounter("bytes_processed", bytesProcessed, attribute.String("type", "upload"))
		c.IncrementCounter("uploads_total")
		if err := c.JSON(http.StatusOK, map[string]string{"status": "ok"}); err != nil {
			log.Printf("Failed to write response: %v", err)
		}
	})

	req := httptest.NewRequest(http.MethodPost, "/upload", nil)
	resp, err := a.Test(context.Background(), req)
	if err != nil {
		log.Fatal(err)
	}
	fmt.Printf("Status: %d\n", resp.StatusCode)
	//nolint:errcheck // example cleanup
	resp.Body.Close()
	// Output: Status: 200
}

// ExampleWithErrorStatusResolver maps a sentinel error to 404 without changing the formatter.
func ExampleWithErrorStatusResolver() {
	errNotFound := errors.New("user not found")
	a := app.MustNew(
		app.WithErrorStatusResolver(riverrors.StatusResolverFunc(func(err error) int {
			if errors.Is(err, errNotFound) {
				return http.StatusNotFound
			}
			return riverrors.DefaultStatusResolver{}.Resolve(err)
		})),
	)
	a.GET("/users", func(c *app.Context) {
		c.Fail(errNotFound)
	})

	rec := httptest.NewRecorder()
	a.Router().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/users", nil))
	var body map[string]any
	if err := json.NewDecoder(rec.Body).Decode(&body); err != nil {
		log.Fatal(err)
	}
	fmt.Println(rec.Code)
	fmt.Println(body["title"])
	fmt.Println(body["detail"])
	// Output:
	// 404
	// Not Found
	// user not found
}

// ExampleWithExposeInternalErrors shows that 5xx details stay hidden unless exposure is enabled.
func ExampleWithExposeInternalErrors() {
	secret := errors.New("database authentication failed")
	hidden := app.MustNew()
	hidden.GET("/internal", func(c *app.Context) {
		c.InternalError(secret)
	})
	exposed := app.MustNew(app.WithExposeInternalErrors(true))
	exposed.GET("/internal", func(c *app.Context) {
		c.InternalError(secret)
	})

	for _, a := range []*app.App{hidden, exposed} {
		rec := httptest.NewRecorder()
		a.Router().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/internal", nil))
		fmt.Println(rec.Code)
		fmt.Println(strings.Contains(rec.Body.String(), secret.Error()))
	}
	// Output:
	// 500
	// false
	// 500
	// true
}
