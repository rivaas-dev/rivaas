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

// Package cli builds the forge command. The only subcommand is commit.
package cli

import (
	"context"
	"errors"

	"nabat.dev/nabat"
	"nabat.dev/theme"

	"rivaas.dev/tools/forge/internal/commit"
	"rivaas.dev/tools/forge/internal/git"
)

// execute runs a bound commit. Tests replace it.
var execute = func(c *nabat.Context, ai commit.AI) error {
	repo, err := git.Open(c.Context(), c.Dir())
	if err != nil {
		return commit.NotReady(err)
	}

	return commit.Run(c, ai, repo, nil, commit.UI{})
}

// New builds the forge application. A nil IO uses the process streams.
// Construction failures panic; they are programmer errors.
func New(streams *nabat.IOStreams) *nabat.App {
	opts := []nabat.Option{
		nabat.WithDescription("Commit selected Rivaas module changes"),
		nabat.WithVersion("0.0.0"),
		nabat.WithCompletion(),
		nabat.WithTheme(theme.Dracula),
		nabat.WithEnvPrefix("RIVAAS_FORGE_"),
		nabat.WithSelectFlag("ai-provider", "cursor", []string{"cursor"},
			nabat.WithPersistent(),
			nabat.WithUsage("AI provider"),
			nabat.WithEnv("ai-provider"),
		),
		nabat.WithFlag("ai-model", "auto",
			nabat.WithShort('m'),
			nabat.WithPersistent(),
			nabat.WithUsage("AI model"),
			nabat.WithEnv("ai-model"),
		),
		nabat.WithFlag("ai-api-key", "",
			nabat.WithPersistent(),
			nabat.WithUsage("Cursor API key"),
			nabat.WithEnv("ai-api-key"),
		),
		nabat.WithCommand("commit",
			nabat.WithDescription("Commit changes for one or more modules"),
			nabat.WithRun(runCommit),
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
	var ai commit.AI
	if err := c.Bind(&ai); err != nil {
		return err
	}

	return execute(c, ai)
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

	return 1
}
