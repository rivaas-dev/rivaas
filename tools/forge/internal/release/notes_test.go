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
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"nabat.dev/nabat"
	"nabat.dev/nabat/nabattest"

	"rivaas.dev/tools/forge/internal/ai"
	"rivaas.dev/tools/forge/internal/git"
	"rivaas.dev/tools/forge/internal/github"
	"rivaas.dev/tools/forge/internal/releasenotes"
)

func TestReleaseNotesEmptySkipsProgress(t *testing.T) {
	t.Parallel()
	drafted, numbers, err := releaseNotes(nil, ai.Config{}, nil, nil, nil, nil, nil, nil, nil, nil, "", releasenotes.Document{ProjectTag: "release-2026.12.10"})
	require.NoError(t, err)
	assert.Nil(t, numbers)
	assert.Contains(t, drafted.Markdown, "No module changes in this release.")
}

func TestDraftReleaseCountsAndHighlightFailure(t *testing.T) {
	root := gitRepo(t)
	repo, err := git.Open(context.Background(), root)
	require.NoError(t, err)
	modules := []PlanModule{
		{Path: "rivaas.dev/binding", Dir: "binding", Version: "v0.9.1"},
		{Path: "rivaas.dev/router", Dir: "router", Version: "v0.16.0"},
		{Path: "rivaas.dev/validation", Dir: "validation", Version: "v0.7.2"},
		{Path: "rivaas.dev/app", Dir: "app", Version: "v0.13.0"},
	}
	var gathers, notes int
	var pullID, genID string
	var genHasDeadline bool
	var efforts, tasks []string
	cfg := ai.Config{Provider: "xai", Model: "grok-4.7"}
	pulls := scriptedPulls{fn: func(ctx context.Context, _ string) ([]github.Pull, error) {
		gathers++
		pullID = fmt.Sprintf("%p", ctx)
		return []github.Pull{{Number: 12, Title: "add a sentinel", Author: "ada", URL: "https://github.com/rivaas-dev/rivaas/pull/12", Association: "FIRST_TIME_CONTRIBUTOR", Labels: []string{"feature"}}}, nil
	}}
	gen := func(ctx context.Context, got ai.Config, prompt string) (string, error) {
		notes++
		genID = fmt.Sprintf("%p", ctx)
		_, genHasDeadline = ctx.Deadline()
		efforts = append(efforts, got.Effort)
		if strings.Contains(prompt, "RIVAAS_TASK=release-highlights") {
			tasks = append(tasks, "release-highlights")
			return "", errors.New("highlights failed")
		}
		tasks = append(tasks, "release-notes")
		name := "binding"
		for _, mod := range modules {
			if strings.Contains(prompt, "\n"+mod.Dir+" previous=") {
				name = mod.Dir
			}
		}
		return moduleJSON(name), nil
	}
	streams, _, _, errOut := nabattest.NewIO()
	app := nabat.MustNew("forge", nabat.WithIO(streams))
	c := nabattest.Context(t, app)
	one := map[string][]string{"rivaas.dev/binding": {"0123456789abcdef0123456789abcdef01234567"}}
	_, _, err = draftRelease(c, cfg, repo, modules[:1], nil, one, nil, nil, noteCats(), nil, "", releasenotes.Document{}, pulls, gen)
	require.Error(t, err)
	assert.Equal(t, 1, gathers)
	assert.Equal(t, 2, notes)
	assert.Equal(t, []string{"release-notes", "release-highlights"}, tasks)
	assert.Equal(t, []string{ai.EffortLow, ai.EffortLow}, efforts)
	assert.NotContains(t, errOut.String(), "Generated release note drafts")
	assert.Contains(t, errOut.String(), "1 module")
	assert.NotContains(t, errOut.String(), "\r")
	require.NotEmpty(t, pullID)
	require.NotEmpty(t, genID)
	assert.True(t, genHasDeadline)
	assert.NotEqual(t, pullID, genID)

	gathers, notes = 0, 0
	efforts, tasks = nil, nil
	pulls.fn = func(ctx context.Context, _ string) ([]github.Pull, error) {
		gathers++
		return []github.Pull{{Number: 12, Title: "add a sentinel", Author: "ada", URL: "https://github.com/rivaas-dev/rivaas/pull/12", Association: "FIRST_TIME_CONTRIBUTOR", Labels: []string{"feature"}}}, nil
	}
	gen = func(_ context.Context, got ai.Config, prompt string) (string, error) {
		notes++
		efforts = append(efforts, got.Effort)
		if strings.Contains(prompt, "RIVAAS_TASK=release-highlights") {
			tasks = append(tasks, "release-highlights")
			return `{"highlights":["Routes can set a timeout."]}`, nil
		}
		tasks = append(tasks, "release-notes")
		name := "binding"
		for _, mod := range modules {
			if strings.Contains(prompt, "\n"+mod.Dir+" previous=") {
				name = mod.Dir
			}
		}
		return moduleJSON(name), nil
	}
	streams, _, _, errOut = nabattest.NewIO()
	app = nabat.MustNew("forge", nabat.WithIO(streams))
	c = nabattest.Context(t, app)
	shas := map[string][]string{}
	for _, mod := range modules {
		shas[mod.Path] = []string{"0123456789abcdef0123456789abcdef01234567"}
	}
	drafted, _, err := draftRelease(c, cfg, repo, modules, nil, shas, nil, nil, noteCats(), nil, "", releasenotes.Document{}, pulls, gen)
	require.NoError(t, err)
	assert.Equal(t, 4, gathers)
	assert.Equal(t, 5, notes)
	assert.Equal(t, []string{"release-notes", "release-notes", "release-notes", "release-notes", "release-highlights"}, tasks)
	assert.Equal(t, []string{ai.EffortLow, ai.EffortLow, ai.EffortLow, ai.EffortLow, ai.EffortLow}, efforts)
	assert.Contains(t, errOut.String(), "Generated release note drafts")
	assert.NotEmpty(t, drafted.Markdown)
	assert.NotContains(t, drafted.Markdown, "edit ")
}

func TestRequestNotesClassifiesDeadline(t *testing.T) {
	t.Parallel()
	secret := "AKIAIOSFODNN7EXAMPLE"
	var seen string
	_, err := requestNotes(context.Background(), ai.Config{}, secret, func(_ context.Context, _ ai.Config, prompt string) (string, error) {
		seen = prompt
		return "ok", nil
	})
	require.NoError(t, err)
	assert.NotContains(t, seen, secret)
	assert.Contains(t, seen, "[redacted]")

	providerDown := errors.New("provider down")
	parent, cancel := context.WithCancel(context.Background())
	_, err = requestNotes(parent, ai.Config{}, "prompt", func(ctx context.Context, _ ai.Config, _ string) (string, error) {
		cancel()
		<-ctx.Done()
		return "", providerDown
	})
	require.Error(t, err)
	assert.ErrorIs(t, err, context.Canceled)
	assert.ErrorIs(t, err, providerDown)
	assert.NotContains(t, err.Error(), "timed out")

	provider := fmt.Errorf("provider: %w", context.DeadlineExceeded)
	_, err = requestNotes(context.Background(), ai.Config{}, "prompt", func(context.Context, ai.Config, string) (string, error) {
		return "", provider
	})
	require.ErrorIs(t, err, provider)
	assert.ErrorIs(t, err, context.DeadlineExceeded)
	wrapped := noteFailure(context.Background(), err, "the release notes request for app timed out after 1s", "release notes for app")
	assert.NotContains(t, wrapped.Error(), "timed out")
	assert.ErrorIs(t, wrapped, provider)

	expired, stop := context.WithTimeout(context.Background(), time.Nanosecond)
	defer stop()
	time.Sleep(time.Millisecond)
	_, err = requestNotes(expired, ai.Config{}, "prompt", func(context.Context, ai.Config, string) (string, error) {
		return "", expired.Err()
	})
	require.ErrorIs(t, err, context.DeadlineExceeded)
	parentWrapped := noteFailure(expired, err, "the release notes request for app timed out after 1s", "release notes for app")
	assert.NotContains(t, parentWrapped.Error(), "timed out")
	assert.ErrorIs(t, parentWrapped, context.DeadlineExceeded)

	var remain time.Duration
	_, err = requestNotes(context.Background(), ai.Config{}, "prompt", func(ctx context.Context, _ ai.Config, _ string) (string, error) {
		deadline, ok := ctx.Deadline()
		require.True(t, ok)
		remain = time.Until(deadline)
		return "ok", nil
	})
	require.NoError(t, err)
	assert.InDelta(t, ai.Timeout.Seconds(), remain.Seconds(), 1)

	child, childCancel := context.WithTimeout(context.Background(), time.Nanosecond)
	defer childCancel()
	time.Sleep(time.Millisecond)
	classified := classifyRequest(context.Background(), child, context.DeadlineExceeded)
	var timed aiTimeout
	require.ErrorAs(t, classified, &timed)
	assert.ErrorIs(t, classified, context.DeadlineExceeded)
	sentence := noteFailure(context.Background(), classified, "the release notes request for app timed out after 3m0s", "release notes for app")
	assert.Contains(t, sentence.Error(), "timed out after")
	assert.ErrorIs(t, sentence, context.DeadlineExceeded)
}

func TestRequestNotesSendsLowEffort(t *testing.T) {
	var efforts, tasks []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, err := io.ReadAll(r.Body)
		if err != nil {
			t.Error(err)
			return
		}
		var payload struct {
			Reasoning struct {
				Effort string `json:"effort"`
			} `json:"reasoning"`
		}
		if err = json.Unmarshal(body, &payload); err != nil {
			t.Error(err)
			return
		}
		efforts = append(efforts, payload.Reasoning.Effort)
		text := string(body)
		switch {
		case strings.Contains(text, "RIVAAS_TASK=release-highlights"):
			tasks = append(tasks, "release-highlights")
		case strings.Contains(text, "RIVAAS_TASK=release-notes"):
			tasks = append(tasks, "release-notes")
		default:
			tasks = append(tasks, "other")
		}
		w.Header().Set("Content-Type", "application/json")
		if _, err = io.WriteString(w, `{"id":"resp_test","status":"completed","output":[{"type":"message","role":"assistant","content":[{"type":"output_text","text":"ok"}]}]}`); err != nil {
			t.Error(err)
		}
	}))
	t.Cleanup(srv.Close)
	cfg := ai.Config{
		Provider: "xai",
		Model:    "grok-4.7",
		APIKey:   "k",
		HTTP:     srv.Client(),
		BaseURL:  srv.URL + "/v1",
	}
	for i, tc := range []struct {
		prompt, task string
	}{
		{"RIVAAS_TASK=release-notes\nbinding", "release-notes"},
		{"RIVAAS_TASK=release-highlights\nsummary", "release-highlights"},
	} {
		got, err := requestNotes(context.Background(), cfg, tc.prompt, ai.Generate)
		require.NoError(t, err)
		assert.Equal(t, "ok", got)
		assert.Equal(t, tc.task, tasks[i])
		assert.Equal(t, "low", efforts[i])
	}
}

func TestHighlightNumberFailsBothPasses(t *testing.T) {
	t.Parallel()
	raw := `{"highlights":["See #9."],"modules":[]}`
	edits := 0
	_, err := AcceptNotes(raw, nil, map[string]map[int]bool{"app": {12: true}}, func(seed string) (string, error) {
		edits++
		return seed, nil
	})
	var exit *ExitError
	require.ErrorAs(t, err, &exit)
	assert.Equal(t, 3, exit.Code)
	assert.Equal(t, 1, edits)
	assert.ErrorIs(t, err, errNotesRejected)
}

type scriptedPulls struct {
	fn func(context.Context, string) ([]github.Pull, error)
}

func (s scriptedPulls) Pulls(ctx context.Context, sha string) ([]github.Pull, error) {
	return s.fn(ctx, sha)
}

func TestRunPhaseCompletion(t *testing.T) {
	t.Parallel()
	boom := errors.New("draft failed")
	for _, tc := range []struct {
		name    string
		step    func(context.Context, int, *nabat.Progress) error
		wantErr error
	}{
		{
			name: "success",
			step: func(_ context.Context, i int, p *nabat.Progress) error {
				p.SetDetail(phaseDetail("binding", i, 2, "Drafting module notes"))
				return nil
			},
		},
		{
			name:    "failure",
			step:    func(context.Context, int, *nabat.Progress) error { return boom },
			wantErr: boom,
		},
		{
			name:    "cancel",
			step:    func(context.Context, int, *nabat.Progress) error { return context.Canceled },
			wantErr: context.Canceled,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			streams, _, _, errOut := nabattest.NewIO()
			app := nabat.MustNew("forge", nabat.WithIO(streams))
			c := nabattest.Context(t, app)
			err := runPhase(c, 2, "Generating release notes", "Generated release note drafts", tc.step)
			text := errOut.String()
			if tc.wantErr != nil {
				require.ErrorIs(t, err, tc.wantErr)
				assert.NotContains(t, text, "Generated release note drafts")
				return
			}
			require.NoError(t, err)
			assert.Equal(t, 1, strings.Count(text, "Generated release note drafts"))
		})
	}
}

func TestPhaseDetailCounts(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, action, want string
		index, total       int
	}{
		{"middleware/methodoverride", "Drafting module notes", "middleware/methodoverride · 2 / 24 · Drafting module notes", 1, 24},
		{"binding", "Reading pull requests and diff", "binding · 1 / 1 · Reading pull requests and diff", 0, 1},
		{"Highlights", "Summarizing the release", "Highlights · 4 / 4 · Summarizing the release", 3, 4},
	} {
		assert.Equal(t, tc.want, phaseDetail(tc.name, tc.index, tc.total, tc.action))
	}
}

func noteCats() []releasenotes.Category {
	return []releasenotes.Category{{Title: "New Features", Labels: []string{"feature"}}}
}

func moduleJSON(name string) string {
	return fmt.Sprintf(`{"name":%q,"changes":{"breaking":[],"features":[],"enhancements":[],"fixed":[],"documentation":[],"dependencies":[]},"migration":[]}`, name)
}
