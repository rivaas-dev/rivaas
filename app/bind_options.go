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

import (
	"fmt"

	"rivaas.dev/binding"
	"rivaas.dev/validation"
)

// bindConfig holds unified configuration for Bind operations.
// It combines binding and validation options into a single configuration.
type bindConfig struct {
	// Binding behavior
	strict         bool // Reject unknown fields
	skipValidation bool // Skip validation step

	// Validation behavior
	partial  bool                   // Partial validation (PATCH)
	presence validation.PresenceMap // Field presence tracking

	// Pass-through options for advanced use
	bindingOpts    []binding.Option
	validationOpts []validation.Option
}

// BindOption configures Bind behavior.
// Pass BindOptions to [Context.Bind], [Context.BindAs], [Context.MustBind],
// [Context.MustBindAs], [Context.BindOnly], and [Context.BindOnlyAs].
type BindOption func(*bindConfig)

// WithStrict rejects unknown JSON fields during binding.
// Use this to catch typos and API drift early.
//
// Example:
//
//	req, err := c.BindAs[CreateUserRequest](app.WithStrict())
//
// Equivalent to the old BindAndValidateStrict method.
func WithStrict() BindOption {
	return func(cfg *bindConfig) {
		cfg.strict = true
	}
}

// WithPartial enables partial validation for PATCH requests.
// Only fields present in the request body are validated.
// The "required" constraint is ignored for absent fields.
//
// Example:
//
//	req, err := c.BindAs[UpdateUserRequest](app.WithPartial())
func WithPartial() BindOption {
	return func(cfg *bindConfig) {
		cfg.partial = true
	}
}

// WithoutValidation skips the validation step.
// Use when you only need binding, or will validate separately.
//
// Example:
//
//	req, err := c.BindAs[Request](app.WithoutValidation())
//
// Equivalent to using [Context.BindOnly] or [Context.BindOnlyAs].
func WithoutValidation() BindOption {
	return func(cfg *bindConfig) {
		cfg.skipValidation = true
	}
}

// WithPresence explicitly sets the presence map.
// Usually auto-detected from JSON body; use this for custom scenarios.
//
// Example:
//
//	pm, _ := validation.ComputePresence(rawJSON)
//	req, err := c.BindAs[Request](app.WithPresence(pm))
func WithPresence(pm validation.PresenceMap) BindOption {
	return func(cfg *bindConfig) {
		cfg.presence = pm
	}
}

// WithBindingOptions passes options directly to the binding package.
// Use for advanced binding configuration.
//
// Example:
//
//	req, err := c.BindAs[Request](
//	    app.WithBindingOptions(
//	        binding.WithTimeLayouts("2006-01-02"),
//	        binding.WithMaxDepth(16),
//	    ),
//	)
func WithBindingOptions(opts ...binding.Option) BindOption {
	return func(cfg *bindConfig) {
		cfg.bindingOpts = append(cfg.bindingOpts, opts...)
	}
}

// WithValidationOptions passes options directly to the validation package.
// Use for advanced validation configuration.
//
// Example:
//
//	req, err := c.BindAs[Request](
//	    app.WithValidationOptions(
//	        validation.WithStrategy(validation.StrategyTags),
//	        validation.WithMaxErrors(10),
//	    ),
//	)
func WithValidationOptions(opts ...validation.Option) BindOption {
	return func(cfg *bindConfig) {
		cfg.validationOpts = append(cfg.validationOpts, opts...)
	}
}

// applyBindOptions creates a bindConfig with default values and applies the given options.
// Returns an error if any option is nil.
func applyBindOptions(opts []BindOption) (*bindConfig, error) {
	cfg := &bindConfig{
		strict:         false,
		skipValidation: false,
		partial:        false,
		presence:       nil,
		bindingOpts:    nil,
		validationOpts: nil,
	}

	for i, opt := range opts {
		if opt == nil {
			return nil, fmt.Errorf("app: bind option at index %d cannot be nil", i)
		}
		opt(cfg)
	}

	return cfg, nil
}
