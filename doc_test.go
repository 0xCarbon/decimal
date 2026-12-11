// SPDX-License-Identifier: Apache-2.0

package decimal_test

import (
	"database/sql"
	"database/sql/driver"
	"encoding"
	"encoding/json"
	"errors"
	"fmt"
	"go/ast"
	"go/doc"
	"go/parser"
	"go/token"
	"hash/maphash"
	"io/fs"
	"maps"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"testing/fstest"

	decimal "github.com/0xCarbon/decimal"
)

// Compile-time stdlib interface conformance assertions (kept in tests so root
// doc.go does not import database/sql, encoding/json, etc.).
var (
	_ encoding.TextMarshaler          = decimal.Decimal{}
	_ encoding.TextAppender           = decimal.Decimal{}
	_ encoding.TextUnmarshaler        = (*decimal.Decimal)(nil)
	_ json.Marshaler                  = decimal.Decimal{}
	_ json.Unmarshaler                = (*decimal.Decimal)(nil)
	_ driver.Valuer                   = decimal.Decimal{}
	_ driver.Valuer                   = decimal.NullDecimal{}
	_ sql.Scanner                     = (*decimal.Decimal)(nil)
	_ sql.Scanner                     = (*decimal.NullDecimal)(nil)
	_ maphash.Hasher[decimal.Decimal] = decimal.Hasher{}
)

// roundingVocabularyViolations reports the rounding vocabulary breaks in
// one line of documentation or source: "half up" or "half down" (any
// spacing, hyphen, underscore or case, so identifiers such as HalfUp match)
// unless qualified in place as "(= ties ...)" (the gloss itself may cite
// GDA's round-half-up), and "commercial rounding" or
// "banker's rounding" unless glossed to TiesAwayFromZero or TiesToEven.
func roundingVocabularyViolations(line string) []string {
	var bad []string
	lower := strings.ToLower(line)
	for _, m := range roundingHalfPattern.FindAllStringIndex(lower, -1) {
		before := lower[:m[0]]
		inGloss := strings.LastIndex(before, "(= ties") > strings.LastIndex(before, ")")
		if !inGloss && !strings.HasPrefix(strings.TrimLeft(lower[m[1]:], " "), "(= ties") {
			bad = append(bad, "unqualified "+line[m[0]:m[1]])
		}
	}
	for alias, gloss := range map[string]string{"commercial rounding": "TiesAwayFromZero", "banker's rounding": "TiesToEven", "bankers rounding": "TiesToEven", "bankers' rounding": "TiesToEven"} {
		if strings.Contains(lower, alias) && !strings.Contains(line, gloss) {
			bad = append(bad, "unglossed "+alias)
		}
	}
	return bad
}

var roundingHalfPattern = regexp.MustCompile(`half[\s_-]*(up|down)`)

// TestRoundingVocabularyScan checks the rounding vocabulary: no exported identifier,
// comment or user document of the library contains "half up" or "half
// down" unqualified, and the commercial/banker's aliases appear only glossed
// to their mode. The matcher is checked on hand-written
// lines first so the scan cannot pass vacuously.
func TestRoundingVocabularyScan(t *testing.T) {
	t.Parallel()
	for line, want := range map[string]int{
		"RoundHalfUp":              1,
		"rounds half-down on ties": 1,
		"ROUND_HALF_UP":            1,
		"half up (= ties away from zero, GDA round-half-up)": 0,
		"commercial rounding":                                1,
		"commercial rounding (TiesAwayFromZero)":             0,
		"banker's rounding is TiesToEven":                    0,
		"banker's rounding":                                  1,
		"TiesAwayFromZero rounds a half away from zero":      0,
	} {
		if got := len(roundingVocabularyViolations(line)); got != want {
			t.Fatalf("matcher on %q found %d violations, want %d", line, got, want)
		}
	}
	files, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	var docs []string
	for _, file := range files {
		if !strings.HasSuffix(file, "_test.go") || file == "example_test.go" {
			docs = append(docs, file)
		}
	}
	docs = append(docs, "README.md", "ARCHITECTURE.md")
	for _, pattern := range []string{"docs/*.md", "docs/*/*.md"} {
		guides, err := filepath.Glob(pattern)
		if err != nil {
			t.Fatal(err)
		}
		docs = append(docs, guides...)
	}
	scannedLines := 0
	for _, file := range docs {
		data, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		for i, line := range strings.Split(string(data), "\n") {
			scannedLines++
			for _, v := range roundingVocabularyViolations(line) {
				t.Errorf("%s:%d: %s", file, i+1, v)
			}
		}
	}
	if len(docs) < 30 || scannedLines < 10000 {
		t.Fatalf("scanned %d files, %d lines: the library sources are missing", len(docs), scannedLines)
	}
}

// TestPackageDocumentationStatesDefaultsAndKeyRecipes checks the reference
// documentation contracts on the package doc and
// its executable examples (whose outputs go test verifies):
//   - documented recipes and behavior: the
//     package doc states that == and map[Decimal]V do not compile and
//     presents the Reduce().Text() text-key and Hasher recipes, and both
//     recipes exist as examples with their checked outputs;
//   - explicit monetary rounding: the package doc names TiesToEven as
//     the default and the package example rounds tax to cents by selecting
//     TiesAwayFromZero explicitly.
func TestPackageDocumentationStatesDefaultsAndKeyRecipes(t *testing.T) {
	t.Parallel()
	fset := token.NewFileSet()
	pkgFile, err := parser.ParseFile(fset, "doc.go", nil, parser.ParseComments|parser.SkipObjectResolution)
	if err != nil {
		t.Fatal(err)
	}
	pkgDoc := strings.Join(strings.Fields(pkgFile.Doc.Text()), " ")
	for _, want := range []string{
		"== and map[Decimal]V do not compile",
		"a text key from d.Reduce().Text()",
		"[Hasher] with a caller-owned [maphash.Hash]",
		"The zero RoundingMode is [TiesToEven]",
	} {
		if !strings.Contains(pkgDoc, want) {
			t.Errorf("package documentation lacks %q", want)
		}
	}
	examplesFile, err := parser.ParseFile(fset, "example_test.go", nil, parser.ParseComments|parser.SkipObjectResolution)
	if err != nil {
		t.Fatal(err)
	}
	examples := map[string]*doc.Example{}
	for _, ex := range doc.Examples(examplesFile) {
		examples[ex.Name] = ex
	}
	for name, output := range map[string]string{
		"":                "59.97 4.95 64.92\n",
		"Decimal_mapKeys": "1 1\n",
		"Hasher_mapKeys":  "true true\n",
	} {
		ex := examples[name]
		if ex == nil || ex.Output != output {
			t.Fatalf("Example%s missing or its checked output changed: %+v", name, ex)
		}
	}
	var monetary bool
	ast.Inspect(examples[""].Code, func(n ast.Node) bool {
		if call, ok := n.(*ast.CallExpr); ok {
			if sel, ok := call.Fun.(*ast.SelectorExpr); ok && sel.Sel.Name == "Quantize" && len(call.Args) == 2 {
				if mode, ok := call.Args[1].(*ast.SelectorExpr); ok && mode.Sel.Name == "TiesAwayFromZero" {
					monetary = true
				}
			}
		}
		return true
	})
	if !monetary {
		t.Error("the package example does not select TiesAwayFromZero explicitly for its monetary rounding")
	}
	for name, calls := range map[string][]string{"Decimal_mapKeys": {"Reduce", "Text"}, "Hasher_mapKeys": {"Hash", "Equal"}} {
		seen := map[string]bool{}
		ast.Inspect(examples[name].Code, func(n ast.Node) bool {
			if sel, ok := n.(*ast.SelectorExpr); ok {
				seen[sel.Sel.Name] = true
			}
			return true
		})
		for _, call := range calls {
			if !seen[call] {
				t.Errorf("Example%s no longer calls %s", name, call)
			}
		}
	}
}

// TestAdaptiveEvaluationIsDocumented checks the documentation of the
// adaptive elementary functions: the package doc presents Exp, Ln, Log10
// and PowDecimal as correctly rounded, and no package doc, exported declaration's
// doc comment or README line uses tolerance language (a tolerance, an
// approximate or faithfully rounded result, a result within some ulps).
// The pattern is checked on hand-written lines first.
func TestAdaptiveEvaluationIsDocumented(t *testing.T) {
	t.Parallel()
	tolerance := regexp.MustCompile(`(?i)toleran|\bapproximat|faithful|within (one|two|a few|\d+) ulps?`)
	for line, want := range map[string]bool{
		"results are within 1 ulp": true, "an approximate logarithm": true, "GDA tolerance": true,
		"faithfully rounded": true, "rounds once, correctly in every mode": false, "the half-ulp cell": false,
	} {
		if tolerance.MatchString(line) != want {
			t.Fatalf("tolerance pattern on %q = %v, want %v", line, !want, want)
		}
	}
	fset := token.NewFileSet()
	files, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	var docs []string
	for _, file := range files {
		if strings.HasSuffix(file, "_test.go") {
			continue
		}
		f, err := parser.ParseFile(fset, file, nil, parser.ParseComments|parser.SkipObjectResolution)
		if err != nil {
			t.Fatal(err)
		}
		if f.Doc != nil {
			docs = append(docs, file+" package doc: "+f.Doc.Text())
		}
		for _, decl := range f.Decls {
			switch decl := decl.(type) {
			case *ast.FuncDecl:
				if decl.Name.IsExported() && decl.Doc != nil {
					docs = append(docs, file+" "+decl.Name.Name+": "+decl.Doc.Text())
				}
			case *ast.GenDecl:
				if decl.Doc != nil {
					docs = append(docs, file+" declaration: "+decl.Doc.Text())
				}
				for _, spec := range decl.Specs {
					if ts, ok := spec.(*ast.TypeSpec); ok && ts.Name.IsExported() && ts.Doc != nil {
						docs = append(docs, file+" "+ts.Name.Name+": "+ts.Doc.Text())
					}
				}
			}
		}
	}
	readme, err := os.ReadFile("README.md")
	if err != nil {
		t.Fatal(err)
	}
	docs = append(docs, "README.md: "+string(readme))
	if len(docs) < 150 {
		t.Fatalf("collected only %d doc comments", len(docs))
	}
	for _, doc := range docs {
		if m := tolerance.FindString(doc); m != "" {
			t.Errorf("tolerance language %q in %.80s", m, doc)
		}
	}
	pkgDoc := ""
	for _, doc := range docs {
		if strings.HasPrefix(doc, "doc.go package doc: ") {
			pkgDoc = strings.Join(strings.Fields(doc), " ")
		}
	}
	for _, want := range []string{"[Context.Exp], [Context.Ln], [Context.Log10] and [Context.PowDecimal] (a Decimal exponent) are correctly rounded", "correctly in every mode", "BoundEvaluation"} {
		if !strings.Contains(pkgDoc, want) {
			t.Errorf("package doc lacks %q", want)
		}
	}
}

// TestMonetaryRoundingIsDocumented checks that the documentation makes
// monetary rounding explicit: the API reference (package doc and the
// RoundingMode doc) and the cookbook state that the zero RoundingMode is
// TiesToEven and point monetary rounding at TiesAwayFromZero; the
// ExampleRoundingMode_monetary example selects TiesAwayFromZero, has a
// checked Output (so go test compiles and executes it), and the cookbook's
// code block is its body verbatim, so the cookbook cannot drift from code
// that runs.
func TestMonetaryRoundingIsDocumented(t *testing.T) {
	t.Parallel()
	fset := token.NewFileSet()
	src, err := os.ReadFile("example_test.go")
	if err != nil {
		t.Fatal(err)
	}
	f, err := parser.ParseFile(fset, "example_test.go", src, parser.ParseComments)
	if err != nil {
		t.Fatal(err)
	}
	var example *doc.Example
	for _, ex := range doc.Examples(f) {
		if ex.Name == "RoundingMode_monetary" {
			example = ex
		}
	}
	if example == nil || example.EmptyOutput || !strings.Contains(example.Output, "2.15 Inexact|Rounded|Increased") {
		t.Fatalf("ExampleRoundingMode_monetary missing or without a checked Output: %+v", example)
	}
	var body string
	for _, decl := range f.Decls {
		if fn, ok := decl.(*ast.FuncDecl); ok && fn.Name.Name == "ExampleRoundingMode_monetary" {
			inner := string(src[fset.Position(fn.Body.Lbrace).Offset+2 : fset.Position(fn.Body.Rbrace).Offset-1])
			var lines []string
			for line := range strings.SplitSeq(inner, "\n") {
				lines = append(lines, strings.TrimPrefix(line, "\t"))
			}
			body = strings.Join(lines, "\n")
		}
	}
	if !strings.Contains(body, "decimal.TiesAwayFromZero") || !strings.Contains(body, "var unset decimal.RoundingMode") {
		t.Fatalf("example does not select TiesAwayFromZero against the default mode:\n%s", body)
	}
	cookbook, err := os.ReadFile("docs/cookbook.md")
	if err != nil {
		t.Fatal(err)
	}
	_, section, ok := strings.Cut(string(cookbook), "\n## Rounding money\n")
	if !ok {
		t.Fatal("cookbook has no Rounding money section")
	}
	_, block, ok := strings.Cut(section, "```go\n")
	block, _, closed := strings.Cut(block, "\n```\n")
	if !ok || !closed || block != body {
		t.Fatalf("cookbook code block differs from ExampleRoundingMode_monetary:\n%s\n--- example ---\n%s", block, body)
	}
	flat := func(s string) string { return strings.Join(strings.Fields(s), " ") }
	for _, want := range []string{"the zero `RoundingMode` is `TiesToEven`", "`TiesAwayFromZero`", "ExampleRoundingMode_monetary"} {
		if !strings.Contains(flat(section), want) {
			t.Errorf("cookbook lacks %q", want)
		}
	}
	docs := map[string]string{}
	for _, file := range []string{"doc.go", "context.go"} {
		pf, err := parser.ParseFile(token.NewFileSet(), file, nil, parser.ParseComments|parser.SkipObjectResolution)
		if err != nil {
			t.Fatal(err)
		}
		if pf.Doc != nil {
			docs["package"] = flat(pf.Doc.Text())
		}
		for _, decl := range pf.Decls {
			if gd, ok := decl.(*ast.GenDecl); ok && gd.Doc != nil && gd.Tok == token.TYPE && gd.Specs[0].(*ast.TypeSpec).Name.Name == "RoundingMode" {
				docs["RoundingMode"] = flat(gd.Doc.Text())
			}
		}
	}
	for where, wants := range map[string][]string{
		"package":      {"The zero RoundingMode is [TiesToEven]", "Monetary code should name its mode, usually [TiesAwayFromZero]", "docs/cookbook.md"},
		"RoundingMode": {"The zero value is TiesToEven", "Monetary rounding should name its mode explicitly, usually TiesAwayFromZero"},
	} {
		for _, want := range wants {
			if !strings.Contains(docs[where], want) {
				t.Errorf("%s documentation lacks %q", where, want)
			}
		}
	}
}

// exampleBodies returns the body of every example in example_test.go whose
// output go test checks, as documentation shows it: the text between the
// braces with one leading tab removed from each line.
func exampleBodies(t *testing.T) map[string]string {
	t.Helper()
	src, err := os.ReadFile("example_test.go")
	if err != nil {
		t.Fatal(err)
	}
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, "example_test.go", src, parser.ParseComments)
	if err != nil {
		t.Fatal(err)
	}
	checked := map[string]bool{}
	for _, ex := range doc.Examples(f) {
		checked["Example"+strings.TrimPrefix("_"+ex.Name, "_")] = !ex.EmptyOutput && ex.Output != ""
	}
	bodies := map[string]string{}
	for _, decl := range f.Decls {
		fn, ok := decl.(*ast.FuncDecl)
		if !ok || !checked[fn.Name.Name] {
			continue
		}
		inner := string(src[fset.Position(fn.Body.Lbrace).Offset+2 : fset.Position(fn.Body.Rbrace).Offset-1])
		var lines []string
		for line := range strings.SplitSeq(inner, "\n") {
			lines = append(lines, strings.TrimPrefix(line, "\t"))
		}
		bodies[fn.Name.Name] = strings.Join(lines, "\n")
	}
	return bodies
}

// docExampleMarker precedes every Go block of the documentation set and
// names the example whose body the block is.
var docExampleMarker = regexp.MustCompile(`^<!-- example: (Example\w*) -->$`)

// goFence matches any fence opening a Go block, in any spelling Markdown
// renderers accept; only the exact "```go" form can be pinned.
var goFence = regexp.MustCompile("(?i)^\\s*(```|~~~)\\s*(go|golang)\\s*$")

// checkDocBlocks returns, per document, the examples its Go blocks pin, and
// every block that is not pinned: a Go block without a marker on the line
// before it, a marker without a Go block after it, a marker naming no
// example with checked output, an unterminated block, or a block that
// differs from its example's body.
func checkDocBlocks(docs, bodies map[string]string) (map[string][]string, []string) {
	pinned := map[string][]string{}
	var problems []string
	for _, name := range slices.Sorted(maps.Keys(docs)) {
		lines := strings.Split(docs[name], "\n")
		for i := 0; i < len(lines); i++ {
			m := docExampleMarker.FindStringSubmatch(lines[i])
			if m == nil {
				if goFence.MatchString(lines[i]) {
					problems = append(problems, fmt.Sprintf("%s:%d: Go block without an example marker", name, i+1))
				}
				continue
			}
			if i+1 >= len(lines) || lines[i+1] != "```go" {
				problems = append(problems, fmt.Sprintf("%s:%d: marker for %s not followed by a Go block", name, i+1, m[1]))
				continue
			}
			end := slices.Index(lines[i+2:], "```")
			if end < 0 {
				problems = append(problems, fmt.Sprintf("%s:%d: unterminated Go block", name, i+2))
				break
			}
			block := strings.Join(lines[i+2:i+2+end], "\n")
			switch body, ok := bodies[m[1]]; {
			case !ok:
				problems = append(problems, fmt.Sprintf("%s:%d: %s is not an example with checked output", name, i+1, m[1]))
			case block != body:
				problems = append(problems, fmt.Sprintf("%s:%d: block differs from %s:\n%s\n--- example ---\n%s", name, i+1, m[1], block, body))
			default:
				pinned[name] = append(pinned[name], m[1])
			}
			i += 2 + end
		}
	}
	return pinned, problems
}

// TestDocumentationCodeBlocksAreExamples checks the documentation set:
// every Go block in
// docs/ is the verbatim body of an example in example_test.go whose output
// go test checks, named by the marker line before it, so no page shows code
// that does not compile or prints something else. The pages pin the SQL
// DECIMAL(p,s) recipe, the cross-domain numeric key recipe, the map-key
// recipes and the minor-units round trip; doc.go and README.md link every
// page, including the correct-rounding reference and the design rationale.
// Controls: a changed character, a
// missing marker, an unknown example and a marker without a block are each
// caught, as is a Go block fenced in another spelling (~~~, golang, any
// case), and an empty documentation set pins nothing, which the required
// list rejects.
func TestDocumentationCodeBlocksAreExamples(t *testing.T) {
	t.Parallel()
	docs := map[string]string{}
	err := filepath.WalkDir("docs", func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(path, ".md") {
			return err
		}
		text, err := os.ReadFile(path)
		docs[filepath.ToSlash(path)] = string(text)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	bodies := exampleBodies(t)
	pinned, problems := checkDocBlocks(docs, bodies)
	for _, p := range problems {
		t.Error(p)
	}
	required := map[string][]string{
		"docs/api-guide.md": {"Example", "ExampleNew_minorUnits"},
		"docs/cookbook.md":  {"ExampleRoundingMode_monetary", "ExampleDecimal_mapKeys", "ExampleHasher_mapKeys", "ExampleDecimal_numericKey"},
		"docs/interop.md":   {"ExampleNullDecimal", "ExampleContext_sqlDecimal", "ExampleDecimal_MarshalJSON", "ExampleNewTwosComplement", "ExampleContext_Float64"},
	}
	for page, names := range required {
		for _, name := range names {
			if !slices.Contains(pinned[page], name) {
				t.Errorf("%s does not pin %s (pinned: %v)", page, name, pinned[page])
			}
		}
	}
	for _, file := range []string{"doc.go", "README.md"} {
		text, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		for _, page := range []string{"docs/reference/semantics.md", "docs/api-guide.md", "docs/cookbook.md", "docs/interop.md", "docs/reference/correct-rounding.md", "docs/rationale.md"} {
			if !strings.Contains(string(text), page) {
				t.Errorf("%s does not link %s", file, page)
			}
		}
	}

	// Controls: each defect class is caught on a copy of a real page.
	page := docs["docs/cookbook.md"]
	for name, mutate := range map[string]func(string) string{
		"changed character": func(s string) string { return strings.Replace(s, "entries[key] = i", "entries[key] = i+1", 1) },
		"missing marker":    func(s string) string { return strings.Replace(s, "<!-- example: ExampleHasher_mapKeys -->\n", "", 1) },
		"unknown example": func(s string) string {
			return strings.Replace(s, "example: ExampleHasher_mapKeys", "example: ExampleHasher_absent", 1)
		},
		"orphan marker": func(s string) string { return s + "\n<!-- example: Example -->\ntext\n" },
		"tilde fence":   func(s string) string { return s + "\n~~~Golang\nfmt.Println()\n~~~\n" },
	} {
		mutated := mutate(page)
		if mutated == page {
			t.Fatalf("control %s did not change the page", name)
		}
		if _, got := checkDocBlocks(map[string]string{"docs/cookbook.md": mutated}, bodies); len(got) == 0 {
			t.Errorf("control %s: defect not caught", name)
		}
	}
	if got, _ := checkDocBlocks(map[string]string{}, bodies); len(got) != 0 {
		t.Errorf("empty documentation set pinned %v", got)
	}
}

// correctlyRoundedClaim matches documentation that claims correct rounding.
var correctlyRoundedClaim = regexp.MustCompile(`(?i)\bcorrectly\b`)

// toleranceLanguage matches accuracy stated as a tolerance, which no
// correct-rounding claim or its register may use.
var toleranceLanguage = regexp.MustCompile(`(?i)toleran|\bapproximat|faithful|within (one|two|a few|\d+) ulps?`)

// claimDocument is one claiming-document candidate: the godoc of the
// package (package comments and exported declaration comments) or one
// Markdown file, split into paragraphs. implied maps a paragraph index to
// the operation whose own doc comment it belongs to.
type claimDocument struct {
	name       string
	paragraphs []string
	implied    map[int]string
}

// markdownParagraphs splits Markdown into blank-line-separated blocks, and
// list items and table rows into their own paragraphs.
func markdownParagraphs(text string) []string {
	var out []string
	item := regexp.MustCompile(`^\s*([-*+]|\d+\.|\|)\s`)
	for block := range strings.SplitSeq(text, "\n\n") {
		var cur []string
		for line := range strings.SplitSeq(block, "\n") {
			if item.MatchString(line) && len(cur) > 0 {
				out = append(out, strings.Join(cur, "\n"))
				cur = nil
			}
			cur = append(cur, line)
		}
		if len(cur) > 0 {
			out = append(out, strings.Join(cur, "\n"))
		}
	}
	return out
}

// claimDocuments gathers the claiming-document candidates of fsys: the
// package godoc of its non-test Go files, README.md, ARCHITECTURE.md and
// docs/**/*.md. It also returns the exported methods of Decimal.
func claimDocuments(fsys fs.FS) ([]claimDocument, map[string]bool, error) {
	godoc := claimDocument{name: "package godoc", implied: map[int]string{}}
	methods := map[string]bool{}
	add := func(text, op string) {
		for paragraph := range strings.SplitSeq(text, "\n\n") {
			if op != "" {
				godoc.implied[len(godoc.paragraphs)] = op
			}
			godoc.paragraphs = append(godoc.paragraphs, paragraph)
		}
	}
	files, err := fs.Glob(fsys, "*.go")
	if err != nil {
		return nil, nil, err
	}
	fset := token.NewFileSet()
	for _, file := range files {
		if strings.HasSuffix(file, "_test.go") {
			continue
		}
		src, err := fs.ReadFile(fsys, file)
		if err != nil {
			return nil, nil, err
		}
		f, err := parser.ParseFile(fset, file, src, parser.ParseComments|parser.SkipObjectResolution)
		if err != nil {
			return nil, nil, err
		}
		if f.Doc != nil {
			add(f.Doc.Text(), "")
		}
		for _, decl := range f.Decls {
			switch d := decl.(type) {
			case *ast.FuncDecl:
				if !d.Name.IsExported() {
					continue
				}
				op := ""
				if d.Recv != nil && len(d.Recv.List) == 1 {
					if id, ok := d.Recv.List[0].Type.(*ast.Ident); ok && (id.Name == "Decimal" || id.Name == "Context" && !isContextConfigMethod(d.Name.Name)) {
						methods[d.Name.Name], op = true, d.Name.Name
					}
				}
				if d.Doc != nil {
					add(d.Doc.Text(), op)
				}
			case *ast.GenDecl:
				exported := false
				for _, spec := range d.Specs {
					switch s := spec.(type) {
					case *ast.TypeSpec:
						exported = exported || s.Name.IsExported()
						if s.Doc != nil && s.Name.IsExported() {
							add(s.Doc.Text(), "")
						}
					case *ast.ValueSpec:
						for _, n := range s.Names {
							exported = exported || n.IsExported()
						}
						if s.Doc != nil && slices.ContainsFunc(s.Names, (*ast.Ident).IsExported) {
							add(s.Doc.Text(), "")
						}
					}
				}
				if exported && d.Doc != nil {
					add(d.Doc.Text(), "")
				}
			}
		}
	}
	docs := []claimDocument{godoc}
	markdown := []string{"README.md", "ARCHITECTURE.md"}
	err = fs.WalkDir(fsys, "docs", func(name string, d fs.DirEntry, err error) error {
		if errors.Is(err, fs.ErrNotExist) && name == "docs" {
			return fs.SkipDir
		}
		if err == nil && !d.IsDir() && strings.HasSuffix(name, ".md") {
			markdown = append(markdown, name)
		}
		return err
	})
	if err != nil {
		return nil, nil, err
	}
	for _, file := range markdown {
		data, err := fs.ReadFile(fsys, file)
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			return nil, nil, err
		}
		docs = append(docs, claimDocument{name: file, paragraphs: markdownParagraphs(string(data))})
	}
	return docs, methods, nil
}

func isContextConfigMethod(name string) bool {
	switch name {
	case "Budget", "Precision", "Rounding", "ExponentGuards", "Traps", "Spec",
		"WithoutGuards", "NewSession", "NewAccumulator":
		return true
	}
	return strings.HasPrefix(name, "With")
}

// markdownLinkTarget matches the target of an inline Markdown link.
var markdownLinkTarget = regexp.MustCompile(`\]\(([^)\s#]*)(?:#[^)\s]*)?\)`)

// citesReference reports whether a claiming paragraph of the named document
// cites the register: by its repository path in text (Go doc comments) or
// by a Markdown link whose target, resolved against the document's
// directory, is the register.
func citesReference(name, paragraph, register string) bool {
	if strings.Contains(paragraph, register) {
		return true
	}
	for _, m := range markdownLinkTarget.FindAllStringSubmatch(paragraph, -1) {
		if m[1] != "" && !strings.Contains(m[1], "://") && path.Join(path.Dir(name), m[1]) == register {
			return true
		}
	}
	return false
}

// checkRoundingClaims returns the operations claimed correctly rounded
// (with where each claim is made) and the problems of the claiming
// documents: every claiming paragraph outside the register must cite the
// register, and no claiming document, nor the register, may use tolerance
// language anywhere.
func checkRoundingClaims(docs []claimDocument, methods map[string]bool, register string) (map[string]string, []string) {
	claimed := map[string]string{}
	var problems []string
	decimalLink := regexp.MustCompile(`\[?\x60?Decimal\.([A-Za-z0-9]+)\x60?\]?`)
	backticked := regexp.MustCompile("`([A-Z][A-Za-z0-9]*)`")
	flat := func(s string) string { return strings.Join(strings.Fields(s), " ") }
	for _, doc := range docs {
		isReference := doc.name == register
		claims := isReference
		for i, paragraph := range doc.paragraphs {
			if !correctlyRoundedClaim.MatchString(paragraph) {
				continue
			}
			claims = true
			if isReference {
				continue
			}
			if !citesReference(doc.name, flat(paragraph), register) {
				problems = append(problems, fmt.Sprintf("%s: claiming paragraph does not cite %s: %.80q", doc.name, register, flat(paragraph)))
			}
			if op := doc.implied[i]; op != "" {
				claimed[op] = doc.name + " " + op + " doc"
			}
			for _, m := range decimalLink.FindAllStringSubmatch(paragraph, -1) {
				claimed[m[1]] = doc.name
			}
			for _, m := range backticked.FindAllStringSubmatch(paragraph, -1) {
				if methods[m[1]] {
					claimed[m[1]] = doc.name
				}
			}
		}
		if !claims {
			continue
		}
		for _, paragraph := range doc.paragraphs {
			if m := toleranceLanguage.FindString(paragraph); m != "" {
				problems = append(problems, fmt.Sprintf("%s: claiming document uses tolerance language %q: %.80q", doc.name, m, flat(paragraph)))
			}
		}
	}
	return claimed, problems
}

// TestCorrectRoundingClaimsCiteReference checks that every claim of correct
// rounding cites the correct-rounding register. Claims are extracted per paragraph
// from the package godoc (package and exported declaration comments),
// README.md, ARCHITECTURE.md and docs/**/*.md. Every claiming paragraph
// cites docs/reference/correct-rounding.md itself, and no claiming document
// or the register uses tolerance language anywhere. Every operation so
// claimed has a register row naming its reduction or enclosure argument, a
// checker test that exists in the package, and validating named cases that
// are tests of the root package; the register names only
// real methods. Mutated fixtures (an uncited second paragraph beside a
// citing one, uncited claims in README, ARCHITECTURE and docs/, a method
// doc claim, tolerance language away from the claim) must each be caught,
// and the extraction is guarded against vacuity: the current documentation
// claims correct rounding for at least the 21 adaptive, root and power
// operations.
func TestCorrectRoundingClaimsCiteReference(t *testing.T) {
	t.Parallel()
	const register = "docs/reference/correct-rounding.md"
	cite := " (" + register + ")"
	fixture := fstest.MapFS{
		"doc.go":    {Data: []byte("// Package p.\n//\n// [Decimal.Sqrt] rounds correctly" + cite + ".\npackage p\n")},
		"exp.go":    {Data: []byte("package p\n\ntype Decimal struct{}\n\n// Exp returns e^x.\nfunc (Decimal) Exp() {}\n\n// Sqrt returns a root.\nfunc (Decimal) Sqrt() {}\n")},
		"README.md": {Data: []byte("# P\n\n- **Roots.** `Sqrt` is correctly rounded;\n  see " + register + ".\n- Other.\n")},
		register:    {Data: []byte("# Register\n\nAn operation documented as correctly rounded.\n")},
	}
	fixtureDocs := func(changes map[string]string) ([]claimDocument, map[string]bool) {
		t.Helper()
		fsys := fstest.MapFS{}
		maps.Copy(fsys, fixture)
		for name, text := range changes {
			fsys[name] = &fstest.MapFile{Data: []byte(text)}
		}
		docs, methods, err := claimDocuments(fsys)
		if err != nil {
			t.Fatal(err)
		}
		return docs, methods
	}
	docs, methods := fixtureDocs(nil)
	if claimed, problems := checkRoundingClaims(docs, methods, register); len(problems) > 0 || claimed["Sqrt"] == "" {
		t.Fatalf("clean fixture: claimed %v, problems %q", claimed, problems)
	}
	for name, m := range map[string]struct {
		changes map[string]string
		want    string
	}{
		"uncited second package paragraph": {map[string]string{"doc.go": "// Package p.\n//\n// [Decimal.Sqrt] rounds correctly" + cite + ".\n//\n// [Decimal.Exp] also rounds correctly.\npackage p\n"},
			"package godoc: claiming paragraph does not cite"},
		"uncited method doc claim": {map[string]string{"exp.go": strings.Replace(string(fixture["exp.go"].Data), "e^x.", "e^x, correctly rounded.", 1)},
			"package godoc: claiming paragraph does not cite"},
		"uncited README claim": {map[string]string{"README.md": "# P\n\n- `Exp` is correctly rounded.\n- `Sqrt` is correctly rounded" + cite + ".\n"},
			"README.md: claiming paragraph does not cite"},
		"uncited ARCHITECTURE claim": {map[string]string{"ARCHITECTURE.md": "# A\n\nExp rounds correctly.\n"},
			"ARCHITECTURE.md: claiming paragraph does not cite"},
		"uncited docs claim": {map[string]string{"docs/guide.md": "# Guide\n\n| `Exp` | correctly rounded |\n"},
			"docs/guide.md: claiming paragraph does not cite"},
		"tolerance away from the claim": {map[string]string{"docs/guide.md": "# Guide\n\n`Exp` is correctly rounded" + cite + ".\n\nLn is accurate within one ulp.\n"},
			"docs/guide.md: claiming document uses tolerance language"},
		"tolerance in the register": {map[string]string{register: "# Register\n\nResults are faithful.\n"},
			register + ": claiming document uses tolerance language"},
	} {
		docs, methods := fixtureDocs(m.changes)
		_, problems := checkRoundingClaims(docs, methods, register)
		if !slices.ContainsFunc(problems, func(p string) bool { return strings.Contains(p, m.want) }) {
			t.Errorf("%s: mutated fixture accepted (problems %q, want %q)", name, problems, m.want)
		}
	}
	docs, methods = fixtureDocs(map[string]string{"docs/guide.md": "# Guide\n\n`Exp` is correctly rounded.\n"})
	if claimed, _ := checkRoundingClaims(docs, methods, register); claimed["Exp"] != "docs/guide.md" {
		t.Errorf("docs/ claim not extracted: %v", claimed)
	}
	// A relative link resolves against its document's directory: from
	// docs/reference/ it cites the register, from docs/ it does not.
	docs, methods = fixtureDocs(map[string]string{"docs/reference/guide.md": "# Guide\n\n`Exp` is correctly rounded ([register](correct-rounding.md#exp)).\n"})
	if _, problems := checkRoundingClaims(docs, methods, register); len(problems) != 0 {
		t.Errorf("relative register link from docs/reference rejected: %q", problems)
	}
	docs, methods = fixtureDocs(map[string]string{"docs/guide.md": "# Guide\n\n`Exp` is correctly rounded ([register](correct-rounding.md)).\n"})
	if _, problems := checkRoundingClaims(docs, methods, register); !slices.ContainsFunc(problems, func(p string) bool { return strings.Contains(p, "docs/guide.md: claiming paragraph does not cite") }) {
		t.Errorf("misresolved relative link accepted: %q", problems)
	}
	docs, methods = fixtureDocs(map[string]string{"docs/a/b/deep.md": "# Deep\n\n`Exp` is correctly rounded.\n"})
	if claimed, problems := checkRoundingClaims(docs, methods, register); claimed["Exp"] != "docs/a/b/deep.md" || len(problems) == 0 {
		t.Errorf("nested docs/ claim not extracted: %v, %q", claimed, problems)
	}

	docs, methods, err := claimDocuments(os.DirFS("."))
	if err != nil {
		t.Fatal(err)
	}
	claimed, problems := checkRoundingClaims(docs, methods, register)
	for _, p := range problems {
		t.Error(p)
	}
	fset := token.NewFileSet()
	files, err := filepath.Glob("*_test.go")
	if err != nil {
		t.Fatal(err)
	}
	tests := map[string]bool{}
	for _, file := range files {
		f, err := parser.ParseFile(fset, file, nil, parser.SkipObjectResolution)
		if err != nil {
			t.Fatal(err)
		}
		for _, decl := range f.Decls {
			if fn, ok := decl.(*ast.FuncDecl); ok && strings.HasPrefix(fn.Name.Name, "Test") {
				tests[fn.Name.Name] = true
			}
		}
	}
	if len(claimed) < 19 || len(methods) < 50 || len(tests) < 300 {
		t.Fatalf("extracted %d claims, %d methods, %d tests: the scan is vacuous", len(claimed), len(methods), len(tests))
	}

	table, err := os.ReadFile(register)
	if err != nil {
		t.Fatal(err)
	}
	covered := map[string]bool{}
	testName := regexp.MustCompile("`(Test[A-Za-z0-9]+)`")
	operation := regexp.MustCompile("`(?:Decimal|Context)\\.([A-Za-z0-9]+)`")
	rows := 0
	for line := range strings.SplitSeq(string(table), "\n") {
		cells := strings.Split(line, " | ")
		if (!strings.HasPrefix(line, "| `Decimal.") && !strings.HasPrefix(line, "| `Context.")) || len(cells) != 4 {
			continue
		}
		rows++
		ops, argument, checker, cases := cells[0], cells[1], cells[2], cells[3]
		for _, m := range operation.FindAllStringSubmatch(ops, -1) {
			name := strings.TrimSuffix(m[1], "WithContext")
			if !methods[name] {
				t.Errorf("register row names %s, which is not an exported method", m[1])
			}
			covered[name] = true
		}
		if !strings.HasPrefix(argument, "Reduction") && !strings.HasPrefix(argument, "Enclosure") {
			t.Errorf("register row %.60q states no reduction or enclosure argument", ops)
		}
		checkers, named := testName.FindAllStringSubmatch(checker, -1), testName.FindAllStringSubmatch(cases, -1)
		if len(checkers) == 0 || len(named) == 0 {
			t.Errorf("register row %.60q lacks a checker or named cases", ops)
		}
		for _, m := range checkers {
			if !tests[m[1]] {
				t.Errorf("checker %s is not a test of the package", m[1])
			}
		}
		for _, m := range named {
			if !tests[m[1]] {
				t.Errorf("named case %s is not a test of the package", m[1])
			}
		}
	}
	if rows == 0 {
		t.Fatal("register has no claim rows")
	}
	for op, where := range claimed {
		if !covered[op] {
			t.Errorf("%s claims Decimal.%s is correctly rounded, but the register has no row for it", where, op)
		}
	}
}
