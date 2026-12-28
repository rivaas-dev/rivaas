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

package app

import (
	"encoding/json"
	stderrors "errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"rivaas.dev/binding"
	riverrors "rivaas.dev/errors"
	"rivaas.dev/validation"
)

func TestContext_BindAs(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name    string
		body    any
		wantErr bool
	}{
		{
			name: "valid request",
			body: map[string]any{
				"name":  "Alice",
				"email": "alice@example.com",
				"age":   30,
			},
			wantErr: false,
		},
		{
			name: "missing required field",
			body: map[string]any{
				"name": "Alice",
			},
			wantErr: true,
		},
		{
			name: "invalid email format",
			body: map[string]any{
				"name":  "Alice",
				"email": "not-an-email",
				"age":   30,
			},
			wantErr: true,
		},
		{
			name:    "malformed JSON",
			body:    "not-json",
			wantErr: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			c, err := TestContextWithBody("POST", "/test", tt.body)
			require.NoError(t, err)

			req, err := c.BindAs[testBindRequest]()

			if tt.wantErr {
				require.Error(t, err)
				assert.Equal(t, testBindRequest{}, req)
				return
			}

			require.NoError(t, err)
			body, ok := tt.body.(map[string]any)
			require.True(t, ok)
			assert.Equal(t, body["name"], req.Name)
			assert.Equal(t, body["email"], req.Email)
			assert.Equal(t, body["age"], req.Age)
		})
	}
}

func TestContext_BindAs_MatchesPointerBind(t *testing.T) {
	t.Parallel()

	body := map[string]any{
		"name":  "Alice",
		"email": "alice@example.com",
		"age":   30,
	}

	typedCtx, err := TestContextWithBody("POST", "/test", body)
	require.NoError(t, err)
	got, err := typedCtx.BindAs[testBindRequest]()
	require.NoError(t, err)

	pointerCtx, err := TestContextWithBody("POST", "/test", body)
	require.NoError(t, err)
	var want testBindRequest
	require.NoError(t, pointerCtx.Bind(&want))

	assert.Equal(t, want, got)
}

func TestContext_BindAs_InvalidTargetType(t *testing.T) {
	t.Parallel()

	c, err := TestContextWithBody("POST", "/test", map[string]any{"name": "Alice"})
	require.NoError(t, err)

	got, err := c.BindAs[int]()
	require.ErrorIs(t, err, binding.ErrOutMustBePointer)
	assert.Equal(t, 0, got)

	pointer, err := c.BindAs[*testBindRequest]()
	require.ErrorIs(t, err, binding.ErrOutMustBePointer)
	assert.Nil(t, pointer)
}

func TestContext_BindAs_Map(t *testing.T) {
	t.Parallel()

	c, err := TestContextWithBody("POST", "/test", map[string]any{
		"name": "Alice",
	})
	require.NoError(t, err)

	got, err := c.BindAs[map[string]any]()
	require.NoError(t, err)
	assert.Equal(t, "Alice", got["name"])
}

func TestContext_BindAs_NilOption(t *testing.T) {
	t.Parallel()

	c, err := TestContextWithBody("POST", "/test", map[string]any{
		"name":  "Alice",
		"email": "alice@example.com",
		"age":   30,
	})
	require.NoError(t, err)

	got, err := c.BindAs[testBindRequest](nil)
	require.Error(t, err)
	assert.ErrorContains(t, err, "option at index 0 cannot be nil")
	assert.Equal(t, testBindRequest{}, got)
}

func TestContext_BindAs_Options(t *testing.T) {
	t.Parallel()

	t.Run("strict mode rejects unknown fields", func(t *testing.T) {
		t.Parallel()

		c, err := TestContextWithBody("POST", "/test", map[string]any{
			"name":    "Alice",
			"email":   "alice@example.com",
			"age":     30,
			"unknown": "field",
		})
		require.NoError(t, err)

		got, err := c.BindAs[testBindRequest](WithStrict())
		require.Error(t, err)
		assert.Equal(t, testBindRequest{}, got)
	})

	t.Run("strict mode accepts known fields", func(t *testing.T) {
		t.Parallel()

		c, err := TestContextWithBody("POST", "/test", map[string]any{
			"name":  "Alice",
			"email": "alice@example.com",
			"age":   30,
		})
		require.NoError(t, err)

		got, err := c.BindAs[testBindRequest](WithStrict())
		require.NoError(t, err)
		assert.Equal(t, "Alice", got.Name)
	})

	t.Run("partial mode allows a missing required field", func(t *testing.T) {
		t.Parallel()

		type updateRequest struct {
			Name  *string `json:"name" validate:"omitempty,min=2"`
			Email *string `json:"email" validate:"omitempty,email"`
		}

		c, err := TestContextWithBody("PATCH", "/test", map[string]any{
			"name": "Alice",
		})
		require.NoError(t, err)

		got, err := c.BindAs[updateRequest](WithPartial())
		require.NoError(t, err)
		require.NotNil(t, got.Name)
		assert.Equal(t, "Alice", *got.Name)
		assert.Nil(t, got.Email)
	})

	t.Run("partial mode rejects an invalid present field", func(t *testing.T) {
		t.Parallel()

		type updateRequest struct {
			Name *string `json:"name" validate:"omitempty,min=2"`
		}

		c, err := TestContextWithBody("PATCH", "/test", map[string]any{
			"name": "A",
		})
		require.NoError(t, err)

		got, err := c.BindAs[updateRequest](WithPartial())
		require.Error(t, err)
		assert.Equal(t, updateRequest{}, got)
	})

	t.Run("without validation skips validation", func(t *testing.T) {
		t.Parallel()

		c, err := TestContextWithBody("POST", "/test", map[string]any{
			"name":  "A",
			"email": "not-an-email",
			"age":   -1,
		})
		require.NoError(t, err)

		got, err := c.BindAs[testBindRequest](WithoutValidation())
		require.NoError(t, err)
		assert.Equal(t, "A", got.Name)
		assert.Equal(t, "not-an-email", got.Email)
		assert.Equal(t, -1, got.Age)
	})

	t.Run("presence option is accepted", func(t *testing.T) {
		t.Parallel()

		c, err := TestContextWithBody("POST", "/test", map[string]any{
			"name":  "Alice",
			"email": "alice@example.com",
			"age":   30,
		})
		require.NoError(t, err)

		got, err := c.BindAs[testBindRequest](WithPresence(validation.PresenceMap{
			"name": true,
		}))
		require.NoError(t, err)
		assert.Equal(t, "Alice", got.Name)
	})

	t.Run("binding options are forwarded", func(t *testing.T) {
		t.Parallel()

		c, err := TestContextWithBody("POST", "/test", map[string]any{
			"name":  "Alice",
			"email": "alice@example.com",
			"age":   30,
		})
		require.NoError(t, err)

		got, err := c.BindAs[testBindRequest](WithBindingOptions(binding.WithMaxDepth(10)))
		require.NoError(t, err)
		assert.Equal(t, "Alice", got.Name)
	})

	t.Run("validation options are forwarded", func(t *testing.T) {
		t.Parallel()

		c, err := TestContextWithBody("POST", "/test", map[string]any{
			"name":  "Alice",
			"email": "alice@example.com",
			"age":   30,
		})
		require.NoError(t, err)

		got, err := c.BindAs[testBindRequest](WithValidationOptions(validation.WithMaxErrors(5)))
		require.NoError(t, err)
		assert.Equal(t, "Alice", got.Name)
	})
}

func TestContext_MustBindAs(t *testing.T) {
	t.Parallel()

	t.Run("valid request returns the value", func(t *testing.T) {
		t.Parallel()

		c, err := TestContextWithBody("POST", "/test", map[string]any{
			"name":  "Alice",
			"email": "alice@example.com",
			"age":   30,
		})
		require.NoError(t, err)

		req, ok := c.MustBindAs[testBindRequest]()
		require.True(t, ok)
		assert.Equal(t, "Alice", req.Name)
		assert.Equal(t, "alice@example.com", req.Email)
		assert.Equal(t, 30, req.Age)

		rec := responseRecorder(t, c)
		assert.Empty(t, rec.Body.String())
	})

	t.Run("validation failure writes the error response", func(t *testing.T) {
		t.Parallel()

		c, err := TestContextWithBody("POST", "/test", map[string]any{
			"name": "Alice",
		})
		require.NoError(t, err)

		req, ok := c.MustBindAs[testBindRequest]()
		assert.False(t, ok)
		assert.Equal(t, testBindRequest{}, req)

		rec := responseRecorder(t, c)
		assert.Equal(t, http.StatusUnprocessableEntity, rec.Code)
		assert.NotEmpty(t, rec.Body.String())
	})

	t.Run("binding failure writes the error response", func(t *testing.T) {
		t.Parallel()

		c, err := TestContextWithBody("POST", "/test", "not-json")
		require.NoError(t, err)

		req, ok := c.MustBindAs[testBindRequest]()
		assert.False(t, ok)
		assert.Equal(t, testBindRequest{}, req)

		rec := responseRecorder(t, c)
		assert.GreaterOrEqual(t, rec.Code, http.StatusBadRequest)
		assert.NotEmpty(t, rec.Body.String())
	})

	t.Run("classified unmarshal error keeps status and hides details", func(t *testing.T) {
		t.Parallel()

		for _, expose := range []bool{false, true} {
			t.Run(map[bool]string{false: "hidden", true: "exposed"}[expose], func(t *testing.T) {
				t.Parallel()

				a, err := New(WithExposeInternalErrors(expose))
				require.NoError(t, err)

				c, err := TestContextWithBodyAndApp(a, "POST", "/test", json.RawMessage(`{"value":"x"}`))
				require.NoError(t, err)

				req, ok := c.MustBindAs[classifiedBindRequest]()
				assert.False(t, ok)
				assert.Equal(t, classifiedBindRequest{}, req)

				rec := responseRecorder(t, c)
				assert.Equal(t, http.StatusServiceUnavailable, rec.Code)
				if expose {
					assert.Contains(t, rec.Body.String(), "upstream unavailable")
				} else {
					assert.NotContains(t, rec.Body.String(), "upstream unavailable")
				}
			})
		}
	})

	t.Run("JSON decode errors write 400", func(t *testing.T) {
		t.Parallel()

		for _, tc := range []struct {
			name string
			body any
		}{
			{name: "wrong type", body: map[string]any{"name": 1}},
			{name: "not an object", body: "not-json"},
			{name: "empty body", body: nil},
		} {
			t.Run(tc.name, func(t *testing.T) {
				t.Parallel()

				c, err := TestContextWithBody("POST", "/test", tc.body)
				require.NoError(t, err)

				req, ok := c.MustBindAs[testBindRequest]()
				assert.False(t, ok)
				assert.Equal(t, testBindRequest{}, req)

				rec := responseRecorder(t, c)
				assert.Equal(t, http.StatusBadRequest, rec.Code)
				assert.NotEmpty(t, rec.Body.String())
			})
		}
	})

	t.Run("invalid destination writes 500", func(t *testing.T) {
		t.Parallel()

		c, err := TestContextWithBody("POST", "/test", map[string]any{"name": "Alice"})
		require.NoError(t, err)

		var dest *map[string]any
		assert.False(t, c.MustBind(dest))

		rec := responseRecorder(t, c)
		assert.Equal(t, http.StatusInternalServerError, rec.Code)
		assert.NotEmpty(t, rec.Body.String())
	})

	t.Run("partial option", func(t *testing.T) {
		t.Parallel()

		type updateRequest struct {
			Name *string `json:"name" validate:"omitempty,min=2"`
		}

		c, err := TestContextWithBody("PATCH", "/test", map[string]any{
			"name": "Alice",
		})
		require.NoError(t, err)

		req, ok := c.MustBindAs[updateRequest](WithPartial())
		require.True(t, ok)
		require.NotNil(t, req.Name)
		assert.Equal(t, "Alice", *req.Name)
	})

	t.Run("strict option rejects unknown fields", func(t *testing.T) {
		t.Parallel()

		c, err := TestContextWithBody("POST", "/test", map[string]any{
			"name":    "Alice",
			"email":   "alice@example.com",
			"age":     30,
			"unknown": "field",
		})
		require.NoError(t, err)

		req, ok := c.MustBindAs[testBindRequest](WithStrict())
		assert.False(t, ok)
		assert.Equal(t, testBindRequest{}, req)

		rec := responseRecorder(t, c)
		assert.Equal(t, http.StatusUnprocessableEntity, rec.Code)
	})
}

func TestContext_BindOnlyAs(t *testing.T) {
	t.Parallel()

	t.Run("skips validation", func(t *testing.T) {
		t.Parallel()

		c, err := TestContextWithBody("POST", "/test", map[string]any{
			"name":  "A",
			"email": "not-an-email",
			"age":   -1,
		})
		require.NoError(t, err)

		req, err := c.BindOnlyAs[testBindRequest]()
		require.NoError(t, err)
		assert.Equal(t, "A", req.Name)
		assert.Equal(t, "not-an-email", req.Email)
		assert.Equal(t, -1, req.Age)

		err = c.Validate(&req)
		require.Error(t, err)
		var verr *validation.Error
		assert.ErrorAs(t, err, &verr)
	})

	t.Run("binding failure returns the zero value", func(t *testing.T) {
		t.Parallel()

		c, err := TestContextWithBody("POST", "/test", "not-json")
		require.NoError(t, err)

		req, err := c.BindOnlyAs[testBindRequest]()
		require.Error(t, err)
		assert.Equal(t, testBindRequest{}, req)
	})

	t.Run("matches pointer BindOnly", func(t *testing.T) {
		t.Parallel()

		body := map[string]any{
			"name":  "A",
			"email": "not-an-email",
			"age":   -1,
		}

		typedCtx, err := TestContextWithBody("POST", "/test", body)
		require.NoError(t, err)
		got, err := typedCtx.BindOnlyAs[testBindRequest]()
		require.NoError(t, err)

		pointerCtx, err := TestContextWithBody("POST", "/test", body)
		require.NoError(t, err)
		var want testBindRequest
		require.NoError(t, pointerCtx.BindOnly(&want))

		assert.Equal(t, want, got)
	})
}

func TestDeprecatedBindWrappersMatchMethods(t *testing.T) {
	t.Parallel()

	body := map[string]any{
		"name":  "Alice",
		"email": "alice@example.com",
		"age":   30,
	}
	invalid := map[string]any{
		"name": "Alice",
	}

	t.Run("Bind matches BindAs", func(t *testing.T) {
		t.Parallel()

		methodCtx, err := TestContextWithBody("POST", "/test", body)
		require.NoError(t, err)
		fromMethod, methodErr := methodCtx.BindAs[testBindRequest]()

		wrapperCtx, err := TestContextWithBody("POST", "/test", body)
		require.NoError(t, err)
		fromWrapper, wrapperErr := Bind[testBindRequest](wrapperCtx) //nolint:staticcheck // deprecated wrapper must keep working

		assert.Equal(t, fromMethod, fromWrapper)
		assert.Equal(t, methodErr, wrapperErr)
	})

	t.Run("Bind matches BindAs on failure", func(t *testing.T) {
		t.Parallel()

		methodCtx, err := TestContextWithBody("POST", "/test", invalid)
		require.NoError(t, err)
		fromMethod, methodErr := methodCtx.BindAs[testBindRequest]()
		require.Error(t, methodErr)

		wrapperCtx, err := TestContextWithBody("POST", "/test", invalid)
		require.NoError(t, err)
		fromWrapper, wrapperErr := Bind[testBindRequest](wrapperCtx) //nolint:staticcheck // deprecated wrapper must keep working

		assert.Equal(t, fromMethod, fromWrapper)
		assert.Equal(t, testBindRequest{}, fromWrapper)
		require.Error(t, wrapperErr)
		assert.Equal(t, methodErr.Error(), wrapperErr.Error())
	})

	t.Run("MustBind matches MustBindAs", func(t *testing.T) {
		t.Parallel()

		methodCtx, err := TestContextWithBody("POST", "/test", body)
		require.NoError(t, err)
		fromMethod, methodOK := methodCtx.MustBindAs[testBindRequest]()

		wrapperCtx, err := TestContextWithBody("POST", "/test", body)
		require.NoError(t, err)
		fromWrapper, wrapperOK := MustBind[testBindRequest](wrapperCtx) //nolint:staticcheck // deprecated wrapper must keep working

		assert.Equal(t, fromMethod, fromWrapper)
		assert.Equal(t, methodOK, wrapperOK)
		assert.True(t, wrapperOK)
	})

	t.Run("MustBind matches MustBindAs on failure", func(t *testing.T) {
		t.Parallel()

		methodCtx, err := TestContextWithBody("POST", "/test", invalid)
		require.NoError(t, err)
		fromMethod, methodOK := methodCtx.MustBindAs[testBindRequest]()

		wrapperCtx, err := TestContextWithBody("POST", "/test", invalid)
		require.NoError(t, err)
		fromWrapper, wrapperOK := MustBind[testBindRequest](wrapperCtx) //nolint:staticcheck // deprecated wrapper must keep working

		assert.Equal(t, fromMethod, fromWrapper)
		assert.Equal(t, testBindRequest{}, fromWrapper)
		assert.Equal(t, methodOK, wrapperOK)
		assert.False(t, wrapperOK)
		assert.Equal(t, http.StatusUnprocessableEntity, responseRecorder(t, wrapperCtx).Code)
	})

	t.Run("BindOnly matches BindOnlyAs", func(t *testing.T) {
		t.Parallel()

		methodCtx, err := TestContextWithBody("POST", "/test", invalid)
		require.NoError(t, err)
		fromMethod, methodErr := methodCtx.BindOnlyAs[testBindRequest]()

		wrapperCtx, err := TestContextWithBody("POST", "/test", invalid)
		require.NoError(t, err)
		fromWrapper, wrapperErr := BindOnly[testBindRequest](wrapperCtx) //nolint:staticcheck // deprecated wrapper must keep working

		assert.Equal(t, fromMethod, fromWrapper)
		require.NoError(t, methodErr)
		require.NoError(t, wrapperErr)
	})
}

func responseRecorder(t *testing.T, c *Context) *httptest.ResponseRecorder {
	t.Helper()

	rec, ok := c.Response.(*httptest.ResponseRecorder)
	require.True(t, ok)
	return rec
}

// classifiedBindRequest fails to decode with an error that declares HTTP 503.
type classifiedBindRequest struct {
	Value string `json:"value"`
}

func (r *classifiedBindRequest) UnmarshalJSON([]byte) error {
	return riverrors.WithStatus(stderrors.New("upstream unavailable"), http.StatusServiceUnavailable)
}
