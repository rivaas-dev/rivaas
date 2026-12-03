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

package errors

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestRFC9457_Format(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name      string
		formatter Formatter
		err       error
		status    int
		wantType  string
	}{
		{
			name:      "simple error",
			formatter: MustNew(WithRFC9457("https://api.example.com/problems")),
			err:       &testError{message: "something went wrong"},
			status:    http.StatusInternalServerError,
			wantType:  "about:blank",
		},
		{
			name:      "error with code",
			formatter: MustNew(WithRFC9457("https://api.example.com/problems")),
			err:       &testErrorWithCode{message: "validation failed", code: "validation_error"},
			status:    http.StatusBadRequest,
			wantType:  "https://api.example.com/problems/validation_error",
		},
		{
			name:      "supplied status overrides declared status",
			formatter: MustNew(WithRFC9457("https://api.example.com/problems")),
			err:       &testErrorWithStatus{message: "not found", status: http.StatusNotFound},
			status:    http.StatusConflict,
			wantType:  "about:blank",
		},
		{
			name:      "error with code uses supplied status",
			formatter: MustNew(WithRFC9457("https://api.example.com/problems")),
			err:       &testErrorFull{message: "bad request", code: "invalid_input", status: http.StatusBadRequest},
			status:    http.StatusUnprocessableEntity,
			wantType:  "https://api.example.com/problems/invalid_input",
		},
		{
			name: "custom type resolver",
			formatter: MustNew(
				WithRFC9457("https://api.example.com/problems"),
				WithProblemTypeResolver(func(error) string {
					return "https://api.example.com/problems/custom-type"
				}),
			),
			err:      &testError{message: "test"},
			status:   http.StatusInternalServerError,
			wantType: "https://api.example.com/problems/custom-type",
		},
		{
			name:      "no base URL",
			formatter: MustNew(WithRFC9457("")),
			err:       &testErrorWithCode{message: "test", code: "test_code"},
			status:    http.StatusInternalServerError,
			wantType:  "test_code",
		},
		{
			name: "disabled error ID",
			formatter: MustNew(
				WithRFC9457("https://api.example.com/problems"),
				WithDisableProblemErrorID(),
			),
			err:      &testError{message: "test"},
			status:   http.StatusInternalServerError,
			wantType: "about:blank",
		},
		{
			name: "custom error ID generator",
			formatter: MustNew(
				WithRFC9457("https://api.example.com/problems"),
				WithProblemErrorIDGenerator(func() string {
					return "custom-id-123"
				}),
			),
			err:      &testError{message: "test"},
			status:   http.StatusInternalServerError,
			wantType: "about:blank",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			req := httptest.NewRequest(http.MethodGet, "/test", nil)
			response := tt.formatter.Format(req, tt.status, tt.err)

			assert.Equal(t, "application/problem+json; charset=utf-8", response.ContentType, "ContentType")

			body, ok := response.Body.(ProblemDetail)
			require.True(t, ok, "Body is not ProblemDetail, got %T", response.Body)

			assert.Equal(t, tt.wantType, body.Type, "Type")
			assert.Equal(t, tt.status, body.Status, "Status")
			assert.Equal(t, http.StatusText(tt.status), body.Title, "Title")
			assert.Equal(t, tt.err.Error(), body.Detail, "Detail")
			assert.Equal(t, "/test", body.Instance, "Instance")

			// Check error_id unless disabled (only *RFC9457 has these fields)
			if rfc, isRFC := tt.formatter.(*RFC9457); isRFC {
				if rfc.DisableErrorID {
					assert.NotContains(t, body.Extensions, "error_id", "error_id should not be present when disabled")
				} else {
					assert.Contains(t, body.Extensions, "error_id", "error_id not found in extensions")
				}
				if rfc.ErrorIDGenerator != nil {
					if id, idOk := body.Extensions["error_id"].(string); idOk {
						assert.Equal(t, "custom-id-123", id, "error_id")
					}
				}
			}
		})
	}
}

func TestRFC9457_Format_WithDetails(t *testing.T) {
	t.Parallel()

	formatter := MustNew(WithRFC9457("https://api.example.com/problems"))
	err := &testErrorWithDetails{
		message: "validation failed",
		details: map[string]any{
			"field1": "error1",
			"field2": "error2",
		},
	}

	req := httptest.NewRequest(http.MethodGet, "/test", nil)
	response := formatter.Format(req, http.StatusBadRequest, err)

	body, ok := response.Body.(ProblemDetail)
	require.True(t, ok, "Body is not ProblemDetail, got %T", response.Body)

	errors, ok := body.Extensions["errors"].(map[string]any)
	require.True(t, ok, "errors not found in extensions or wrong type")
	assert.Equal(t, "error1", errors["field1"], "errors[field1]")
}

func TestRFC9457_MarshalJSON(t *testing.T) {
	t.Parallel()

	p := ProblemDetail{
		Type:     "https://api.example.com/problems/validation_error",
		Title:    "Bad Request",
		Status:   400,
		Detail:   "Validation failed",
		Instance: "/api/users",
		Extensions: map[string]any{
			"error_id": "err-123",
			"code":     "validation_error",
			"errors":   []string{"field1 is required"},
		},
	}

	data, err := json.Marshal(p)
	require.NoError(t, err, "MarshalJSON failed")

	var result map[string]any
	require.NoError(t, json.Unmarshal(data, &result), "Unmarshal failed")

	assert.Equal(t, p.Type, result["type"], "type")
	assert.Equal(t, "err-123", result["error_id"], "error_id")

	// Reserved fields should not be overwritten
	assert.NotEqual(t, "overwritten", result["type"], "reserved field 'type' was overwritten")
}
