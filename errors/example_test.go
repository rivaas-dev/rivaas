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

package errors_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"

	"rivaas.dev/errors"

	stderrors "errors"
)

func writeExample(status int, response errors.Response) {
	w := httptest.NewRecorder()
	w.Header().Set("Content-Type", response.ContentType)
	w.WriteHeader(status)
	//nolint:errcheck // Example test writes to recorder; encoding cannot fail
	json.NewEncoder(w).Encode(response.Body)
	fmt.Printf("Status: %d\n", status)
	fmt.Printf("Content-Type: %s\n", response.ContentType)
}

// ExampleRFC9457 demonstrates how to use the RFC9457 formatter.
func ExampleRFC9457() {
	formatter := errors.MustNew(errors.WithRFC9457("https://api.example.com/problems"))
	err := stderrors.New("validation failed")
	req := httptest.NewRequest(http.MethodPost, "/api/users", nil)
	status := errors.DefaultStatusResolver{}.Resolve(err)
	response := formatter.Format(req, status, err)
	writeExample(status, response)
	// Output:
	// Status: 500
	// Content-Type: application/problem+json; charset=utf-8
}

// ExampleJSONAPI demonstrates how to use the JSONAPI formatter.
func ExampleJSONAPI() {
	formatter := errors.MustNew(errors.WithJSONAPI())
	err := stderrors.New("resource not found")
	req := httptest.NewRequest(http.MethodGet, "/api/users/123", nil)
	status := errors.DefaultStatusResolver{}.Resolve(err)
	response := formatter.Format(req, status, err)
	writeExample(status, response)
	// Output:
	// Status: 500
	// Content-Type: application/vnd.api+json; charset=utf-8
}

// ExampleSimple demonstrates how to use the Simple formatter.
func ExampleSimple() {
	formatter := errors.MustNew(errors.WithSimple())
	err := stderrors.New("internal server error")
	req := httptest.NewRequest(http.MethodGet, "/api/health", nil)
	status := errors.DefaultStatusResolver{}.Resolve(err)
	response := formatter.Format(req, status, err)
	writeExample(status, response)
	// Output:
	// Status: 500
	// Content-Type: application/json; charset=utf-8
}

// ExampleRFC9457_customErrorID demonstrates custom error ID generation.
func ExampleRFC9457_customErrorID() {
	formatter := errors.MustNew(
		errors.WithRFC9457("https://api.example.com/problems"),
		errors.WithProblemErrorIDGenerator(func() string {
			return "custom-id-12345"
		}),
	)

	err := stderrors.New("test error")
	req := httptest.NewRequest(http.MethodGet, "/test", nil)
	status := errors.DefaultStatusResolver{}.Resolve(err)
	response := formatter.Format(req, status, err)

	//nolint:forcetypeassert,errcheck // Safe: example test, formatter always returns ProblemDetail; encoding cannot fail
	body := response.Body.(errors.ProblemDetail)
	fmt.Printf("Error ID: %v\n", body.Extensions["error_id"])
	// Output:
	// Error ID: custom-id-12345
}

// ExampleRFC9457_disableErrorID demonstrates disabling error ID generation.
func ExampleRFC9457_disableErrorID() {
	formatter := errors.MustNew(
		errors.WithRFC9457("https://api.example.com/problems"),
		errors.WithDisableProblemErrorID(),
	)

	err := stderrors.New("test error")
	req := httptest.NewRequest(http.MethodGet, "/test", nil)
	status := errors.DefaultStatusResolver{}.Resolve(err)
	response := formatter.Format(req, status, err)

	//nolint:forcetypeassert,errcheck // Safe: example test, formatter always returns ProblemDetail; encoding cannot fail
	body := response.Body.(errors.ProblemDetail)
	if _, ok := body.Extensions["error_id"]; !ok {
		fmt.Println("Error ID is disabled")
	}
	// Output:
	// Error ID is disabled
}

// ExampleDefaultStatusResolver resolves a status from an error that declares one.
func ExampleDefaultStatusResolver() {
	err := errors.WithStatus(stderrors.New("user missing"), http.StatusNotFound)
	status := errors.DefaultStatusResolver{}.Resolve(err)
	fmt.Println(status)
	// Output:
	// 404
}

// ExampleStatusResolverFunc maps a domain sentinel and delegates the rest.
func ExampleStatusResolverFunc() {
	errNotFound := stderrors.New("user not found")
	resolver := errors.StatusResolverFunc(func(err error) int {
		if stderrors.Is(err, errNotFound) {
			return http.StatusNotFound
		}
		return errors.DefaultStatusResolver{}.Resolve(err)
	})
	fmt.Println(resolver.Resolve(errNotFound))
	fmt.Println(resolver.Resolve(stderrors.New("database timeout")))
	// Output:
	// 404
	// 500
}
