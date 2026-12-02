// Copyright 2026 The Rivaas Authors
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
	"net/http"

	stderrors "errors"
)

// StatusResolver maps an error to an HTTP status code.
// It does not validate, normalize, log, or rewrite the status.
//
// Implementations must be safe for concurrent Resolve calls.
// [DefaultStatusResolver] has no state and is safe to share.
//
// A resolver can map domain sentinel errors to statuses so domain
// packages do not import this package or net/http.
//
// Example:
//
//	resolver := errors.StatusResolverFunc(func(err error) int {
//		switch {
//		case stderrors.Is(err, ErrUserNotFound):
//			return http.StatusNotFound
//		default:
//			return errors.DefaultStatusResolver{}.Resolve(err)
//		}
//	})
//	status := resolver.Resolve(err)
type StatusResolver interface {
	// Resolve returns the HTTP status declared by err.
	// It returns 500 when err is nil or declares no status.
	Resolve(err error) int
}

// DefaultStatusResolver reads [ErrorType] from the error chain.
// The zero value is ready to use and is safe for concurrent use.
//
// Resolve returns HTTPStatus from the first [ErrorType] in the chain,
// including errors wrapped with [WithStatus], fmt.Errorf("%w"), and
// errors.Join. It returns that status unchanged, even when the code
// is outside the 4xx and 5xx ranges.
//
// It returns [net/http.StatusInternalServerError] when err is nil or
// when no error in the chain implements [ErrorType].
//
// Resolve does not validate the status, hide error text, or classify
// errors by their message. Callers that write HTTP responses decide
// whether the status is allowed and what the client may see.
type DefaultStatusResolver struct{}

// Resolve returns the status declared by err, or 500 when none is declared.
func (DefaultStatusResolver) Resolve(err error) int {
	var typed ErrorType
	if stderrors.As(err, &typed) {
		return typed.HTTPStatus()
	}
	return http.StatusInternalServerError
}

// StatusResolverFunc adapts a function to [StatusResolver].
// The function must not be nil. Calling Resolve on a nil function panics.
//
// The function must be safe for concurrent calls when the resolver is
// shared across requests.
type StatusResolverFunc func(error) int

// Resolve calls f.
func (f StatusResolverFunc) Resolve(err error) int {
	return f(err)
}
