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

package release

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"time"
)

const downloadTries = 12

// Download fetches module@version with go mod download -json.
func Download(ctx context.Context, module, version string) error {
	return download(ctx, module, version, execGo, downloadTries, 5*time.Second)
}

type goRunner func(ctx context.Context, args []string) ([]byte, error)

func download(ctx context.Context, module, version string, run goRunner, tries int, wait time.Duration) error {
	if tries < 1 {
		tries = 1
	}
	args := []string{"mod", "download", "-json", module + "@" + version}
	var last error
	for attempt := range tries {
		if attempt > 0 && wait > 0 {
			timer := time.NewTimer(wait)
			select {
			case <-ctx.Done():
				timer.Stop()
				if last != nil {
					return fmt.Errorf("%w: %w", ctx.Err(), last)
				}
				return ctx.Err()
			case <-timer.C:
			}
		}
		out, err := run(ctx, args)
		if err != nil {
			last = err

			continue
		}
		ver, err := downloadVersion(module, out)
		if err != nil {
			last = err

			continue
		}
		if ver == version {
			return nil
		}
		last = fmt.Errorf("downloaded %s, want %s", ver, version)
	}
	if last == nil {
		last = fmt.Errorf("download failed")
	}

	return last
}

func downloadVersion(module string, out []byte) (string, error) {
	dec := json.NewDecoder(bytes.NewReader(out))
	for dec.More() {
		var row struct {
			Path    string
			Version string
			Error   string
		}
		if err := dec.Decode(&row); err != nil {
			return "", err
		}
		if row.Error != "" {
			return "", fmt.Errorf("%s", row.Error)
		}
		if row.Path != "" && row.Path != module {
			return "", fmt.Errorf("download path is %s, want %s", row.Path, module)
		}
		if row.Version != "" {
			if row.Path == "" {
				return "", fmt.Errorf("download json has no path")
			}
			return row.Version, nil
		}
	}

	return "", fmt.Errorf("download json has no version")
}

func execGo(ctx context.Context, args []string) (out []byte, err error) {
	cache, err := os.MkdirTemp("", "forge-gomodcache-")
	if err != nil {
		return nil, err
	}
	defer func() {
		if rmErr := os.RemoveAll(cache); rmErr != nil && err == nil {
			err = rmErr
		}
	}()
	dir, err := os.MkdirTemp("", "forge-download-")
	if err != nil {
		return nil, err
	}
	defer func() {
		if rmErr := os.RemoveAll(dir); rmErr != nil && err == nil {
			err = rmErr
		}
	}()
	//nolint:gosec // G204: args are go mod download -json module@version
	cmd := exec.CommandContext(ctx, "go", args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(),
		"GOWORK=off",
		"GOPROXY=https://proxy.golang.org",
		"GOSUMDB=sum.golang.org",
		"GOMODCACHE="+cache,
	)
	out, err = cmd.Output()
	if err != nil {
		return nil, fmt.Errorf("go mod download: %w", err)
	}

	return out, nil
}
