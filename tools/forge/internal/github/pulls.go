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

// Package github reads pull requests and creates one unpublished release.
package github

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"

	"github.com/cli/go-gh/v2/pkg/api"
	"github.com/cli/go-gh/v2/pkg/auth"
)

const repoPath = "repos/rivaas-dev/rivaas"

// Pull is one pull request kept for the release notes.
type Pull struct {
	Number      int
	Title       string
	Author      string
	URL         string
	Association string
	Labels      []string
}

// Client calls the GitHub REST API.
type Client struct {
	rest *api.RESTClient
}

// New builds a client for github.com. token is not logged.
func New(token string) (*Client, error) {
	return newClient(token, nil)
}

// Token reads a GitHub token for github.com.
func Token() (string, error) {
	token, _ := auth.TokenForHost("github.com")
	if token == "" {
		return "", fmt.Errorf("no GitHub token. set GH_TOKEN or run gh auth login")
	}

	return token, nil
}

func newClient(token string, transport http.RoundTripper) (*Client, error) {
	opts := api.ClientOptions{Host: "github.com", AuthToken: token}
	if transport != nil {
		opts.Transport = transport
	}
	rest, err := api.NewRESTClient(opts)
	if err != nil {
		return nil, err
	}

	return &Client{rest: rest}, nil
}

// Pulls lists pull requests for a commit, following Link rel=next.
func (c *Client) Pulls(ctx context.Context, sha string) ([]Pull, error) {
	path := repoPath + "/commits/" + sha + "/pulls?per_page=100"
	var all []Pull
	for path != "" {
		resp, err := c.rest.RequestWithContext(ctx, http.MethodGet, path, nil)
		if err != nil {
			return nil, err
		}
		page, err := decodePulls(resp.Body)
		closeErr := resp.Body.Close()
		if err != nil {
			return nil, err
		}
		if closeErr != nil {
			return nil, closeErr
		}
		all = append(all, page...)
		path = nextLink(resp.Header)
	}

	return all, nil
}

func decodePulls(body io.Reader) ([]Pull, error) {
	var raw []struct {
		Number      int    `json:"number"`
		Title       string `json:"title"`
		HTMLURL     string `json:"html_url"`
		Association string `json:"author_association"`
		User        struct {
			Login string `json:"login"`
		} `json:"user"`
		Labels []struct {
			Name string `json:"name"`
		} `json:"labels"`
	}
	if err := json.NewDecoder(body).Decode(&raw); err != nil {
		return nil, err
	}
	out := make([]Pull, 0, len(raw))
	for _, item := range raw {
		pull := Pull{
			Number:      item.Number,
			Title:       item.Title,
			Author:      item.User.Login,
			URL:         item.HTMLURL,
			Association: item.Association,
		}
		for _, label := range item.Labels {
			pull.Labels = append(pull.Labels, label.Name)
		}
		out = append(out, pull)
	}

	return out, nil
}

func nextLink(header http.Header) string {
	for part := range strings.SplitSeq(header.Get("Link"), ",") {
		part = strings.TrimSpace(part)
		if !strings.Contains(part, `rel="next"`) {
			continue
		}
		start := strings.Index(part, "<")
		end := strings.Index(part, ">")
		if start >= 0 && end > start {
			return part[start+1 : end]
		}
	}

	return ""
}
