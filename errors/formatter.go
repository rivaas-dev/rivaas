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

package errors

import (
	"fmt"
	"net/http"
)

// Formatter defines how errors are formatted in HTTP responses.
// Implementations are framework-agnostic and work with any HTTP handler.
//
// Format does not choose or change the HTTP status. The caller resolves
// the status, then passes it in. See [StatusResolver].
//
// Example:
//
//	resolver := errors.DefaultStatusResolver{}
//	formatter := errors.MustNew(errors.WithRFC9457("https://api.example.com/problems"))
//	status := resolver.Resolve(err)
//	response := formatter.Format(req, status, err)
//	w.Header().Set("Content-Type", response.ContentType)
//	w.WriteHeader(status)
//	json.NewEncoder(w).Encode(response.Body)
type Formatter interface {
	// Format converts an error into HTTP response components.
	// status is copied into the body. Format does not validate it or
	// replace it with a status read from err.
	//
	// err must be non-nil. A nil err panics.
	//
	// Example:
	//
	//	response := formatter.Format(req, status, err)
	//	w.Header().Set("Content-Type", response.ContentType)
	//	w.WriteHeader(status)
	//	json.NewEncoder(w).Encode(response.Body)
	//
	// Parameters:
	//   - req: HTTP request context (used for instance URI in RFC9457)
	//   - status: HTTP status chosen by the caller
	//   - err: Error to format
	//
	// Returns a Response containing content type, body, and optional headers.
	// The caller writes status.
	Format(req *http.Request, status int, err error) Response
}

// Response represents a formatted error response.
// It contains the components needed to write an HTTP error body.
// The caller owns the HTTP status and must not read it from Response.
//
// Example:
//
//	response := formatter.Format(req, status, err)
//	w.Header().Set("Content-Type", response.ContentType)
//	if response.Headers != nil {
//		for k, v := range response.Headers {
//			for _, val := range v {
//				w.Header().Add(k, val)
//			}
//		}
//	}
//	w.WriteHeader(status)
//	json.NewEncoder(w).Encode(response.Body)
type Response struct {
	// ContentType is the Content-Type header value.
	ContentType string

	// Body is the response body (will be marshaled to JSON/XML/etc).
	Body any

	// Headers contains additional headers to set (optional).
	Headers http.Header
}

// ErrorType allows errors to declare their own HTTP status code.
// Domain errors can optionally implement this interface to control their status code.
//
// Example:
//
//	type ValidationError struct {
//		Message string
//	}
//
//	func (e ValidationError) Error() string {
//		return e.Message
//	}
//
//	func (e ValidationError) HTTPStatus() int {
//		return http.StatusBadRequest
//	}
type ErrorType interface {
	error
	// HTTPStatus returns the HTTP status code for this error.
	HTTPStatus() int
}

// ErrorDetails allows errors to provide additional structured information.
// Domain errors can implement this interface to expose field-level details.
//
// Example:
//
//	type ValidationError struct {
//		Message string
//		Fields  []FieldError
//	}
//
//	func (e ValidationError) Error() string {
//		return e.Message
//	}
//
//	func (e ValidationError) Details() any {
//		return e.Fields
//	}
type ErrorDetails interface {
	error
	// Details returns structured information about the error.
	Details() any
}

// ErrorCode allows errors to provide a machine-readable code.
// Domain errors can implement this interface to expose application-specific error codes.
//
// Example:
//
//	type NotFoundError struct {
//		Resource string
//	}
//
//	func (e NotFoundError) Error() string {
//		return fmt.Sprintf("%s not found", e.Resource)
//	}
//
//	func (e NotFoundError) Code() string {
//		return "RESOURCE_NOT_FOUND"
//	}
type ErrorCode interface {
	error
	// Code returns a machine-readable error code.
	Code() string
}

// New creates a new Formatter with the given options.
// Default (no options) is RFC9457 with empty base URL.
// Exactly one of WithRFC9457, WithJSONAPI, or WithSimple must be implied (default or explicit); passing multiple formatter types returns an error.
//
// Example:
//
//	formatter, err := errors.New(errors.WithRFC9457("https://api.example.com/problems"))
//	if err != nil {
//	    return err
//	}
func New(opts ...Option) (Formatter, error) {
	cfg := defaultConfig()
	for i, opt := range opts {
		if opt == nil {
			return nil, fmt.Errorf("errors: option at index %d cannot be nil", i)
		}
		opt(cfg)
	}
	if err := cfg.validate(); err != nil {
		return nil, fmt.Errorf("errors: %w", err)
	}
	return formatterFromConfig(cfg), nil
}

// MustNew creates a new Formatter or panics on error.
// Use in main or app wiring where panic is acceptable.
//
// Example:
//
//	formatter := errors.MustNew(errors.WithRFC9457("https://api.example.com/problems"))
func MustNew(opts ...Option) Formatter {
	f, err := New(opts...)
	if err != nil {
		panic(err)
	}
	return f
}

// formatterFromConfig builds a Formatter from validated config.
func formatterFromConfig(cfg *config) Formatter {
	switch cfg.kind {
	case kindJSONAPI:
		return &JSONAPI{}
	case kindSimple:
		return &Simple{}
	case kindRFC9457, 0:
		fallthrough
	default:
		return &RFC9457{
			BaseURL:          cfg.rfc9457BaseURL,
			TypeResolver:     cfg.typeResolver,
			ErrorIDGenerator: cfg.errorIDGenerator,
			DisableErrorID:   cfg.disableErrorID,
		}
	}
}

// WithStatus wraps an error with an explicit HTTP status code.
// The wrapped error implements ErrorType interface.
//
// This is useful when you want to override the default status code for an error.
// If err is nil, the status text for the given status code is used as the error message.
//
// Example:
//
//	return errors.WithStatus(err, http.StatusNotFound)
//	return errors.WithStatus(nil, http.StatusNoContent) // nil allowed
func WithStatus(err error, status int) error {
	return &statusError{err: err, status: status}
}

// statusError wraps an error with an explicit status code.
type statusError struct {
	err    error
	status int
}

func (e *statusError) Error() string {
	if e.err == nil {
		return http.StatusText(e.status)
	}
	return e.err.Error()
}

func (e *statusError) Unwrap() error {
	return e.err
}

func (e *statusError) HTTPStatus() int {
	return e.status
}
