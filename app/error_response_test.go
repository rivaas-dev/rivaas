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

//go:build !integration

package app

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/otel/trace"

	"rivaas.dev/logging"
	"rivaas.dev/router"
	"rivaas.dev/validation"

	stderrors "errors"
	riverrors "rivaas.dev/errors"
)

const issue2Secret = "pq: password authentication failed for user admin"

type sensitiveError struct {
	message string
	code    string
	details map[string]any
}

func (e *sensitiveError) Error() string { return e.message }

func (e *sensitiveError) Code() string { return e.code }

func (e *sensitiveError) Details() any { return e.details }

func (e *sensitiveError) HTTPStatus() int { return http.StatusInternalServerError }

type statusError struct {
	message string
	status  int
}

func (e *statusError) Error() string { return e.message }

func (e *statusError) HTTPStatus() int { return e.status }

type countingResolver struct {
	calls  int
	status int
}

func (r *countingResolver) Resolve(error) int {
	r.calls++
	return r.status
}

type captureFormatter struct {
	got         error
	contentType string
	body        any
}

func (f *captureFormatter) Format(_ *http.Request, status int, err error) riverrors.Response {
	f.got = err
	body := f.body
	if body == nil {
		body = map[string]any{"detail": err.Error(), "status": status}
	}
	headers := make(http.Header)
	headers.Set("X-Error-ID", "err-test")
	contentType := f.contentType
	if contentType == "" {
		contentType = "application/vnd.custom+json"
	}
	return riverrors.Response{
		ContentType: contentType,
		Body:        body,
		Headers:     headers,
	}
}

func testApp(t *testing.T, opts ...Option) *App {
	t.Helper()
	base := []Option{
		WithServiceName("test"),
		WithServiceVersion("1.0.0"),
	}
	a, err := New(append(base, opts...)...)
	require.NoError(t, err)
	return a
}

func testContext(t *testing.T, a *App) *Context {
	t.Helper()
	c, err := TestContextWithBodyAndApp(a, http.MethodGet, "/internal", nil)
	require.NoError(t, err)
	return c
}

func recorderOf(t *testing.T, c *Context) *httptest.ResponseRecorder {
	t.Helper()
	rec, ok := c.Response.(*httptest.ResponseRecorder)
	require.True(t, ok)
	return rec
}

func bodyMap(t *testing.T, rec *httptest.ResponseRecorder) map[string]any {
	t.Helper()
	var body map[string]any
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &body))
	return body
}

func TestFailResponses(t *testing.T) {
	t.Parallel()

	secret := &sensitiveError{
		message: issue2Secret,
		code:    "DB_AUTH",
		details: map[string]any{"user": "admin"},
	}
	wrapped := fmt.Errorf("query: %w", secret)
	clientErr := &sensitiveError{
		message: "Invalid email address",
		code:    "EMAIL_INVALID",
		details: map[string]any{"field": "email"},
	}
	validationErr := &validation.Error{Fields: []validation.FieldError{{
		Path:    "email",
		Message: "is required",
		Code:    "required",
	}}}

	tests := []struct {
		name           string
		opts           func(resolver *countingResolver) []Option
		track          bool
		resolverStatus int
		wantCalls      int
		invoke         func(*Context)
		wantStatus     int
		wantCT         string
		rejectCT       string
		contains       []string
		excludes       []string
		aborted        bool
		emptyBody      bool
	}{
		{
			name:       "nil fail is a no-op",
			invoke:     func(c *Context) { c.Fail(nil) },
			wantStatus: http.StatusOK,
			emptyBody:  true,
		},
		{
			name:       "nil explicit status uses status text",
			invoke:     func(c *Context) { c.FailStatus(http.StatusNotFound, nil) },
			wantStatus: http.StatusNotFound,
			contains:   []string{"Not Found"},
			aborted:    true,
		},
		{
			name:           "explicit status skips resolver",
			track:          true,
			resolverStatus: http.StatusTeapot,
			wantCalls:      0,
			invoke:         func(c *Context) { c.FailStatus(http.StatusNotFound, stderrors.New("missing")) },
			wantStatus:     http.StatusNotFound,
			aborted:        true,
		},
		{
			name: "custom resolver does not follow the formatter",
			opts: func(*countingResolver) []Option {
				return []Option{WithErrorFormatterFor("", riverrors.WithSimple())}
			},
			track:          true,
			resolverStatus: http.StatusNotFound,
			wantCalls:      1,
			invoke:         func(c *Context) { c.Fail(stderrors.New("missing user")) },
			wantStatus:     http.StatusNotFound,
			wantCT:         "application/json",
			rejectCT:       "problem+json",
			contains:       []string{"missing user"},
			aborted:        true,
		},
		{
			name: "rfc9457 hides wrapped server error",
			opts: func(*countingResolver) []Option {
				return []Option{WithErrorFormatterFor("", riverrors.WithRFC9457("https://api.example.com/problems"))}
			},
			invoke:     func(c *Context) { c.InternalError(wrapped) },
			wantStatus: http.StatusInternalServerError,
			wantCT:     "application/problem+json",
			contains:   []string{"Internal Server Error"},
			excludes:   []string{issue2Secret, "DB_AUTH", "admin"},
			aborted:    true,
		},
		{
			name: "simple hides wrapped server error",
			opts: func(*countingResolver) []Option {
				return []Option{WithErrorFormatterFor("", riverrors.WithSimple())}
			},
			invoke:     func(c *Context) { c.InternalError(wrapped) },
			wantStatus: http.StatusInternalServerError,
			wantCT:     "application/json",
			contains:   []string{"Internal Server Error"},
			excludes:   []string{issue2Secret, "DB_AUTH", "admin"},
			aborted:    true,
		},
		{
			name: "jsonapi hides wrapped server error",
			opts: func(*countingResolver) []Option {
				return []Option{WithErrorFormatterFor("", riverrors.WithJSONAPI())}
			},
			invoke:     func(c *Context) { c.InternalError(wrapped) },
			wantStatus: http.StatusInternalServerError,
			wantCT:     "application/vnd.api+json",
			contains:   []string{"Internal Server Error"},
			excludes:   []string{issue2Secret, "DB_AUTH", "admin"},
			aborted:    true,
		},
		{
			name: "exposure shows the original server error",
			opts: func(*countingResolver) []Option {
				return []Option{WithExposeInternalErrors(true)}
			},
			invoke:     func(c *Context) { c.InternalError(stderrors.New(issue2Secret)) },
			wantStatus: http.StatusInternalServerError,
			contains:   []string{issue2Secret},
			aborted:    true,
		},
		{
			name: "explicit disable hides the server error",
			opts: func(*countingResolver) []Option {
				return []Option{WithExposeInternalErrors(false)}
			},
			invoke:     func(c *Context) { c.InternalError(stderrors.New(issue2Secret)) },
			wantStatus: http.StatusInternalServerError,
			excludes:   []string{issue2Secret},
			aborted:    true,
		},
		{
			name: "development hides server error text",
			opts: func(*countingResolver) []Option {
				return []Option{WithEnvironment(EnvironmentDevelopment)}
			},
			invoke:     func(c *Context) { c.InternalError(stderrors.New(issue2Secret)) },
			wantStatus: http.StatusInternalServerError,
			contains:   []string{"Internal Server Error"},
			excludes:   []string{"password authentication"},
			aborted:    true,
		},
		{
			name: "production hides server error text",
			opts: func(*countingResolver) []Option {
				return []Option{WithEnvironment(EnvironmentProduction)}
			},
			invoke:     func(c *Context) { c.InternalError(stderrors.New(issue2Secret)) },
			wantStatus: http.StatusInternalServerError,
			contains:   []string{"Internal Server Error"},
			excludes:   []string{"password authentication"},
			aborted:    true,
		},
		{
			name:       "service unavailable keeps 503 and generic text",
			invoke:     func(c *Context) { c.ServiceUnavailable(stderrors.New("Redis connection refused")) },
			wantStatus: http.StatusServiceUnavailable,
			contains:   []string{"Service Unavailable"},
			excludes:   []string{"Redis"},
			aborted:    true,
		},
		{
			name:       "validation error keeps field details",
			invoke:     func(c *Context) { c.Fail(validationErr) },
			wantStatus: http.StatusUnprocessableEntity,
			contains:   []string{"is required", "validation_error", "email"},
			aborted:    true,
		},
		{
			name:       "client error keeps code and details",
			invoke:     func(c *Context) { c.BadRequest(clientErr) },
			wantStatus: http.StatusBadRequest,
			contains:   []string{"Invalid email address", "EMAIL_INVALID", "email"},
			aborted:    true,
		},
		{
			name:       "nonstandard 5xx uses generic 500 text",
			invoke:     func(c *Context) { c.FailStatus(599, stderrors.New(issue2Secret)) },
			wantStatus: 599,
			contains:   []string{"Internal Server Error"},
			excludes:   []string{issue2Secret},
			aborted:    true,
		},
		{
			name: "resolver status 200 becomes 500",
			opts: func(*countingResolver) []Option {
				return []Option{WithErrorStatusResolver(riverrors.StatusResolverFunc(func(error) int {
					return http.StatusOK
				}))}
			},
			invoke:     func(c *Context) { c.Fail(stderrors.New(issue2Secret)) },
			wantStatus: http.StatusInternalServerError,
			excludes:   []string{issue2Secret},
			aborted:    true,
		},
		{
			name:       "error type status 200 becomes 500",
			invoke:     func(c *Context) { c.Fail(&statusError{message: issue2Secret, status: http.StatusOK}) },
			wantStatus: http.StatusInternalServerError,
			excludes:   []string{issue2Secret},
			aborted:    true,
		},
	}

	for _, status := range []int{400, 499, 500, 599} {
		tests = append(tests, struct {
			name           string
			opts           func(resolver *countingResolver) []Option
			track          bool
			resolverStatus int
			wantCalls      int
			invoke         func(*Context)
			wantStatus     int
			wantCT         string
			rejectCT       string
			contains       []string
			excludes       []string
			aborted        bool
			emptyBody      bool
		}{
			name:       fmt.Sprintf("valid status %d", status),
			invoke:     func(c *Context) { c.FailStatus(status, stderrors.New("boundary")) },
			wantStatus: status,
			aborted:    true,
		})
	}
	for _, status := range []int{-1, 0, 100, 200, 302, 399, 600, 999} {
		tests = append(tests, struct {
			name           string
			opts           func(resolver *countingResolver) []Option
			track          bool
			resolverStatus int
			wantCalls      int
			invoke         func(*Context)
			wantStatus     int
			wantCT         string
			rejectCT       string
			contains       []string
			excludes       []string
			aborted        bool
			emptyBody      bool
		}{
			name:       fmt.Sprintf("invalid status %d", status),
			invoke:     func(c *Context) { c.FailStatus(status, stderrors.New(issue2Secret)) },
			wantStatus: http.StatusInternalServerError,
			excludes:   []string{issue2Secret},
			aborted:    true,
		})
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			var resolver *countingResolver
			var opts []Option
			if tt.track {
				resolver = &countingResolver{status: tt.resolverStatus}
				opts = append(opts, WithErrorStatusResolver(resolver))
			}
			if tt.opts != nil {
				opts = append(opts, tt.opts(resolver)...)
			}
			a := testApp(t, opts...)
			c := testContext(t, a)
			assert.NotPanics(t, func() { tt.invoke(c) })

			rec := recorderOf(t, c)
			if tt.wantStatus != 0 {
				assert.Equal(t, tt.wantStatus, rec.Code)
			}
			assert.Equal(t, tt.aborted, c.IsAborted())
			if tt.emptyBody {
				assert.Empty(t, rec.Body.String())
			}
			if tt.wantCT != "" {
				assert.Contains(t, rec.Header().Get("Content-Type"), tt.wantCT)
			}
			if tt.rejectCT != "" {
				assert.NotContains(t, rec.Header().Get("Content-Type"), tt.rejectCT)
			}
			for _, text := range tt.contains {
				assert.Contains(t, rec.Body.String(), text)
			}
			for _, text := range tt.excludes {
				assert.NotContains(t, rec.Body.String(), text)
			}
			if tt.track {
				assert.Equal(t, tt.wantCalls, resolver.calls)
			}
		})
	}
}

func TestFail_ContentNegotiationPreservesContentType(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name    string
		accept  string
		wantCT  string
		status  int
		call    func(*Context, error)
		message string
	}{
		{
			name:    "rfc9457",
			accept:  "application/problem+json",
			wantCT:  "application/problem+json",
			status:  http.StatusBadRequest,
			message: "Invalid email address",
			call:    func(c *Context, err error) { c.BadRequest(err) },
		},
		{
			name:    "simple",
			accept:  "application/json",
			wantCT:  "application/json",
			status:  http.StatusBadRequest,
			message: "Invalid email address",
			call:    func(c *Context, err error) { c.BadRequest(err) },
		},
		{
			name:    "jsonapi",
			accept:  "application/vnd.api+json",
			wantCT:  "application/vnd.api+json",
			status:  http.StatusBadRequest,
			message: "Invalid email address",
			call:    func(c *Context, err error) { c.BadRequest(err) },
		},
	}

	a := testApp(t,
		WithErrorFormatterFor("application/problem+json", riverrors.WithRFC9457("https://api.example.com/problems")),
		WithErrorFormatterFor("application/json", riverrors.WithSimple()),
		WithErrorFormatterFor("application/vnd.api+json", riverrors.WithJSONAPI()),
		WithDefaultErrorFormat("application/problem+json"),
	)

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			c := testContext(t, a)
			c.Request.Header.Set("Accept", tt.accept)
			tt.call(c, stderrors.New(tt.message))
			rec := recorderOf(t, c)
			assert.Equal(t, tt.status, rec.Code)
			assert.Contains(t, rec.Header().Get("Content-Type"), tt.wantCT)
			assert.Contains(t, rec.Body.String(), tt.message)
		})
	}
}

func TestFail_CustomFormatterHeadersAndContentType(t *testing.T) {
	t.Parallel()

	formatter := &captureFormatter{}
	a := testApp(t, WithErrorFormatters(map[string]riverrors.Formatter{
		"application/vnd.custom+json": formatter,
	}), WithDefaultErrorFormat("application/vnd.custom+json"))
	c := testContext(t, a)
	c.Request.Header.Set("Accept", "application/vnd.custom+json")
	c.BadRequest(stderrors.New("Invalid email address"))

	rec := recorderOf(t, c)
	assert.Equal(t, "application/vnd.custom+json", rec.Header().Get("Content-Type"))
	assert.Equal(t, "err-test", rec.Header().Get("X-Error-ID"))
	assert.Contains(t, rec.Body.String(), "Invalid email address")
	require.Error(t, formatter.got)
	assert.Equal(t, "Invalid email address", formatter.got.Error())
}

func TestCaptureFormatter_DoesNotReceiveOriginal5xx(t *testing.T) {
	t.Parallel()

	formatter := &captureFormatter{}
	a := testApp(t, WithErrorFormatters(map[string]riverrors.Formatter{
		"application/vnd.custom+json": formatter,
	}), WithDefaultErrorFormat("application/vnd.custom+json"))
	c := testContext(t, a)
	c.Request.Header.Set("Accept", "application/vnd.custom+json")
	original := &sensitiveError{message: issue2Secret, code: "DB_AUTH", details: map[string]any{"user": "admin"}}
	c.InternalError(fmt.Errorf("wrap: %w", original))

	require.NotNil(t, formatter.got)
	assert.NotContains(t, formatter.got.Error(), issue2Secret)
	assert.NotErrorIs(t, formatter.got, original)
	var got *sensitiveError
	assert.NotErrorAs(t, formatter.got, &got)
	assert.Nil(t, stderrors.Unwrap(formatter.got))
}

func TestTypeResolver_SeesPublicError(t *testing.T) {
	t.Parallel()

	a := testApp(t, WithErrorFormatterFor("",
		riverrors.WithRFC9457("https://api.example.com/problems"),
		riverrors.WithProblemTypeResolver(func(err error) string {
			return "problem:" + err.Error()
		}),
	))
	tests := []struct {
		name     string
		invoke   func(*Context)
		contains string
		excludes string
	}{
		{
			name:     "server error",
			invoke:   func(c *Context) { c.InternalError(stderrors.New(issue2Secret)) },
			contains: "problem:Internal Server Error",
			excludes: issue2Secret,
		},
		{
			name:     "client error",
			invoke:   func(c *Context) { c.BadRequest(stderrors.New("Invalid email address")) },
			contains: "problem:Invalid email address",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			c := testContext(t, a)
			tt.invoke(c)
			body := recorderOf(t, c).Body.String()
			assert.Contains(t, body, tt.contains)
			if tt.excludes != "" {
				assert.NotContains(t, body, tt.excludes)
			}
		})
	}
}

func TestLogging_StatusNormalization(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name         string
		expose       bool
		trace        bool
		invoke       func(*Context)
		wantStatus   int
		secretInBody bool
		wantNorm     bool
		handlerText  string
	}{
		{
			name:         "invalid status stays hidden",
			invoke:       func(c *Context) { c.FailStatus(http.StatusOK, stderrors.New(issue2Secret)) },
			wantStatus:   http.StatusInternalServerError,
			wantNorm:     true,
			handlerText:  issue2Secret,
			secretInBody: false,
		},
		{
			name:         "invalid status can be exposed",
			expose:       true,
			invoke:       func(c *Context) { c.FailStatus(http.StatusOK, stderrors.New(issue2Secret)) },
			wantStatus:   http.StatusInternalServerError,
			wantNorm:     true,
			handlerText:  issue2Secret,
			secretInBody: true,
		},
		{
			name:        "invalid status logs are separate and traced",
			trace:       true,
			invoke:      func(c *Context) { c.FailStatus(http.StatusOK, stderrors.New(issue2Secret)) },
			wantStatus:  http.StatusInternalServerError,
			wantNorm:    true,
			handlerText: issue2Secret,
		},
		{
			name:        "valid client status has no normalization record",
			invoke:      func(c *Context) { c.BadRequest(stderrors.New("Invalid email address")) },
			wantStatus:  http.StatusBadRequest,
			handlerText: "Invalid email address",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			buf := &bytes.Buffer{}
			a := loggedApp(t, buf, WithExposeInternalErrors(tt.expose))
			c := testContext(t, a)
			if tt.trace {
				attachTrace(t, c)
			}
			tt.invoke(c)
			require.NoError(t, a.logging.FlushBuffer())

			body := recorderOf(t, c).Body.String()
			assert.Equal(t, tt.wantStatus, recorderOf(t, c).Code)
			if tt.secretInBody {
				assert.Contains(t, body, issue2Secret)
			} else if tt.wantNorm {
				assert.NotContains(t, body, issue2Secret)
			}

			entries, err := logging.ParseJSONLogEntries(buf)
			require.NoError(t, err)
			var norm, handler int
			for _, entry := range entries {
				if tt.trace {
					assert.Equal(t, "ERROR", entry.Level)
					assert.Equal(t, "00000000000000000000000000000001", entry.Attrs["trace_id"])
				}
				switch entry.Message {
				case "Invalid HTTP error status; falling back to 500":
					norm++
					assert.EqualValues(t, http.StatusOK, entry.Attrs["original_status"])
					assert.EqualValues(t, http.StatusInternalServerError, entry.Attrs["status"])
				case "handler error":
					handler++
					assert.EqualValues(t, tt.wantStatus, entry.Attrs["status"])
					assert.Contains(t, fmt.Sprint(entry.Attrs["error"]), tt.handlerText)
				}
			}
			if tt.wantNorm {
				assert.Equal(t, 1, norm)
			} else {
				assert.Equal(t, 0, norm)
			}
			assert.Equal(t, 1, handler)
		})
	}
}

func TestWriteError_EncodingFailureStillLogsHandlerError(t *testing.T) {
	t.Parallel()

	buf := &bytes.Buffer{}
	formatter := &captureFormatter{body: make(chan int)}
	a := loggedApp(t, buf, WithErrorFormatters(map[string]riverrors.Formatter{
		"application/vnd.custom+json": formatter,
	}), WithDefaultErrorFormat("application/vnd.custom+json"))
	c := testContext(t, a)
	c.Request.Header.Set("Accept", "application/vnd.custom+json")
	c.BadRequest(stderrors.New("Invalid email address"))
	require.NoError(t, a.logging.FlushBuffer())

	assert.Contains(t, buf.String(), "handler error")
	assert.Contains(t, buf.String(), "failed to write JSON response")
	assert.Equal(t, http.StatusOK, recorderOf(t, c).Code)
}

func TestRFC9457_MetadataSurvivesSanitization(t *testing.T) {
	t.Parallel()

	a := testApp(t, WithErrorFormatterFor("",
		riverrors.WithRFC9457(""),
		riverrors.WithProblemErrorIDGenerator(func() string { return "err-fixed" }),
	))
	c := testContext(t, a)
	c.InternalError(stderrors.New(issue2Secret))
	body := bodyMap(t, recorderOf(t, c))
	assert.Equal(t, "err-fixed", body["error_id"])
	assert.Equal(t, "/internal", body["instance"])
	assert.Equal(t, "Internal Server Error", body["detail"])
	assert.Equal(t, float64(500), body["status"])
}

func TestWriteFormattedError(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name       string
		nilWriter  bool
		response   riverrors.Response
		wantErr    error
		wantStatus int
		wantCT     string
		wantHeader string
	}{
		{
			name:      "nil response",
			nilWriter: true,
			response: riverrors.Response{
				Body: map[string]string{"error": "Internal Server Error"},
			},
			wantErr: router.ErrContextResponseNil,
		},
		{
			name: "empty content type falls back to json",
			response: riverrors.Response{
				Body:    map[string]string{"error": "Bad Request"},
				Headers: http.Header{"X-Error-ID": []string{"id-1"}},
			},
			wantStatus: http.StatusBadRequest,
			wantCT:     "application/json",
			wantHeader: "id-1",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			var rec *httptest.ResponseRecorder
			rc := &router.Context{}
			if !tt.nilWriter {
				rec = httptest.NewRecorder()
				rc.Response = rec
			}
			c := &Context{Context: rc}
			err := c.writeFormattedError(tt.wantStatus, tt.response)
			if tt.wantErr != nil {
				assert.ErrorIs(t, err, tt.wantErr)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tt.wantStatus, rec.Code)
			assert.Contains(t, rec.Header().Get("Content-Type"), tt.wantCT)
			assert.Equal(t, tt.wantHeader, rec.Header().Get("X-Error-ID"))
		})
	}
}

func loggedApp(t *testing.T, buf *bytes.Buffer, opts ...Option) *App {
	t.Helper()
	base := []Option{
		WithObservability(WithLogging(
			logging.WithJSONHandler(),
			logging.WithOutput(buf),
			logging.WithLevel(logging.LevelDebug),
		)),
	}
	return testApp(t, append(base, opts...)...)
}

func attachTrace(t *testing.T, c *Context) {
	t.Helper()
	tid, err := trace.TraceIDFromHex("00000000000000000000000000000001")
	require.NoError(t, err)
	sid, err := trace.SpanIDFromHex("0000000000000001")
	require.NoError(t, err)
	sc := trace.NewSpanContext(trace.SpanContextConfig{TraceID: tid, SpanID: sid})
	c.Request = c.Request.WithContext(trace.ContextWithSpanContext(c.Request.Context(), sc))
}
