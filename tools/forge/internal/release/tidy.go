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

//nolint:gosec // G304,G703: paths are module files inside the repository or a temp copy.
package release

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"golang.org/x/mod/modfile"

	"rivaas.dev/tools/forge/internal/git"
)

// ModuleFile is a parsed publishable go.mod.
type ModuleFile struct {
	Path     string
	Dir      string
	Go       string
	Requires map[string]string
	Direct   []string
}

// ParseModule reads dir/go.mod. Requires holds every direct require.
func ParseModule(root, dir string) (ModuleFile, error) {
	path := filepath.Join(root, dir, "go.mod")
	data, err := os.ReadFile(path) //nolint:gosec // G304: path is a module go.mod inside the repository
	if err != nil {
		return ModuleFile{}, err
	}
	file, err := modfile.Parse(path, data, nil)
	if err != nil {
		return ModuleFile{}, err
	}
	mod := ModuleFile{Path: file.Module.Mod.Path, Dir: dir, Requires: map[string]string{}}
	if file.Go != nil {
		mod.Go = file.Go.Version
	}
	for _, req := range file.Require {
		if req.Indirect {
			continue
		}
		mod.Direct = append(mod.Direct, req.Mod.Path)
		mod.Requires[req.Mod.Path] = req.Mod.Version
	}

	return mod, nil
}

// RewriteValidation drops relative replace directives and sets planned requires.
// The caller writes the result into a copy, not the repository.
func RewriteValidation(data []byte, requires map[string]string) ([]byte, error) {
	file, err := modfile.Parse("go.mod", data, nil)
	if err != nil {
		return nil, err
	}
	for _, rep := range file.Replace {
		if rep.New.Path == "" {
			continue
		}
		if strings.HasPrefix(rep.New.Path, ".") {
			if err = file.DropReplace(rep.Old.Path, rep.Old.Version); err != nil {
				return nil, err
			}
		}
	}

	return setRequires(file, requires)
}

// RewriteInPlace changes planned require versions and leaves every replace.
func RewriteInPlace(data []byte, requires map[string]string) ([]byte, error) {
	file, err := modfile.Parse("go.mod", data, nil)
	if err != nil {
		return nil, err
	}

	return setRequires(file, requires)
}

func setRequires(file *modfile.File, requires map[string]string) ([]byte, error) {
	existing := map[string]bool{}
	for _, req := range file.Require {
		existing[req.Mod.Path] = true
	}
	for path, version := range requires {
		if existing[path] {
			if err := file.DropRequire(path); err != nil {
				return nil, err
			}
		}
		if err := file.AddRequire(path, version); err != nil {
			return nil, err
		}
	}
	file.Cleanup()

	return file.Format()
}

// VerifyKeeps checks the direct require set, planned versions, unrelated
// direct versions, and the replace set in both directions.
func VerifyKeeps(updated, original []byte, requires map[string]string) error {
	next, err := modfile.Parse("go.mod", updated, nil)
	if err != nil {
		return err
	}
	prev, err := modfile.Parse("go.mod", original, nil)
	if err != nil {
		return err
	}
	got := directVersions(next)
	wantDirect := directVersions(prev)
	for path := range got {
		if _, ok := wantDirect[path]; !ok {
			return fmt.Errorf("require %s is not an original direct requirement", path)
		}
	}
	for path := range wantDirect {
		if _, ok := got[path]; !ok {
			return fmt.Errorf("require %s is not direct after tidy", path)
		}
	}
	for path, version := range requires {
		gotVersion, ok := got[path]
		if !ok {
			return fmt.Errorf("require %s is not direct", path)
		}
		if gotVersion != version {
			return fmt.Errorf("require %s is %s, want %s", path, gotVersion, version)
		}
	}
	for path, version := range wantDirect {
		if _, planned := requires[path]; planned {
			continue
		}
		if got[path] != version {
			return fmt.Errorf("require %s is %s, want %s", path, got[path], version)
		}
	}
	if !sameReplaceSet(next.Replace, prev.Replace) {
		return fmt.Errorf("replace directives changed")
	}
	return nil
}

func directVersions(file *modfile.File) map[string]string {
	got := map[string]string{}
	for _, req := range file.Require {
		if req.Indirect {
			continue
		}
		got[req.Mod.Path] = req.Mod.Version
	}
	return got
}

func sameReplaceSet(got, want []*modfile.Replace) bool {
	if len(got) != len(want) {
		return false
	}
	for _, item := range want {
		if !sameReplace(got, item) {
			return false
		}
	}
	for _, item := range got {
		if !sameReplace(want, item) {
			return false
		}
	}
	return true
}

func plannedDirect(data []byte, requires map[string]string) error {
	file, err := modfile.Parse("go.mod", data, nil)
	if err != nil {
		return err
	}
	got := directVersions(file)
	for path, want := range requires {
		version, ok := got[path]
		if !ok {
			return fmt.Errorf("require %s is not direct after tidy", path)
		}
		if version != want {
			return fmt.Errorf("require %s is %s, want %s", path, version, want)
		}
	}
	return nil
}

func sameReplace(got []*modfile.Replace, want *modfile.Replace) bool {
	for _, rep := range got {
		if rep.Old.Path == want.Old.Path &&
			rep.Old.Version == want.Old.Version &&
			rep.New.Path == want.New.Path &&
			rep.New.Version == want.New.Version {
			return true
		}
	}

	return false
}

// PrepareValidation copies the module directory and rewrites its go.mod.
// It does not copy the result back. The returned directory is the copy.
func PrepareValidation(moduleDir string, requires map[string]string) (string, error) {
	parent, err := os.MkdirTemp("", "forge-tidy-")
	if err != nil {
		return "", err
	}
	dest := filepath.Join(parent, filepath.Base(moduleDir))
	if err = copyDir(moduleDir, dest); err != nil {
		return "", cleanupDir(parent, err)
	}
	modPath := filepath.Join(dest, "go.mod")
	data, err := os.ReadFile(modPath) //nolint:gosec // G304: path is the validation copy
	if err != nil {
		return "", cleanupDir(parent, err)
	}
	next, err := RewriteValidation(data, requires)
	if err != nil {
		return "", cleanupDir(parent, err)
	}
	if err = os.WriteFile(modPath, next, 0o600); err != nil {
		return "", cleanupDir(parent, err)
	}

	return parent, nil
}

// TidyValidation runs go mod tidy in a copy and then deletes the copy.
func TidyValidation(ctx context.Context, moduleDir string, requires map[string]string) (err error) {
	parent, err := PrepareValidation(moduleDir, requires)
	if err != nil {
		return err
	}
	defer func() {
		if rmErr := os.RemoveAll(parent); rmErr != nil && err == nil {
			err = rmErr
		}
	}()
	cache, err := os.MkdirTemp("", "forge-gomodcache-")
	if err != nil {
		return err
	}
	defer func() {
		if rmErr := os.RemoveAll(cache); rmErr != nil && err == nil {
			err = rmErr
		}
	}()
	dest := filepath.Join(parent, filepath.Base(moduleDir))
	if err = runTidy(ctx, dest, []string{"GOWORK=off", "GOPROXY=https://proxy.golang.org", "GOSUMDB=sum.golang.org", "GOMODCACHE=" + cache}); err != nil {
		return err
	}
	updated, err := os.ReadFile(filepath.Join(dest, "go.mod")) //nolint:gosec // G304: validation copy
	if err != nil {
		return err
	}
	return plannedDirect(updated, requires)
}

// InPlaceResult is the module after the real tidy.
type InPlaceResult struct {
	Paths       []string
	Changes     []git.Change
	OriginalMod []byte
	OriginalSum []byte
	SumExisted  bool
}

// TidyInPlace updates require versions in the real module and runs go mod tidy.
// A failed check restores the original bytes.
func TidyInPlace(ctx context.Context, repo *git.Repository, moduleDir string, requires map[string]string) (InPlaceResult, error) {
	modPath := filepath.Join(repo.Root(), moduleDir, "go.mod")
	sumPath := filepath.Join(repo.Root(), moduleDir, "go.sum")
	original, err := os.ReadFile(modPath) //nolint:gosec // G304: module go.mod
	if err != nil {
		return InPlaceResult{}, err
	}
	var result InPlaceResult
	result.OriginalMod = original
	sum, sumErr := os.ReadFile(sumPath) //nolint:gosec // G304: module go.sum
	switch {
	case sumErr == nil:
		result.SumExisted = true
		result.OriginalSum = sum
	case errors.Is(sumErr, os.ErrNotExist):
		result.SumExisted = false
	default:
		return InPlaceResult{}, sumErr
	}
	next, err := RewriteInPlace(original, requires)
	if err != nil {
		return InPlaceResult{}, err
	}
	if err = os.WriteFile(modPath, next, 0o600); err != nil {
		return InPlaceResult{}, afterRestore(err, Restore(modPath, original, sumPath, sum, result.SumExisted))
	}
	if err = runTidy(ctx, filepath.Dir(modPath), []string{"GOWORK=off"}); err != nil {
		return InPlaceResult{}, afterRestore(err, Restore(modPath, original, sumPath, sum, result.SumExisted))
	}
	updated, err := os.ReadFile(modPath) //nolint:gosec // G304: module go.mod
	if err != nil {
		return InPlaceResult{}, afterRestore(err, Restore(modPath, original, sumPath, sum, result.SumExisted))
	}
	if err = VerifyKeeps(updated, original, requires); err != nil {
		return InPlaceResult{}, afterRestore(err, Restore(modPath, original, sumPath, sum, result.SumExisted))
	}
	paths, err := moduleCommitPaths(repo.Root(), moduleDir, original, result.OriginalSum, result.SumExisted)
	if err != nil {
		return InPlaceResult{}, afterRestore(err, Restore(modPath, original, sumPath, sum, result.SumExisted))
	}
	changes, err := repo.Status(ctx)
	if err != nil {
		return InPlaceResult{}, afterRestore(err, Restore(modPath, original, sumPath, sum, result.SumExisted))
	}
	if err = onlyModuleFiles(changes, paths); err != nil {
		return InPlaceResult{}, afterRestore(err, Restore(modPath, original, sumPath, sum, result.SumExisted))
	}
	result.Paths = paths
	result.Changes = changes

	return result, nil
}

func moduleCommitPaths(root, dir string, originalMod, originalSum []byte, sumExisted bool) ([]string, error) {
	modPath := filepath.Join(root, dir, "go.mod")
	sumPath := filepath.Join(root, dir, "go.sum")
	mod, err := os.ReadFile(modPath) //nolint:gosec // G304: module go.mod
	if err != nil {
		return nil, err
	}
	var paths []string
	if !bytes.Equal(mod, originalMod) {
		paths = append(paths, filepath.Join(dir, "go.mod"))
	}
	sum, sumErr := os.ReadFile(sumPath) //nolint:gosec // G304: module go.sum
	switch {
	case sumErr == nil && (!sumExisted || !bytes.Equal(sum, originalSum)):
		paths = append(paths, filepath.Join(dir, "go.sum"))
	case errors.Is(sumErr, os.ErrNotExist) && sumExisted:
		paths = append(paths, filepath.Join(dir, "go.sum"))
	case sumErr != nil && !errors.Is(sumErr, os.ErrNotExist):
		return nil, sumErr
	}
	for _, path := range paths {
		base := filepath.Base(path)
		if base != "go.mod" && base != "go.sum" {
			return nil, fmt.Errorf("commit path %s is not a module file", path)
		}
	}

	return paths, nil
}

func onlyModuleFiles(changes []git.Change, allowed []string) error {
	ok := map[string]struct{}{}
	for _, path := range allowed {
		ok[path] = struct{}{}
	}
	for _, change := range changes {
		if change.Path == "" || change.Kind == "skip" {
			continue
		}
		if _, allowedPath := ok[change.Path]; !allowedPath {
			return fmt.Errorf("unexpected change %s", change.Path)
		}
		base := filepath.Base(change.Path)
		if base != "go.mod" && base != "go.sum" {
			return fmt.Errorf("commit path %s is not a module file", change.Path)
		}
	}

	return nil
}

// Restore writes the original module files. A go.sum that did not exist is removed.
func Restore(modPath string, mod []byte, sumPath string, sum []byte, sumExisted bool) error {
	if err := os.WriteFile(modPath, mod, 0o600); err != nil {
		return err
	}
	if !sumExisted {
		if err := os.Remove(sumPath); err != nil && !os.IsNotExist(err) {
			return err
		}

		return nil
	}

	return os.WriteFile(sumPath, sum, 0o600)
}

func runTidy(ctx context.Context, dir string, extra []string) error {
	//nolint:gosec // G204: tidy arguments are fixed
	cmd := exec.CommandContext(ctx, "go", "mod", "tidy", "-modcacherw")
	cmd.Dir = dir
	env := os.Environ()
	filtered := env[:0]
	for _, item := range env {
		if strings.HasPrefix(item, "GOWORK=") {
			continue
		}
		filtered = append(filtered, item)
	}
	cmd.Env = append(filtered, extra...)
	out, err := cmd.CombinedOutput()
	if err != nil {
		return fmt.Errorf("go mod tidy: %w: %s", err, strings.TrimSpace(string(out)))
	}

	return nil
}

func cleanupDir(path string, err error) error {
	if rmErr := os.RemoveAll(path); rmErr != nil {
		return fmt.Errorf("%w (%w)", err, rmErr)
	}

	return err
}

func afterRestore(err, restoreErr error) error {
	if restoreErr == nil {
		return err
	}
	if err == nil {
		return restoreErr
	}

	return fmt.Errorf("%w (%w)", err, restoreErr)
}

func copyFile(src, dest string) error {
	in, err := os.Open(src) //nolint:gosec // G304: path is inside the module copy
	if err != nil {
		return err
	}
	if err = os.MkdirAll(filepath.Dir(dest), 0o750); err != nil {
		return afterRestore(err, in.Close())
	}
	out, err := os.OpenFile(dest, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o600) //nolint:gosec // G304: dest is inside the temp copy
	if err != nil {
		return afterRestore(err, in.Close())
	}
	_, copyErr := io.Copy(out, in)
	closeIn := in.Close()
	closeOut := out.Close()
	if copyErr != nil {
		return copyErr
	}
	if closeIn != nil {
		return closeIn
	}

	return closeOut
}

func copyDir(src, dest string) error {
	return filepath.Walk(src, func(path string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(src, path)
		if err != nil {
			return err
		}
		target := filepath.Join(dest, rel)
		if info.IsDir() {
			return os.MkdirAll(target, 0o750)
		}
		if err = copyFile(path, target); err != nil {
			return err
		}

		return nil
	})
}
