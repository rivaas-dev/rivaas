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

package commit

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"text/template"
	"time"

	"rivaas.dev/tools/forge/internal/ai"
	"rivaas.dev/tools/forge/internal/git"

	_ "embed"
)

//go:embed prompt.tmpl
var promptTemplate string

const diffLimit = 20000

// generateTimeout is how long Generate waits for the model. Tests shorten it.
var generateTimeout = 3 * time.Minute

// Message is the subject and body returned by the model.
type Message struct {
	Subject string `json:"subject"`
	Body    string `json:"body"`
}

// Generate asks the shared model client for a commit message.
// A set API key is left out of the returned error.
func Generate(ctx context.Context, cfg ai.Config, prompt string) (Message, error) {
	ctx, cancel := context.WithTimeout(ctx, generateTimeout)
	defer cancel()
	cfg.Effort = ai.EffortLow
	text, err := ai.Generate(ctx, cfg, prompt)
	if err != nil {
		if errors.Is(ctx.Err(), context.DeadlineExceeded) {
			return Message{}, fmt.Errorf("the model request timed out after %s", generateTimeout)
		}
		if cfg.APIKey != "" {
			return Message{}, errModelFailed
		}

		return Message{}, err
	}

	return parseMessage([]byte(text))
}

// parseMessage reads the Cursor Agent JSON object. Markdown fences and leading
// prose are ignored when a single JSON object is still present.
func parseMessage(raw []byte) (Message, error) {
	raw = bytes.TrimSpace(raw)
	if len(raw) == 0 {
		return Message{}, errInvalidMessage
	}
	if bytes.HasPrefix(raw, []byte("```")) {
		raw = stripFence(raw)
	}
	start := bytes.IndexByte(raw, '{')
	end := bytes.LastIndexByte(raw, '}')
	if start < 0 || end < start {
		return Message{}, errInvalidMessage
	}
	var msg Message
	if err := json.Unmarshal(raw[start:end+1], &msg); err != nil {
		return Message{}, errInvalidMessage
	}
	if strings.TrimSpace(msg.Subject) == "" {
		return Message{}, errInvalidMessage
	}

	return msg, nil
}

func stripFence(raw []byte) []byte {
	raw = bytes.TrimSpace(raw)
	if !bytes.HasPrefix(raw, []byte("```")) {
		return raw
	}
	if nl := bytes.IndexByte(raw, '\n'); nl >= 0 {
		raw = raw[nl+1:]
	}
	if idx := bytes.LastIndex(raw, []byte("```")); idx >= 0 {
		raw = raw[:idx]
	}

	return bytes.TrimSpace(raw)
}

// Prompt builds the commit-message prompt. The diff is capped and redacted.
func Prompt(scope string, files []string, diff string) (string, error) {
	marker, err := marker()
	if err != nil {
		return "", err
	}
	tmpl, err := template.New("commit").Parse(promptTemplate)
	if err != nil {
		return "", err
	}
	var buf bytes.Buffer
	err = tmpl.Execute(&buf, struct {
		Marker string
		Scope  string
		Files  []string
		Diff   string
	}{
		Marker: marker,
		Scope:  scope,
		Files:  files,
		Diff:   diff,
	})
	if err != nil {
		return "", err
	}

	return Redact(buf.String()), nil
}

func marker() (string, error) {
	var raw [8]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return "", err
	}

	return fmt.Sprintf("M%x", raw), nil
}

// DiffText is the diff sent to the model. Untracked file contents are
// included. Sensitive paths are named and not copied in.
func DiffText(ctx context.Context, repo *git.Repository, changes []git.Change) (string, error) {
	var tracked []string
	var b strings.Builder
	for _, ch := range changes {
		if ch.Kind == "skip" || ch.Kind == "unmerged" || ch.Path == "" {
			continue
		}
		if sensitive(ch.Path) || (ch.OldPath != "" && sensitive(ch.OldPath)) {
			fmt.Fprintf(&b, "Sensitive file omitted from the diff: %s\n", ch.Path)
			continue
		}
		if ch.Kind == "untracked" {
			text, err := repo.DiffUntracked(ctx, ch.Path)
			if err != nil {
				return "", err
			}
			b.WriteString(text)

			continue
		}
		if ch.OldPath != "" {
			tracked = append(tracked, ch.OldPath)
		}
		tracked = append(tracked, ch.Path)
	}
	if len(tracked) > 0 {
		text, err := repo.DiffHEAD(ctx, tracked)
		if err != nil {
			return "", err
		}
		b.WriteString(text)
	}

	return capDiff(Redact(b.String())), nil
}

// BoundDiff redacts a diff and caps it for a model prompt.
func BoundDiff(text string) string {
	return capDiff(Redact(text))
}

func capDiff(text string) string {
	if len(text) <= diffLimit {
		return text
	}

	return text[:diffLimit] + fmt.Sprintf("\nFORGE_DIFF_CUT bytes=%d\n", len(text))
}

func sensitive(path string) bool {
	slash := "/" + strings.ToLower(path)
	switch {
	case strings.HasSuffix(slash, ".pem"),
		strings.HasSuffix(slash, ".key"),
		strings.HasSuffix(slash, ".p12"),
		strings.HasSuffix(slash, ".pfx"),
		strings.HasSuffix(slash, ".env"),
		strings.Contains(slash, ".env."),
		strings.Contains(slash, "id_rsa"),
		strings.Contains(slash, "id_dsa"),
		strings.Contains(slash, "id_ecdsa"),
		strings.Contains(slash, "id_ed25519"),
		strings.Contains(slash, "credentials"),
		strings.Contains(slash, "secret"),
		strings.Contains(slash, "password"),
		strings.Contains(slash, "/.ssh/"),
		strings.HasSuffix(slash, "/.netrc"),
		strings.HasSuffix(slash, "/.npmrc"),
		strings.HasSuffix(slash, "/.pypirc"):
		return true
	default:
		return false
	}
}

var (
	privateKey = regexp.MustCompile(`(?s)-----BEGIN [A-Z ]*PRIVATE KEY-----.*?-----END [A-Z ]*PRIVATE KEY-----`)
	akia       = regexp.MustCompile(`AKIA[0-9A-Z]{16}`)
	ghp        = regexp.MustCompile(`ghp_[A-Za-z0-9]{20,}`)
	ghPat      = regexp.MustCompile(`github_pat_[A-Za-z0-9_]{20,}`)
	sk         = regexp.MustCompile(`sk-[A-Za-z0-9]{20,}`)
)

// Redact replaces private keys and common credential tokens.
func Redact(text string) string {
	text = privateKey.ReplaceAllString(text, "[redacted private key]")
	text = akia.ReplaceAllString(text, "[redacted]")
	text = ghp.ReplaceAllString(text, "[redacted]")
	text = ghPat.ReplaceAllString(text, "[redacted]")
	text = sk.ReplaceAllString(text, "[redacted]")

	return text
}
