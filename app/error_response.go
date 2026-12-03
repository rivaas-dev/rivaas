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

package app

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"

	"rivaas.dev/router"

	stderrors "errors"
	riverrors "rivaas.dev/errors"
)

// publicError returns the error passed to the formatter.
// For a 5xx status with exposure disabled, the result is a new error whose
// message is the standard status text. It does not wrap err.
// A non-standard 5xx status with no status text uses "Internal Server Error".
// For any other status, err is returned. A nil err becomes the status text.
func publicError(status int, err error, exposeInternalErrors bool) error {
	if status >= http.StatusInternalServerError && status <= maxFailStatus && !exposeInternalErrors {
		message := http.StatusText(status)
		if message == "" {
			message = http.StatusText(http.StatusInternalServerError)
		}
		return stderrors.New(message)
	}
	if err == nil {
		return stderrors.New(http.StatusText(status))
	}
	return err
}

// writeFormattedError encodes the formatter body and writes it with the
// formatter content type and headers.
//
// router.Context.JSON always sets Content-Type to application/json. This
// helper does not call it, so RFC 9457 and JSON:API types stay intact.
// Encoding matches JSON: a failure returns before headers are written.
func (c *Context) writeFormattedError(status int, response riverrors.Response) error {
	var buf strings.Builder
	buf.Grow(256)
	if err := json.NewEncoder(&buf).Encode(response.Body); err != nil {
		return fmt.Errorf("JSON encoding failed for type %T: %w", response.Body, err)
	}
	if c.Response == nil {
		return router.ErrContextResponseNil
	}

	contentType := response.ContentType
	if contentType == "" {
		contentType = "application/json; charset=utf-8"
	}
	c.Header("Content-Type", contentType)
	if response.Headers != nil {
		for key, values := range response.Headers {
			for _, value := range values {
				c.Header(key, value)
			}
		}
	}

	if rw, ok := c.Response.(router.WrittenChecker); ok {
		if !rw.Written() {
			c.Response.WriteHeader(status)
		}
	} else {
		c.Response.WriteHeader(status)
	}

	_, writeErr := c.Response.Write([]byte(buf.String()))
	return writeErr
}
