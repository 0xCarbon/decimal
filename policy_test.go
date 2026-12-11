// SPDX-License-Identifier: Apache-2.0

package decimal_test

import (
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"flag"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"io"
	"math"
	"math/big"
	randv2 "math/rand/v2"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"

	decimal "github.com/0xCarbon/decimal"
)

var (
	updatePortableDigest = flag.Bool("update-portable-digest", false, "rewrite testdata/portable-results.sha256 from this run")
	dumpPortableResults  = flag.String("dump-portable-results", "", "write every portable result line to this file for diffing")
)

const portableDigestFile = "testdata/portable-results.sha256"

// TestPortableResultDigest checks that results are bit-identical across
// build profiles and architectures. A seeded corpus drives every shipped public operation family and
// hashes each result, condition set and error text; the digest must equal
// the committed golden on the default SIMD profile, the scalar profile,
// GOARCH=386, arm64 and js/wasm. Semantic changes rewrite the golden with
// -update-portable-digest in the same commit; on a mismatch, compare
// two -dump-portable-results files to find the first divergent line.
func TestPortableResultDigest(t *testing.T) {
	t.Parallel()
	lines := portableResultLines(t)
	sum := sha256.New()
	for _, line := range lines {
		io.WriteString(sum, line)
		sum.Write([]byte{'\n'})
	}
	got := fmt.Sprintf("%s %d\n", hex.EncodeToString(sum.Sum(nil)), len(lines))
	if *dumpPortableResults != "" {
		if err := os.WriteFile(*dumpPortableResults, []byte(strings.Join(lines, "\n")+"\n"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if *updatePortableDigest {
		if err := os.WriteFile(portableDigestFile, []byte(got), 0o600); err != nil {
			t.Fatal(err)
		}
		return
	}
	want, err := os.ReadFile(portableDigestFile)
	if err != nil {
		t.Fatal(err)
	}
	if got != string(want) {
		t.Fatalf("portable result digest %q, want %q; rerun with -dump-portable-results on a reference target and diff", strings.TrimSpace(got), strings.TrimSpace(string(want)))
	}
}

// TestIdenticalCallsGiveIdenticalResults checks that identical calls give
// identical results: the full portable corpus replayed after unrelated
// library use in the same process (huge parses, refusals, every context
// preset and all display paths) yields the identical result sequence.
func TestIdenticalCallsGiveIdenticalResults(t *testing.T) {
	t.Parallel()
	first := portableResultLines(t)
	huge := "1" + strings.Repeat("0", 5000) + "E-4000"
	for range 3 {
		d := decimal.MustParse(huge)
		_, _ = d.Mul(d)
		_, _, _ = decimal.ParseContext(decimal.Context{}.WithBudget(decimal.Budget{MaxDigits: 3}), huge)
		for _, ctx := range []decimal.Context{decimal.Decimal32(), decimal.Decimal64(), decimal.Decimal128()} {
			_, _, _ = ctx.Add(d, decimal.One())
		}
		_, _ = d.Scientific(40, decimal.TiesToEven)
		_, _ = d.BigInt(nil)
	}
	second := portableResultLines(t)
	if len(first) != len(second) {
		t.Fatalf("result count changed: %d then %d", len(first), len(second))
	}
	for i := range first {
		if first[i] != second[i] {
			t.Fatalf("line %d changed after unrelated use: %q then %q", i, first[i], second[i])
		}
	}
}

func portableResultLines(t *testing.T) []string {
	t.Helper()
	rng := randv2.New(randv2.NewPCG(20260925, 42))
	operand := func() string {
		var b strings.Builder
		if rng.IntN(3) == 0 {
			b.WriteByte('-')
		}
		digits := 1 + rng.IntN(60)
		if rng.IntN(4) == 0 {
			digits = 1 + rng.IntN(4)
		}
		for i := range digits {
			d := byte('0' + rng.IntN(10))
			if i == 0 && rng.IntN(5) == 0 {
				d = '9'
			}
			b.WriteByte(d)
		}
		if rng.IntN(10) == 0 { // long zero runs and zero coefficients
			b.WriteString(strings.Repeat("0", rng.IntN(40)))
		}
		fmt.Fprintf(&b, "E%d", rng.IntN(81)-40)
		return b.String()
	}
	var lines []string
	emit := func(format string, args ...any) { lines = append(lines, fmt.Sprintf(format, args...)) }
	result := func(d decimal.Decimal, err error) string {
		if err != nil {
			return "err:" + err.Error()
		}
		return d.String() + "@" + strconv.Itoa(int(d.Exponent()))
	}
	for _, src := range []any{*big.NewInt(-123), big.NewInt(256), *big.NewRat(11, 10), big.NewRat(1, 8)} {
		var d decimal.Decimal
		err := d.Scan(src)
		emit("scan %T %s", src, result(d, err))
	}
	contexts := []decimal.Context{decimal.Decimal32(), decimal.Decimal64(), decimal.Decimal128()}
	for mode := decimal.RoundingMode(0); mode <= decimal.Exact; mode++ {
		ctx, err := decimal.NewContext(decimal.ContextConfig{Precision: 7, Rounding: mode, Guards: &decimal.ExponentGuards{Emin: -20, Emax: 20}, Traps: 0})
		if err != nil {
			t.Fatal(err)
		}
		contexts = append(contexts, ctx)
	}
	values := make([]decimal.Decimal, 0, 400)
	for range 400 {
		text := operand()
		d, err := decimal.Parse(text)
		emit("parse %s %s", text, result(d, err))
		for _, mode := range []decimal.RoundingMode{decimal.TiesToEven, decimal.TowardNegativeInfinity} {
			q, c, qerr := decimal.ParseToExponent(decimal.MustNewContext(decimal.ContextConfig{Rounding: mode}), text, -2)
			emit("parsetoexp %v %s %v", mode, result(q, qerr), c)
		}
		pc, c, perr := decimal.ParseContext(decimal.Decimal64(), []byte(text))
		emit("parsectx %s %v", result(pc, perr), c)
		var scanned decimal.Decimal
		serr := scanned.Scan([]byte(text))
		emit("scan %s", result(scanned, serr))
		if err != nil {
			continue
		}
		values = append(values, d)
		// []byte carriers reach the portable SIMD span kernel for long digit
		// runs; the string path uses SWAR, so both kernels feed the digest.
		var fromText, fromJSON decimal.Decimal
		long := text
		if rng.IntN(2) == 0 {
			long = strings.Repeat(strings.TrimPrefix(strings.SplitN(text, "E", 2)[0], "-"), 1+rng.IntN(24)) + "." + strings.Repeat("7", rng.IntN(600))
		}
		err = fromText.UnmarshalText([]byte(long))
		emit("unmarshaltext %s %s", long, result(fromText, err))
		err = fromJSON.UnmarshalJSON([]byte(long))
		emit("unmarshaljson %s", result(fromJSON, err))
		canonical, err := d.Text()
		emit("text %s %v digits=%d sign=%d reduce=%s", canonical, err, d.CoefficientDigits(), d.Sign(), d.Reduce())
		fixed, err := d.Fixed(3, decimal.TiesToEven)
		emit("fixed %s %v", fixed, err)
		sci, err := d.Scientific(6, decimal.TiesToEven)
		emit("sci %s %v", sci, err)
		eng, err := d.Engineering()
		emit("eng %s %v", eng, err)
		js, err := json.Marshal(d)
		emit("json %s %v", js, err)
		i64, err := d.Int64()
		emit("int64 %d %v", i64, err)
		hi, lo, fits := decimal.CoefficientInt128(d)
		lane, err := decimal.AppendTwosComplement(nil, d, 32, binary.LittleEndian)
		emit("lanes %d %d %t %x %v", hi, lo, fits, lane, err)
		form, negative, magnitude, exponent := decimal.SQLDecimal{Decimal: d}.Decompose(nil)
		var composed decimal.Decimal
		err = composed.Compose(form, negative, magnitude, exponent)
		emit("decompose %d %t %x %d %s %v", form, negative, magnitude, exponent, composed, err)
		u64, err := d.Uint64()
		emit("uint64 %d %v", u64, err)
		bi, err := d.BigInt(nil)
		emit("bigint %v %v", bi, err)
		if bi != nil {
			back, err := decimal.FromBigInt(bi)
			emit("frombigint %s", result(back, err))
		}
		for mode := decimal.RoundingMode(0); mode <= decimal.Exact; mode++ {
			for _, e := range []int32{-5, 0, 3} {
				q, c, err := d.Quantize(e, mode)
				emit("quantize %v %d %s %v", mode, e, result(q, err), c)
			}
			r, c, err := decimal.MustNewContext(decimal.ContextConfig{Rounding: mode}).RoundToIntegral(d)
			emit("integral %v %s %v", mode, result(r, err), c)
		}
	}
	// Exponents at the int32 limits run only through operations whose output
	// is bounded (canonical text, comparison, finite-precision contexts and
	// budgeted arithmetic); exact unbudgeted operations on them legitimately
	// produce coefficients of about 2^31 digits.
	budget := decimal.Budget{MaxDigits: 80, MaxWork: 1 << 16}
	for range 120 {
		exponent := 2147483647 - rng.IntN(80)
		if rng.IntN(2) == 0 {
			exponent = -2147483648 + rng.IntN(80)
		}
		text := strings.SplitN(operand(), "E", 2)[0] + "E" + strconv.Itoa(exponent)
		d, err := decimal.Parse(text)
		emit("extreme parse %s %s", text, result(d, err))
		if err != nil {
			continue
		}
		canonical, err := d.Text()
		emit("extreme text %s %v digits=%d", canonical, err, d.CoefficientDigits())
		sci, err := d.Scientific(4, decimal.TiesToEven)
		emit("extreme sci %s %v", sci, err)
		js, err := json.Marshal(d)
		emit("extreme json %s %v", js, err)
		i64, err := d.Int64()
		emit("extreme int64 %d %v", i64, err)
		other := values[rng.IntN(len(values))]
		emit("extreme cmp %d %t", d.Compare(other), d.Equal(other))
		for _, pair := range [][2]decimal.Decimal{{d, other}, {d, d}} {
			sum, _, err := (decimal.Context{}.WithBudget(budget)).Add(pair[0], pair[1])
			emit("extreme addbudget %s", result(sum, err))
			prod, _, err := (decimal.Context{}.WithBudget(budget)).Mul(pair[0], pair[1])
			emit("extreme mulbudget %s", result(prod, err))
			for _, ctx := range contexts {
				s, c, err := ctx.WithBudget(budget).Add(pair[0], pair[1])
				emit("extreme ctxadd %s %v", result(s, err), c)
				p, c, err := ctx.WithBudget(budget).Mul(pair[0], pair[1])
				emit("extreme ctxmul %s %v", result(p, err), c)
				r, c, err := ctx.WithBudget(budget).RoundToIntegral(pair[0])
				emit("extreme ctxintegral %s %v", result(r, err), c)
			}
		}
	}
	for i := 0; i+1 < len(values); i++ {
		a, b := values[i], values[i+1]
		emit("cmp %d eq=%t min=%s max=%s", a.Compare(b), a.Equal(b), a.Min(b), a.Max(b))
		sum, err := a.Add(b)
		emit("add %s", result(sum, err))
		diff, err := a.Sub(b)
		emit("sub %s", result(diff, err))
		prod, err := a.Mul(b)
		emit("mul %s", result(prod, err))
		capped, _, err := (decimal.Context{}.WithBudget(decimal.Budget{MaxDigits: 40})).Mul(a, b)
		emit("mulbudget %s", result(capped, err))
		quotient, err := a.Div(b)
		emit("div %s", result(quotient, err))
		for _, mode := range []decimal.RoundingMode{decimal.TiesToEven, decimal.TowardNegativeInfinity, decimal.Exact} {
			q, c, err := decimal.MustNewContext(decimal.ContextConfig{Rounding: mode}).DivToExponent(a, b, b.Exponent()-3)
			emit("divtoexp %v %s %v", mode, result(q, err), c)
		}
		for _, ctx := range contexts {
			q, c, err := ctx.Div(a, b)
			emit("ctxdiv %s %v", result(q, err), c)
			s, c, err := ctx.Add(a, b)
			emit("ctxadd %s %v", result(s, err), c)
			p, c, err := ctx.Mul(a, b)
			emit("ctxmul %s %v", result(p, err), c)
			qz, c, err := ctx.Quantize(a, b.Exponent())
			emit("ctxquantize %s %v", result(qz, err), c)
		}
		f, c := a.Float64()
		lo, lc, _ := decimal.MustNewContext(decimal.ContextConfig{Rounding: decimal.TowardNegativeInfinity}).Float64(a)
		hi, hc, _ := decimal.MustNewContext(decimal.ContextConfig{Rounding: decimal.TowardPositiveInfinity}).Float64(a)
		cmp, _ := decimal.CompareFloat64(a, f)
		emit("float64 %x %v %x %v %x %v cmp=%d", math.Float64bits(f), c, math.Float64bits(lo), lc, math.Float64bits(hi), hc, cmp)
		ra, err := a.Rat(nil)
		if err != nil {
			t.Fatal(err)
		}
		emit("rat %s", ra.RatString())
		if rb, err := b.Rat(nil); err == nil && rb.Sign() != 0 {
			r := new(big.Rat).Quo(ra, rb)
			fr, err := decimal.FromRat(r)
			emit("fromrat %s", result(fr, err))
			fr, c, err := decimal.MustNewContext(decimal.ContextConfig{Rounding: decimal.TiesToEven}).FromRatToExponent(r, b.Exponent()-3)
			emit("fromrattoexp %s %v", result(fr, err), c)
			for _, ctx := range contexts {
				fr, c, err := ctx.FromRat(r)
				emit("ctxfromrat %s %v", result(fr, err), c)
			}
		}
	}
	for _, bitsIn := range []uint64{0x3FB999999999999A, 1, 0x000FFFFFFFFFFFFF, 0x7FEFFFFFFFFFFFFF, 0xC005666666666666, 0x4340000000000001, 0x8000000000000000} {
		v := math.Float64frombits(bitsIn)
		s, err := decimal.FromFloat64(v)
		emit("fromfloat64 %x %s", bitsIn, result(s, err))
		e, err := decimal.FromFloat64Exact(v)
		emit("fromfloat64exact %x %s", bitsIn, result(e, err))
		for _, mode := range []decimal.RoundingMode{decimal.TiesToEven, decimal.TowardNegativeInfinity, decimal.AwayFromZero} {
			q, c, err := decimal.MustNewContext(decimal.ContextConfig{Rounding: mode}).FromFloat64ToExponent(v, -2)
			emit("fromfloat64toexp %x %v %s %v", bitsIn, mode, result(q, err), c)
		}
		for _, ctx := range contexts {
			q, c, err := ctx.FromFloat64(v)
			emit("ctxfromfloat64 %x %s %v", bitsIn, result(q, err), c)
		}
	}
	for _, text := range []string{"1e-99999999999", "-1e-99999999999", "1e+99999999999", "0.125" + strings.Repeat("0", 1000) + "1", "0e-99999999999"} {
		for _, mode := range []decimal.RoundingMode{decimal.TiesToEven, decimal.TowardPositiveInfinity, decimal.TowardNegativeInfinity} {
			q, c, err := decimal.ParseToExponent(decimal.MustNewContext(decimal.ContextConfig{Rounding: mode}), text, -2)
			emit("parsetoexp-magnitude %.20s %v %s %v", text, mode, result(q, err), c)
		}
		q, c, err := decimal.ParseContext(decimal.Decimal64(), text)
		emit("parsectx-magnitude %.20s %s %v", text, result(q, err), c)
	}
	for _, src := range []any{int64(-9223372036854775808), 0.1, -2.5e-320, decimal.SQLDecimal{Decimal: decimal.MustParse("-1.10")}, "NaN", true} {
		var scanned decimal.Decimal
		err := scanned.Scan(src)
		emit("scan-kind %T %s", src, result(scanned, err))
		var null decimal.NullDecimal
		err = null.Scan(src)
		emit("scan-null %T %t %s", src, null.Valid, result(null.Decimal, err))
	}
	return lines
}

// TestOutOfScopeOperationsAreNotExported checks the operation catalogue:
// no exported identifier —
// function, method, type, variable or constant, parsed from the library's
// non-test sources — starts with an excluded operation's stem followed by
// the end of the name, a digit or an uppercase letter (so NextUp, Exp10,
// Log1p, CompareTotalMagnitude and the type Money are caught, while
// Exponent is not). The catalogue admits exactly the four forms of Exp,
// Ln, Log10, PowDecimal and the thirteen trigonometric and hyperbolic
// functions; every other stem stays excluded, and Pow and
// its forms still take an int32 exponent. MustParse is the only function that panics.
// A bare FMA is absent, with the context form present as a vacuity guard.
func TestOutOfScopeOperationsAreNotExported(t *testing.T) {
	t.Parallel()
	excluded := regexp.MustCompile(`^(?i:` +
		`exp|expm1|ln|log|sin|cos|tan|sqrtreal|powreal|powdecimal|ulp|` +
		`next|maxmag|minmag|` +
		`comparesignal|comparetotal|copysign|copyabs|copynegate|nan|inf|isnan|isinf|payload|signaling|quiet|` +
		`and|or|xor|invert|logical|shift|rotate|scaleb|samequantum|class|` +
		`allocate|prorate|distribute|split|placement|roundcash|roundper|perline|perinvoice|` +
		`currency|money|locale|grouping|exchange|convertcurrency` +
		`)([0-9A-Z]|$)`)
	admitted := regexp.MustCompile(`^(Exp|Ln|Log10|PowDecimal|Sin|Cos|Tan|Asin|Acos|Atan|Atan2|Sinh|Cosh|Tanh|Asinh|Acosh|Atanh)(WithBudget|WithContext)?$`)
	outOfScope := func(name string) bool { return excluded.MatchString(name) && !admitted.MatchString(name) }
	for name, want := range map[string]bool{
		"Exp10": true, "Expm1": true, "Ulp": true, "Log1p": true, "Log2": true, "LogB": true, "LnGamma": true, "SinPi": true, "Tan2": true, "CosPi": true,
		"PowReal": true, "PowDecimalToExponent": true, "NextUp": true, "NextToward": true,
		"CompareTotalMagnitude": true, "CopySign": true, "ScaleB": true, "Allocate": true, "RoundPerLineItems": true,
		"Money": true, "NaN": true, "Exponent": false, "Sqrt": false, "Shape": false, "Sum": false, "Compare": false,
		"Exp": false, "ExpWithContext": false, "LnWithContext": false, "Log10WithContext": false, "PowDecimal": false,
		"Sin": false, "Atan2WithContext": false, "AcoshWithContext": false,
	} {
		if outOfScope(name) != want {
			t.Fatalf("exclusion predicate on %s = %v, want %v", name, !want, want)
		}
	}
	fset := token.NewFileSet()
	files, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	var names, musts []string
	for _, file := range files {
		if strings.HasSuffix(file, "_test.go") {
			continue
		}
		f, err := parser.ParseFile(fset, file, nil, parser.SkipObjectResolution)
		if err != nil {
			t.Fatal(err)
		}
		for _, decl := range f.Decls {
			switch decl := decl.(type) {
			case *ast.FuncDecl:
				if !decl.Name.IsExported() {
					continue
				}
				names = append(names, decl.Name.Name)
				if strings.HasPrefix(decl.Name.Name, "Must") {
					musts = append(musts, decl.Name.Name)
				}
				if decl.Name.Name == "Pow" && decl.Type.Params.NumFields() > 0 {
					// Decimal.Pow(n int32) has param 0 = int32; Context.Pow(x Decimal, n int32) and Session.Pow(x Decimal, n int32) have param 1 = int32.
					expIdx := 0
					if decl.Type.Params.NumFields() == 2 {
						expIdx = 1
					}
					if ident, ok := decl.Type.Params.List[expIdx].Type.(*ast.Ident); !ok || ident.Name != "int32" {
						t.Errorf("%s takes a non-int32 exponent", decl.Name.Name)
					}
				}
			case *ast.GenDecl:
				for _, spec := range decl.Specs {
					switch spec := spec.(type) {
					case *ast.TypeSpec:
						names = append(names, spec.Name.Name)
					case *ast.ValueSpec:
						for _, n := range spec.Names {
							if n.IsExported() {
								names = append(names, n.Name)
							}
						}
					}
				}
			}
		}
	}
	if len(names) < 150 {
		t.Fatalf("parsed only %d exported identifiers", len(names))
	}
	for _, name := range names {
		if ast.IsExported(name) && outOfScope(name) {
			t.Errorf("%s is an out-of-scope operation", name)
		}
	}
	slices.Sort(musts)
	if !slices.Equal(musts, []string{"MustNewContext", "MustParse"}) {
		t.Errorf("Must functions %v, want [MustNewContext MustParse]", musts)
	}
	// There is no bare Decimal.FMA: Mul then Add is as fast. FMA lives only on
	// Context and Session (no legacy *WithContext/*WithBudget wrappers).
	s := parseExportedSurface(t)
	if s.funcs["Decimal.FMA"] != nil {
		t.Error("Decimal.FMA must not exist: FMA has only Context/Session forms")
	}
	if s.funcs["Context.FMA"] == nil {
		t.Error("Context.FMA is missing: the exclusion check is vacuous")
	}
	for name := range s.funcs {
		if name == "Context.WithBudget" {
			continue
		}
		if strings.HasSuffix(name, "WithContext") || strings.HasSuffix(name, "WithBudget") {
			t.Errorf("legacy wrapper %s must not exist in greenfield v1", name)
		}
	}
}

// exportedSurface is the parsed exported API of the library package: every
// exported top-level function and method with its receiver type name
// (pointer receivers prefixed with "*"), every exported type with its
// declared type expression, and the package's imports.
type exportedSurface struct {
	funcs   map[string]*ast.FuncDecl // "Name" or "Recv.Name" / "*Recv.Name"
	types   map[string]ast.Expr
	imports []string
}

func parseExportedSurface(t *testing.T) exportedSurface {
	t.Helper()
	s := exportedSurface{funcs: map[string]*ast.FuncDecl{}, types: map[string]ast.Expr{}}
	files, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	fset := token.NewFileSet()
	for _, file := range files {
		if strings.HasSuffix(file, "_test.go") {
			continue
		}
		f, err := parser.ParseFile(fset, file, nil, parser.SkipObjectResolution)
		if err != nil {
			t.Fatal(err)
		}
		for _, imp := range f.Imports {
			path, _ := strconv.Unquote(imp.Path.Value)
			s.imports = append(s.imports, path)
		}
		for _, decl := range f.Decls {
			switch decl := decl.(type) {
			case *ast.FuncDecl:
				if !decl.Name.IsExported() {
					continue
				}
				key := decl.Name.Name
				if decl.Recv != nil {
					recv := decl.Recv.List[0].Type
					prefix := ""
					if star, ok := recv.(*ast.StarExpr); ok {
						recv, prefix = star.X, "*"
					}
					if ident, ok := recv.(*ast.Ident); ok {
						if !ident.IsExported() {
							continue
						}
						key = prefix + ident.Name + "." + key
					}
				}
				s.funcs[key] = decl
			case *ast.GenDecl:
				for _, spec := range decl.Specs {
					if ts, ok := spec.(*ast.TypeSpec); ok && ts.Name.IsExported() {
						s.types[ts.Name.Name] = ts.Type
					}
				}
			}
		}
	}
	if len(s.funcs) < 150 || len(s.types) < 15 {
		t.Fatalf("parsed %d exported functions and %d types: the library sources are missing", len(s.funcs), len(s.types))
	}
	return s
}

// carrierViolations walks a type expression at any depth (slices, arrays,
// maps, channels, exported struct fields, function signatures) and reports a
// *Decimal or *NullDecimal (a mutable carrier), a function type (a
// callback or iterator) or an iter package type (an iterator).
func carrierViolations(expr ast.Expr) []string {
	var bad []string
	ast.Inspect(expr, func(n ast.Node) bool {
		switch n := n.(type) {
		case *ast.StructType: // only exported fields are public surface
			for _, field := range n.Fields.List {
				exported := len(field.Names) == 0 // embedded
				for _, name := range field.Names {
					exported = exported || name.IsExported()
				}
				if exported {
					bad = append(bad, carrierViolations(field.Type)...)
				}
			}
			return false
		case *ast.StarExpr:
			if ident, ok := n.X.(*ast.Ident); ok && (ident.Name == "Decimal" || ident.Name == "NullDecimal") {
				bad = append(bad, "passes *"+ident.Name+" (mutable carrier)")
			}
		case *ast.FuncType:
			bad = append(bad, "has a function type (callback or iterator)")
		case *ast.SelectorExpr:
			if x, ok := n.X.(*ast.Ident); ok && x.Name == "iter" {
				bad = append(bad, "uses iter."+n.Sel.Name+" (iterator)")
			}
		}
		return true
	})
	return bad
}

// TestPublicSurfaceHasNoCarriersIteratorsOrContainers scans the exported API
// for surfaces the design excludes, each checked against a
// hand-written allowlist or ban:
//   - no destination-style mutable carrier. The only exported
//     pointer-receiver methods on library values are the stdlib inbound
//     contracts (Scan, UnmarshalText/JSON, Compose) and the error types'
//     methods; no exported function signature or type mentions *Decimal
//     or *NullDecimal at any nesting depth ([]*Decimal, struct fields).
//   - no iterator surface (no import of iter, no function type at
//     any depth of an exported signature or type).
//   - no unseeded public hash; the only hash surface is the seeded
//     Hasher pair.
//   - no decimal-keyed map or set container type.
//   - traps live on the context: only NewContext and
//     Context.WithTraps accept Conditions, and Decimal has no Conditions
//     field.
//   - no CSV, FIX, ISO or other envelope type.
func TestPublicSurfaceHasNoCarriersIteratorsOrContainers(t *testing.T) {
	t.Parallel()
	s := parseExportedSurface(t)
	wantPointer := map[string]bool{
		"*Decimal.Compose": true, "*Decimal.Scan": true,
		"*Decimal.UnmarshalBinary": true, "*Decimal.UnmarshalJSON": true,
		"*Decimal.UnmarshalJSONFrom": true, "*Decimal.UnmarshalText": true,
		"*NullDecimal.Scan": true, "*NullDecimal.UnmarshalBinary": true,
		"*NullDecimal.UnmarshalJSON": true, "*NullDecimal.UnmarshalJSONFrom": true,
		"*NullDecimal.UnmarshalText":   true,
		"*QuotedDecimal.UnmarshalJSON": true, "*QuotedDecimal.UnmarshalJSONFrom": true,
		"*NullQuotedDecimal.UnmarshalJSON": true, "*NullQuotedDecimal.UnmarshalJSONFrom": true,
	}
	for key, decl := range s.funcs {
		recvType := strings.SplitN(key, ".", 2)[0]
		if strings.HasPrefix(key, "*") && !wantPointer[key] && !strings.HasSuffix(recvType, "Error") &&
			recvType != "*Session" && recvType != "*Accumulator" {
			t.Errorf("unexpected pointer-receiver method %s (mutable carrier)", key)
		}
		for _, list := range []*ast.FieldList{decl.Type.Params, decl.Type.Results} {
			if list == nil {
				continue
			}
			for _, field := range list.List {
				for _, v := range carrierViolations(field.Type) {
					if key == "*Accumulator.AddSeq" && v == "uses iter.Seq (iterator)" {
						continue
					}
					t.Errorf("%s: %s", key, v)
				}
				if ident, ok := field.Type.(*ast.Ident); ok && ident.Name == "Conditions" && decl.Type.Params == list &&
					key != "NewContext" && key != "Context.WithTraps" && key != "Conditions.Has" {
					t.Errorf("%s accepts Conditions: trap configuration outside the context", key)
				}
			}
		}
		name := key[strings.LastIndex(key, ".")+1:]
		if regexp.MustCompile(`(?i)hash|digest|fingerprint|sum64`).MatchString(name) && key != "Hasher.Hash" {
			t.Errorf("%s is a hash surface other than the seeded Hasher pair", key)
		}
	}
	for _, key := range []string{"Hasher.Hash", "Hasher.Equal", "NewContext", "Context.WithTraps"} {
		if s.funcs[key] == nil {
			t.Errorf("%s missing: the scan lost its anchors", key)
		}
	}
	container := regexp.MustCompile(`(?i)map|set$|table|cache|container|builder`)
	envelope := regexp.MustCompile(`^(?i:csv|iso|envelope|swift|iban|record|field)|^FIX`)
	for name, expr := range s.types {
		for _, v := range carrierViolations(expr) {
			t.Errorf("type %s: %s", name, v)
		}
		switch expr.(type) {
		case *ast.MapType, *ast.ArrayType, *ast.ChanType:
			t.Errorf("exported type %s is a container", name)
		}
		if container.MatchString(name) {
			t.Errorf("exported type %s is named as a container or builder", name)
		}
		if envelope.MatchString(name) {
			t.Errorf("exported type %s is an envelope type", name)
		}
		if regexp.MustCompile(`(?i)hash|digest`).MatchString(name) && name != "Hasher" {
			t.Errorf("exported type %s is a hash surface", name)
		}
	}
	for src, want := range map[string]int{
		"[]*Decimal": 1, "map[string][]*Decimal": 1, "struct{ D *Decimal }": 1, "struct{ _ [0]func(); d *Decimal }": 0, "struct{ OnChange func(Decimal) }": 1, "func(yield func(Decimal) bool)": 2,
		"iter.Seq[Decimal]": 1, "[]Decimal": 0, "*maphash.Hash": 0, "chan *NullDecimal": 1,
	} {
		expr, err := parser.ParseExpr(src)
		if err != nil {
			t.Fatal(err)
		}
		if got := len(carrierViolations(expr)); got != want {
			t.Fatalf("carrier walk on %s found %d violations, want %d", src, got, want)
		}
	}
	for name, want := range map[string]bool{"CSVField": true, "FIXMessage": true, "ISO20022": true, "Fixed": false, "Decimal": false} {
		if envelope.MatchString(name) != want {
			t.Fatalf("envelope pattern on %s = %v, want %v", name, !want, want)
		}
	}
	for name, want := range map[string]bool{"DecimalMap": true, "DecimalSet": true, "Accumulator": false, "Shape": false, "SumShape": false, "Context": false} {
		if container.MatchString(name) != want {
			t.Fatalf("container pattern on %s = %v, want %v", name, !want, want)
		}
	}
	decimalType := reflect.TypeFor[decimal.Decimal]()
	for field := range decimalType.Fields() {
		if field.Type == reflect.TypeFor[decimal.Conditions]() {
			t.Errorf("Decimal carries a Conditions field %s", field.Name)
		}
	}
}

// TestLibraryImportsOnlyStandardPackages checks that the library has no
// format-specific or third-party dependency: every import of the root library
// package's non-test files is either a standard-library path (no dot in its
// first element, so no YAML, CBOR, MessagePack or external module) or an
// in-module core/* or internal/* package, and the library go.mod carries no
// require or replace directive.
func TestLibraryImportsOnlyStandardPackages(t *testing.T) {
	t.Parallel()
	s := parseExportedSurface(t)
	if len(s.imports) < 30 {
		t.Fatalf("parsed only %d imports", len(s.imports))
	}
	const modPrefix = "github.com/0xCarbon/decimal/"
	for _, imp := range s.imports {
		if strings.HasPrefix(imp, modPrefix) {
			sub := strings.TrimPrefix(imp, modPrefix)
			if !strings.HasPrefix(sub, "core/") && !strings.HasPrefix(sub, "internal/") {
				t.Errorf("root package imports disallowed in-module package %q", imp)
			}
			continue
		}
		first, _, _ := strings.Cut(imp, "/")
		if strings.Contains(first, ".") {
			t.Errorf("library imports non-standard package %q", imp)
		}
		if regexp.MustCompile(`(?i)yaml|cbor|msgpack|messagepack`).MatchString(imp) {
			t.Errorf("library imports a format-specific package %q", imp)
		}
	}
	mod, err := os.ReadFile("go.mod")
	if err != nil {
		t.Fatal(err)
	}
	for line := range strings.SplitSeq(string(mod), "\n") {
		if field := strings.Fields(line); len(field) > 0 && (field[0] == "require" || field[0] == "replace") {
			t.Errorf("library go.mod has a %s directive: %q", field[0], line)
		}
	}
	if !strings.HasPrefix(string(mod), "module github.com/0xCarbon/decimal\n") {
		t.Fatalf("go.mod does not declare the library module: %.60q", mod)
	}
}

// TestThreeTierPackageDAGPolicy validates the module's 3-tier repository layout
// and acyclic dependency DAG:
//   - Exact allowed public packages: root "." ("decimal"),
//     core/{fixed,arith,limbs,ball,text,cost}, and benchmarks/workloads.
//   - All internal/* packages remain strictly private and never import root or
//     core/*.
//   - core/* packages never import root (or tools/benchmarks).
//   - The in-module import graph across root, core/*, and internal/* is acyclic.
//   - Every other non-main package (e.g. benchmarks) exports nothing.
func TestThreeTierPackageDAGPolicy(t *testing.T) {
	t.Parallel()
	const modPath = "github.com/0xCarbon/decimal"
	allowedPublic := map[string]bool{
		".":                    true,
		"core/fixed":           true,
		"core/arith":           true,
		"core/limbs":           true,
		"core/ball":            true,
		"core/text":            true,
		"core/cost":            true,
		"benchmarks/workloads": true,
	}
	skip := map[string]bool{"testdata": true, "dist": true, "node_modules": true}
	fset := token.NewFileSet()
	packages := map[string]string{}
	graph := map[string][]string{}
	err := filepath.WalkDir(".", func(p string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			if p != "." && (skip[d.Name()] || strings.HasPrefix(d.Name(), ".")) {
				return filepath.SkipDir
			}
			if _, err := os.Stat(filepath.Join(p, "go.mod")); p != "." && err == nil {
				return filepath.SkipDir // a nested module is not part of this module
			}
			return nil
		}
		if !strings.HasSuffix(p, ".go") || strings.HasSuffix(p, "_test.go") {
			return nil
		}
		f, err := parser.ParseFile(fset, p, nil, parser.SkipObjectResolution)
		if err != nil {
			return err
		}
		dir := filepath.ToSlash(filepath.Dir(p))
		packages[dir] = f.Name.Name

		isInternal := dir == "internal" || strings.HasPrefix(dir, "internal/")
		isCore := dir == "core" || strings.HasPrefix(dir, "core/")
		isRoot := dir == "."

		// Validate 3-tier DAG edges on non-test imports.
		if isRoot || isCore || isInternal {
			fromPkg := modPath
			if !isRoot {
				fromPkg = modPath + "/" + dir
			}
			for _, spec := range f.Imports {
				imp, _ := strconv.Unquote(spec.Path.Value)
				if imp != modPath && !strings.HasPrefix(imp, modPath+"/") {
					continue
				}
				sub := ""
				if imp != modPath {
					sub = strings.TrimPrefix(imp, modPath+"/")
				}
				toRoot := sub == ""
				toCore := sub == "core" || strings.HasPrefix(sub, "core/")
				toInternal := sub == "internal" || strings.HasPrefix(sub, "internal/")
				switch {
				case isInternal && !toInternal:
					t.Errorf("%s: internal package must not import %s", p, imp)
				case isCore && (toRoot || (!toCore && !toInternal)):
					t.Errorf("%s: core package must not import %s", p, imp)
				case isRoot && !toRoot && !toCore && !toInternal:
					t.Errorf("%s: root package must not import %s", p, imp)
				}
				if !slices.Contains(graph[fromPkg], imp) {
					graph[fromPkg] = append(graph[fromPkg], imp)
				}
			}
		}

		// Public export allowlist: allowedPublic, package main (tools), and
		// private internal/* packages may declare exported identifiers.
		if allowedPublic[dir] || f.Name.Name == "main" || isInternal {
			return nil
		}
		for _, decl := range f.Decls {
			switch decl := decl.(type) {
			case *ast.FuncDecl:
				if decl.Name.IsExported() {
					t.Errorf("%s exports %s outside allowed public packages", p, decl.Name.Name)
				}
			case *ast.GenDecl:
				for _, spec := range decl.Specs {
					switch spec := spec.(type) {
					case *ast.TypeSpec:
						if spec.Name.IsExported() {
							t.Errorf("%s exports type %s outside allowed public packages", p, spec.Name.Name)
						}
					case *ast.ValueSpec:
						for _, n := range spec.Names {
							if n.IsExported() {
								t.Errorf("%s exports %s outside allowed public packages", p, n.Name)
							}
						}
					}
				}
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	// Every allowed public package must exist.
	for dir := range allowedPublic {
		if packages[dir] == "" {
			t.Errorf("expected allowed public package %q not found", dir)
		}
	}
	if packages["."] != "decimal" {
		t.Fatalf("root package = %q, want decimal", packages["."])
	}
	if packages["benchmarks"] == "" || packages["tools/benchcmp"] != "main" {
		t.Fatalf("walk missed known packages: %v", packages)
	}
	// Verify internal/* contains private packages.
	hasInternal := false
	for dir := range packages {
		if strings.HasPrefix(dir, "internal/") {
			hasInternal = true
			break
		}
	}
	if !hasInternal {
		t.Fatal("expected at least one private internal/* package")
	}
	// Verify the in-module DAG is strictly acyclic (3-color DFS).
	const (
		unvisited = 0
		visiting  = 1
		visited   = 2
	)
	state := map[string]int{}
	var dfs func(node string, stack []string)
	dfs = func(node string, stack []string) {
		state[node] = visiting
		stack = append(stack, node)
		for _, next := range graph[node] {
			switch state[next] {
			case visiting:
				t.Errorf("import cycle detected: %s -> %s", strings.Join(stack, " -> "), next)
			case unvisited:
				dfs(next, stack)
			}
		}
		state[node] = visited
	}
	for node := range graph {
		if state[node] == unvisited {
			dfs(node, nil)
		}
	}
}

// TestValueTypeHasNoMathBigCoupling checks that the value type has no
// math/big coupling: the stored representation reachable from Decimal
// (reflect walk through its fields, pointers, slices and arrays, including
// slowCoefficient's limbs) holds no type from math/big, and among the
// library's non-test files only the boundary files import math/big:
// integer.go (big.Int conversion), rational.go (big.Rat conversion),
// sql.go (Scan's big.Int, big.Rat and big.Float sources) and cost.go
// (their estimates). The walk counts the uint32 limb slice so a changed
// layout cannot pass vacuously.
func TestValueTypeHasNoMathBigCoupling(t *testing.T) {
	t.Parallel()
	seen := map[reflect.Type]bool{}
	var walk func(reflect.Type, string)
	walk = func(ty reflect.Type, path string) {
		if seen[ty] {
			return
		}
		seen[ty] = true
		if ty.PkgPath() == "math/big" {
			t.Errorf("Decimal stores math/big type %s at %s", ty, path)
		}
		switch ty.Kind() {
		case reflect.Pointer, reflect.Slice, reflect.Array, reflect.Chan:
			walk(ty.Elem(), path+"[]")
		case reflect.Map:
			walk(ty.Key(), path+"[key]")
			walk(ty.Elem(), path+"[value]")
		case reflect.Struct:
			for field := range ty.Fields() {
				walk(field.Type, path+"."+field.Name)
			}
		}
	}
	walk(reflect.TypeFor[decimal.Decimal](), "Decimal")
	hasSlow := seen[reflect.TypeFor[*uint64]()] || seen[reflect.TypeFor[[]uint64]()]
	if !hasSlow || !seen[reflect.TypeFor[uint64]()] {
		t.Fatalf("the walk did not reach the inline words and the slow limb backing: %v", seen)
	}

	files, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	var importers []string
	fset := token.NewFileSet()
	for _, file := range files {
		if strings.HasSuffix(file, "_test.go") {
			continue
		}
		f, err := parser.ParseFile(fset, file, nil, parser.ImportsOnly)
		if err != nil {
			t.Fatal(err)
		}
		for _, imp := range f.Imports {
			if imp.Path.Value == `"math/big"` {
				importers = append(importers, file)
			}
		}
	}
	if want := []string{"integer.go", "rational.go", "session.go", "sql.go"}; !slices.Equal(importers, want) {
		t.Errorf("math/big importers = %v; want only the boundary files %v", importers, want)
	}
}

// TestWave2APIGates verifies Wave 2/4/6 structural invariants:
//   - Context fits in <= 24 bytes (compact ABI value)
//   - Decimal exposes <= 54 exported methods (value + pointer receivers, incl. Key, Binary*, JSON v2, AppendJSON*, Float64Approx)
//   - Budget is a pure data alias with 0 methods
func TestWave2APIGates(t *testing.T) {
	t.Parallel()
	if sz := reflect.TypeFor[decimal.Context]().Size(); sz > 24 {
		t.Errorf("sizeof(Context) = %d, want <= 24", sz)
	}
	if n := reflect.TypeFor[*decimal.Decimal]().NumMethod(); n > 54 {
		t.Errorf("Decimal exported method count = %d, want <= 54", n)
	}
	if n := reflect.TypeFor[*decimal.Budget]().NumMethod(); n != 0 {
		t.Errorf("Budget exported method count = %d, want 0", n)
	}
}
