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

// Package cli builds the forge command. Subcommands are commit and release.
package cli

import (
	"context"
	"errors"

	"nabat.dev/nabat"
	"nabat.dev/theme"

	"rivaas.dev/tools/forge/internal/ai"
	"rivaas.dev/tools/forge/internal/commit"
	"rivaas.dev/tools/forge/internal/git"
	"rivaas.dev/tools/forge/internal/release"
)

// execute runs a bound commit. Tests replace it.
var execute = func(c *nabat.Context, cfg ai.Config) error {
	repo, err := git.Open(c.Context(), c.Dir())
	if err != nil {
		return commit.NotReady(err)
	}

	return commit.Run(c, cfg, repo, nil, commit.UI{})
}

// New builds the forge application. A nil IO uses the process streams.
// Construction failures panic; they are programmer errors.
func New(streams *nabat.IOStreams) *nabat.App {
	opts := []nabat.Option{
		nabat.WithDescription("Commit selected Rivaas module changes and publish a release"),
		nabat.WithVersion("0.0.0"),
		nabat.WithCompletion(),
		nabat.WithTheme(theme.Dracula),
		nabat.WithEnvPrefix("RIVAAS_FORGE_"),
		nabat.WithSelectFlag("ai-provider", "xai", []string{
			"xai", "openai", "anthropic", "google", "openrouter",
		},
			nabat.WithPersistent(),
			nabat.WithUsage("AI provider"),
			nabat.WithEnv("ai-provider"),
		),
		nabat.WithFlag("ai-model", "",
			nabat.WithShort('m'),
			nabat.WithPersistent(),
			nabat.WithUsage("AI model"),
			nabat.WithEnv("ai-model"),
		),
		nabat.WithFlag("ai-api-key", "",
			nabat.WithPersistent(),
			nabat.WithUsage("AI API key"),
			nabat.WithEnv("ai-api-key"),
		),
		nabat.WithCommand("commit",
			nabat.WithDescription("Commit changes for one or more modules"),
			nabat.WithRun(runCommit),
		),
		nabat.WithCommand("release",
			nabat.WithDescription("Publish module tags and one GitHub draft"),
			nabat.WithRun(runRelease),
		),
	}
	if streams != nil {
		opts = append(opts, nabat.WithIO(streams))
	}

	return nabat.MustNew("forge", opts...)
}

func runCommit(c *nabat.Context) error {
	if !c.IsInteractive() {
		return commit.NeedsTerminal()
	}
	var cfg ai.Config
	if err := c.Bind(&cfg); err != nil {
		return err
	}
	cfg.ExplicitModel = c.Explicit("ai-model")
	cfg, err := ai.Model(cfg)
	if err != nil {
		return err
	}

	return execute(c, cfg)
}

func runRelease(c *nabat.Context) error {
	if !c.IsInteractive() {
		return &release.ExitError{Code: 2, Err: errors.New("forge release needs a terminal")}
	}
	var cfg ai.Config
	if err := c.Bind(&cfg); err != nil {
		return err
	}
	cfg.ExplicitModel = c.Explicit("ai-model")
	cfg, err := ai.Model(cfg)
	if err != nil {
		return err
	}
	opened, err := git.Open(c.Context(), c.Dir())
	if err != nil {
		return &release.ExitError{Code: 3, Err: err}
	}

	return release.Run(c, cfg, opened)
}

// Main runs forge and returns the process status.
func Main(ctx context.Context) int {
	err := New(nil).Run(ctx)
	if err == nil {
		return 0
	}
	if exit, ok := errors.AsType[*commit.ExitError](err); ok {
		return exit.Code
	}
	if exit, ok := errors.AsType[*release.ExitError](err); ok {
		return exit.Code
	}

	return 1
}
