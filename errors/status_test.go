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

package errors

import (
	"fmt"
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	stderrors "errors"
)

func TestDefaultStatusResolver_Resolve(t *testing.T) {
	t.Parallel()

	resolver := DefaultStatusResolver{}
	typed := &testErrorWithStatus{message: "missing", status: http.StatusNotFound}

	tests := []struct {
		name string
		err  error
		want int
	}{
		{name: "nil error", err: nil, want: http.StatusInternalServerError},
		{name: "unclassified error", err: stderrors.New("boom"), want: http.StatusInternalServerError},
		{name: "error type", err: typed, want: http.StatusNotFound},
		{name: "wrapped error type", err: fmt.Errorf("load user: %w", typed), want: http.StatusNotFound},
		{
			name: "joined error chain",
			err:  stderrors.Join(stderrors.New("other"), typed),
			want: http.StatusNotFound,
		},
		{
			name: "joined error type first",
			err:  stderrors.Join(typed, stderrors.New("other")),
			want: http.StatusNotFound,
		},
		{
			name: "with status",
			err:  WithStatus(stderrors.New("gone"), http.StatusGone),
			want: http.StatusGone,
		},
		{
			name: "with status nil error",
			err:  WithStatus(nil, http.StatusNoContent),
			want: http.StatusNoContent,
		},
		{
			name: "declared success status unchanged",
			err:  WithStatus(stderrors.New("ok"), http.StatusOK),
			want: http.StatusOK,
		},
		{
			name: "declared zero status unchanged",
			err:  WithStatus(stderrors.New("zero"), 0),
			want: 0,
		},
		{
			name: "declared invalid status unchanged",
			err:  &testErrorWithStatus{message: "bad", status: 999},
			want: 999,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			assert.Equal(t, tt.want, resolver.Resolve(tt.err))
		})
	}
}

func TestStatusResolverFunc(t *testing.T) {
	t.Parallel()

	errNotFound := stderrors.New("user not found")
	errConflict := stderrors.New("email exists")

	resolver := StatusResolverFunc(func(err error) int {
		switch {
		case stderrors.Is(err, errNotFound):
			return http.StatusNotFound
		case stderrors.Is(err, errConflict):
			return http.StatusConflict
		default:
			return DefaultStatusResolver{}.Resolve(err)
		}
	})

	tests := []struct {
		name string
		err  error
		want int
	}{
		{name: "wrapped sentinel", err: fmt.Errorf("get user: %w", errNotFound), want: http.StatusNotFound},
		{name: "conflict sentinel", err: errConflict, want: http.StatusConflict},
		{
			name: "declared status",
			err:  &testErrorWithStatus{message: "invalid", status: http.StatusBadRequest},
			want: http.StatusBadRequest,
		},
		{name: "unknown error", err: stderrors.New("unknown"), want: http.StatusInternalServerError},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			assert.Equal(t, tt.want, resolver.Resolve(tt.err))
		})
	}

	var iface StatusResolver = resolver
	require.NotNil(t, iface)
}

func TestWithStatus_ErrorText(t *testing.T) {
	t.Parallel()

	inner := stderrors.New("missing row")
	tests := []struct {
		name   string
		err    error
		status int
		want   string
		is     error
	}{
		{name: "keeps inner text", err: inner, status: http.StatusNotFound, want: "missing row", is: inner},
		{name: "nil uses status text", err: nil, status: http.StatusNotFound, want: http.StatusText(http.StatusNotFound)},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			wrapped := WithStatus(tt.err, tt.status)
			assert.Equal(t, tt.want, wrapped.Error())
			if tt.is != nil {
				assert.ErrorIs(t, wrapped, tt.is)
			}
		})
	}
}
