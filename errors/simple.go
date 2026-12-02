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
	"errors"
	"net/http"
)

// Simple formats errors as simple JSON objects.
// It produces responses with Content-Type "application/json".
// Format: {"error": "message", "details": {...}, "code": "..."}
//
// The caller supplies the HTTP status. Format does not read a status from the error.
//
// Example:
//
//	formatter := errors.MustNew(errors.WithSimple())
//	status := errors.DefaultStatusResolver{}.Resolve(err)
//	response := formatter.Format(req, status, err)
//	w.Header().Set("Content-Type", response.ContentType)
//	w.WriteHeader(status)
//	json.NewEncoder(w).Encode(response.Body)
type Simple struct{}

// Format converts an error into a simple JSON response.
// If the error implements ErrorDetails or ErrorCode interfaces, those are included in the response.
//
// status is accepted so Simple matches [Formatter]. The simple body does not
// include a status field. err must be non-nil.
//
// Example:
//
//	formatter := errors.MustNew(errors.WithSimple())
//	status := errors.DefaultStatusResolver{}.Resolve(err)
//	response := formatter.Format(req, status, err)
//	w.Header().Set("Content-Type", response.ContentType)
//	w.WriteHeader(status)
//	json.NewEncoder(w).Encode(response.Body)
//
// Parameters:
//   - req: HTTP request (currently unused, reserved for future use)
//   - status: HTTP status chosen by the caller
//   - err: Error to format. Must be non-nil.
//
// Returns a Response with simple JSON formatted error.
func (f *Simple) Format(req *http.Request, status int, err error) Response {
	body := map[string]any{
		"error": err.Error(),
	}

	// Add details if available
	var detailed ErrorDetails
	if errors.As(err, &detailed) {
		body["details"] = detailed.Details()
	}

	// Add code if available
	var coded ErrorCode
	if errors.As(err, &coded) {
		body["code"] = coded.Code()
	}

	return Response{
		ContentType: "application/json; charset=utf-8",
		Body:        body,
	}
}
