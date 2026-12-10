// SPDX-License-Identifier: Apache-2.0

// Command checkstate audits the library packages (root, core/..., and
// internal/...) for hidden state and unplanned panics. Across every shipped
// GOOS/GOARCH/GOEXPERIMENT/purego configuration, it type-checks the non-test
// files of every library package (excluding tools/ and benchmarks/) and
// requires that:
//
//   - every package-level variable is unexported and has a value type
//     (basic, or arrays and structs of value types), so it cannot be a knob
//     another package sets or a reference another value shares;
//   - no expression anywhere in the package, including package-level
//     initializers and function literals, writes such a variable: no
//     assignment, increment, range assignment, address-of, aliasing slice of
//     an array, pointer-receiver method call or copy/append/delete/clear
//     through it;
//   - there is no init function;
//   - panic appears only inside functions named Must followed by an
//     upper-case letter (e.g. MustParse, MustNewContext).
//
// Names are resolved with go/types using target-specific gc export data for
// stdlib imports and recursive in-module type-checking, so cross-architecture
// files (including arm64 simd/archsimd on an amd64 host) and shadowing/aliasing
// are handled accurately.
package main

import (
	"bufio"
	"bytes"
	"errors"
	"fmt"
	"go/ast"
	"go/build"
	"go/importer"
	"go/parser"
	"go/token"
	"go/types"
	"io"
	"io/fs"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
)

var mustName = regexp.MustCompile(`^Must[A-Z]`)

type buildSpec struct {
	goos, goarch string
	simd         bool
	purego       bool
}

func (s buildSpec) String() string {
	if s.purego {
		return fmt.Sprintf("%s/%s simd=%t purego=true", s.goos, s.goarch, s.simd)
	}
	return fmt.Sprintf("%s/%s simd=%t", s.goos, s.goarch, s.simd)
}

// buildConfigs lists the file selections the library ships under: every
// supported GOOS/GOARCH class in both the SIMD and scalar profiles, plus the
// purego build tag. Auditing only the host's selection would let scalar-only,
// 386-only, arm64-only, wasm-only, or purego-only files carry state unseen.
var buildConfigs = []buildSpec{
	{"linux", "amd64", true, false}, {"linux", "amd64", false, false},
	{"linux", "386", true, false}, {"linux", "386", false, false},
	{"linux", "arm64", true, false}, {"linux", "arm64", false, false},
	{"js", "wasm", true, false}, {"js", "wasm", false, false},
	{"linux", "amd64", false, true},
}

func buildContext(s buildSpec) build.Context {
	ctx := build.Default
	ctx.GOOS, ctx.GOARCH = s.goos, s.goarch
	ctx.CgoEnabled = false
	tags := make([]string, 0, len(ctx.ToolTags)+1)
	for _, tag := range ctx.ToolTags {
		if tag != "goexperiment.simd" {
			tags = append(tags, tag)
		}
	}
	if s.simd {
		tags = append(tags, "goexperiment.simd")
	}
	ctx.ToolTags = tags
	if s.purego {
		ctx.BuildTags = []string{"purego"}
	} else {
		ctx.BuildTags = nil
	}
	return ctx
}

// Process-wide cache of stdlib export file paths keyed by target buildSpec.
var (
	stdExportMu    sync.Mutex
	stdExportCache = map[buildSpec]map[string]string{}
)

func ensureStdExports(s buildSpec, pkgs []string) (map[string]string, error) {
	stdExportMu.Lock()
	cache := stdExportCache[s]
	var missing []string
	for _, p := range pkgs {
		if p == "unsafe" || p == "C" || p == "" {
			continue
		}
		if cache == nil || cache[p] == "" {
			missing = append(missing, p)
		}
	}
	stdExportMu.Unlock()

	if len(missing) > 0 {
		slices.Sort(missing)
		missing = slices.Compact(missing)

		args := []string{"list", "-export", "-deps", "-f", "{{.ImportPath}}={{.Export}}"}
		if s.purego {
			args = append(args, "-tags=purego")
		}
		args = append(args, missing...)

		cmd := exec.Command("go", args...)
		goexp := "GOEXPERIMENT="
		if s.simd {
			goexp = "GOEXPERIMENT=simd"
		}
		cmd.Env = append(os.Environ(),
			"CGO_ENABLED=0",
			"GOWORK=off",
			"GOTOOLCHAIN=local",
			"GOOS="+s.goos,
			"GOARCH="+s.goarch,
			goexp,
		)
		var stderr bytes.Buffer
		cmd.Stderr = &stderr
		out, err := cmd.Output()
		if err != nil {
			return nil, fmt.Errorf("go list -export (%s) for %v: %w\n%s", s, missing, err, stderr.String())
		}

		stdExportMu.Lock()
		if stdExportCache[s] == nil {
			stdExportCache[s] = map[string]string{}
		}
		for line := range strings.Lines(string(out)) {
			line = strings.TrimSpace(line)
			if imp, exp, ok := strings.Cut(line, "="); ok && imp != "" && exp != "" {
				stdExportCache[s][imp] = exp
			}
		}
		stdExportMu.Unlock()
	}

	stdExportMu.Lock()
	snap := make(map[string]string, len(stdExportCache[s]))
	maps.Copy(snap, stdExportCache[s])
	stdExportMu.Unlock()
	return snap, nil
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

func findModule(startDir string) (modRoot, modPath string, err error) {
	cur, err := filepath.Abs(startDir)
	if err != nil {
		return "", "", err
	}
	for {
		goMod := filepath.Join(cur, "go.mod")
		p, err := readModulePath(goMod)
		if err != nil {
			return "", "", err
		}
		if p != "" {
			return cur, p, nil
		}
		parent := filepath.Dir(cur)
		if parent == cur {
			return "", "", nil
		}
		cur = parent
	}
}

// discoverLibraryPackages walks root and returns every library package
// directory (root, core/..., internal/...) containing at least one non-test
// .go file, excluding tools/, benchmarks/, testdata/, and hidden/build dirs.
func discoverLibraryPackages(root string) ([]string, error) {
	absRoot, err := filepath.Abs(root)
	if err != nil {
		return nil, err
	}
	var dirs []string
	err = filepath.WalkDir(absRoot, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if !d.IsDir() {
			return nil
		}
		rel, err := filepath.Rel(absRoot, p)
		if err != nil {
			return err
		}
		if rel != "." {
			name := d.Name()
			if strings.HasPrefix(name, ".") || strings.HasPrefix(name, "_") {
				return filepath.SkipDir
			}
			// Exclude non-library directories at root level and testdata anywhere.
			if name == "testdata" {
				return filepath.SkipDir
			}
			if filepath.Dir(rel) == "." {
				switch name {
				case "tools", "benchmarks", "dist", "docs", "project", "node_modules", "vendor":
					return filepath.SkipDir
				}
			}
		}
		entries, err := os.ReadDir(p)
		if err != nil {
			return err
		}
		for _, e := range entries {
			if e.IsDir() {
				continue
			}
			n := e.Name()
			if strings.HasSuffix(n, ".go") && !strings.HasSuffix(n, "_test.go") {
				dirs = append(dirs, p)
				break
			}
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	sort.Strings(dirs)
	return dirs, nil
}

func normalizeTarget(arg string) string {
	arg = strings.TrimSpace(arg)
	if arg == "" || arg == "./..." || arg == "..." {
		return "."
	}
	if trimmed, ok := strings.CutSuffix(arg, "/..."); ok {
		if trimmed == "" {
			return "."
		}
		return trimmed
	}
	return arg
}

// auditDir audits every library package under dir (root, core/...,
// internal/...) across every shipped build configuration and returns the
// sorted deduplicated union of findings.
func auditDir(dir string) ([]string, error) {
	absRoot, err := filepath.Abs(normalizeTarget(dir))
	if err != nil {
		return nil, err
	}
	pkgDirs, err := discoverLibraryPackages(absRoot)
	if err != nil {
		return nil, err
	}
	modRoot, modPath, err := findModule(absRoot)
	if err != nil {
		return nil, err
	}
	seen := map[string]bool{}
	var findings []string
	for _, spec := range buildConfigs {
		got, err := auditSpec(absRoot, modRoot, modPath, pkgDirs, spec)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", spec, err)
		}
		for _, f := range got {
			if !seen[f] {
				seen[f] = true
				findings = append(findings, f)
			}
		}
	}
	sort.Strings(findings)
	return findings, nil
}

type configLoader struct {
	spec       buildSpec
	ctx        build.Context
	modRoot    string
	modPath    string
	fset       *token.FileSet
	exports    map[string]string
	gcImporter types.Importer
	pkgs       map[string]*types.Package
	inProgress map[string]bool
}

func newConfigLoader(spec buildSpec, modRoot, modPath string) *configLoader {
	fset := token.NewFileSet()
	l := &configLoader{
		spec:       spec,
		ctx:        buildContext(spec),
		modRoot:    modRoot,
		modPath:    modPath,
		fset:       fset,
		exports:    map[string]string{},
		pkgs:       map[string]*types.Package{},
		inProgress: map[string]bool{},
	}
	l.gcImporter = importer.ForCompiler(fset, "gc", func(path string) (io.ReadCloser, error) {
		exp := l.exports[path]
		if exp == "" {
			updated, err := ensureStdExports(l.spec, []string{path})
			if err != nil {
				return nil, err
			}
			l.exports = updated
			exp = l.exports[path]
		}
		if exp == "" {
			return nil, fmt.Errorf("no export data for %s under %s", path, l.spec)
		}
		return os.Open(exp)
	})
	return l
}

func (l *configLoader) isInModule(importPath string) bool {
	return l.modPath != "" && (importPath == l.modPath || strings.HasPrefix(importPath, l.modPath+"/"))
}

func (l *configLoader) importPathForDir(dir string) string {
	if l.modRoot != "" && l.modPath != "" {
		if rel, err := filepath.Rel(l.modRoot, dir); err == nil && !strings.HasPrefix(rel, "..") {
			if rel == "." {
				return l.modPath
			}
			return l.modPath + "/" + filepath.ToSlash(rel)
		}
	}
	return ""
}

func (l *configLoader) Import(path string) (*types.Package, error) {
	if path == "unsafe" {
		return types.Unsafe, nil
	}
	if l.isInModule(path) {
		if pkg, ok := l.pkgs[path]; ok {
			return pkg, nil
		}
		if l.inProgress[path] {
			return nil, fmt.Errorf("import cycle involving %s", path)
		}
		subDir := l.modRoot
		if path != l.modPath {
			subDir = filepath.Join(l.modRoot, filepath.FromSlash(strings.TrimPrefix(path, l.modPath+"/")))
		}
		pkg, _, _, err := l.checkPackage(subDir, path)
		if err != nil {
			return nil, err
		}
		if pkg == nil {
			return nil, fmt.Errorf("in-module package %s has no buildable files under %s", path, l.spec)
		}
		return pkg, nil
	}
	return l.gcImporter.Import(path)
}

func (l *configLoader) checkPackage(dir, importPath string) (*types.Package, []*ast.File, *types.Info, error) {
	bp, err := l.ctx.ImportDir(dir, 0)
	if err != nil {
		if _, ok := errors.AsType[*build.NoGoError](err); ok {
			return nil, nil, nil, nil
		}
		return nil, nil, nil, err
	}
	if importPath == "" {
		importPath = l.importPathForDir(dir)
		if importPath == "" {
			importPath = bp.ImportPath
		}
	}
	var files []*ast.File
	var stdImps []string
	for _, name := range bp.GoFiles {
		file, err := parser.ParseFile(l.fset, filepath.Join(dir, name), nil, parser.SkipObjectResolution)
		if err != nil {
			return nil, nil, nil, err
		}
		files = append(files, file)
		for _, imp := range file.Imports {
			p, err := strconv.Unquote(imp.Path.Value)
			if err != nil {
				return nil, nil, nil, err
			}
			if !l.isInModule(p) && p != "unsafe" && p != "C" {
				stdImps = append(stdImps, p)
			}
		}
	}
	if len(stdImps) > 0 {
		updated, err := ensureStdExports(l.spec, stdImps)
		if err != nil {
			return nil, nil, nil, err
		}
		l.exports = updated
	}
	info := &types.Info{
		Defs:       map[*ast.Ident]types.Object{},
		Uses:       map[*ast.Ident]types.Object{},
		Selections: map[*ast.SelectorExpr]*types.Selection{},
		Types:      map[ast.Expr]types.TypeAndValue{},
	}
	l.inProgress[importPath] = true
	defer delete(l.inProgress, importPath)

	conf := types.Config{
		Importer: l,
		Sizes:    types.SizesFor("gc", l.spec.goarch),
	}
	pkg, err := conf.Check(importPath, l.fset, files, info)
	if err != nil {
		return nil, nil, nil, fmt.Errorf("type-check %s: %w", dir, err)
	}
	if l.isInModule(importPath) {
		l.pkgs[importPath] = pkg
	}
	return pkg, files, info, nil
}

func auditSpec(absRoot, modRoot, modPath string, pkgDirs []string, spec buildSpec) ([]string, error) {
	loader := newConfigLoader(spec, modRoot, modPath)
	var findings []string
	for _, dir := range pkgDirs {
		pkg, files, info, err := loader.checkPackage(dir, "")
		if err != nil {
			return nil, err
		}
		if pkg == nil {
			continue
		}
		a := auditor{root: absRoot, fset: loader.fset, info: info, scope: pkg.Scope()}
		for _, name := range pkg.Scope().Names() {
			v, ok := pkg.Scope().Lookup(name).(*types.Var)
			if !ok {
				continue
			}
			if v.Exported() {
				a.report(v.Pos(), "exported package variable %s", name)
			}
			if !valueType(v.Type()) {
				a.report(v.Pos(), "package variable %s has reference type %s", name, v.Type())
			}
		}
		for _, file := range files {
			a.file(file)
		}
		findings = append(findings, a.findings...)
	}
	return findings, nil
}

// valueType reports whether copies of t share no storage.
func valueType(t types.Type) bool {
	switch u := t.Underlying().(type) {
	case *types.Basic:
		return true
	case *types.Array:
		return valueType(u.Elem())
	case *types.Struct:
		for field := range u.Fields() {
			if !valueType(field.Type()) {
				return false
			}
		}
		return true
	default:
		return false
	}
}

type auditor struct {
	root     string
	fset     *token.FileSet
	info     *types.Info
	scope    *types.Scope
	findings []string
}

func (a *auditor) report(pos token.Pos, format string, args ...any) {
	p := a.fset.Position(pos)
	name := filepath.Base(p.Filename)
	if a.root != "" {
		if rel, err := filepath.Rel(a.root, p.Filename); err == nil && !strings.HasPrefix(rel, "..") {
			name = filepath.ToSlash(rel)
		}
	}
	a.findings = append(a.findings, fmt.Sprintf("%s:%d: %s", name, p.Line, fmt.Sprintf(format, args...)))
}

// global returns the package-level variable an lvalue-like expression is
// rooted at, following indexing, field selection and slicing.
func (a *auditor) global(e ast.Expr) (*types.Var, bool) {
	for {
		switch x := e.(type) {
		case *ast.Ident:
			v, ok := a.info.Uses[x].(*types.Var)
			return v, ok && v.Parent() == a.scope
		case *ast.IndexExpr:
			e = x.X
		case *ast.IndexListExpr:
			e = x.X
		case *ast.SelectorExpr:
			if sel := a.info.Selections[x]; sel == nil || sel.Kind() != types.FieldVal {
				return nil, false
			}
			e = x.X
		case *ast.SliceExpr:
			e = x.X
		case *ast.ParenExpr:
			e = x.X
		default:
			return nil, false
		}
	}
}

func (a *auditor) write(e ast.Expr, what string) {
	if v, ok := a.global(e); ok {
		a.report(e.Pos(), "%s package variable %s", what, v.Name())
	}
}

func (a *auditor) file(file *ast.File) {
	for _, decl := range file.Decls {
		if fn, ok := decl.(*ast.FuncDecl); ok && fn.Recv == nil && fn.Name.Name == "init" {
			a.report(fn.Pos(), "init function")
		}
	}
	var enclosing []string
	var visit func(n ast.Node) bool
	visit = func(n ast.Node) bool {
		switch n := n.(type) {
		case *ast.FuncDecl:
			enclosing = append(enclosing, n.Name.Name)
			if n.Body != nil {
				ast.Inspect(n.Body, visit)
			}
			enclosing = enclosing[:len(enclosing)-1]
			return false
		case *ast.AssignStmt:
			if n.Tok != token.DEFINE {
				for _, lhs := range n.Lhs {
					a.write(lhs, "write to")
				}
			}
		case *ast.IncDecStmt:
			a.write(n.X, "write to")
		case *ast.RangeStmt:
			if n.Tok == token.ASSIGN {
				for _, e := range []ast.Expr{n.Key, n.Value} {
					if e != nil {
						a.write(e, "write to")
					}
				}
			}
		case *ast.UnaryExpr:
			if n.Op == token.AND {
				a.write(n.X, "address of")
			}
		case *ast.SliceExpr:
			if tv, ok := a.info.Types[n.X]; ok {
				if _, isString := tv.Type.Underlying().(*types.Basic); !isString {
					a.write(n.X, "aliasing slice of")
				}
			}
		case *ast.CallExpr:
			a.call(n, enclosing)
		case *ast.SelectorExpr:
			a.selector(n)
		}
		return true
	}
	ast.Inspect(file, visit)
}

func (a *auditor) call(n *ast.CallExpr, enclosing []string) {
	switch fun := n.Fun.(type) {
	case *ast.Ident:
		if b, ok := a.info.Uses[fun].(*types.Builtin); ok {
			switch b.Name() {
			case "panic":
				if len(enclosing) == 0 || !mustName.MatchString(enclosing[len(enclosing)-1]) {
					where := "package scope"
					if len(enclosing) > 0 {
						where = enclosing[len(enclosing)-1]
					}
					a.report(n.Pos(), "panic outside a Must function (%s)", where)
				}
			case "copy", "append", "delete", "clear":
				if len(n.Args) > 0 {
					a.write(n.Args[0], b.Name()+" through")
				}
			}
		}
	}
}

// selector flags a pointer-receiver method selected on a package
// variable, whether it is called directly or taken as a method value.
func (a *auditor) selector(n *ast.SelectorExpr) {
	sel := a.info.Selections[n]
	if sel == nil || sel.Kind() != types.MethodVal {
		return
	}
	if sig, ok := sel.Obj().Type().(*types.Signature); ok && sig.Recv() != nil {
		if _, pointer := sig.Recv().Type().(*types.Pointer); pointer {
			a.write(n.X, "pointer-receiver method on")
		}
	}
}

func main() {
	dir := "."
	if len(os.Args) > 1 {
		dir = os.Args[1]
	}
	findings, err := auditDir(dir)
	if err != nil {
		fmt.Fprintln(os.Stderr, "check-state:", err)
		os.Exit(1)
	}
	for _, f := range findings {
		fmt.Fprintln(os.Stderr, "check-state:", f)
	}
	if len(findings) > 0 {
		os.Exit(1)
	}
	fmt.Println("check-state: library packages have no mutable package state, no init and no unplanned panic")
}
