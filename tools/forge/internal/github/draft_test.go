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
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestDraftReuse(t *testing.T) {
	t.Parallel()
	posts := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost {
			posts++
			w.WriteHeader(http.StatusCreated)

			return
		}
		if err := json.NewEncoder(w).Encode([]map[string]any{{
			"html_url":         "https://github.com/rivaas-dev/rivaas/releases/tag/release-2026.12.10",
			"tag_name":         "release-2026.12.10",
			"target_commitish": "abc",
			"body":             "notes",
			"draft":            true,
		}}); err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
		}
	}))
	t.Cleanup(srv.Close)
	client := testClient(t, srv)
	got, err := client.Draft(context.Background(), "release-2026.12.10", "abc", "Rivaas 2026.12.10", "notes")
	require.NoError(t, err)
	assert.Contains(t, got, "release-2026.12.10")
	assert.Zero(t, posts)
}

func TestDraftMismatchStops(t *testing.T) {
	t.Parallel()
	posts := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost {
			posts++
		}
		if err := json.NewEncoder(w).Encode([]map[string]any{{
			"html_url":         "https://github.com/rivaas-dev/rivaas/releases/tag/release-2026.12.10",
			"tag_name":         "release-2026.12.10",
			"target_commitish": "other",
			"body":             "different",
			"draft":            false,
		}}); err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
		}
	}))
	t.Cleanup(srv.Close)
	client := testClient(t, srv)
	_, err := client.Draft(context.Background(), "release-2026.12.10", "abc", "Rivaas 2026.12.10", "notes")
	require.Error(t, err)
	assert.Zero(t, posts)
}

func testClient(t *testing.T, srv *httptest.Server) *Client {
	t.Helper()
	base, err := url.Parse(srv.URL)
	require.NoError(t, err)
	client, err := newClient("token", rewrite{base: base})
	require.NoError(t, err)

	return client
}

type rewrite struct{ base *url.URL }

func (r rewrite) RoundTrip(req *http.Request) (*http.Response, error) {
	clone := req.Clone(req.Context())
	clone.URL.Scheme = r.base.Scheme
	clone.URL.Host = r.base.Host
	clone.Host = r.base.Host

	return http.DefaultTransport.RoundTrip(clone)
}
