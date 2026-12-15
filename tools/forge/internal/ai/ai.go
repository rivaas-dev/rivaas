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

// Package ai calls a language model through Charm Fantasy.
// Credentials are read only when a prompt is sent.
package ai

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"
	"strings"
	"time"

	"charm.land/fantasy"
	"charm.land/fantasy/providers/anthropic"
	"charm.land/fantasy/providers/google"
	"charm.land/fantasy/providers/openai"
	"charm.land/fantasy/providers/openaicompat"
	"charm.land/fantasy/providers/openrouter"
)

// Config is the provider, model, and Forge API key bound by Nabat.
// ExplicitModel is true when the model came from a flag or RIVAAS_FORGE_AI_MODEL.
// HTTP and BaseURL are not flags. Tests set them to point at a local server.
type Config struct {
	Provider      string `nabat:"ai-provider"`
	Model         string `nabat:"ai-model"`
	APIKey        string `nabat:"ai-api-key"`
	ExplicitModel bool
	HTTP          *http.Client
	BaseURL       string
	// Effort selects reasoning depth for this call. Empty keeps the model default.
	// It is not a flag. Commit generation and release notes set EffortLow.
	Effort string
}

// EffortLow asks a reasoning model for its fastest accepted depth.
// grok-4.7 rejects "none".
const EffortLow = "low"

const xaiBaseURL = "https://api.x.ai/v1"

// Timeout is how long release-notes generation waits for the model.
// Commit generation sets its own deadline on the context.
// Tests shorten either value.
var Timeout = 3 * time.Minute

// Model checks the provider and fills the default model.
// It does not read an API key and does not open a connection.
func Model(cfg Config) (Config, error) {
	if _, ok := defaultModels[cfg.Provider]; !ok {
		return Config{}, fmt.Errorf("unknown AI provider %q", cfg.Provider)
	}
	if cfg.Model == "auto" {
		return Config{}, errors.New("the model name auto is not supported")
	}
	if !cfg.ExplicitModel && cfg.Model == "" {
		cfg.Model = defaultModels[cfg.Provider]
	}
	if cfg.Model == "" {
		return Config{}, errors.New("the model name is empty")
	}

	return cfg, nil
}

// Generate sends prompt to the configured model and returns the response text.
// The key is the Forge key when one was set, otherwise the provider's own
// environment variable. A missing key returns before any HTTP request.
func Generate(ctx context.Context, cfg Config, prompt string) (string, error) {
	if _, ok := defaultModels[cfg.Provider]; !ok {
		return "", fmt.Errorf("unknown AI provider %q", cfg.Provider)
	}
	if cfg.Model == "" || cfg.Model == "auto" {
		return "", errors.New("the model name is empty")
	}
	key, err := resolveKey(cfg)
	if err != nil {
		return "", err
	}
	provider, err := newProvider(cfg, key)
	if err != nil {
		return "", scrub(err, key)
	}
	model, err := provider.LanguageModel(ctx, cfg.Model)
	if err != nil {
		return "", scrub(err, key)
	}
	call := fantasy.Call{
		Prompt: fantasy.Prompt{fantasy.NewUserMessage(prompt)},
	}
	if cfg.Effort != "" {
		effort := openai.ReasoningEffort(cfg.Effort)
		call.ProviderOptions = openai.NewResponsesProviderOptions(&openai.ResponsesProviderOptions{
			ReasoningEffort: &effort,
		})
	}
	resp, err := model.Generate(ctx, call)
	if err != nil {
		return "", scrub(err, key)
	}
	text := strings.TrimSpace(resp.Content.Text())
	if text == "" {
		return "", errors.New("the model returned an empty response")
	}

	return text, nil
}

var defaultModels = map[string]string{
	"xai":        "grok-4.7",
	"openai":     "gpt-5.5",
	"anthropic":  "claude-sonnet-5-5",
	"google":     "gemini-4-hydrogen",
	"openrouter": "moonshotai/kimi-k2",
}

func officialEnv(provider string) string {
	switch provider {
	case "xai":
		return "XAI_API_KEY"
	case "openai":
		return "OPENAI_API_KEY"
	case "anthropic":
		return "ANTHROPIC_API_KEY"
	case "google":
		return "GEMINI_API_KEY"
	case "openrouter":
		return "OPENROUTER_API_KEY"
	default:
		return ""
	}
}

func resolveKey(cfg Config) (string, error) {
	if cfg.APIKey != "" {
		return cfg.APIKey, nil
	}
	name := officialEnv(cfg.Provider)
	if key := os.Getenv(name); key != "" {
		return key, nil
	}

	return "", fmt.Errorf(
		"no API key for provider %s. Set --ai-api-key, RIVAAS_FORGE_AI_API_KEY, or %s",
		cfg.Provider, name,
	)
}

func newProvider(cfg Config, key string) (fantasy.Provider, error) {
	switch cfg.Provider {
	case "xai":
		base := xaiBaseURL
		if cfg.BaseURL != "" {
			base = cfg.BaseURL
		}
		opts := []openaicompat.Option{
			openaicompat.WithName("xai"),
			openaicompat.WithBaseURL(base),
			openaicompat.WithAPIKey(key),
			openaicompat.WithUseResponsesAPI(),
			openaicompat.WithResponsesAPIFunc(func(modelID string) bool {
				return strings.HasPrefix(modelID, "grok-")
			}),
		}
		if cfg.HTTP != nil {
			opts = append(opts, openaicompat.WithHTTPClient(cfg.HTTP))
		}

		return openaicompat.New(opts...)
	case "openai":
		opts := []openai.Option{
			openai.WithAPIKey(key),
			openai.WithUseResponsesAPI(),
		}
		if cfg.BaseURL != "" {
			opts = append(opts, openai.WithBaseURL(cfg.BaseURL))
		}
		if cfg.HTTP != nil {
			opts = append(opts, openai.WithHTTPClient(cfg.HTTP))
		}

		return openai.New(opts...)
	case "anthropic":
		return anthropic.New(anthropic.WithAPIKey(key))
	case "google":
		return google.New(google.WithGeminiAPIKey(key))
	case "openrouter":
		return openrouter.New(openrouter.WithAPIKey(key))
	default:
		return nil, fmt.Errorf("unknown AI provider %q", cfg.Provider)
	}
}

func scrub(err error, key string) error {
	if err == nil || key == "" || !strings.Contains(err.Error(), key) {
		return err
	}

	return errors.New(strings.ReplaceAll(err.Error(), key, "[redacted]"))
}
