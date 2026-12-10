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

package github

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"

	"github.com/cli/go-gh/v2/pkg/api"
)

type releaseBody struct {
	URL             string `json:"html_url"`
	TagName         string `json:"tag_name"`
	TargetCommitish string `json:"target_commitish"`
	Name            string `json:"name"`
	Body            string `json:"body"`
	Draft           bool   `json:"draft"`
	Prerelease      bool   `json:"prerelease"`
}

// Lookup reports whether a release exists for tag. It does not create one.
func (c *Client) Lookup(ctx context.Context, tag string) (url string, draft, ok bool, err error) {
	found, ok, err := c.find(ctx, tag)
	if err != nil || !ok {
		return "", false, false, err
	}

	return found.URL, found.Draft, true, nil
}

// Draft returns the URL of the unpublished release for tag.
// A matching draft is reused. A published release or a different body or
// target is an error. A lost POST lists once more and does not create another.
func (c *Client) Draft(ctx context.Context, tag, sha, name, body string) (string, error) {
	found, ok, err := c.find(ctx, tag)
	if err != nil {
		return "", err
	}
	if ok {
		return matchDraft(found, tag, sha, body)
	}
	payload, err := json.Marshal(releaseBody{
		TagName:         tag,
		TargetCommitish: sha,
		Name:            name,
		Body:            body,
		Draft:           true,
		Prerelease:      false,
	})
	if err != nil {
		return "", err
	}
	resp, postErr := c.rest.RequestWithContext(ctx, http.MethodPost, repoPath+"/releases", bytes.NewReader(payload))
	if postErr == nil {
		var created releaseBody
		err = json.NewDecoder(resp.Body).Decode(&created)
		closeErr := resp.Body.Close()
		if err != nil {
			return "", err
		}
		if closeErr != nil {
			return "", closeErr
		}
		if created.URL == "" {
			return "", fmt.Errorf("github did not return a draft url")
		}

		return created.URL, nil
	}
	again, ok, findErr := c.find(ctx, tag)
	if findErr != nil || !ok {
		return "", postErr
	}

	return matchDraft(again, tag, sha, body)
}

func matchDraft(found releaseBody, tag, sha, body string) (string, error) {
	if !found.Draft || found.Body != body || found.TargetCommitish != sha {
		return "", fmt.Errorf("release %s already exists and does not match this release", tag)
	}
	if found.URL == "" {
		return "", fmt.Errorf("release %s has no url", tag)
	}

	return found.URL, nil
}

func (c *Client) find(ctx context.Context, tag string) (releaseBody, bool, error) {
	listed, err := c.list(ctx)
	if err != nil {
		return releaseBody{}, false, err
	}
	for _, item := range listed {
		if item.TagName == tag {
			return item, true, nil
		}
	}
	resp, err := c.rest.RequestWithContext(ctx, http.MethodGet, repoPath+"/releases/tags/"+tag, nil)
	if err != nil {
		var httpErr *api.HTTPError
		if errors.As(err, &httpErr) && httpErr.StatusCode == http.StatusNotFound {
			return releaseBody{}, false, nil
		}

		return releaseBody{}, false, err
	}
	var one releaseBody
	err = json.NewDecoder(resp.Body).Decode(&one)
	closeErr := resp.Body.Close()
	if err != nil {
		return releaseBody{}, false, err
	}
	if closeErr != nil {
		return releaseBody{}, false, closeErr
	}

	return one, true, nil
}

func (c *Client) list(ctx context.Context) ([]releaseBody, error) {
	resp, err := c.rest.RequestWithContext(ctx, http.MethodGet, repoPath+"/releases?per_page=100", nil)
	if err != nil {
		return nil, err
	}
	body, err := io.ReadAll(resp.Body)
	closeErr := resp.Body.Close()
	if err != nil {
		return nil, err
	}
	if closeErr != nil {
		return nil, closeErr
	}
	var listed []releaseBody
	if err = json.Unmarshal(body, &listed); err != nil {
		return nil, err
	}

	return listed, nil
}
