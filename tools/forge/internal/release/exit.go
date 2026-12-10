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

// Package release publishes module tags and one unpublished GitHub draft.
package release

import "fmt"

// ExitError is a failed forge release and the status to exit with.
// 2 means no terminal. 3 means the release stopped before Forge could continue.
type ExitError struct {
	Code int
	Err  error
}

// Error returns the message Nabat prints.
func (e *ExitError) Error() string {
	if e == nil || e.Err == nil {
		return ""
	}

	return e.Err.Error()
}

// Unwrap returns the cause.
func (e *ExitError) Unwrap() error { return e.Err }

func stop(format string, args ...any) error {
	return &ExitError{Code: 3, Err: fmt.Errorf(format, args...)}
}
