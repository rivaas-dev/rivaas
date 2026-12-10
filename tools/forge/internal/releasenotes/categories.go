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

package releasenotes

import "go.yaml.in/yaml/v3"

type releaseFile struct {
	Changelog struct {
		Exclude struct {
			Labels []string `yaml:"labels"`
		} `yaml:"exclude"`
		Categories []struct {
			Title  string   `yaml:"title"`
			Labels []string `yaml:"labels"`
		} `yaml:"categories"`
	} `yaml:"changelog"`
}

// Categories reads .github/release.yml. The label order is unchanged.
func Categories(data []byte) ([]Category, []string, error) {
	var file releaseFile
	if err := yaml.Unmarshal(data, &file); err != nil {
		return nil, nil, err
	}
	cats := make([]Category, 0, len(file.Changelog.Categories))
	for _, cat := range file.Changelog.Categories {
		cats = append(cats, Category{Title: cat.Title, Labels: cat.Labels})
	}

	return cats, file.Changelog.Exclude.Labels, nil
}
