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

package app

// BindAs binds request data to T and validates it.
// T must be a struct or a map. Write the type argument explicitly.
// It cannot be inferred from the call.
//
// BindAs uses the same binding and validation as [Context.Bind].
// [Context.Bind] writes into an existing value. BindAs returns the
// value. On failure it returns the zero value of T and a non-nil error.
//
// It returns [binding.ErrOutMustBePointer] when T is not a struct or map.
// It returns [binding.ErrUnsupportedContentType] when the Content-Type
// is not supported, and [validation.Error] when validation fails.
//
// A generic method cannot implement an interface method.
//
// Example:
//
//	req, err := c.BindAs[CreateUserRequest]()
//	if err != nil {
//	    c.Fail(err)
//	    return
//	}
//
// With options:
//
//	req, err := c.BindAs[CreateUserRequest](app.WithStrict())
//	req, err := c.BindAs[UpdateUserRequest](app.WithPartial())
func (c *Context) BindAs[T any](opts ...BindOption) (T, error) {
	var out T
	if err := c.Bind(&out, opts...); err != nil {
		var zero T
		return zero, err
	}
	return out, nil
}

// MustBindAs binds and validates T, and writes an error response on failure.
// It returns the bound value and true when binding and validation succeed.
// On failure it writes the error response, returns the zero value of T,
// and returns false.
//
// T must be a struct or a map. Write the type argument explicitly.
// It cannot be inferred from the call.
//
// MustBindAs uses the same behavior as [Context.MustBind].
// [Context.MustBind] writes into an existing value.
// A generic method cannot implement an interface method.
//
// Example:
//
//	req, ok := c.MustBindAs[CreateUserRequest]()
//	if !ok {
//	    return // Error already written
//	}
func (c *Context) MustBindAs[T any](opts ...BindOption) (T, bool) {
	var out T
	if !c.MustBind(&out, opts...) {
		var zero T
		return zero, false
	}
	return out, true
}

// BindOnlyAs binds request data to T without validation.
// T must be a struct or a map. Write the type argument explicitly.
// It cannot be inferred from the call.
//
// BindOnlyAs uses the same binding as [Context.BindOnly].
// [Context.BindOnly] writes into an existing value. BindOnlyAs returns
// the value. On failure it returns the zero value of T and a non-nil error.
// Call [Context.Validate] when you are ready to validate.
//
// It returns [binding.ErrOutMustBePointer] when T is not a struct or map,
// and [binding.ErrUnsupportedContentType] when the Content-Type is not
// supported.
//
// A generic method cannot implement an interface method.
//
// Example:
//
//	req, err := c.BindOnlyAs[Request]()
//	if err != nil {
//	    c.Fail(err)
//	    return
//	}
//	req.Normalize()
//	if err := c.Validate(&req); err != nil {
//	    c.Fail(err)
//	    return
//	}
func (c *Context) BindOnlyAs[T any](opts ...BindOption) (T, error) {
	var out T
	if err := c.BindOnly(&out, opts...); err != nil {
		var zero T
		return zero, err
	}
	return out, nil
}

// Bind binds request data to type T and validates it.
//
// Deprecated: Use [Context.BindAs] instead.
func Bind[T any](c *Context, opts ...BindOption) (T, error) {
	return c.BindAs[T](opts...)
}

// MustBind binds and validates T, and writes an error response on failure.
//
// Deprecated: Use [Context.MustBindAs] instead.
func MustBind[T any](c *Context, opts ...BindOption) (T, bool) {
	return c.MustBindAs[T](opts...)
}

// BindOnly binds request data to type T without validation.
//
// Deprecated: Use [Context.BindOnlyAs] instead.
func BindOnly[T any](c *Context, opts ...BindOption) (T, error) {
	return c.BindOnlyAs[T](opts...)
}
