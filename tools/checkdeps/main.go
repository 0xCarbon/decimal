// SPDX-License-Identifier: Apache-2.0

// Command checkdeps audits every module and package of the repository:
//
//   - The main library module (root, core/..., internal/..., tools/...,
//     benchmarks/...) is stdlib-only with zero third-party dependencies.
//   - A separate module under tools, should one be added, may additionally
//     use official golang.org/x and 0xCarbon modules.
//   - The incumbent comparison harness under benchmarks/incumbents may
//     require the third-party decimal libraries it measures (nothing
//     imports it).
//   - The main module enforces a strict 3-tier acyclic DAG:
//     root -> core/* -> internal/*
//     core/* packages may import stdlib, other core/* packages (without
//     cycles), and internal/*, and must never import root.
//     internal/* packages may import stdlib and other internal/* packages
//     (without cycles), and must never import root or core/*.
//   - Repository code has no assembly or object files (.s, .S, .sx, .syso).
//   - unsafe is allowlisted strictly inside internal/unsafeutil, and the
//     //go:build purego profile must contain zero unsafe imports across all
//     library packages.
//   - simd/archsimd is allowlisted strictly inside internal/simd; the portable
//     simd package is prohibited everywhere in the library.
//
// Downloaded material under .cache and build output under dist are not audited.
package main

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"go/parser"
	"go/token"
	"io"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
)

type module struct {
	Path    string
	Main    bool
	Replace *module
}

func approved(modPath string) bool {
	return strings.HasPrefix(modPath, "golang.org/x/") || strings.HasPrefix(modPath, "github.com/0xCarbon/")
}

// incumbents are the third-party modules the comparison harness may require:
// the four measured decimal libraries and their transitive requirements.
var incumbents = map[string]bool{
	"github.com/cockroachdb/apd/v3":    true,
	"github.com/ericlagergren/decimal": true,
	"github.com/govalues/decimal":      true,
	"github.com/shopspring/decimal":    true,
	"github.com/lib/pq":                true, // required by apd's go.mod
}

// policy is the dependency rule a module is audited under.
type policy int

const (
	stdlibOnly policy = iota // the library module
	toolPolicy               // a separate tool module: approved modules only
	comparison               // the incumbent harness: approved modules and incumbents
)

// policyFor returns the rule for the module whose go.mod is at rel.
func policyFor(rel string) policy {
	rel = filepath.ToSlash(rel)
	switch {
	case strings.HasPrefix(rel, "tools/"):
		return toolPolicy
	case strings.HasPrefix(rel, "benchmarks/incumbents/"):
		return comparison
	}
	return stdlibOnly
}

type tier int

const (
	tierExternal tier = iota
	tierRoot
	tierCore
	tierInternal
	tierTools
	tierBenchmarks
	tierOtherInModule
)

func dirTier(relDir string) tier {
	relDir = path.Clean(filepath.ToSlash(relDir))
	switch {
	case relDir == ".":
		return tierRoot
	case relDir == "core" || strings.HasPrefix(relDir, "core/"):
		return tierCore
	case relDir == "internal" || strings.HasPrefix(relDir, "internal/"):
		return tierInternal
	case relDir == "tools" || strings.HasPrefix(relDir, "tools/"):
		return tierTools
	case relDir == "benchmarks" || strings.HasPrefix(relDir, "benchmarks/"):
		return tierBenchmarks
	default:
		return tierOtherInModule
	}
}

func pkgTier(importPath, modPath string) tier {
	if modPath == "" {
		return tierExternal
	}
	if importPath == modPath {
		return tierRoot
	}
	if !strings.HasPrefix(importPath, modPath+"/") {
		return tierExternal
	}
	return dirTier(strings.TrimPrefix(importPath, modPath+"/"))
}

func checkTierImport(fromDesc string, fromTier tier, targetImport, modPath string) error {
	toTier := pkgTier(targetImport, modPath)
	if toTier == tierExternal {
		return nil
	}
	switch fromTier {
	case tierInternal:
		switch toTier {
		case tierInternal:
			return nil
		case tierRoot:
			return fmt.Errorf("%s: internal package must not import root %s", fromDesc, targetImport)
		case tierCore:
			return fmt.Errorf("%s: internal package must not import core package %s", fromDesc, targetImport)
		default:
			return fmt.Errorf("%s: internal package must not import %s", fromDesc, targetImport)
		}
	case tierCore:
		switch toTier {
		case tierCore, tierInternal:
			return nil
		case tierRoot:
			return fmt.Errorf("%s: core package must not import root %s", fromDesc, targetImport)
		default:
			return fmt.Errorf("%s: core package must not import %s", fromDesc, targetImport)
		}
	case tierRoot:
		switch toTier {
		case tierRoot, tierCore, tierInternal:
			return nil
		default:
			return fmt.Errorf("%s: root package must not import %s", fromDesc, targetImport)
		}
	default:
		return nil
	}
}

// checkAllowlistedImport enforces package allowlists for restricted stdlib
// packages across all source files regardless of build tags.
func checkAllowlistedImport(relFile, relDir, name string) error {
	if name == "unsafe" && relDir != "internal/unsafeutil" {
		return fmt.Errorf("%s: unsafe import prohibited outside internal/unsafeutil", relFile)
	}
	if (name == "simd/archsimd" || strings.HasPrefix(name, "simd/archsimd/")) && relDir != "internal/simd" {
		return fmt.Errorf("%s: simd/archsimd import prohibited outside internal/simd", relFile)
	}
	if name == "simd" {
		return fmt.Errorf("%s: portable simd import prohibited; use simd/archsimd strictly inside internal/simd", relFile)
	}
	return nil
}

func readModulePath(goModPath string) (string, error) {
	f, err := os.Open(goModPath)
	if errors.Is(err, os.ErrNotExist) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if idx := strings.Index(line, "//"); idx >= 0 {
			line = strings.TrimSpace(line[:idx])
		}
		if line == "" {
			continue
		}
		fields := strings.Fields(line)
		if len(fields) >= 2 && fields[0] == "module" {
			p := fields[1]
			if unq, err := strconv.Unquote(p); err == nil {
				return unq, nil
			}
			return p, nil
		}
	}
	return "", sc.Err()
}

func auditGraph(data []byte, p policy) error {
	dec := json.NewDecoder(bytes.NewReader(data))
	count := 0
	for {
		var m module
		if err := dec.Decode(&m); err != nil {
			if errors.Is(err, io.EOF) {
				break
			}
			return fmt.Errorf("module graph: %w", err)
		}
		count++
		if m.Path == "" {
			return errors.New("module graph contains an empty module path")
		}
		if m.Main {
			continue
		}
		if p == comparison {
			// The harness measures this repository's library in place.
			if m.Path == "github.com/0xCarbon/decimal" && m.Replace != nil && m.Replace.Path == "../.." {
				continue
			}
			if !incumbents[m.Path] && !approved(m.Path) {
				return fmt.Errorf("prohibited dependency %s", m.Path)
			}
		} else if p != toolPolicy || !approved(m.Path) {
			return fmt.Errorf("prohibited dependency %s", m.Path)
		}
		if m.Replace != nil && !approved(m.Replace.Path) {
			return fmt.Errorf("prohibited replacement for %s: %s", m.Path, m.Replace.Path)
		}
	}
	if count == 0 {
		return errors.New("empty module graph")
	}
	return nil
}

func audit(root string) error {
	rootModPath, err := readModulePath(filepath.Join(root, "go.mod"))
	if err != nil {
		return fmt.Errorf("go.mod: %w", err)
	}
	return filepath.WalkDir(root, func(p string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			rel, err := filepath.Rel(root, p)
			if err != nil {
				return err
			}
			switch rel {
			case ".git", ".cache", "dist", "node_modules":
				return filepath.SkipDir
			}
			return nil
		}
		switch filepath.Ext(d.Name()) {
		case ".s", ".S", ".sx", ".syso":
			return fmt.Errorf("%s: project-authored assembly or object file prohibited", p)
		}
		rel, err := filepath.Rel(root, p)
		if err != nil {
			return err
		}
		relSlash := filepath.ToSlash(rel)
		if filepath.Ext(d.Name()) == ".go" {
			file, err := parser.ParseFile(token.NewFileSet(), p, nil, parser.ImportsOnly)
			if err != nil {
				return fmt.Errorf("%s: parse imports: %w", relSlash, err)
			}
			relDir := path.Dir(relSlash)
			fromTier := dirTier(relDir)
			for _, spec := range file.Imports {
				name, err := strconv.Unquote(spec.Path.Value)
				if err != nil {
					return fmt.Errorf("%s: import path: %w", relSlash, err)
				}
				if err := checkAllowlistedImport(relSlash, relDir, name); err != nil {
					return err
				}
				if err := checkTierImport(relSlash, fromTier, name, rootModPath); err != nil {
					return err
				}
			}
			return nil
		}
		if d.Name() != "go.mod" && !strings.HasSuffix(d.Name(), ".mod") {
			return nil
		}
		args := []string{"list", "-m", "-json"}
		dir := filepath.Dir(p)
		if d.Name() != "go.mod" {
			args = append(args, "-modfile="+p)
			dir = root
		}
		args = append(args, "all")
		cmd := exec.Command("go", args...)
		cmd.Dir = dir
		cmd.Env = append(os.Environ(), "CGO_ENABLED=0", "GOWORK=off", "GOTOOLCHAIN=local", "GOFLAGS=-mod=readonly")
		var stderr bytes.Buffer
		cmd.Stderr = &stderr
		out, err := cmd.Output()
		if err != nil {
			return fmt.Errorf("%s: go list failed: %w\n%s", relSlash, err, stderr.String())
		}
		if err := auditGraph(out, policyFor(relSlash)); err != nil {
			return fmt.Errorf("%s: %w", relSlash, err)
		}
		if relSlash == "go.mod" {
			if err := auditLibraryModule(dir, rootModPath); err != nil {
				return fmt.Errorf("%s: %w", relSlash, err)
			}
		}
		fmt.Printf("check-deps: %s passed\n", relSlash)
		return nil
	})
}

type buildConfig struct {
	env  []string
	tags string
}

func (c buildConfig) label() string {
	s := strings.Join(c.env, " ")
	if c.tags != "" {
		s += " -tags=" + c.tags
	}
	return s
}

// libraryConfigs lists every file selection the library ships under; the
// dependency closure and allowlists (including zero-unsafe under purego) are
// audited in each so profile- or target-gated files cannot hide an import.
var libraryConfigs = []buildConfig{
	{env: []string{"GOOS=linux", "GOARCH=amd64", "GOEXPERIMENT=simd"}},
	{env: []string{"GOOS=linux", "GOARCH=amd64", "GOEXPERIMENT="}},
	{env: []string{"GOOS=linux", "GOARCH=amd64", "GOEXPERIMENT="}, tags: "purego"},
	{env: []string{"GOOS=linux", "GOARCH=386", "GOEXPERIMENT=simd"}},
	{env: []string{"GOOS=linux", "GOARCH=386", "GOEXPERIMENT="}},
	{env: []string{"GOOS=linux", "GOARCH=386", "GOEXPERIMENT="}, tags: "purego"},
	{env: []string{"GOOS=linux", "GOARCH=arm64", "GOEXPERIMENT=simd"}},
	{env: []string{"GOOS=linux", "GOARCH=arm64", "GOEXPERIMENT="}},
	{env: []string{"GOOS=linux", "GOARCH=arm64", "GOEXPERIMENT="}, tags: "purego"},
	{env: []string{"GOOS=js", "GOARCH=wasm", "GOEXPERIMENT=simd"}},
	{env: []string{"GOOS=js", "GOARCH=wasm", "GOEXPERIMENT="}},
	{env: []string{"GOOS=js", "GOARCH=wasm", "GOEXPERIMENT="}, tags: "purego"},
}

type listedPackage struct {
	ImportPath   string
	Standard     bool
	Imports      []string
	TestImports  []string
	XTestImports []string
	Module       *struct {
		Path string
		Main bool
	}
	Error *struct {
		Err string
	}
}

// auditLibraryModule audits every package in the main module (./...) across
// every shipped configuration, enforcing zero third-party dependencies, the
// 3-tier acyclic DAG, allowlisted simd/archsimd and unsafe, and zero unsafe
// imports under -tags purego.
func auditLibraryModule(dir, modPath string) error {
	for _, cfg := range libraryConfigs {
		env := append(os.Environ(), "CGO_ENABLED=0", "GOWORK=off", "GOTOOLCHAIN=local", "GOFLAGS=-mod=readonly")
		env = append(env, cfg.env...)
		args := []string{"list"}
		if cfg.tags != "" {
			args = append(args, "-tags="+cfg.tags)
		}
		args = append(args, "-deps", "-json", "./...")
		cmd := exec.Command("go", args...)
		cmd.Dir = dir
		cmd.Env = env
		var stderr bytes.Buffer
		cmd.Stderr = &stderr
		out, err := cmd.Output()
		if err != nil {
			return fmt.Errorf("go %s (%s) failed: %w\n%s", strings.Join(args, " "), cfg.label(), err, stderr.String())
		}
		if err := auditListedPackages(out, modPath, cfg); err != nil {
			return err
		}
	}
	return nil
}

func auditListedPackages(data []byte, modPath string, cfg buildConfig) error {
	dec := json.NewDecoder(bytes.NewReader(data))
	inModGraph := map[string][]string{}
	for {
		var pkg listedPackage
		if err := dec.Decode(&pkg); err != nil {
			if errors.Is(err, io.EOF) {
				break
			}
			return fmt.Errorf("decode go list (%s): %w", cfg.label(), err)
		}
		if pkg.Error != nil {
			return fmt.Errorf("%s (%s): %s", pkg.ImportPath, cfg.label(), pkg.Error.Err)
		}
		if pkg.Standard {
			continue
		}
		if modPath == "" && pkg.Module != nil && pkg.Module.Main {
			modPath = pkg.Module.Path
		}
		if pkg.ImportPath != modPath && !strings.HasPrefix(pkg.ImportPath, modPath+"/") {
			return fmt.Errorf("non-standard dependency %s under %s", pkg.ImportPath, cfg.label())
		}
		fromTier := pkgTier(pkg.ImportPath, modPath)
		for _, imp := range pkg.Imports {
			if imp == "unsafe" {
				if cfg.tags == "purego" {
					return fmt.Errorf("%s: unsafe import prohibited under -tags purego (%s)", pkg.ImportPath, cfg.label())
				}
				if pkg.ImportPath != modPath+"/internal/unsafeutil" {
					return fmt.Errorf("%s: unsafe import prohibited outside internal/unsafeutil under %s", pkg.ImportPath, cfg.label())
				}
			}
			if imp == "simd" {
				return fmt.Errorf("%s: portable simd import prohibited under %s", pkg.ImportPath, cfg.label())
			}
			if (imp == "simd/archsimd" || strings.HasPrefix(imp, "simd/archsimd/")) && pkg.ImportPath != modPath+"/internal/simd" {
				return fmt.Errorf("%s: simd/archsimd import prohibited outside internal/simd under %s", pkg.ImportPath, cfg.label())
			}
			if err := checkTierImport(pkg.ImportPath, fromTier, imp, modPath); err != nil {
				return fmt.Errorf("%w (under %s)", err, cfg.label())
			}
			if imp == modPath || strings.HasPrefix(imp, modPath+"/") {
				inModGraph[pkg.ImportPath] = append(inModGraph[pkg.ImportPath], imp)
			}
		}
		for _, imp := range slices.Concat(pkg.TestImports, pkg.XTestImports) {
			if err := checkTierImport(pkg.ImportPath+" (test)", fromTier, imp, modPath); err != nil {
				return fmt.Errorf("%w (under %s)", err, cfg.label())
			}
		}
	}
	if err := checkAcyclic(inModGraph); err != nil {
		return fmt.Errorf("%w (under %s)", err, cfg.label())
	}
	return nil
}

func checkAcyclic(graph map[string][]string) error {
	const (
		unvisited = 0
		visiting  = 1
		visited   = 2
	)
	state := make(map[string]int, len(graph))
	var visit func(node string, stack []string) error
	visit = func(node string, stack []string) error {
		state[node] = visiting
		stack = append(stack, node)
		for _, next := range graph[node] {
			switch state[next] {
			case visiting:
				return fmt.Errorf("import cycle detected: %s -> %s", strings.Join(stack, " -> "), next)
			case unvisited:
				if err := visit(next, stack); err != nil {
					return err
				}
			}
		}
		state[node] = visited
		return nil
	}
	for node := range graph {
		if state[node] == unvisited {
			if err := visit(node, nil); err != nil {
				return err
			}
		}
	}
	return nil
}

func main() {
	root, err := os.Getwd()
	if err == nil {
		err = audit(root)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "check-deps:", err)
		os.Exit(1)
	}
}
