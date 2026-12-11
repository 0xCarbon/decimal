// SPDX-License-Identifier: Apache-2.0

// Benchmark portfolio for the F1–F12 families.
//
// Shared corpora, fixtures, and independent math/big oracles live in
// github.com/0xCarbon/decimal/benchmarks/workloads so both benchmarks and
// benchmarks/incumbents run identical workloads without code duplication.
package benchmarks

import (
	"go/ast"
	"go/parser"
	"go/token"
	"math/rand"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"strings"
	"testing"

	"github.com/0xCarbon/decimal/benchmarks/workloads"
)

const portfolioSeed = workloads.PortfolioSeed

func newPortfolioRNG() *rand.Rand { return workloads.NewPortfolioRNG() }

var (
	portfolioFamilyVariants = workloads.PortfolioFamilyVariants
	portfolioF1Inputs       = workloads.PortfolioF1Inputs
	portfolioF2Inputs       = workloads.PortfolioF2Inputs
	portfolioF4Inputs       = workloads.PortfolioF4Inputs
	portfolioF5Inputs       = workloads.PortfolioF5Inputs
	portfolioF6Inputs       = workloads.PortfolioF6Inputs
)

func randDigits(r *rand.Rand, n int) string        { return workloads.RandDigits(r, n) }
func randNonzeroDigits(r *rand.Rand, n int) string { return workloads.RandNonzeroDigits(r, n) }
func f1ParseInputs() map[string][]string           { return workloads.F1ParseInputs() }
func f2AggregateInputs() []string                  { return workloads.F2AggregateInputs() }
func f3MoneyLoopInputs() (prices, qtys []string)   { return workloads.F3MoneyLoopInputs() }
func f4FormatInputs() map[string][]string          { return workloads.F4FormatInputs() }
func f5MapKeyInputs() []workloads.F5KeyInput       { return workloads.F5MapKeyInputs() }
func f6TightInputs() map[string][2]string          { return workloads.F6TightInputs() }
func f6TightInputsFrom(r *rand.Rand) map[string][2]string {
	return workloads.F6TightInputsFrom(r)
}

func TestF4FixedCorpusRoundingShapes(t *testing.T) {
	inputs := f4FormatInputs()["fixed2dp"]
	if len(inputs) != 256 {
		t.Fatalf("fixed2dp corpus has %d inputs, want 256", len(inputs))
	}
	for _, negative := range []bool{false, true} {
		for _, suffix := range []string{".00", ".12", ".123", ".126", ".125", ".135", ".999", ".995"} {
			count := 0
			for _, input := range inputs {
				if strings.HasPrefix(input, "-") == negative && strings.HasSuffix(input, suffix) {
					count++
				}
			}
			if count != 16 {
				t.Errorf("fixed2dp negative=%t suffix=%q has %d inputs, want 16", negative, suffix, count)
			}
		}
	}
}

// TestPortfolioInputs checks the portfolio's own machinery: inputs are
// deterministic from the committed seed and have the documented shapes, and
// no variant name collides with go test's GOMAXPROCS suffix.
func TestPortfolioInputs(t *testing.T) {
	t.Run("deterministic inputs from the committed seed", func(t *testing.T) {
		first, second := f1ParseInputs(), f1ParseInputs()
		if !reflect.DeepEqual(first, second) || !reflect.DeepEqual(first, portfolioF1Inputs) {
			t.Fatal("F1 generator not deterministic across its full corpus")
		}
		for _, s := range first["money6"] {
			if len(s) != 7 || s[4] != '.' || s[0] == '0' {
				t.Fatalf("money6 shape = %q, want four integer and two fractional digits", s)
			}
		}
		for _, s := range first["int19"] {
			if len(s) != 19 || s[0] == '0' {
				t.Fatalf("int19 shape = %q, want 19 significant digits", s)
			}
		}
		for _, s := range first["big40"] {
			if len(s) != 41 || s[1] != '.' || s[0] == '0' {
				t.Fatalf("big40 shape = %q, want 40 significant digits", s)
			}
		}
		if firstF4, secondF4 := f4FormatInputs(), f4FormatInputs(); !reflect.DeepEqual(firstF4, secondF4) || !reflect.DeepEqual(firstF4, portfolioF4Inputs) {
			t.Fatal("F4 generator not deterministic across its full corpus")
		}
		if firstF5, secondF5 := f5MapKeyInputs(), f5MapKeyInputs(); !reflect.DeepEqual(firstF5, secondF5) || !reflect.DeepEqual(firstF5, portfolioF5Inputs) || len(firstF5) != 1024 {
			t.Fatal("F5 generator not deterministic or not 1024 entries")
		}
		seenF5 := make(map[string]bool, len(portfolioF5Inputs))
		for _, pair := range portfolioF5Inputs {
			if len(pair.Base) != 7 || pair.Base[4] != '.' || pair.Base[0] == '0' || seenF5[pair.Base] || pair.Cohort != pair.Base+"0" {
				t.Fatalf("F5 duplicate or broken cohort pair: %+v", pair)
			}
			seenF5[pair.Base] = true
		}
		a, b := f2AggregateInputs(), f2AggregateInputs()
		if len(a) != 1000 || len(portfolioF2Inputs) != 1000 || !reflect.DeepEqual(a, portfolioF2Inputs) {
			t.Fatal("F2 generator differs from init-time corpus")
		}
		for i := range a {
			if a[i] != b[i] {
				t.Fatalf("F2 generator not deterministic at %d: %q vs %q", i, a[i], b[i])
			}
		}
		firstF6, secondF6 := f6TightInputs(), f6TightInputs()
		if !reflect.DeepEqual(firstF6, secondF6) || !reflect.DeepEqual(firstF6, portfolioF6Inputs) {
			t.Fatal("F6 generator not deterministic")
		}
		for variant, pair := range firstF6 {
			if len(pair[0]) != 19 || pair[0][0] == '0' {
				t.Fatalf("F6 %s first operand %q is not 19 significant digits", variant, pair[0])
			}
			if variant != "mulsmall" && variant != "divby4" && (len(pair[1]) != 19 || pair[1][0] == '0') {
				t.Fatalf("F6 %s second operand %q is not 19 significant digits", variant, pair[1])
			}
		}
		for seed := range int64(32) {
			for variant, pair := range f6TightInputsFrom(rand.New(rand.NewSource(seed))) {
				if len(pair[0]) != 19 || pair[0][0] == '0' {
					t.Fatalf("F6 seed %d %s first operand %q is not 19 significant digits", seed, variant, pair[0])
				}
				if variant != "mulsmall" && variant != "divby4" && (len(pair[1]) != 19 || pair[1][0] == '0') {
					t.Fatalf("F6 seed %d %s second operand %q is not 19 significant digits", seed, variant, pair[1])
				}
			}
		}
	})
	t.Run("variant names", func(t *testing.T) {
		for family, variants := range portfolioFamilyVariants {
			for _, v := range variants {
				if procSuffixName.MatchString(v) {
					t.Errorf("family %s variant %q ends in -<digits>, which go test reads as a GOMAXPROCS suffix", family, v)
				}
			}
		}
	})
}

// sink variables keep timed loops from being optimized away.
var (
	sinkString string
	sinkInt    int
)

// benchmarkFunctions lists the Benchmark functions declared in this
// package's source files.
func benchmarkFunctions(t *testing.T) map[string]*ast.FuncDecl {
	t.Helper()
	files, err := filepath.Glob("*_test.go")
	if err != nil || len(files) == 0 {
		t.Fatalf("listing benchmark sources: %v", err)
	}
	out := map[string]*ast.FuncDecl{}
	fset := token.NewFileSet()
	for _, name := range files {
		file, err := parser.ParseFile(fset, name, nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		for _, decl := range file.Decls {
			if fn, ok := decl.(*ast.FuncDecl); ok && fn.Recv == nil && strings.HasPrefix(fn.Name.Name, "Benchmark") {
				out[fn.Name.Name] = fn
			}
		}
	}
	return out
}

// TestPortfolioFamiliesAreF1ToF12 checks that the family table is F1–F12
// and that no benchmark runs in parallel.
func TestPortfolioFamiliesAreF1ToF12(t *testing.T) {
	familyPattern := regexp.MustCompile(`^F([1-9]|1[0-2])[A-Za-z]+$`)
	for family := range portfolioFamilyVariants {
		if !familyPattern.MatchString(family) {
			t.Errorf("family %q is outside F1–F12", family)
		}
	}
	if len(portfolioFamilyVariants) != 12 {
		t.Errorf("portfolioFamilyVariants has %d families, want 12 (F1–F12)", len(portfolioFamilyVariants))
	}
	for name, fn := range benchmarkFunctions(t) {
		ast.Inspect(fn, func(n ast.Node) bool {
			if sel, ok := n.(*ast.SelectorExpr); ok && (sel.Sel.Name == "RunParallel" || sel.Sel.Name == "SetParallelism") {
				t.Errorf("%s calls %s: a concurrent throughput family needs a documented workload and contention measurements", name, sel.Sel.Name)
			}
			return true
		})
	}
	sources, err := filepath.Glob("../*_test.go")
	if err != nil {
		t.Fatal(err)
	}
	concurrent := 0
	for _, name := range sources {
		src, err := os.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		concurrent += len(regexp.MustCompile(`(?m)^func Test\w*Concurrent\w*\(t \*testing\.T\)`).FindAll(src, -1))
	}
	if concurrent < 5 {
		t.Fatalf("found %d concurrent correctness tests in the library package, want the pure-Go concurrency suite", concurrent)
	}
}
