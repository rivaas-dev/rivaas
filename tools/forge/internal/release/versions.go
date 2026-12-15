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
	"fmt"
	"regexp"
	"strings"

	"github.com/Masterminds/semver/v3"
)

var pseudoVersion = regexp.MustCompile(`^[0-9]{14}-`)

// requireDirection rejects a planned require that moves to an older version.
// Equal strings are not a change. The stored strings keep their original spelling.
func requireDirection(current, next string) error {
	if current == next {
		return nil
	}
	got, err := semver.StrictNewVersion(strings.TrimPrefix(current, "v"))
	if err != nil {
		return fmt.Errorf("invalid require %s: %w", current, err)
	}
	want, err := semver.StrictNewVersion(strings.TrimPrefix(next, "v"))
	if err != nil {
		return fmt.Errorf("invalid require %s: %w", next, err)
	}
	if want.LessThan(got) {
		return fmt.Errorf("require would move from %s to %s", current, next)
	}
	return nil
}

// Candidates returns the patch, minor, and major versions after latest.
// latest is empty for a first release. Versions include the leading v.
func Candidates(latest string) (string, string, string, error) {
	if latest == "" {
		return "v0.0.1", "v0.1.0", "v1.0.0", nil
	}
	parsed, err := semver.StrictNewVersion(strings.TrimPrefix(latest, "v"))
	if err != nil {
		return "", "", "", err
	}

	return "v" + parsed.IncPatch().String(), "v" + parsed.IncMinor().String(), "v" + parsed.IncMajor().String(), nil
}

// Offered returns the patch, minor, and major candidates that pass the same
// checks as a typed version. A major that the import path cannot hold is omitted.
func Offered(latest, modulePath string) ([]versionChoice, error) {
	patch, minor, major, err := Candidates(latest)
	if err != nil {
		return nil, err
	}
	var out []versionChoice
	for _, item := range []versionChoice{{"patch", patch}, {"minor", minor}, {"major", major}} {
		if _, err = ValidateCustom(item.Version, latest, modulePath); err != nil {
			continue
		}
		out = append(out, item)
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("no compatible version after %s", latest)
	}

	return out, nil
}

// ValidateCustom checks a maintainer-typed version.
// modulePath is the Go import path. latest is the current stable tag version.
func ValidateCustom(raw, latest, modulePath string) (string, error) {
	raw = strings.TrimSpace(raw)
	raw = strings.TrimPrefix(raw, "v")
	parsed, err := semver.StrictNewVersion(raw)
	if err != nil {
		return "", fmt.Errorf("invalid version %q", raw)
	}
	if parsed.Metadata() != "" {
		return "", fmt.Errorf("version %s must not contain build metadata", raw)
	}
	if pseudoVersion.MatchString(parsed.Prerelease()) {
		return "", fmt.Errorf("version %s is a pseudo-version", raw)
	}
	if latest != "" {
		base, parseErr := semver.StrictNewVersion(strings.TrimPrefix(latest, "v"))
		if parseErr != nil {
			return "", parseErr
		}
		if !parsed.GreaterThan(base) {
			return "", fmt.Errorf("version %s is not greater than %s", raw, strings.TrimPrefix(latest, "v"))
		}
	}
	if parsed.Major() >= 2 && !strings.HasSuffix(modulePath, fmt.Sprintf("/v%d", parsed.Major())) {
		return "", fmt.Errorf("major %d requires an import path ending in /v%d", parsed.Major(), parsed.Major())
	}

	return "v" + parsed.String(), nil
}

// LatestStable returns the greatest stable tag for dir.
// Tags look like dir/v1.2.3. The returned version includes the leading v.
func LatestStable(tags []string, dir string) (string, bool) {
	prefix := dir + "/v"
	var best *semver.Version
	for _, tag := range tags {
		if !strings.HasPrefix(tag, prefix) {
			continue
		}
		raw := strings.TrimPrefix(tag, dir+"/")
		raw = strings.TrimPrefix(raw, "v")
		parsed, err := semver.StrictNewVersion(raw)
		if err != nil || parsed.Prerelease() != "" || parsed.Metadata() != "" {
			continue
		}
		if best == nil || parsed.GreaterThan(best) {
			best = parsed
		}
	}
	if best == nil {
		return "", false
	}

	return "v" + best.String(), true
}
