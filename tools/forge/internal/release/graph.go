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
	"errors"

	"github.com/dominikbraun/graph"
)

// errCycle is the module graph failure. The sentence is the release transcript.
//
//nolint:staticcheck // ST1005: the release transcript uses this sentence.
var errCycle = errors.New("The module graph has a cycle.")

// Module is one publishable module.
type Module struct {
	Path string
	Dir  string
}

// Build returns module paths with dependencies first.
// requires maps a module path to the publishable paths it directly requires.
// A cycle exits 3.
func Build(mods []Module, requires map[string][]string) ([]string, error) {
	g := graph.New(graph.StringHash, graph.Directed(), graph.PreventCycles())
	known := map[string]struct{}{}
	for _, mod := range mods {
		if err := g.AddVertex(mod.Path); err != nil {
			return nil, err
		}
		known[mod.Path] = struct{}{}
	}
	for dependent, deps := range requires {
		if _, ok := known[dependent]; !ok {
			continue
		}
		for _, dep := range deps {
			if _, ok := known[dep]; !ok {
				continue
			}
			if err := g.AddEdge(dep, dependent); err != nil {
				return nil, &ExitError{Code: 3, Err: errCycle}
			}
		}
	}
	order, err := graph.StableTopologicalSort(g, func(a, b string) bool { return a < b })
	if err != nil {
		return nil, &ExitError{Code: 3, Err: errCycle}
	}

	return order, nil
}

// ReleaseSet keeps changed modules and every module reached through edges.
// edges maps a dependency to the modules that directly require it.
func ReleaseSet(order []string, changed map[string]bool, edges map[string][]string) []string {
	in := map[string]bool{}
	var queue []string
	for _, path := range order {
		if changed[path] {
			in[path] = true
			queue = append(queue, path)
		}
	}
	for len(queue) > 0 {
		cur := queue[0]
		queue = queue[1:]
		for _, next := range edges[cur] {
			if in[next] {
				continue
			}
			in[next] = true
			queue = append(queue, next)
		}
	}
	var out []string
	for _, path := range order {
		if in[path] {
			out = append(out, path)
		}
	}

	return out
}
