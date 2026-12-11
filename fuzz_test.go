// SPDX-License-Identifier: Apache-2.0

// Public parser, round-trip, arithmetic and conversion fuzz targets. Every
// target must neither panic nor do unbounded work.
//
// FuzzParse and FuzzRoundtrip exercise Decimal's public entry points under
// per-call budgets; FuzzArithmetic checks exact and context arithmetic
// against the rational oracle. Crasher promotion is mandatory: see
// testdata/fuzz/README.md; TestFuzzCorpusPromotion enforces it.

package decimal_test

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"encoding/json/jsontext"
	jsonv2 "encoding/json/v2"
	"errors"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"math"
	"math/big"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"

	decimal "github.com/0xCarbon/decimal"
	"github.com/0xCarbon/decimal/core/text"
)

// requireFuzzRepresentation checks the representation invariant on every
// produced Decimal,
// including refused-result zeros and receivers after failed mutations. Numeric,
// cohort, condition and resource oracles remain independent checks below it.
func requireFuzzRepresentation(t *testing.T, values ...decimal.Decimal) {
	t.Helper()
	for _, value := range values {
		if !decimal.ValidRepresentationForTest(value) {
			t.Fatalf("invalid Decimal representation: %#v", value)
		}
	}
}

// maxShapeExponent bounds the exponents the oracle checks touch, keeping
// every property bounded-work: no panic and bounded work.
const maxShapeExponent = 10000

// scanDecimalShape recognizes an independent strict subset of the public
// decimal grammar: optional sign; digits with at most one dot and at least
// one digit on each side of a present dot; optional bounded exponent. Its
// narrower acceptance keeps rational-oracle work bounded.
func scanDecimalShape(s string) bool {
	if s == "" {
		return false
	}
	if s[0] == '+' || s[0] == '-' {
		s = s[1:]
	}
	mant := s
	if i := strings.IndexAny(s, "eE"); i >= 0 {
		if !boundedExp(s[i+1:]) {
			return false
		}
		mant = s[:i]
	}
	intPart := mant
	if i := strings.IndexByte(mant, '.'); i >= 0 {
		intPart = mant[:i]
		frac := mant[i+1:]
		if frac == "" || intPart == "" {
			return false
		}
		if !allDigits(frac) {
			return false
		}
	}
	return intPart != "" && allDigits(intPart)
}

func allDigits(s string) bool {
	if s == "" {
		return false
	}
	for i := range len(s) {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return true
}

func boundedExp(exp string) bool {
	if exp == "" {
		return false
	}
	if exp[0] == '+' || exp[0] == '-' {
		exp = exp[1:]
	}
	if !allDigits(exp) || len(exp) > 5 {
		return false
	}
	v := 0
	for i := range len(exp) {
		v = v*10 + int(exp[i]-'0')
	}
	return v <= maxShapeExponent
}

// splitShape splits a shape-accepted string into sign, integer digits,
// fraction digits and exponent ("" when absent); exponents are normalized
// to a signed integer value.
func splitShape(s string) (neg bool, intPart, frac, exp string, expVal int, ok bool) {
	if s == "" {
		return false, "", "", "", 0, false
	}
	if s[0] == '+' {
		s = s[1:]
	} else if s[0] == '-' {
		neg = true
		s = s[1:]
	}
	if i := strings.IndexAny(s, "eE"); i >= 0 {
		exp = s[i+1:]
		s = s[:i]
		sign := 1
		if exp != "" && (exp[0] == '+' || exp[0] == '-') {
			if exp[0] == '-' {
				sign = -1
			}
			exp = exp[1:]
		}
		for j := range len(exp) {
			expVal = expVal*10 + int(exp[j]-'0')
		}
		expVal *= sign
	}
	if i := strings.IndexByte(s, '.'); i >= 0 {
		intPart, frac = s[:i], s[i+1:]
	} else {
		intPart = s
	}
	return neg, intPart, frac, exp, expVal, intPart != ""
}

// shapeRat parses a shape-accepted string exactly with the rational oracle.
func shapeRat(s string) (*big.Rat, bool) {
	if _, _, _, _, expVal, ok := splitShape(s); !ok || expVal > maxShapeExponent || expVal < -maxShapeExponent {
		return nil, false
	}
	r, ok := new(big.Rat).SetString(s)
	return r, ok
}

// FuzzParse checks public parsing against an independently accepted grammar
// subset and an exact rational oracle. Its per-call limits bound fuzz work.
func FuzzParse(f *testing.F) {
	for _, seed := range []string{
		"1.25", "-0.001", "1234567890123456789", "0.0000001", "9E+9", "-7.5E-2",
		"0", "100", ".5", "5.", "-0.00", "1.2E+2147483648",
	} {
		f.Add([]byte(seed))
	}
	f.Fuzz(func(t *testing.T, data []byte) {
		if len(data) > 4096 {
			return
		}
		s := string(data)
		value, _, err := decimal.ParseContext(decimal.Context{}.WithBudget(decimal.Budget{
			MaxInputBytes: 4096, MaxDigits: 4096,
		}), s)
		requireFuzzRepresentation(t, value)
		if scanDecimalShape(s) {
			oracle, ok := shapeRat(s)
			if !ok {
				t.Fatalf("independent grammar accepted %q but rational oracle refused it", s)
			}
			if err != nil {
				t.Fatalf("public parser rejected independent grammar subset %q: %v", s, err)
			}
			canonical, err := decimal.BudgetContext(decimal.Budget{MaxOutputBytes: 8192}).Text(value)
			if err != nil {
				t.Fatalf("Text(Parse(%q)): %v", s, err)
			}
			got, ok := new(big.Rat).SetString(canonical)
			if !ok || got.Cmp(oracle) != 0 {
				t.Fatalf("numeric disagreement for %q: canonical %q, want %s", s, canonical, oracle.RatString())
			}
		}
		if err == nil {
			canonical, err := decimal.BudgetContext(decimal.Budget{MaxOutputBytes: 8192}).Text(value)
			if err != nil || !json.Valid([]byte(canonical)) {
				t.Fatalf("public parser accepted %q but canonical text is %q, %v", s, canonical, err)
			}
		}
	})
}

// FuzzRoundtrip checks the public canonical-text bijection on successful
// bounded parses, including cohort-preserving trailing zeros and zero scale.
func FuzzRoundtrip(f *testing.F) {
	for _, seed := range []string{
		"001.2500", "+3", "-0.500", "12E+004", "0.000", "-000", "7.5E-2",
		"1000", ".5", "5.", "1.2300", "0E+9", "1.2E+2147483648",
	} {
		f.Add(seed)
	}
	f.Fuzz(func(t *testing.T, s string) {
		if len(s) > 4096 {
			return
		}
		value, _, err := decimal.ParseContext(decimal.Context{}.WithBudget(decimal.Budget{
			MaxInputBytes: 4096, MaxDigits: 4096,
		}), s)
		requireFuzzRepresentation(t, value)
		if err != nil {
			if scanDecimalShape(s) {
				t.Fatalf("public parser rejected independent grammar subset %q: %v", s, err)
			}
			return
		}
		canonical, err := decimal.BudgetContext(decimal.Budget{MaxOutputBytes: 8192}).Text(value)
		if err != nil {
			t.Fatalf("Text(Parse(%q)): %v", s, err)
		}
		again, err := decimal.Parse(canonical)
		requireFuzzRepresentation(t, again)
		if err != nil {
			t.Fatalf("canonical text %q does not parse: %v", canonical, err)
		}
		second, err := decimal.BudgetContext(decimal.Budget{MaxOutputBytes: 8192}).Text(again)
		if err != nil || second != canonical || !again.Equal(value) {
			t.Fatalf("roundtrip changed %q -> %q -> %q, %v", s, canonical, second, err)
		}
		if !json.Valid([]byte(canonical)) || strings.HasPrefix(canonical, "+") {
			t.Fatalf("canonical text %q is not a JSON number", canonical)
		}
	})
}

// FuzzArithmetic is the arithmetic-law target: on
// shape-accepted operands (exponents within ±10000, so exact work stays
// bounded), the library's exact Add, Sub and Mul equal the
// rational oracle at the GDA exponents (min(ex, ey), ex+ey), Add and Mul
// commute in cohort, x - y = -(y - x), and a context sum at a precision
// and mode derived from the operands lies within one unit of the exact sum
// (the reversed operations use the budgeted forms, which must agree)
// on the side its direction bit reports, with Inexact exactly when it
// differs.
func FuzzArithmetic(f *testing.F) {
	for _, pair := range [][2]string{
		{"1.25", "2.50"}, {"-0.001", "0.001"}, {"9999999999999999999", "1"},
		{"0", "0"}, {"1E+3", "-1E-3"}, {"-7.5", "-2.5"}, {"99999999999999999999999999999999999999", "1"},
	} {
		f.Add(pair[0], pair[1])
	}
	budget := decimal.Budget{MaxDigits: 1 << 16, MaxWork: 1 << 24}
	f.Fuzz(func(t *testing.T, a, b string) {
		if !scanDecimalShape(a) || !scanDecimalShape(b) || len(a) > 200 || len(b) > 200 {
			return
		}
		ra, _ := shapeRat(a)
		rb, _ := shapeRat(b)
		x, err1 := decimal.Parse(a)
		requireFuzzRepresentation(t, x)
		y, err2 := decimal.Parse(b)
		requireFuzzRepresentation(t, y)
		if err1 != nil || err2 != nil || ra == nil || rb == nil {
			t.Fatalf("shape-accepted operands %q, %q: %v %v", a, b, err1, err2)
		}
		exact := func(name string, got decimal.Decimal, err error, want *big.Rat, exponent int32) {
			t.Helper()
			if err != nil {
				t.Fatalf("%s(%q, %q): %v", name, a, b, err)
			}
			r, ok := new(big.Rat).SetString(got.String())
			if !ok || r.Cmp(want) != 0 || got.Exponent() != exponent {
				t.Fatalf("%s(%q, %q) = %v, want %s at exponent %d", name, a, b, got, want.RatString(), exponent)
			}
		}
		lo := min(x.Exponent(), y.Exponent())
		sum, err := x.Add(y)
		requireFuzzRepresentation(t, sum)
		exact("Add", sum, err, new(big.Rat).Add(ra, rb), lo)
		diff, err := x.Sub(y)
		requireFuzzRepresentation(t, diff)
		exact("Sub", diff, err, new(big.Rat).Sub(ra, rb), lo)
		prod, err := x.Mul(y)
		requireFuzzRepresentation(t, prod)
		exact("Mul", prod, err, new(big.Rat).Mul(ra, rb), x.Exponent()+y.Exponent())
		{
			rev, _, _ := (decimal.Context{}.WithBudget(budget)).Add(y, x)
			requireFuzzRepresentation(t, rev)
			if rev.String() != sum.String() {
				t.Fatalf("Add does not commute: %v + %v = %v, reversed %v", x, y, sum, rev)
			}
		}
		{
			rev, _, _ := (decimal.Context{}.WithBudget(budget)).Mul(y, x)
			requireFuzzRepresentation(t, rev)
			if rev.String() != prod.String() {
				t.Fatalf("Mul does not commute: %v * %v = %v, reversed %v", x, y, prod, rev)
			}
		}
		{
			rev, _, _ := (decimal.Context{}.WithBudget(budget)).Sub(y, x)
			requireFuzzRepresentation(t, rev)
			negative := rev.Neg()
			requireFuzzRepresentation(t, negative)
			if !negative.Equal(diff) {
				t.Fatalf("x - y != -(y - x): %v, %v", diff, rev)
			}
		}
		p := uint32(1 + len(a)%40)
		mode := decimal.RoundingMode(len(b) % 7)
		ctx, err := decimal.NewContext(decimal.ContextConfig{Precision: p, Rounding: mode, Guards: nil, Traps: 0})
		if err != nil {
			t.Fatal(err)
		}
		r, cond, err := ctx.WithBudget(budget).Add(x, y)
		requireFuzzRepresentation(t, r)
		if err != nil {
			t.Fatalf("AddWithContext(%q, %q, p=%d, %v): %v", a, b, p, mode, err)
		}
		rv, _ := new(big.Rat).SetString(r.String())
		want := new(big.Rat).Add(ra, rb)
		side := rv.Cmp(want)
		if (side != 0) != (cond&decimal.Inexact != 0) || side != cond.Direction() || r.CoefficientDigits() > uint64(p) {
			t.Fatalf("AddWithContext(%q, %q, p=%d, %v) = %v %v; exact %s", a, b, p, mode, r, cond, want.RatString())
		}
		if side != 0 {
			// Within one unit in the last place of the p-digit result.
			ulp := new(big.Rat).SetFrac(big.NewInt(1), big.NewInt(1))
			e := int(r.Exponent())
			ten := new(big.Rat).SetInt64(10)
			for range max(e, -e) {
				if e > 0 {
					ulp.Mul(ulp, ten)
				} else {
					ulp.Quo(ulp, ten)
				}
			}
			if gap := new(big.Rat).Abs(new(big.Rat).Sub(rv, want)); gap.Cmp(ulp) >= 0 {
				t.Fatalf("AddWithContext(%q, %q, p=%d, %v) = %v is %s from the exact sum, not within one unit", a, b, p, mode, r, gap.RatString())
			}
		}
	})
}

// FuzzDivision checks DivToExponent and Div against a
// self-contained math/big.Rat oracle written over the public API only; the
// internal oracles of division_test.go are a second, independent check.
func FuzzDivision(f *testing.F) {
	for _, seed := range []struct {
		a, b   string
		target int8
		mode   uint8
	}{
		{"1", "8", -2, 0}, {"-1", "3", 0, 6}, {"2.400", "2.0", -2, 0},
		{"100", "1", 1, 7}, {"12345678901234567890123456789012345678", "7", -40, 1},
	} {
		f.Add(seed.a, seed.b, seed.target, seed.mode)
	}
	f.Fuzz(func(t *testing.T, a, b string, target int8, modeByte uint8) {
		x, _, err := decimal.ParseContext(decimal.Context{}.WithBudget(decimal.Budget{MaxInputBytes: 200}), a)
		requireFuzzRepresentation(t, x)
		if err != nil {
			return
		}
		y, _, err := decimal.ParseContext(decimal.Context{}.WithBudget(decimal.Budget{MaxInputBytes: 200}), b)
		requireFuzzRepresentation(t, y)
		if err != nil || y.IsZero() || x.Exponent() < -60 || x.Exponent() > 60 || y.Exponent() < -60 || y.Exponent() > 60 {
			return
		}
		mode := decimal.RoundingMode(modeByte % 8)
		rx, _ := new(big.Rat).SetString(x.String())
		ry, _ := new(big.Rat).SetString(y.String())
		q := new(big.Rat).Quo(rx, ry)
		got, cond, err := decimal.MustNewContext(decimal.ContextConfig{Rounding: mode}).DivToExponent(x, y, int32(target))
		requireFuzzRepresentation(t, got)
		scale := new(big.Rat).SetInt(new(big.Int).Exp(big.NewInt(10), big.NewInt(int64(max(target, -target))), nil))
		v := new(big.Rat).Abs(q)
		if target >= 0 {
			v.Quo(v, scale)
		} else {
			v.Mul(v, scale)
		}
		floor := new(big.Int).Quo(v.Num(), v.Denom())
		frac := new(big.Rat).Sub(v, new(big.Rat).SetInt(floor))
		negative := q.Sign() < 0
		up := false
		if frac.Sign() != 0 {
			half := frac.Cmp(big.NewRat(1, 2))
			switch mode {
			case decimal.AwayFromZero:
				up = true
			case decimal.TowardPositiveInfinity:
				up = !negative
			case decimal.TowardNegativeInfinity:
				up = negative
			case decimal.TiesToEven:
				up = half > 0 || half == 0 && floor.Bit(0) == 1
			case decimal.TiesAwayFromZero:
				up = half >= 0
			case decimal.TiesTowardZero:
				up = half > 0
			}
		}
		if mode == decimal.Exact && frac.Sign() != 0 {
			if !errors.Is(err, decimal.ErrInexact) {
				t.Fatalf("%v/%v t=%d Exact: want refusal, got (%v, %v)", x, y, target, got, err)
			}
			return
		}
		if up {
			floor.Add(floor, big.NewInt(1))
		}
		want := new(big.Rat).SetInt(floor)
		if target >= 0 {
			want.Mul(want, scale)
		} else {
			want.Quo(want, scale)
		}
		if negative {
			want.Neg(want)
		}
		rgot, _ := new(big.Rat).SetString(got.String())
		if err != nil || rgot.Cmp(want) != 0 || got.Exponent() != int32(target) {
			t.Fatalf("%v/%v t=%d %v: got (%v, %v, %v), want %s at exponent %d", x, y, target, mode, got, cond, err, want.RatString(), target)
		}
		if (frac.Sign() != 0) != (cond&decimal.Inexact != 0) {
			t.Fatalf("%v/%v t=%d: Inexact %v disagrees with oracle", x, y, target, cond)
		}
		// Bare Div: exact exactly when the reduced denominator has only 2s and 5s.
		exact, err := x.Div(y)
		requireFuzzRepresentation(t, exact)
		den := new(big.Int).Set(q.Denom())
		for _, factor := range []int64{2, 5} {
			for new(big.Int).Mod(den, big.NewInt(factor)).Sign() == 0 {
				den.Quo(den, big.NewInt(factor))
			}
		}
		if den.Cmp(big.NewInt(1)) != 0 {
			if !errors.Is(err, decimal.ErrInexact) {
				t.Fatalf("Div %v/%v: want remedy refusal, got (%v, %v)", x, y, exact, err)
			}
			return
		}
		rexact, _ := new(big.Rat).SetString(exact.String())
		if err != nil || rexact.Cmp(q) != 0 || exact.Exponent() > x.Exponent()-y.Exponent() {
			t.Fatalf("Div %v/%v: got (%v, %v), want %s", x, y, exact, err, q.RatString())
		}
	})
}

// FuzzFromRat checks the math/big.Rat conversion over the public API: the
// math/big boundary division agrees with the independent Div kernel on the
// same numerator and denominator for exponent, context and exact targets,
// and Rat of every result returns the exact value.
func FuzzFromRat(f *testing.F) {
	for _, seed := range []struct {
		n, d   string
		target int8
		mode   uint8
		prec   uint8
	}{
		{"1", "3", -5, 0, 7}, {"-22", "7", 0, 6, 1}, {"5", "2", 2, 7, 34},
		{"100", "1", 1, 1, 3}, {"123456789012345678901234567890", "-8", -40, 2, 20},
	} {
		f.Add(seed.n, seed.d, seed.target, seed.mode, seed.prec)
	}
	f.Fuzz(func(t *testing.T, ns, ds string, target int8, modeByte, precByte uint8) {
		if len(ns) > 80 || len(ds) > 80 {
			return
		}
		n, ok1 := new(big.Int).SetString(ns, 10)
		d, ok2 := new(big.Int).SetString(ds, 10)
		if !ok1 || !ok2 || d.Sign() == 0 {
			return
		}
		r := new(big.Rat).SetFrac(n, d)
		x, err := decimal.FromBigInt(r.Num())
		requireFuzzRepresentation(t, x)
		if err != nil {
			t.Fatal(err)
		}
		y, err := decimal.FromBigInt(r.Denom())
		requireFuzzRepresentation(t, y)
		if err != nil {
			t.Fatal(err)
		}
		mode := decimal.RoundingMode(modeByte % 8)
		same := func(what string, a decimal.Decimal, ac decimal.Conditions, ae error, b decimal.Decimal, bc decimal.Conditions, be error) {
			if (ae == nil) != (be == nil) || ae == nil && (!a.Equal(b) || a.Exponent() != b.Exponent() || ac != bc) {
				t.Fatalf("%s %s: FromRat (%v, %v, %v) vs Div (%v, %v, %v)", r.RatString(), what, a, ac, ae, b, bc, be)
			}
			if ae != nil {
				return
			}
			back, err := a.Rat(nil)
			if err != nil {
				t.Fatalf("%s %s: Rat of %v: %v", r.RatString(), what, a, err)
			}
			if want, _ := new(big.Rat).SetString(a.String()); back.Cmp(want) != 0 {
				t.Fatalf("%s %s: Rat of %v = %s", r.RatString(), what, a, back.RatString())
			}
		}
		a, ac, ae := decimal.MustNewContext(decimal.ContextConfig{Rounding: mode}).FromRatToExponent(r, int32(target))
		requireFuzzRepresentation(t, a)
		b, bc, be := decimal.MustNewContext(decimal.ContextConfig{Rounding: mode}).DivToExponent(x, y, int32(target))
		requireFuzzRepresentation(t, b)
		same("exponent", a, ac, ae, b, bc, be)
		ctx, err := decimal.NewContext(decimal.ContextConfig{Precision: uint32(1 + precByte%60), Rounding: mode, Guards: nil, Traps: 0})
		if err != nil {
			t.Fatal(err)
		}
		a, ac, ae = ctx.FromRat(r)
		requireFuzzRepresentation(t, a)
		b, bc, be = ctx.Div(x, y)
		requireFuzzRepresentation(t, b)
		same("context", a, ac, ae, b, bc, be)
		a, ae = decimal.FromRat(r)
		requireFuzzRepresentation(t, a)
		b, be = x.Div(y)
		requireFuzzRepresentation(t, b)
		same("exact", a, 0, ae, b, 0, be)
	})
}

// FuzzFloat64Egress checks float64 egress over the public API against
// math/big: TowardNegativeInfinity and TowardPositiveInfinity bracket the
// decimal with adjacent doubles (MaxFloat64 and ±Inf at overflow) without
// the wrong direction bit, and Float64 is the nearer bracket, ties to even,
// with an exactness signal that holds exactly when the double equals it.
func FuzzFloat64Egress(f *testing.F) {
	for _, seed := range []string{"0.1", "-9007199254740993", "1E+400", "2.4703282292062327208828439643411068618252990130716238221279284125033775363510437593264991818081799618989828234772285886546332835517796989819938739800539093906315035659515570226392290858392449105184435931802849936536152500319370457678249219365623669863658480757001585769269903706311928279558551332927834338409351978015531246597263579574622766465272827220056374006485499977096599470454020828166226237857393450736339007967761930577506740176324673600968951340535537458516661134223766678604162159680461914467291840300530057530849048765391711386591646239524912623653881879636239373280423891018672348497668235089863388587925628302755995657524455507255189313690836254779186948667994968324049705821028513185451396213837722826145437693412532098591327667236328125E-324", "0E-9"} {
		f.Add(seed)
	}
	f.Fuzz(func(t *testing.T, text string) {
		d, _, err := decimal.ParseContext(decimal.Context{}.WithBudget(decimal.Budget{MaxInputBytes: 2000}), text)
		requireFuzzRepresentation(t, d)
		if err != nil || d.Exponent() < -2000 || d.Exponent() > 2000 {
			return
		}
		exact, _ := new(big.Rat).SetString(d.String())
		asRat := func(v float64) *big.Rat {
			if math.IsInf(v, 0) {
				r := new(big.Rat).SetInt(new(big.Int).Lsh(big.NewInt(1), 1024))
				if v < 0 {
					r.Neg(r)
				}
				return r
			}
			return new(big.Rat).SetFloat64(v)
		}
		lo, lc, err1 := decimal.MustNewContext(decimal.ContextConfig{Rounding: decimal.TowardNegativeInfinity}).Float64(d)
		hi, hc, err2 := decimal.MustNewContext(decimal.ContextConfig{Rounding: decimal.TowardPositiveInfinity}).Float64(d)
		cmpTo := func(v float64) int { // sign(v − exact), ±Inf beyond every decimal
			if math.IsInf(v, 0) {
				if v > 0 {
					return 1
				}
				return -1
			}
			return asRat(v).Cmp(exact)
		}
		if err1 != nil || err2 != nil || cmpTo(lo) > 0 || cmpTo(hi) < 0 ||
			lo != hi && math.Nextafter(lo, math.Inf(1)) != hi || lc&decimal.Increased != 0 || hc&decimal.Decreased != 0 {
			t.Fatalf("%s: enclosure (%v %v %v, %v %v %v)", d, lo, lc, err1, hi, hc, err2)
		}
		near, nc := d.Float64()
		if (lo == hi) != (nc&decimal.Inexact == 0) || near != lo && near != hi {
			t.Fatalf("%s: Float64 (%v, %v) outside [%v, %v]", d, near, nc, lo, hi)
		}
		if lo != hi && !math.IsInf(lo, 0) && !math.IsInf(hi, 0) {
			dl := new(big.Rat).Sub(exact, asRat(lo))
			dh := new(big.Rat).Sub(asRat(hi), exact)
			want := lo
			if c := dl.Cmp(dh); c > 0 || c == 0 && math.Float64bits(math.Abs(lo))&1 == 1 {
				want = hi
			}
			if near != want && !(want == math.MaxFloat64 || want == -math.MaxFloat64) {
				t.Fatalf("%s: Float64 %v, want %v", d, near, want)
			}
		}
		// Every mode picks lo or hi by the mode's rule, with the direction of
		// its choice, Overflow exactly when the unbounded rounding exceeds
		// MaxFloat64, and Subnormal/Underflow by |d| < 2^−1022.
		negative := exact.Sign() < 0
		magnitude := new(big.Rat).Abs(exact)
		huge := magnitude.Cmp(new(big.Rat).SetInt(new(big.Int).Lsh(big.NewInt(1), 1024))) >= 0
		tiny := exact.Sign() != 0 && magnitude.Cmp(new(big.Rat).SetFrac(big.NewInt(1), new(big.Int).Lsh(big.NewInt(1), 1022))) < 0
		for mode := range decimal.Exact {
			got, c, err := decimal.MustNewContext(decimal.ContextConfig{Rounding: mode}).Float64(d)
			if err != nil {
				t.Fatalf("%s %v: %v", d, mode, err)
			}
			if got != lo && got != hi {
				t.Fatalf("%s %v: %v outside [%v, %v]", d, mode, got, lo, hi)
			}
			awayFromZero := got != 0 && (got == hi) != negative
			switch mode {
			case decimal.TowardNegativeInfinity:
				if got != lo {
					t.Fatalf("%s floor: %v", d, got)
				}
			case decimal.TowardPositiveInfinity:
				if got != hi {
					t.Fatalf("%s ceiling: %v", d, got)
				}
			case decimal.TowardZero:
				if lo != hi && awayFromZero {
					t.Fatalf("%s toward zero: %v", d, got)
				}
			case decimal.AwayFromZero:
				if lo != hi && !awayFromZero {
					t.Fatalf("%s away from zero: %v", d, got)
				}
			}
			inexact := lo != hi
			if (c&decimal.Inexact != 0) != inexact || inexact && (c&decimal.Increased != 0) != (cmpTo(got) > 0) {
				t.Fatalf("%s %v: conditions %v for %v", d, mode, c, got)
			}
			overflow := math.IsInf(got, 0) || math.Abs(got) == math.MaxFloat64 && huge
			if (c&decimal.Overflow != 0) != overflow || (c&decimal.Subnormal != 0) != tiny || (c&decimal.Underflow != 0) != (tiny && inexact) {
				t.Fatalf("%s %v: conditions %v for %v (overflow %t, tiny %t)", d, mode, c, got, overflow, tiny)
			}
		}
	})
}

// FuzzCompareFloat64 checks that CompareFloat64 orders a decimal against
// any double exactly as big.Rat does, with ±Inf beyond every decimal and
// NaN refused.
func FuzzCompareFloat64(f *testing.F) {
	for _, seed := range []struct {
		d    string
		bits uint64
	}{{"0.1", 0x3FB999999999999A}, {"9007199254740993", 0x4340000000000000}, {"-0", 0x8000000000000000}, {"1E+400", 0x7FF0000000000000}, {"1", 0x7FF8000000000001}} {
		f.Add(seed.d, seed.bits)
	}
	f.Fuzz(func(t *testing.T, text string, bitsIn uint64) {
		d, _, err := decimal.ParseContext(decimal.Context{}.WithBudget(decimal.Budget{MaxInputBytes: 2000}), text)
		requireFuzzRepresentation(t, d)
		if err != nil || d.Exponent() < -2000 || d.Exponent() > 2000 {
			return
		}
		g := math.Float64frombits(bitsIn)
		got, err := decimal.CompareFloat64(d, g)
		switch {
		case math.IsNaN(g):
			if !errors.Is(err, decimal.ErrInvalidOperation) {
				t.Fatalf("CompareFloat64(%s, NaN): (%d, %v)", d, got, err)
			}
			return
		case math.IsInf(g, 0):
			if want := -int(math.Copysign(1, g)); err != nil || got != want {
				t.Fatalf("CompareFloat64(%s, %v) = (%d, %v)", d, g, got, err)
			}
			return
		}
		exact, _ := new(big.Rat).SetString(d.String())
		if want := exact.Cmp(new(big.Rat).SetFloat64(g)); err != nil || got != want {
			t.Fatalf("CompareFloat64(%s, %v) = (%d, %v), want %d", d, g, got, err, want)
		}
	})
}

// FuzzFromFloat64 checks float64 ingress over the public API: the
// shortest regime equals strconv's shortest text and round-trips, the
// exact regime equals the double's big.Rat, and rounded ingress equals
// FromRat on that rational for value, Conditions and error.
func FuzzFromFloat64(f *testing.F) {
	for _, seed := range []uint64{0x3FB999999999999A, 1, 0x7FEFFFFFFFFFFFFF, 0x8000000000000000, 0x4005666666666666} {
		f.Add(seed, int16(-2), uint8(0), uint8(7))
	}
	f.Fuzz(func(t *testing.T, bitsIn uint64, target int16, modeByte, precByte uint8) {
		v := math.Float64frombits(bitsIn)
		if math.IsNaN(v) || math.IsInf(v, 0) {
			{
				refused, err := decimal.FromFloat64(v)
				requireFuzzRepresentation(t, refused)
				if !errors.Is(err, decimal.ErrConversionSyntax) {
					t.Fatalf("FromFloat64(%v): %v", v, err)
				}
			}
			return
		}
		r := new(big.Rat).SetFloat64(v)
		s, err := decimal.FromFloat64(v)
		requireFuzzRepresentation(t, s)
		want, _ := new(big.Rat).SetString(strconv.FormatFloat(v, 'e', -1, 64))
		if got, _ := new(big.Rat).SetString(s.String()); err != nil || got.Cmp(want) != 0 || s.Exponent() > 0 {
			t.Fatalf("FromFloat64(%v) = (%v, %v)", v, s, err)
		}
		e, err := decimal.FromFloat64Exact(v)
		requireFuzzRepresentation(t, e)
		if got, _ := new(big.Rat).SetString(e.String()); err != nil || got.Cmp(r) != 0 {
			t.Fatalf("FromFloat64Exact(%v) = (%v, %v)", v, e, err)
		}
		mode := decimal.RoundingMode(modeByte % 8)
		a, ac, ae := decimal.MustNewContext(decimal.ContextConfig{Rounding: mode}).FromFloat64ToExponent(v, int32(target))
		requireFuzzRepresentation(t, a)
		b, bc, be := decimal.MustNewContext(decimal.ContextConfig{Rounding: mode}).FromRatToExponent(r, int32(target))
		requireFuzzRepresentation(t, b)
		if (ae == nil) != (be == nil) || ae == nil && (!a.Equal(b) || a.Exponent() != b.Exponent() || ac != bc) {
			t.Fatalf("%v t=%d %v: (%v, %v, %v) vs FromRat (%v, %v, %v)", v, target, mode, a, ac, ae, b, bc, be)
		}
		var guards *decimal.ExponentGuards
		if precByte&0x80 != 0 { // guarded, around the double's own decades
			emin := int32(target) % 400
			guards = &decimal.ExponentGuards{Emin: emin, Emax: emin + int32(precByte%97)}
		}
		traps := decimal.Conditions(0)
		if precByte&0x40 != 0 {
			traps = decimal.Inexact | decimal.Underflow
		}
		ctx, err := decimal.NewContext(decimal.ContextConfig{Precision: uint32(1 + precByte%60), Rounding: mode, Guards: guards, Traps: traps})
		if err != nil {
			t.Fatal(err)
		}
		// The budgeted form is the unbudgeted result or a resource refusal.
		limit := decimal.Budget{MaxWork: uint64(precByte) * 40, MaxDigits: uint64(modeByte%50 + 1)}
		q, qc, qe := decimal.MustNewContext(decimal.ContextConfig{Rounding: mode, Budget: limit}).FromFloat64ToExponent(v, int32(target))
		requireFuzzRepresentation(t, q)
		if qe != nil && !errors.Is(qe, decimal.ErrInsufficientStorage) && (ae == nil) || qe == nil && (ae != nil || !q.Equal(a) || qc != ac) {
			t.Fatalf("%v t=%d %v budget %+v: (%v, %v, %v) vs (%v, %v, %v)", v, target, mode, limit, q, qc, qe, a, ac, ae)
		}
		a, ac, ae = ctx.FromFloat64(v)
		requireFuzzRepresentation(t, a)
		b, bc, be = ctx.FromRat(r)
		requireFuzzRepresentation(t, b)
		if (ae == nil) != (be == nil) || ae == nil && (!a.Equal(b) || a.Exponent() != b.Exponent() || ac != bc) {
			t.Fatalf("%v %+v %v: (%v, %v, %v) vs FromRat (%v, %v, %v)", v, guards, mode, a, ac, ae, b, bc, be)
		}
	})
}

// FuzzParseToExponent checks rounding parse over the public API: whenever Parse
// succeeds, ParseToExponent equals Parse followed by Quantize in value,
// cohort, Conditions and error sentinel, for string and []byte carriers;
// otherwise it returns a typed error or a magnitude-resolved value, never a
// panic. Seeds live in testdata/fuzz/FuzzParseToExponent.
func FuzzParseToExponent(f *testing.F) {
	f.Add("2.675", int32(-2), uint8(0))
	f.Add("1e-99999999999", int32(-2), uint8(5))
	f.Fuzz(func(t *testing.T, s string, target int32, modeByte uint8) {
		if len(s) > 4096 {
			return
		}
		mode := decimal.RoundingMode(modeByte % 9) // includes one invalid mode
		// Budgeted calls: an unbudgeted pad toward MinInt32 would demand
		// about 2^31 digits per fuzz worker.
		limit := decimal.Budget{MaxDigits: 1 << 20}
		ctx, ctxErr := decimal.NewContext(decimal.ContextConfig{Rounding: mode, Budget: limit})
		if mode > decimal.Exact {
			if !errors.Is(ctxErr, decimal.ErrInvalidContext) {
				t.Fatalf("NewContext(invalid mode %d) = %v, want ErrInvalidContext", mode, ctxErr)
			}
			return
		}
		if ctxErr != nil {
			t.Fatalf("NewContext(mode %v): %v", mode, ctxErr)
		}
		a, ac, ae := decimal.ParseToExponent(ctx, s, target)
		requireFuzzRepresentation(t, a)
		b, bc, be := decimal.ParseToExponent(ctx, []byte(s), target)
		requireFuzzRepresentation(t, b)
		if (ae == nil) != (be == nil) || ae == nil && (!a.Equal(b) || a.Exponent() != b.Exponent() || ac != bc) {
			t.Fatalf("%q: string (%v, %v, %v) vs bytes (%v, %v, %v)", s, a, ac, ae, b, bc, be)
		}
		parsed, err := decimal.Parse(s)
		requireFuzzRepresentation(t, parsed)
		if err != nil {
			return
		}
		if d := int64(parsed.Exponent()) - int64(target); d > 100000 || d < -100000 {
			return // pads beyond 10^5 digits are exercised by named tests
		}
		want, wc, we := parsed.Quantize(target, mode)
		requireFuzzRepresentation(t, want)
		sentinel := func(err error) string {
			if ce, ok := errors.AsType[*decimal.Error](err); ok {
				return "trapped " + ce.Condition.String()
			}
			for _, code := range []decimal.ErrorCode{decimal.ErrExponentRange, decimal.ErrInsufficientStorage, decimal.ErrInvalidOperation} {
				if errors.Is(err, code) {
					return code.Error()
				}
			}
			if err != nil {
				return err.Error()
			}
			return ""
		}
		if sentinel(ae) != sentinel(we) || we == nil && (!a.Equal(want) || a.Exponent() != want.Exponent() || ac != wc) {
			t.Fatalf("%q t=%d %v: (%v, %v, %v), want (%v, %v, %v)", s, target, mode, a, ac, ae, want, wc, we)
		}
	})
}

// scanSource is a foreign decompose-only value for FuzzScan.
type scanSource struct {
	form        byte
	negative    bool
	coefficient []byte
	exponent    int32
}

func (s scanSource) Decompose([]byte) (byte, bool, []byte, int32) {
	return s.form, s.negative, s.coefficient, s.exponent
}

// FuzzScan checks database/sql scanning over the public API: for every accepted source
// kind, Decimal.Scan and NullDecimal.Scan equal the matching constructor
// (Parse, FromInt64, FromFloat64Exact, Compose) in value, cohort and error
// identity, and a failed scan leaves the receiver unchanged. Seeds live in
// testdata/fuzz/FuzzScan.
func FuzzScan(f *testing.F) {
	f.Add(uint8(0), "1.10", int64(0), uint64(0), int32(0))
	f.Add(uint8(3), "", int64(0), uint64(0x3FB999999999999A), int32(0))
	f.Add(uint8(4), "\x6e", int64(0), uint64(0), int32(-2))
	f.Add(uint8(6), "\x80", int64(-1), uint64(0), int32(0))
	f.Add(uint8(7), "", int64(1), uint64(3), int32(0))
	f.Add(uint8(8), "", int64(1), uint64(127), int32(-2000000000))
	f.Fuzz(func(t *testing.T, kind uint8, text string, integer int64, floatBits uint64, exponent int32) {
		if len(text) > 4096 {
			return
		}
		var src any
		var want decimal.Decimal
		requireFuzzRepresentation(t, want)
		var wantErr error
		switch kind % 9 {
		case 0:
			src = text
			want, wantErr = decimal.Parse(text)
			requireFuzzRepresentation(t, want)
		case 1:
			src = []byte(text)
			want, wantErr = decimal.Parse([]byte(text))
			requireFuzzRepresentation(t, want)
		case 2:
			src, want = integer, decimal.FromInt64(integer)
			requireFuzzRepresentation(t, want)
		case 3:
			v := math.Float64frombits(floatBits)
			src = v
			want, wantErr = decimal.FromFloat64Exact(v)
			requireFuzzRepresentation(t, want)
		case 4:
			source := scanSource{form: byte(integer & 3 % 3), negative: integer < 0, coefficient: []byte(text), exponent: exponent}
			src = source
			wantErr = want.Compose(source.form, source.negative, source.coefficient, source.exponent)
			requireFuzzRepresentation(t, want)
		case 6:
			x := new(big.Int).SetBytes([]byte(text))
			if integer < 0 {
				x.Neg(x)
			}
			src = x
			want, wantErr = decimal.FromBigInt(x)
			requireFuzzRepresentation(t, want)
		case 7:
			r := new(big.Rat).SetFrac(big.NewInt(integer), new(big.Int).SetUint64(floatBits|1))
			src = r
			want, wantErr = decimal.FromRat(r)
			requireFuzzRepresentation(t, want)
		case 8:
			x := new(big.Float).SetPrec(uint(floatBits%256 + 1)).SetInt64(integer)
			x.SetMantExp(x, int(exponent))
			src = x
			wantErr = decimal.ErrConversionSyntax
		default:
			src = struct{ text string }{text}
			wantErr = decimal.ErrConversionSyntax
		}
		sentinel := func(err error) string {
			for _, code := range []decimal.ErrorCode{decimal.ErrConversionSyntax, decimal.ErrExponentRange, decimal.ErrInsufficientStorage, decimal.ErrInvalidOperation, decimal.ErrInexact} {
				if errors.Is(err, code) {
					return code.Error()
				}
			}
			if err != nil {
				return err.Error()
			}
			return ""
		}
		prior := decimal.MustParse("-7.25")
		requireFuzzRepresentation(t, prior)
		got := prior
		requireFuzzRepresentation(t, got)
		err := got.Scan(src)
		requireFuzzRepresentation(t, got)
		if sentinel(err) != sentinel(wantErr) {
			t.Fatalf("Scan(%T): %v, want %v", src, err, wantErr)
		}
		if err != nil {
			if !got.Equal(prior) || got.Exponent() != prior.Exponent() {
				t.Fatalf("failed Scan(%T) changed the receiver to %v", src, got)
			}
			return
		}
		if !got.Equal(want) || got.Exponent() != want.Exponent() {
			t.Fatalf("Scan(%T) = %v, want %v", src, got, want)
		}
		var null decimal.NullDecimal
		{
			err := null.Scan(src)
			requireFuzzRepresentation(t, null.Decimal)
			if err != nil || !null.Valid || !null.Decimal.Equal(want) || null.Decimal.Exponent() != want.Exponent() {
				t.Fatalf("NullDecimal.Scan(%T) = (%+v, %v)", src, null, err)
			}
		}
	})
}

// FuzzTwosComplement checks two's-complement exchange over the public API: any
// nonempty two's-complement input decodes, re-encodes at its own width to
// the identical bytes in both byte orders, and survives SQLDecimal
// Decompose followed by Compose with its exponent.
func FuzzTwosComplement(f *testing.F) {
	for _, seed := range [][]byte{{0x85}, {0xFF, 0xFF, 0x85}, {0x00, 0x80}, {0x80, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0}, bytes.Repeat([]byte{0xFF}, 33)} {
		f.Add(seed, int8(-2))
	}
	f.Fuzz(func(t *testing.T, b []byte, exponent int8) {
		if len(b) == 0 || len(b) > 256 {
			return
		}
		for _, order := range []binary.ByteOrder{binary.BigEndian, binary.LittleEndian} {
			d, err := decimal.NewTwosComplement(b, order, int32(exponent))
			requireFuzzRepresentation(t, d)
			if err != nil {
				t.Fatalf("%x: %v", b, err)
			}
			out, err := decimal.AppendTwosComplement(nil, d, len(b), order)
			if err != nil || !bytes.Equal(out, b) {
				t.Fatalf("%x %v: re-encoded %x, %v", b, order, out, err)
			}
			form, negative, coefficient, e := decimal.SQLDecimal{Decimal: d}.Decompose(nil)
			var back decimal.Decimal
			requireFuzzRepresentation(t, back)
			{
				err := back.Compose(form, negative, coefficient, e)
				requireFuzzRepresentation(t, back)
				if err != nil || !back.Equal(d) || back.Exponent() != d.Exponent() {
					t.Fatalf("%x: Compose -> (%v, %v), want %v", b, back, err, d)
				}
			}
		}
	})
}

// FuzzQuoRem checks Quo, Rem and RemNear against a
// self-contained math/big oracle over the public API: q = trunc(x/y) at
// exponent 0, x − q·y and x − n·y (nearest-even n) at min(ex, ey), with
// unsigned zeros. The second operand's exponent is shifted by gap so the
// fuzzer reaches the split, stream and modular paths.
func FuzzQuoRem(f *testing.F) {
	for _, seed := range []struct {
		a, b string
		gap  int16
	}{
		{"10.5", "3", 0}, {"-7", "2", 0}, {"12345E-2", "7E+1", 0}, {"1", "7", -1500},
		{"99", "100", 0}, {"9999999999", "3", 20}, {"1001", "1", 3}, {"0.000", "1", 2},
	} {
		f.Add(seed.a, seed.b, seed.gap)
	}
	f.Fuzz(func(t *testing.T, a, b string, gap int16) {
		x, _, err := decimal.ParseContext(decimal.Context{}.WithBudget(decimal.Budget{MaxInputBytes: 200}), a)
		requireFuzzRepresentation(t, x)
		if err != nil {
			return
		}
		y0, _, err := decimal.ParseContext(decimal.Context{}.WithBudget(decimal.Budget{MaxInputBytes: 200}), b)
		requireFuzzRepresentation(t, y0)
		if err != nil || y0.IsZero() {
			return
		}
		ey := int64(y0.Exponent()) + int64(gap%3000)
		if ey < -3000 || ey > 3000 || x.Exponent() < -3000 || x.Exponent() > 3000 {
			return
		}
		coefficient := func(d decimal.Decimal) *big.Int {
			r, _ := new(big.Rat).SetString(d.String())
			e := int64(d.Exponent())
			p := new(big.Int).Exp(big.NewInt(10), big.NewInt(max(e, -e)), nil)
			if e >= 0 {
				r.Quo(r, new(big.Rat).SetInt(p))
			} else {
				r.Mul(r, new(big.Rat).SetInt(p))
			}
			return new(big.Int).Set(r.Num())
		}
		cy := coefficient(y0)
		y, err := decimal.Parse(cy.String() + "E" + strconv.FormatInt(ey, 10))
		requireFuzzRepresentation(t, y)
		if err != nil {
			t.Fatal(err)
		}
		cx := coefficient(x)
		m := min(int64(x.Exponent()), ey)
		pow := func(n int64) *big.Int { return new(big.Int).Exp(big.NewInt(10), big.NewInt(n), nil) }
		X := new(big.Int).Mul(cx, pow(int64(x.Exponent())-m))
		Y := new(big.Int).Mul(cy, pow(ey-m))
		q, r := new(big.Int).QuoRem(X, Y, new(big.Int))
		n := new(big.Int).Set(q)
		if c := new(big.Int).Lsh(new(big.Int).Abs(r), 1).CmpAbs(Y); c > 0 || c == 0 && q.Bit(0) == 1 {
			n.Add(n, big.NewInt(int64(X.Sign()*Y.Sign())))
		}
		rn := new(big.Int).Sub(X, new(big.Int).Mul(n, Y))
		for _, c := range []struct {
			name string
			got  func() (decimal.Decimal, error)
			want *big.Int
			exp  int64
		}{
			{"Quo", func() (decimal.Decimal, error) { return x.Quo(y) }, q, 0},
			{"Rem", func() (decimal.Decimal, error) { return x.Rem(y) }, r, m},
			{"RemNear", func() (decimal.Decimal, error) { return x.RemNear(y) }, rn, m},
		} {
			got, err := c.got()
			requireFuzzRepresentation(t, got)
			if err != nil {
				t.Fatalf("%v %s %v: %v", x, c.name, y, err)
			}
			if gc := coefficient(got); gc.Cmp(c.want) != 0 || int64(got.Exponent()) != c.exp || c.want.Sign() == 0 && strings.HasPrefix(got.String(), "-") {
				t.Fatalf("%v %s %v = %v, want %v at exponent %d", x, c.name, y, got, c.want, c.exp)
			}
		}
	})
}

// FuzzQuantize is the scale/quantize property target:
// Quantize publishes exactly the target exponent, within one unit of the
// exact value on the side its direction bit reports (Inexact exactly when
// it moved), the directed modes enclose every other mode's result, the
// result is a fixed point under Exact, and RoundToIntegral is Quantize at
// exponent zero.
func FuzzQuantize(f *testing.F) {
	for _, seed := range []struct {
		s    string
		k    int16
		mode uint8
	}{{"2.5", 0, 0}, {"-2.5", 0, 1}, {"1.2345", -2, 2}, {"-0.005", -2, 5}, {"123", 2, 6}, {"9.995", -2, 4}, {"0.000", 3, 0}} {
		f.Add(seed.s, seed.k, seed.mode)
	}
	f.Fuzz(func(t *testing.T, s string, k16 int16, modeByte uint8) {
		if !scanDecimalShape(s) || len(s) > 200 {
			return
		}
		k := int32(k16 % 400)
		x, err := decimal.Parse(s)
		requireFuzzRepresentation(t, x)
		exact, _ := shapeRat(s)
		if err != nil || exact == nil {
			t.Fatalf("shape-accepted %q: %v", s, err)
		}
		if gap := int(x.Exponent()) - int(k); gap > 20000 || gap < -20000 {
			return // padding work would be gap-sized; the budgeted forms own that
		}
		mode := decimal.RoundingMode(modeByte % 7)
		q, cond, err := x.Quantize(k, mode)
		requireFuzzRepresentation(t, q)
		if err != nil || q.Exponent() != k {
			t.Fatalf("Quantize(%q, %d, %v) = %v at exponent %d, %v", s, k, mode, q, q.Exponent(), err)
		}
		qv, _ := new(big.Rat).SetString(q.String())
		side := qv.Cmp(exact)
		unit := new(big.Rat).SetInt64(1)
		for range max(k, -k) {
			if k > 0 {
				unit.Mul(unit, big.NewRat(10, 1))
			} else {
				unit.Quo(unit, big.NewRat(10, 1))
			}
		}
		if mode == decimal.TiesToEven || mode == decimal.TiesAwayFromZero || mode == decimal.TiesTowardZero {
			scaled := new(big.Rat).Quo(new(big.Rat).Abs(exact), unit)
			floor, rem := new(big.Int).QuoRem(scaled.Num(), scaled.Denom(), new(big.Int))
			if new(big.Int).Lsh(rem, 1).Cmp(scaled.Denom()) == 0 {
				if mode == decimal.TiesAwayFromZero || mode == decimal.TiesToEven && floor.Bit(0) == 1 {
					floor.Add(floor, big.NewInt(1))
				}
				if exact.Sign() < 0 {
					floor.Neg(floor)
				}
				want := new(big.Rat).Mul(new(big.Rat).SetInt(floor), unit)
				if qv.Cmp(want) != 0 {
					t.Fatalf("tie Quantize(%q, %d, %v) = %v, want %v", s, k, mode, q, want)
				}
			}
		}
		if (side != 0) != (cond&decimal.Inexact != 0) || side != cond.Direction() ||
			new(big.Rat).Abs(new(big.Rat).Sub(qv, exact)).Cmp(unit) >= 0 {
			t.Fatalf("Quantize(%q, %d, %v) = %v %v; exact %s", s, k, mode, q, cond, exact.RatString())
		}
		lo, _, _ := x.Quantize(k, decimal.TowardNegativeInfinity)
		requireFuzzRepresentation(t, lo)
		hi, _, _ := x.Quantize(k, decimal.TowardPositiveInfinity)
		requireFuzzRepresentation(t, hi)
		if q.Compare(lo) < 0 || q.Compare(hi) > 0 {
			t.Fatalf("Quantize(%q, %d, %v) = %v outside [%v, %v]", s, k, mode, q, lo, hi)
		}
		{
			again, c, err := q.Quantize(k, decimal.Exact)
			requireFuzzRepresentation(t, again)
			if err != nil || c != 0 || again.String() != q.String() {
				t.Fatalf("Quantize(%v, %d, Exact) = %v %v %v, want a fixed point", q, k, again, c, err)
			}
		}
		if k == 0 {
			ri, rc, err := decimal.MustNewContext(decimal.ContextConfig{Rounding: mode}).RoundToIntegral(x)
			requireFuzzRepresentation(t, ri)
			if err != nil || ri.String() != q.String() || rc != cond {
				t.Fatalf("RoundToIntegral(%q, %v) = %v %v %v, Quantize gave %v %v", s, mode, ri, rc, err, q, cond)
			}
		}
	})
}

// FuzzJSON is the marshaling target: UnmarshalJSON
// accepts only raw JSON numbers (and quoted numbers) that encoding/json
// accepts as tokens, never panics, and an accepted value marshals to valid
// JSON that unmarshals back to the same cohort.
func FuzzJSON(f *testing.F) {
	for _, seed := range []string{`1.25`, `"1.25"`, `-0.00`, `1e+3`, `null`, `"1E-3"`, `01`, `1.`, `"NaN"`, `[1]`, `1_000`} {
		f.Add([]byte(seed))
	}
	f.Fuzz(func(t *testing.T, raw []byte) {
		if len(raw) > 1024 {
			return
		}
		var d decimal.Decimal
		requireFuzzRepresentation(t, d)
		{
			err := d.UnmarshalJSON(raw)
			requireFuzzRepresentation(t, d)
			if err != nil {
				return
			}
		}
		if trimmed := bytes.TrimSpace(raw); !json.Valid(trimmed) {
			t.Fatalf("UnmarshalJSON accepted %q, which is not valid JSON", raw)
		}
		out, err := d.MarshalJSON()
		if err != nil || !json.Valid(out) {
			t.Fatalf("MarshalJSON(%v) = %q, %v", d, out, err)
		}
		var back decimal.Decimal
		requireFuzzRepresentation(t, back)
		{
			err := back.UnmarshalJSON(out)
			requireFuzzRepresentation(t, back)
			if err != nil || back.String() != d.String() {
				t.Fatalf("JSON round trip of %q: %q -> %v, %v", raw, out, back, err)
			}
		}
	})
}

// FuzzBinaryRoundtrip checks Decimal and NullDecimal compact binary wire
// encoding (AppendBinary, MarshalBinary, UnmarshalBinary) and budgeted
// Context.UnmarshalBinary / Context.UnmarshalBinaryNull over both arbitrary
// byte payloads and parsed decimals. Valid wire encodings must be strictly
// canonical, preserve exact cohort/sign/exponent, never alias caller buffers,
// and failed decodes must never mutate the receiver or panic.
func FuzzBinaryRoundtrip(f *testing.F) {
	for _, seed := range []struct {
		text  string
		raw   []byte
		valid bool
		b     uint8
	}{
		{"0", []byte{0x00}, true, 16},
		{"0.00", []byte{0x20}, true, 8},
		{"-0.0000", []byte{0x40}, false, 4},
		{"123.45", []byte{0x22, 0x39, 0x30}, true, 32},
		{"-123.45", []byte{0xA2, 0x39, 0x30}, true, 3},
		{"12.3400", []byte{0xFC}, false, 1},
		{"340282366920938463463374607431768211455", []byte{0xFC, 0x00}, true, 64},
		{"340282366920938463463374607431768211456", []byte{0xFE}, true, 20},
		{"-99999999999999999999999999999999999999999999999999.00", []byte{0xFF}, true, 5},
		{"0E+2147483647", []byte{0x80}, true, 10},
		{"0E-2147483648", []byte{0x60, 0x00}, false, 12},
		{"1E-100", []byte{0x01, 0x00}, true, 2},
		{"", []byte{}, false, 1},
	} {
		f.Add(seed.text, seed.raw, seed.valid, seed.b)
	}
	sameCohort := func(a, b decimal.Decimal) bool {
		return a.Equal(b) && a.Exponent() == b.Exponent() && a.Sign() == b.Sign() && a.String() == b.String()
	}
	f.Fuzz(func(t *testing.T, textIn string, raw []byte, valid bool, budgetByte uint8) {
		if len(textIn) > 2048 || len(raw) > 2048 {
			return
		}
		prior := decimal.MustParse("-7.25")
		priorNull := decimal.NullOf(prior)

		// Part A: arbitrary / corrupt byte slice decoding.
		d := prior
		err := d.UnmarshalBinary(raw)
		requireFuzzRepresentation(t, d)
		if err != nil {
			if !sameCohort(d, prior) {
				t.Fatalf("Decimal.UnmarshalBinary(%x) mutated receiver on error %v: got %v", raw, err, d)
			}
		} else {
			re, merr := d.MarshalBinary()
			if merr != nil || !bytes.Equal(re, raw) {
				t.Fatalf("Decimal.UnmarshalBinary(%x) non-canonical re-encode: (%x, %v)", raw, re, merr)
			}
			app, aerr := d.AppendBinary([]byte("pfx:"))
			if aerr != nil || !bytes.Equal(app, append([]byte("pfx:"), raw...)) {
				t.Fatalf("Decimal.AppendBinary(%v) = (%x, %v), want pfx:+%x", d, app, aerr, raw)
			}
			ctxDec, cerr := decimal.ExactContext().UnmarshalBinary(raw)
			requireFuzzRepresentation(t, ctxDec)
			if cerr != nil || !sameCohort(ctxDec, d) {
				t.Fatalf("ExactContext().UnmarshalBinary(%x) = (%v, %v), want %v", raw, ctxDec, cerr, d)
			}
		}

		nd := priorNull
		nerr := nd.UnmarshalBinary(raw)
		requireFuzzRepresentation(t, nd.Decimal)
		if nerr != nil {
			if nd.Valid != priorNull.Valid || !sameCohort(nd.Decimal, priorNull.Decimal) {
				t.Fatalf("NullDecimal.UnmarshalBinary(%x) mutated receiver on error %v: got %+v", raw, nerr, nd)
			}
			if err == nil {
				t.Fatalf("Decimal accepted %x (%v) but NullDecimal rejected: %v", raw, d, nerr)
			}
		} else {
			if len(raw) == 1 && raw[0] == 0xFC {
				if nd.Valid || !nd.Decimal.IsZero() || nd.Decimal.Exponent() != 0 {
					t.Fatalf("NullDecimal.UnmarshalBinary(0xFC) = %+v, want invalid zero", nd)
				}
				if !errors.Is(err, decimal.ErrConversionSyntax) {
					t.Fatalf("Decimal.UnmarshalBinary(0xFC) err = %v, want ErrConversionSyntax", err)
				}
			} else {
				if !nd.Valid || err != nil || !sameCohort(nd.Decimal, d) {
					t.Fatalf("NullDecimal.UnmarshalBinary(%x) = (%+v, nil) vs Decimal (%v, %v)", raw, nd, d, err)
				}
			}
			nre, nmerr := nd.MarshalBinary()
			if nmerr != nil || !bytes.Equal(nre, raw) {
				t.Fatalf("NullDecimal.MarshalBinary(%+v) = (%x, %v), want %x", nd, nre, nmerr, raw)
			}
			napp, naerr := nd.AppendBinary([]byte{0xAA})
			if naerr != nil || !bytes.Equal(napp, append([]byte{0xAA}, raw...)) {
				t.Fatalf("NullDecimal.AppendBinary(%+v) = (%x, %v)", nd, napp, naerr)
			}
		}

		// Budgeted Context.UnmarshalBinary / Context.UnmarshalBinaryNull.
		smallBudget := decimal.Budget{
			MaxInputBytes:  uint64(budgetByte%32) + 1,
			MaxInputDigits: uint64((budgetByte>>2)%24) + 1,
			MaxDigits:      uint64((budgetByte>>4)%24) + 1,
			MaxAllocBytes:  uint64(budgetByte%4) * 64,
			MaxWork:        uint64(budgetByte%8) + 1,
		}
		bctx := decimal.BudgetContext(smallBudget)
		bd, berr := bctx.UnmarshalBinary(raw)
		requireFuzzRepresentation(t, bd)
		if berr == nil {
			if err != nil || !sameCohort(bd, d) {
				t.Fatalf("budgeted UnmarshalBinary(%x) = %v, unbudgeted (%v, %v)", raw, bd, d, err)
			}
			if uint64(len(raw)) > smallBudget.MaxInputBytes || bd.CoefficientDigits() > smallBudget.MaxDigits || bd.CoefficientDigits() > smallBudget.MaxInputDigits {
				t.Fatalf("budgeted UnmarshalBinary(%x) exceeded %+v", raw, smallBudget)
			}
		} else if err == nil && !errors.Is(berr, decimal.ErrInsufficientStorage) {
			t.Fatalf("budgeted UnmarshalBinary(%x) valid payload failed with non-budget error: %v", raw, berr)
		}

		bnd, bnerr := bctx.UnmarshalBinaryNull(raw)
		requireFuzzRepresentation(t, bnd.Decimal)
		if bnerr == nil {
			if nerr != nil || bnd.Valid != nd.Valid || !sameCohort(bnd.Decimal, nd.Decimal) {
				t.Fatalf("budgeted UnmarshalBinaryNull(%x) = %+v, unbudgeted (%+v, %v)", raw, bnd, nd, nerr)
			}
		} else if nerr == nil && !errors.Is(bnerr, decimal.ErrInsufficientStorage) {
			t.Fatalf("budgeted UnmarshalBinaryNull(%x) valid payload failed with non-budget error: %v", raw, bnerr)
		}

		// Part B: valid Decimal and NullDecimal round-trip from parsed text.
		v, _, perr := decimal.ParseContext(decimal.BudgetContext(decimal.Budget{
			MaxInputBytes: 2048, MaxDigits: 2048,
		}), textIn)
		requireFuzzRepresentation(t, v)
		if perr != nil {
			return
		}
		for _, val := range []decimal.Decimal{v, v.Neg()} {
			requireFuzzRepresentation(t, val)
			enc, err := val.MarshalBinary()
			if err != nil {
				t.Fatalf("MarshalBinary(%v): %v", val, err)
			}
			// AppendBinary with pre-sized buffer.
			pre := make([]byte, 2, len(enc)+8)
			pre[0], pre[1] = 0x5A, 0xA5
			app, err := val.AppendBinary(pre)
			if err != nil || app[0] != 0x5A || app[1] != 0xA5 || !bytes.Equal(app[2:], enc) {
				t.Fatalf("AppendBinary(%v) = (%x, %v), want 5aa5+%x", val, app, err, enc)
			}
			// Mutate buffer after decode to prove zero aliasing.
			mut := append([]byte(nil), enc...)
			var got decimal.Decimal
			if err := got.UnmarshalBinary(mut); err != nil {
				t.Fatalf("UnmarshalBinary(%x) for %v: %v", enc, val, err)
			}
			requireFuzzRepresentation(t, got)
			for i := range mut {
				mut[i] ^= 0xFF
			}
			if !sameCohort(got, val) {
				t.Fatalf("roundtrip %v -> %x -> %v", val, enc, got)
			}
			// Tight input-byte and digit budgets.
			if len(enc) > 1 {
				if _, err := decimal.BudgetContext(decimal.Budget{MaxInputBytes: uint64(len(enc) - 1)}).UnmarshalBinary(enc); !errors.Is(err, decimal.ErrInsufficientStorage) {
					t.Fatalf("MaxInputBytes=%d accepted len=%d: %v", len(enc)-1, len(enc), err)
				}
			}
			digits := val.CoefficientDigits()
			if digits > 1 {
				if _, err := decimal.BudgetContext(decimal.Budget{MaxDigits: digits - 1}).UnmarshalBinary(enc); !errors.Is(err, decimal.ErrInsufficientStorage) {
					t.Fatalf("MaxDigits=%d accepted %d-digit %v: %v", digits-1, digits, val, err)
				}
			}
			exactCtx, err := decimal.BudgetContext(decimal.Budget{MaxInputBytes: uint64(len(enc)), MaxDigits: digits}).UnmarshalBinary(enc)
			requireFuzzRepresentation(t, exactCtx)
			if err != nil || !sameCohort(exactCtx, val) {
				t.Fatalf("exact budget UnmarshalBinary(%v) = (%v, %v)", val, exactCtx, err)
			}
			// NullDecimal round-trip (valid and invalid).
			nv := decimal.NullDecimal{Decimal: val, Valid: valid}
			nenc, err := nv.MarshalBinary()
			if err != nil {
				t.Fatalf("NullDecimal.MarshalBinary(%+v): %v", nv, err)
			}
			if valid && !bytes.Equal(nenc, enc) {
				t.Fatalf("valid NullDecimal wire %x != Decimal wire %x", nenc, enc)
			}
			if !valid && !bytes.Equal(nenc, []byte{0xFC}) {
				t.Fatalf("invalid NullDecimal wire %x != fc", nenc)
			}
			dst := decimal.NullDecimal{Decimal: prior, Valid: !valid}
			if err := dst.UnmarshalBinary(nenc); err != nil {
				t.Fatalf("NullDecimal.UnmarshalBinary(%x): %v", nenc, err)
			}
			requireFuzzRepresentation(t, dst.Decimal)
			if dst.Valid != valid || (valid && !sameCohort(dst.Decimal, val)) || (!valid && (!dst.Decimal.IsZero() || dst.Decimal.Exponent() != 0)) {
				t.Fatalf("NullDecimal roundtrip %+v -> %x -> %+v", nv, nenc, dst)
			}
		}
	})
}

// FuzzJSONv2 fuzzes Go 1.27 encoding/json/v2 Marshal/Unmarshal (MarshalJSONTo
// and UnmarshalJSONFrom, both bare and jsonv2.StringifyNumbers(true) /
// `json:",string"`), QuotedDecimal, NullQuotedDecimal, and NullDecimal
// (including JSON whitespace around null and arbitrary byte payloads).
func FuzzJSONv2(f *testing.F) {
	for _, seed := range []struct {
		raw   string
		valid bool
	}{
		{`1.25`, true},
		{`"1.25"`, true},
		{`-0.00`, false},
		{`1e+3`, true},
		{`null`, false},
		{" \t\r\n null \n\t ", false},
		{`"null"`, true},
		{`"1E-3"`, true},
		{`"\u0031.25"`, true},
		{`01`, false},
		{`1.`, false},
		{`"NaN"`, false},
		{`[1]`, false},
		{`1_000`, false},
		{`1234567890123456789012345678.123456`, true},
		{`"-99999999999999999999999999999999999999999999999999.50"`, true},
		{`""`, false},
		{`{}`, false},
		{`true`, false},
		{`"\ud800"`, false},
		{`"1.2E+2147483648"`, true},
	} {
		f.Add([]byte(seed.raw), seed.valid)
	}
	sameCohort := func(a, b decimal.Decimal) bool {
		return a.Equal(b) && a.Exponent() == b.Exponent() && a.Sign() == b.Sign() && a.String() == b.String()
	}
	f.Fuzz(func(t *testing.T, raw []byte, valid bool) {
		if len(raw) > 2048 {
			return
		}
		prior := decimal.MustParse("-7.25")
		trimmed := bytes.Trim(raw, " \t\r\n")
		isNull := bytes.Equal(trimmed, []byte("null"))

		// 1. Bare Decimal via encoding/json/v2 and direct UnmarshalJSONFrom.
		dDirect := prior
		if derr := dDirect.UnmarshalJSONFrom(jsontext.NewDecoder(bytes.NewReader(raw))); derr != nil {
			requireFuzzRepresentation(t, dDirect)
			if !sameCohort(dDirect, prior) {
				t.Fatalf("Decimal.UnmarshalJSONFrom(%q) mutated receiver on error %v: %v", raw, derr, dDirect)
			}
		} else {
			requireFuzzRepresentation(t, dDirect)
		}
		d := prior
		err := jsonv2.Unmarshal(raw, &d)
		requireFuzzRepresentation(t, d)
		if err != nil {
			if _, isDecErr := errors.AsType[*decimal.Error](err); isDecErr && !sameCohort(d, prior) {
				t.Fatalf("jsonv2.Unmarshal(%q, &Decimal) mutated receiver on decimal error %v: %v", raw, err, d)
			}
		} else {
			// v1 UnmarshalJSON must agree on accepted inputs.
			var v1 decimal.Decimal
			if v1err := v1.UnmarshalJSON(raw); v1err != nil || !sameCohort(v1, d) {
				t.Fatalf("jsonv2 accepted %q (%v) but UnmarshalJSON gave (%v, %v)", raw, d, v1, v1err)
			}
			// Bare MarshalJSONTo round-trip.
			out, merr := jsonv2.Marshal(d)
			if merr != nil || !json.Valid(out) || len(out) == 0 || out[0] == '"' || string(out) != d.String() {
				t.Fatalf("jsonv2.Marshal(%v) = (%q, %v)", d, out, merr)
			}
			var back decimal.Decimal
			if uerr := jsonv2.Unmarshal(out, &back); uerr != nil || !sameCohort(back, d) {
				t.Fatalf("jsonv2 bare roundtrip %q -> %q -> (%v, %v)", raw, out, back, uerr)
			}
			// Direct jsontext MarshalJSONTo / UnmarshalJSONFrom round-trip.
			var buf bytes.Buffer
			if err := d.MarshalJSONTo(jsontext.NewEncoder(&buf)); err != nil {
				t.Fatalf("MarshalJSONTo(%v): %v", d, err)
			}
			var direct decimal.Decimal
			if err := direct.UnmarshalJSONFrom(jsontext.NewDecoder(bytes.NewReader(buf.Bytes()))); err != nil || !sameCohort(direct, d) {
				t.Fatalf("direct jsontext roundtrip %q -> (%v, %v)", buf.Bytes(), direct, err)
			}
			// StringifyNumbers(true) round-trip and bare-number refusal.
			outStr, merr := jsonv2.Marshal(d, jsonv2.StringifyNumbers(true))
			if merr != nil || string(outStr) != `"`+d.String()+`"` {
				t.Fatalf("jsonv2.Marshal(%v, StringifyNumbers) = (%q, %v)", d, outStr, merr)
			}
			var backStr decimal.Decimal
			if uerr := jsonv2.Unmarshal(outStr, &backStr, jsonv2.StringifyNumbers(true)); uerr != nil || !sameCohort(backStr, d) {
				t.Fatalf("jsonv2 StringifyNumbers roundtrip %q -> (%v, %v)", outStr, backStr, uerr)
			}
			var backBareFromStr decimal.Decimal
			if uerr := jsonv2.Unmarshal(outStr, &backBareFromStr); uerr != nil || !sameCohort(backBareFromStr, d) {
				t.Fatalf("jsonv2 bare decode of quoted %q -> (%v, %v)", outStr, backBareFromStr, uerr)
			}
			kept := prior
			if uerr := jsonv2.Unmarshal(out, &kept, jsonv2.StringifyNumbers(true)); !errors.Is(uerr, decimal.ErrConversionSyntax) || !sameCohort(kept, prior) {
				t.Fatalf("jsonv2.Unmarshal bare %q under StringifyNumbers = (%v, %v), want ErrConversionSyntax", out, kept, uerr)
			}
		}

		// 2. Decimal under jsonv2.StringifyNumbers(true).
		dsDirect := prior
		if derr := dsDirect.UnmarshalJSONFrom(jsontext.NewDecoder(bytes.NewReader(raw), jsonv2.StringifyNumbers(true))); derr != nil {
			requireFuzzRepresentation(t, dsDirect)
			if !sameCohort(dsDirect, prior) {
				t.Fatalf("Decimal.UnmarshalJSONFrom(%q, StringifyNumbers) mutated receiver on error %v: %v", raw, derr, dsDirect)
			}
		} else {
			requireFuzzRepresentation(t, dsDirect)
		}
		ds := prior
		errS := jsonv2.Unmarshal(raw, &ds, jsonv2.StringifyNumbers(true))
		requireFuzzRepresentation(t, ds)
		if errS != nil {
			if _, isDecErr := errors.AsType[*decimal.Error](errS); isDecErr && !sameCohort(ds, prior) {
				t.Fatalf("jsonv2.Unmarshal(%q, StringifyNumbers) mutated receiver on decimal error %v: %v", raw, errS, ds)
			}
		} else {
			if len(trimmed) == 0 || trimmed[0] != '"' {
				t.Fatalf("jsonv2 StringifyNumbers accepted non-string %q -> %v", raw, ds)
			}
			if err != nil || !sameCohort(ds, d) {
				t.Fatalf("jsonv2 StringifyNumbers accepted %q (%v) but bare gave (%v, %v)", raw, ds, d, err)
			}
		}

		// 3. QuotedDecimal (v2 + v1).
		qDirect := decimal.QuotedDecimal{Decimal: prior}
		if derr := qDirect.UnmarshalJSONFrom(jsontext.NewDecoder(bytes.NewReader(raw))); derr != nil {
			requireFuzzRepresentation(t, qDirect.Decimal)
			if !sameCohort(qDirect.Decimal, prior) {
				t.Fatalf("QuotedDecimal.UnmarshalJSONFrom(%q) mutated on error %v: %v", raw, derr, qDirect.Decimal)
			}
		}
		q := decimal.QuotedDecimal{Decimal: prior}
		qerr := jsonv2.Unmarshal(raw, &q)
		requireFuzzRepresentation(t, q.Decimal)
		if (qerr == nil) != (err == nil) {
			t.Fatalf("QuotedDecimal acceptance mismatch on %q: qerr=%v vs err=%v", raw, qerr, err)
		}
		if qerr != nil {
			if _, isDecErr := errors.AsType[*decimal.Error](qerr); isDecErr && !sameCohort(q.Decimal, prior) {
				t.Fatalf("QuotedDecimal mutated on decimal error %v: %v", qerr, q.Decimal)
			}
		} else {
			if !sameCohort(q.Decimal, d) {
				t.Fatalf("QuotedDecimal(%q) = %v, want %v", raw, q.Decimal, d)
			}
			qout, qmerr := jsonv2.Marshal(q)
			qoutV1, qmerrV1 := q.MarshalJSON()
			wantQuoted := `"` + d.String() + `"`
			if qmerr != nil || qmerrV1 != nil || string(qout) != wantQuoted || string(qoutV1) != wantQuoted {
				t.Fatalf("QuotedDecimal.Marshal(%v) v2=(%q,%v) v1=(%q,%v), want %q", d, qout, qmerr, qoutV1, qmerrV1, wantQuoted)
			}
			var qback decimal.QuotedDecimal
			if uerr := jsonv2.Unmarshal(qout, &qback); uerr != nil || !sameCohort(qback.Decimal, d) {
				t.Fatalf("QuotedDecimal roundtrip %q -> (%v, %v)", qout, qback.Decimal, uerr)
			}
		}

		// 4. NullDecimal (bare + StringifyNumbers + whitespace around null).
		ndDirect := decimal.NullOf(prior)
		if derr := ndDirect.UnmarshalJSONFrom(jsontext.NewDecoder(bytes.NewReader(raw))); derr != nil {
			requireFuzzRepresentation(t, ndDirect.Decimal)
			if !ndDirect.Valid || !sameCohort(ndDirect.Decimal, prior) {
				t.Fatalf("NullDecimal.UnmarshalJSONFrom(%q) mutated on error %v: %+v", raw, derr, ndDirect)
			}
		}
		nd := decimal.NullOf(prior)
		nerr := jsonv2.Unmarshal(raw, &nd)
		requireFuzzRepresentation(t, nd.Decimal)
		if nerr != nil {
			if _, isDecErr := errors.AsType[*decimal.Error](nerr); isDecErr && (!nd.Valid || !sameCohort(nd.Decimal, prior)) {
				t.Fatalf("NullDecimal mutated on decimal error %v: %+v", nerr, nd)
			}
		} else {
			if isNull {
				if nd.Valid || !nd.Decimal.IsZero() || nd.Decimal.Exponent() != 0 {
					t.Fatalf("NullDecimal(%q) = %+v, want invalid zero", raw, nd)
				}
				if err == nil {
					t.Fatalf("Decimal accepted null input %q", raw)
				}
				// Verify v1 NullDecimal.UnmarshalJSON and v2 StringifyNumbers also handle whitespace around null.
				ndV1 := decimal.NullOf(prior)
				if uerr := ndV1.UnmarshalJSON(raw); uerr != nil || ndV1.Valid {
					t.Fatalf("v1 NullDecimal.UnmarshalJSON(%q) = (%+v, %v)", raw, ndV1, uerr)
				}
				ndStr := decimal.NullOf(prior)
				if uerr := jsonv2.Unmarshal(raw, &ndStr, jsonv2.StringifyNumbers(true)); uerr != nil || ndStr.Valid {
					t.Fatalf("v2 NullDecimal StringifyNumbers(%q) = (%+v, %v)", raw, ndStr, uerr)
				}
				if out, merr := jsonv2.Marshal(nd); merr != nil || string(out) != "null" {
					t.Fatalf("jsonv2.Marshal(null) = (%q, %v)", out, merr)
				}
				if out, merr := jsonv2.Marshal(nd, jsonv2.StringifyNumbers(true)); merr != nil || string(out) != "null" {
					t.Fatalf("jsonv2.Marshal(null, StringifyNumbers) = (%q, %v)", out, merr)
				}
			} else {
				if !nd.Valid || err != nil || !sameCohort(nd.Decimal, d) {
					t.Fatalf("NullDecimal(%q) = (%+v, nil) vs Decimal (%v, %v)", raw, nd, d, err)
				}
				if out, merr := jsonv2.Marshal(nd); merr != nil || string(out) != d.String() {
					t.Fatalf("jsonv2.Marshal(NullDecimal(%v)) = (%q, %v)", d, out, merr)
				}
				if out, merr := jsonv2.Marshal(nd, jsonv2.StringifyNumbers(true)); merr != nil || string(out) != `"`+d.String()+`"` {
					t.Fatalf("jsonv2.Marshal(NullDecimal(%v), StringifyNumbers) = (%q, %v)", d, out, merr)
				}
			}
		}

		// 5. NullQuotedDecimal.
		nqDirect := decimal.NullQuotedDecimal{Decimal: prior, Valid: true}
		if derr := nqDirect.UnmarshalJSONFrom(jsontext.NewDecoder(bytes.NewReader(raw))); derr != nil {
			requireFuzzRepresentation(t, nqDirect.Decimal)
			if !nqDirect.Valid || !sameCohort(nqDirect.Decimal, prior) {
				t.Fatalf("NullQuotedDecimal.UnmarshalJSONFrom(%q) mutated on error %v: %+v", raw, derr, nqDirect)
			}
		}
		nq := decimal.NullQuotedDecimal{Decimal: prior, Valid: true}
		nqerr := jsonv2.Unmarshal(raw, &nq)
		requireFuzzRepresentation(t, nq.Decimal)
		if (nqerr == nil) != (nerr == nil) {
			t.Fatalf("NullQuotedDecimal acceptance mismatch on %q: nqerr=%v vs nerr=%v", raw, nqerr, nerr)
		}
		if nqerr != nil {
			if _, isDecErr := errors.AsType[*decimal.Error](nqerr); isDecErr && (!nq.Valid || !sameCohort(nq.Decimal, prior)) {
				t.Fatalf("NullQuotedDecimal mutated on decimal error %v: %+v", nqerr, nq)
			}
		} else {
			if nq.Valid != nd.Valid || !sameCohort(nq.Decimal, nd.Decimal) {
				t.Fatalf("NullQuotedDecimal(%q) = %+v, want %+v", raw, nq, nd)
			}
			want := "null"
			if nq.Valid {
				want = `"` + nq.Decimal.String() + `"`
			}
			nqOut, nqmerr := jsonv2.Marshal(nq)
			nqOutV1, nqmerrV1 := nq.MarshalJSON()
			if nqmerr != nil || nqmerrV1 != nil || string(nqOut) != want || string(nqOutV1) != want {
				t.Fatalf("NullQuotedDecimal.Marshal(%+v) v2=(%q,%v) v1=(%q,%v), want %q", nq, nqOut, nqmerr, nqOutV1, nqmerrV1, want)
			}
			var nqBack decimal.NullQuotedDecimal
			if uerr := jsonv2.Unmarshal(nqOut, &nqBack); uerr != nil || nqBack.Valid != nq.Valid || !sameCohort(nqBack.Decimal, nq.Decimal) {
				t.Fatalf("NullQuotedDecimal roundtrip %q -> (%+v, %v)", nqOut, nqBack, uerr)
			}
		}

		// 6. Struct with `json:",string"` tag round-trip for accepted decimals.
		if err == nil {
			type wireStruct struct {
				Bare     decimal.Decimal           `json:"bare"`
				Str      decimal.Decimal           `json:"str,string"`
				NullBare decimal.NullDecimal       `json:"null_bare"`
				NullStr  decimal.NullDecimal       `json:"null_str,string"`
				Quoted   decimal.QuotedDecimal     `json:"quoted"`
				NullQ    decimal.NullQuotedDecimal `json:"null_q"`
			}
			in := wireStruct{
				Bare:     d,
				Str:      d,
				NullBare: decimal.NullDecimal{Decimal: d, Valid: valid},
				NullStr:  decimal.NullDecimal{Decimal: d, Valid: valid},
				Quoted:   decimal.QuotedDecimal{Decimal: d},
				NullQ:    decimal.NullQuotedDecimal{Decimal: d, Valid: valid},
			}
			encoded, merr := jsonv2.Marshal(in)
			if merr != nil || !json.Valid(encoded) {
				t.Fatalf("jsonv2.Marshal(wireStruct) = (%q, %v)", encoded, merr)
			}
			decoded := wireStruct{
				Bare:     prior,
				Str:      prior,
				NullBare: decimal.NullOf(prior),
				NullStr:  decimal.NullOf(prior),
				Quoted:   decimal.QuotedDecimal{Decimal: prior},
				NullQ:    decimal.NullQuotedDecimal{Decimal: prior, Valid: true},
			}
			if uerr := jsonv2.Unmarshal(encoded, &decoded); uerr != nil {
				t.Fatalf("jsonv2.Unmarshal(wireStruct %q): %v", encoded, uerr)
			}
			if !sameCohort(decoded.Bare, d) || !sameCohort(decoded.Str, d) ||
				!sameCohort(decoded.Quoted.Decimal, d) ||
				decoded.NullBare.Valid != valid || (valid && !sameCohort(decoded.NullBare.Decimal, d)) ||
				decoded.NullStr.Valid != valid || (valid && !sameCohort(decoded.NullStr.Decimal, d)) ||
				decoded.NullQ.Valid != valid || (valid && !sameCohort(decoded.NullQ.Decimal, d)) {
				t.Fatalf("wireStruct roundtrip mismatch for %q: got %+v", encoded, decoded)
			}
		}
	})
}

// FuzzParsePrefix checks core/text.ParsePrefix[string] and
// core/text.ParsePrefix[[]byte] (plus a named ~string type covering SWAR)
// against core/text.ScanDecimal on the consumed prefix, ensuring exact
// string/[]byte parity, zero stray exponent consumption, and prefix maximality.
func FuzzParsePrefix(f *testing.F) {
	for _, seed := range []string{
		"0", "-123.45", "+.5e+3", "12.", "1.2E+2147483648",
		"12.34foo", "12.34,56.78", "12.34e+2,next", "-0.005E-3\x0135=D",
		"12.34e+2e3", "12.foo", "12.e2,x", ".5xyz", "-.5e1,z",
		"12e", "12E", "12e+", "12e-", "12e+foo", "12.34E-bar", "12.34e.5",
		"1E+2147483648,next", "1E-9999999999999999999999999;end",
		"", ".", ".foo", "+.foo", "-.e2", "+", "-", " 1", "foo123", "e10", "--1",
		"1234567890123456789012345678901234567890.12345678901234567890e+12,tail",
	} {
		f.Add(seed)
	}
	type namedString string
	f.Fuzz(func(t *testing.T, s string) {
		if len(s) > 4096 {
			return
		}
		b := []byte(s)
		ps, ns, sts := text.ParsePrefix(s)
		pb, nb, stb := text.ParsePrefix(b)
		pn, nn, stn := text.ParsePrefix(namedString(s))

		// Exact parity across string, []byte, and named ~string.
		if ns != nb || sts != stb || string(pb.Integral) != ps.Integral || string(pb.Fraction) != ps.Fraction || pb.Exponent != ps.Exponent || pb.Negative != ps.Negative {
			t.Fatalf("ParsePrefix string vs []byte mismatch on %q: (%+v,%d,%v) vs (%+v,%d,%v)", s, ps, ns, sts, pb, nb, stb)
		}
		if ns != nn || sts != stn || string(pn.Integral) != ps.Integral || string(pn.Fraction) != ps.Fraction || pn.Exponent != ps.Exponent || pn.Negative != ps.Negative {
			t.Fatalf("ParsePrefix string vs namedString mismatch on %q: (%+v,%d,%v) vs (%+v,%d,%v)", s, ps, ns, sts, pn, nn, stn)
		}
		if ns < 0 || ns > len(s) {
			t.Fatalf("ParsePrefix(%q) out-of-range consumed=%d", s, ns)
		}

		if sts == text.ScanSyntax {
			if ns != 0 || ps.Integral != "" || ps.Fraction != "" || ps.Exponent != 0 || ps.Negative {
				t.Fatalf("ParsePrefix(%q) ScanSyntax had non-zero result: (%+v, %d)", s, ps, ns)
			}
		} else {
			if ns == 0 || len(ps.Integral)+len(ps.Fraction) == 0 {
				t.Fatalf("ParsePrefix(%q) non-syntax status %v had empty consumption (%+v, %d)", s, sts, ps, ns)
			}
			prefix := s[:ns]
			last := prefix[ns-1]
			if last == 'e' || last == 'E' || last == '+' || last == '-' {
				t.Fatalf("ParsePrefix(%q) consumed stray exponent/sign byte %q in prefix %q", s, last, prefix)
			}
			if last == '.' && (len(ps.Integral) == 0 || len(ps.Fraction) != 0) {
				t.Fatalf("ParsePrefix(%q) trailing dot with parts %+v", s, ps)
			}
			// Must agree identically with ScanDecimal on the consumed prefix.
			sp, sst := text.ScanDecimal(prefix)
			if sst != sts || sp.Integral != ps.Integral || sp.Fraction != ps.Fraction || sp.Exponent != ps.Exponent || sp.Negative != ps.Negative {
				t.Fatalf("ParsePrefix(%q) prefix %q disagrees with ScanDecimal: (%+v,%v) vs (%+v,%v)", s, prefix, ps, sts, sp, sst)
			}
			// Appending stray exponent tails to a valid prefix must never consume the stray marker.
			for _, stray := range []string{"e", "E", "e+", "e-", "e+foo", "E-bar", "e.5"} {
				p2, n2, st2 := text.ParsePrefix(prefix + stray)
				if n2 != ns || st2 != sts || p2 != ps {
					t.Fatalf("ParsePrefix(%q + %q) = (%+v,%d,%v), want (%+v,%d,%v)", prefix, stray, p2, n2, st2, ps, ns, sts)
				}
			}
			if sts == text.ScanOK {
				v, _, err := decimal.ParseContext(decimal.BudgetContext(decimal.Budget{
					MaxInputBytes: 4096, MaxDigits: 4096,
				}), prefix)
				requireFuzzRepresentation(t, v)
				if err != nil {
					t.Fatalf("decimal.Parse rejected ScanOK prefix %q: %v", prefix, err)
				}
			}
		}

		// Whole-input ScanDecimal agreement: if full s is valid, ParsePrefix must consume all of s.
		if fullP, fullSt := text.ScanDecimal(s); fullSt != text.ScanSyntax {
			if ns != len(s) || sts != fullSt || ps != fullP {
				t.Fatalf("ScanDecimal accepted full %q (%+v,%v) but ParsePrefix returned (%+v,%d,%v)", s, fullP, fullSt, ps, ns, sts)
			}
		}

		// Prefix maximality: no longer prefix s[:k] (k > ns) may be accepted by ScanDecimal.
		limit := min(len(s), ns+16)
		for k := ns + 1; k <= limit; k++ {
			if _, st := text.ScanDecimal(s[:k]); st != text.ScanSyntax {
				t.Fatalf("ParsePrefix(%q) stopped at %d, but longer prefix %q is valid (%v)", s, ns, s[:k], st)
			}
		}
	})
}

// FuzzBallTranscendentals fuzzes Tier-1 (p <= 34: Ball128 and Ball256) vs
// Tier-2 (p > 34: ball.Workspace) and math/big consistency on finite inline
// decimals across Exp, Ln, Log10, Sin, Cos, Atan, Sinh, Cosh, and Tanh.
// Verifies no panics or OOMs on extreme inline inputs under budget, exact-or-refuse,
// all-7-mode monotonicity, Tier-1/Tier-2 enclosure & midpoint tie-breaking,
// odd/even symmetries, and high-precision mathematical identities.
func FuzzBallTranscendentals(f *testing.F) {
	for _, seed := range []struct {
		op   uint8
		lo   uint64
		hi   uint64
		exp  int16
		neg  bool
		prec uint8
	}{
		{0, 0, 0, 0, false, 15},
		{0, 1, 0, 0, false, 15},
		{0, 1, 0, -20, true, 33},
		{1, 1, 0, 0, false, 15},
		{1, 1000000000000000001, 0, -18, false, 33},
		{2, 1, 0, 53, false, 0},
		{2, 2, 0, 0, false, 20},
		{3, 3141592653589793238, 0, -18, false, 16},
		{4, 1570796326794896619, 0, -18, true, 33},
		{5, 1, 0, 0, false, 25},
		{6, 5, 0, -1, true, 12},
		{7, 1, 0, 0, false, 30},
		{8, 1234567890123456789, 12345, -22, false, 18},
		{3, 1, 0, 10000, false, 10},
		{0, 1, 0, 10000, false, 10},
	} {
		f.Add(seed.op, seed.lo, seed.hi, seed.exp, seed.neg, seed.prec)
	}

	makeInline := func(t *testing.T, lo, hi uint64, exp int32, neg bool) decimal.Decimal {
		t.Helper()
		var buf [16]byte
		binary.BigEndian.PutUint64(buf[0:8], hi)
		binary.BigEndian.PutUint64(buf[8:16], lo)
		coeff := buf[:]
		for len(coeff) > 0 && coeff[0] == 0 {
			coeff = coeff[1:]
		}
		var d decimal.Decimal
		if err := d.Compose(0, neg && len(coeff) > 0, coeff, exp); err != nil {
			t.Fatalf("Compose(%d,%d,%d,%v): %v", lo, hi, exp, neg, err)
		}
		requireFuzzRepresentation(t, d)
		return d
	}

	evalOp := func(ctx decimal.Context, op int, x decimal.Decimal) (decimal.Decimal, decimal.Conditions, error) {
		switch op {
		case 0:
			return ctx.Exp(x)
		case 1:
			return ctx.Ln(x)
		case 2:
			return ctx.Log10(x)
		case 3:
			return ctx.Sin(x)
		case 4:
			return ctx.Cos(x)
		case 5:
			return ctx.Atan(x)
		case 6:
			return ctx.Sinh(x)
		case 7:
			return ctx.Cosh(x)
		default:
			return ctx.Tanh(x)
		}
	}

	opNames := [9]string{"Exp", "Ln", "Log10", "Sin", "Cos", "Atan", "Sinh", "Cosh", "Tanh"}
	allModes := [7]decimal.RoundingMode{
		decimal.TowardZero,
		decimal.AwayFromZero,
		decimal.TowardPositiveInfinity,
		decimal.TowardNegativeInfinity,
		decimal.TiesToEven,
		decimal.TiesAwayFromZero,
		decimal.TiesTowardZero,
	}
	budget := decimal.Budget{MaxAllocBytes: 4 << 20, MaxWork: 2_000_000, MaxDigits: 2048}

	f.Fuzz(func(t *testing.T, opByte uint8, lo, hi uint64, exp int16, neg bool, precByte uint8) {
		op := int(opByte % 9)
		p1 := uint32(1 + precByte%34) // Tier-1: 1..16 (Ball128) and 17..34 (Ball256)
		p2 := p1 + 36                 // Tier-2: 37..70 (always > 34, ball.Workspace)

		// 1. Extreme unscaled inline input under budget: must never panic or OOM.
		xRaw := makeInline(t, lo, hi, int32(exp), neg)
		rawCtx := decimal.MustNewContext(decimal.ContextConfig{
			Precision: p1,
			Rounding:  decimal.TiesToEven,
			Budget:    budget,
		})
		rawRes, _, _ := evalOp(rawCtx, op, xRaw)
		requireFuzzRepresentation(t, rawRes)

		// 2. Domain-normalized inline input with full 128-bit significand for
		// Tier-1 vs Tier-2, all-mode monotonicity, exact-or-refuse, and identities.
		digits := int32(xRaw.CoefficientDigits())
		var targetAdj int32
		switch op {
		case 0, 6, 7: // Exp, Sinh, Cosh: |x| up to ~999 (e^|x| <= 10^434)
			targetAdj = int32(exp%23) - 20 // [-20, 2]
		case 3, 4: // Sin, Cos: |x| up to ~10^7 (fast range reduction)
			targetAdj = int32(exp%27) - 20 // [-20, 6]
		case 1, 2: // Ln, Log10: |x| in [10^-100, 10^100]
			targetAdj = int32(exp % 101)
		default: // Atan, Tanh: |x| in [10^-30, 10^30]
			targetAdj = int32(exp % 31)
		}
		normExp := targetAdj - (digits - 1)
		xm := makeInline(t, lo, hi, normExp, neg)

		// Check Ln / Log10 domain refusals on zero and negative inputs before normalizing positive.
		if op == 1 || op == 2 {
			if xm.IsZero() {
				if r, _, err := rawCtx.Ln(xm); !errors.Is(err, decimal.ErrDivisionByZero) {
					t.Fatalf("Ln(0) = (%v, %v), want ErrDivisionByZero", r, err)
				}
				if r, _, err := rawCtx.Log10(xm); !errors.Is(err, decimal.ErrDivisionByZero) {
					t.Fatalf("Log10(0) = (%v, %v), want ErrDivisionByZero", r, err)
				}
				xm = decimal.One()
			} else if xm.Sign() < 0 {
				if r, _, err := evalOp(rawCtx, op, xm); !errors.Is(err, decimal.ErrInvalidOperation) {
					t.Fatalf("%s(%v) = (%v, %v), want ErrInvalidOperation", opNames[op], xm, r, err)
				}
				xm = xm.Abs()
			}
		}

		ctxOf := func(p uint32, mode decimal.RoundingMode) decimal.Context {
			return decimal.MustNewContext(decimal.ContextConfig{
				Precision: p,
				Rounding:  mode,
				Budget:    budget,
			})
		}

		// Tier-1 directed enclosure [lo1, hi1].
		lo1, lc1, err1 := evalOp(ctxOf(p1, decimal.TowardNegativeInfinity), op, xm)
		hi1, hc1, err2 := evalOp(ctxOf(p1, decimal.TowardPositiveInfinity), op, xm)
		requireFuzzRepresentation(t, lo1, hi1)
		if err1 != nil || err2 != nil {
			t.Fatalf("%s(%v) p=%d directed failed: (%v, %v)", opNames[op], xm, p1, err1, err2)
		}
		if lo1.Compare(hi1) > 0 || lc1&decimal.Increased != 0 || hc1&decimal.Decreased != 0 {
			t.Fatalf("%s(%v) p=%d bad Tier-1 bracket: lo=%v (%v), hi=%v (%v)", opNames[op], xm, p1, lo1, lc1, hi1, hc1)
		}

		// Tier-2 directed enclosure [lo2, hi2] (p2 > 34 => always Tier-2 ball.Workspace).
		lo2, lc2, err3 := evalOp(ctxOf(p2, decimal.TowardNegativeInfinity), op, xm)
		hi2, hc2, err4 := evalOp(ctxOf(p2, decimal.TowardPositiveInfinity), op, xm)
		requireFuzzRepresentation(t, lo2, hi2)
		if err3 != nil || err4 != nil {
			t.Fatalf("%s(%v) p=%d Tier-2 directed failed: (%v, %v)", opNames[op], xm, p2, err3, err4)
		}
		if lo2.Compare(hi2) > 0 || lc2&decimal.Increased != 0 || hc2&decimal.Decreased != 0 {
			t.Fatalf("%s(%v) p=%d bad Tier-2 bracket: lo=%v (%v), hi=%v (%v)", opNames[op], xm, p2, lo2, lc2, hi2, hc2)
		}

		// Fundamental Tier-1 vs Tier-2 nesting invariant: lo1 <= lo2 <= hi2 <= hi1.
		if lo1.Compare(lo2) > 0 || hi2.Compare(hi1) > 0 {
			t.Fatalf("%s(%v) Tier-1 p=%d [%v, %v] does not enclose Tier-2 p=%d [%v, %v]",
				opNames[op], xm, p1, lo1, hi1, p2, lo2, hi2)
		}

		// Exact-or-refuse checks: Precision=0 (ExactContext) and Rounding=Exact at p1.
		exact1, ec1, eerr1 := evalOp(ctxOf(p1, decimal.Exact), op, xm)
		exact0, ec0, eerr0 := evalOp(decimal.ExactContext().WithBudget(budget), op, xm)
		requireFuzzRepresentation(t, exact1, exact0)
		isExactAtP1 := lo1.Equal(hi1)
		if isExactAtP1 {
			if eerr1 != nil || !exact1.Equal(lo1) || ec1&decimal.Inexact != 0 || lc1&decimal.Inexact != 0 || hc1&decimal.Inexact != 0 {
				t.Fatalf("%s(%v) p=%d exact mismatch: exact=(%v,%v,%v), lo=(%v,%v), hi=(%v,%v)",
					opNames[op], xm, p1, exact1, ec1, eerr1, lo1, lc1, hi1, hc1)
			}
			if eerr0 != nil || !exact0.Equal(lo1) || ec0 != 0 {
				t.Fatalf("%s(%v) ExactContext mismatch on exact value: (%v,%v,%v), want %v", opNames[op], xm, exact0, ec0, eerr0, lo1)
			}
		} else {
			if !errors.Is(eerr1, decimal.ErrInexact) || !exact1.IsZero() {
				t.Fatalf("%s(%v) p=%d Exact must refuse inexact: got (%v,%v,%v)", opNames[op], xm, p1, exact1, ec1, eerr1)
			}
			if eerr0 == nil {
				// ExactContext succeeded (e.g. Log10(10^k) with >p1 digits): must lie in [lo1, hi1] and [lo2, hi2].
				if ec0 != 0 || lo1.Compare(exact0) > 0 || exact0.Compare(hi1) > 0 || lo2.Compare(exact0) > 0 || exact0.Compare(hi2) > 0 {
					t.Fatalf("%s(%v) ExactContext=%v (%v) outside brackets [%v,%v] / [%v,%v]",
						opNames[op], xm, exact0, ec0, lo1, hi1, lo2, hi2)
				}
			} else if !errors.Is(eerr0, decimal.ErrInexact) {
				t.Fatalf("%s(%v) ExactContext non-inexact error: %v", opNames[op], xm, eerr0)
			}
		}

		// All-7-mode monotonicity, enclosure, direction bits, and Tier-2 tie-break check.
		var byMode [7]decimal.Decimal
		for i, mode := range allModes {
			r, c, err := evalOp(ctxOf(p1, mode), op, xm)
			requireFuzzRepresentation(t, r)
			if err != nil {
				t.Fatalf("%s(%v) p=%d %v: %v", opNames[op], xm, p1, mode, err)
			}
			if r.CoefficientDigits() > uint64(p1) {
				t.Fatalf("%s(%v) p=%d %v returned %d digits: %v", opNames[op], xm, p1, mode, r.CoefficientDigits(), r)
			}
			if !r.Equal(lo1) && !r.Equal(hi1) {
				t.Fatalf("%s(%v) p=%d %v = %v not in {%v, %v}", opNames[op], xm, p1, mode, r, lo1, hi1)
			}
			if (c&decimal.Inexact != 0) != !isExactAtP1 {
				t.Fatalf("%s(%v) p=%d %v Inexact bit %v disagrees with exact=%v", opNames[op], xm, p1, mode, c, isExactAtP1)
			}
			if !isExactAtP1 {
				wantDir := -1
				if r.Equal(hi1) {
					wantDir = 1
				}
				if c.Direction() != wantDir {
					t.Fatalf("%s(%v) p=%d %v = %v dir=%d, want %d (cond=%v)", opNames[op], xm, p1, mode, r, c.Direction(), wantDir, c)
				}
			}
			byMode[i] = r
		}
		// Directional ordering checks across modes.
		rTZ, rAFZ, rPos, rNeg, rTE, rTA, rTT := byMode[0], byMode[1], byMode[2], byMode[3], byMode[4], byMode[5], byMode[6]
		if !rNeg.Equal(lo1) || !rPos.Equal(hi1) {
			t.Fatalf("%s(%v) p=%d directed mismatch", opNames[op], xm, p1)
		}
		if !isExactAtP1 {
			if lo1.Sign() >= 0 && hi1.Sign() > 0 {
				if !rTZ.Equal(lo1) || !rAFZ.Equal(hi1) || rTT.Compare(rTA) > 0 {
					t.Fatalf("%s(%v) p=%d positive monotonicity failed: tz=%v afz=%v tt=%v ta=%v", opNames[op], xm, p1, rTZ, rAFZ, rTT, rTA)
				}
			} else if hi1.Sign() <= 0 && lo1.Sign() < 0 {
				if !rTZ.Equal(hi1) || !rAFZ.Equal(lo1) || rTT.Compare(rTA) < 0 {
					t.Fatalf("%s(%v) p=%d negative monotonicity failed: tz=%v afz=%v tt=%v ta=%v", opNames[op], xm, p1, rTZ, rAFZ, rTT, rTA)
				}
			}
			// Compare midpoint of [lo1, hi1] against Tier-2 [lo2, hi2] in exact math/big.Rat.
			rLo1, ok1 := lo1.Rat(nil)
			rHi1, ok2 := hi1.Rat(nil)
			rLo2, ok3 := lo2.Rat(nil)
			rHi2, ok4 := hi2.Rat(nil)
			if ok1 == nil && ok2 == nil && ok3 == nil && ok4 == nil {
				mid := new(big.Rat).Quo(new(big.Rat).Add(rLo1, rHi1), big.NewRat(2, 1))
				if rHi2.Cmp(mid) < 0 {
					if !rTE.Equal(lo1) || !rTA.Equal(lo1) || !rTT.Equal(lo1) {
						t.Fatalf("%s(%v) p=%d Tier-2 %v < mid %s, but ties chose (%v,%v,%v) != lo=%v",
							opNames[op], xm, p1, hi2, mid.FloatString(20), rTE, rTA, rTT, lo1)
					}
				} else if rLo2.Cmp(mid) > 0 {
					if !rTE.Equal(hi1) || !rTA.Equal(hi1) || !rTT.Equal(hi1) {
						t.Fatalf("%s(%v) p=%d Tier-2 %v > mid %s, but ties chose (%v,%v,%v) != hi=%v",
							opNames[op], xm, p1, lo2, mid.FloatString(20), rTE, rTA, rTT, hi1)
					}
				}
			}
		}

		// Odd/even symmetry & high-precision mathematical identities at p2 (Tier-2) / p1 (Tier-1).
		ctxP2 := ctxOf(p2, decimal.TiesToEven)
		ctxP1 := ctxOf(p1, decimal.TiesToEven)
		tol := decimal.New(1, -25) // 1e-25 (p2 >= 37 gives >= 36 digits of accuracy)
		switch op {
		case 0: // Exp(x) * Exp(-x) == 1
			if xm.Abs().Compare(decimal.New(200, 0)) <= 0 {
				ep, _, errA := ctxP2.Exp(xm)
				em, _, errB := ctxP2.Exp(xm.Neg())
				if errA == nil && errB == nil {
					prod, _, errP := ctxP2.Mul(ep, em)
					if errP == nil {
						diff, _, _ := ctxP2.Sub(prod, decimal.One())
						if diff.Abs().Compare(tol) > 0 {
							t.Fatalf("Exp(%v)*Exp(-%v) = %v, diff from 1 is %v", xm, xm, prod, diff)
						}
					}
				}
			}
		case 1: // Exp(Ln(x)) == x
			lnx, _, errA := ctxP2.Ln(xm)
			if errA == nil {
				ex, _, errB := ctxP2.Exp(lnx)
				if errB == nil {
					diff, _, _ := ctxP2.Sub(ex, xm)
					scale, _, _ := ctxP2.Mul(xm.Abs(), tol)
					if diff.Abs().Compare(scale) > 0 {
						t.Fatalf("Exp(Ln(%v)) = %v (diff %v > %v)", xm, ex, diff, scale)
					}
				}
			}
		case 2: // Log10(x) * Ln(10) == Ln(x)
			if !xm.Equal(decimal.One()) {
				lnx, _, errA := ctxP2.Ln(xm)
				ln10, _, errB := ctxP2.Ln(decimal.New(10, 0))
				l10, _, errC := ctxP2.Log10(xm)
				if errA == nil && errB == nil && errC == nil {
					prod, _, errP := ctxP2.Mul(l10, ln10)
					if errP == nil {
						diff, _, _ := ctxP2.Sub(prod, lnx)
						scale, _, _ := ctxP2.Mul(lnx.Abs(), tol)
						if scale.Compare(tol) < 0 {
							scale = tol
						}
						if diff.Abs().Compare(scale) > 0 {
							t.Fatalf("Log10(%v)*Ln(10) = %v vs Ln = %v (diff %v)", xm, prod, lnx, diff)
						}
					}
				}
			}
		case 3, 4: // Sin^2 + Cos^2 == 1 and odd/even symmetry
			sv, _, errA := ctxP2.Sin(xm)
			cv, _, errB := ctxP2.Cos(xm)
			if errA == nil && errB == nil {
				s2, _, _ := ctxP2.Mul(sv, sv)
				c2, _, _ := ctxP2.Mul(cv, cv)
				sum, _, _ := ctxP2.Add(s2, c2)
				diff, _, _ := ctxP2.Sub(sum, decimal.One())
				if diff.Abs().Compare(tol) > 0 {
					t.Fatalf("Sin(%v)^2+Cos(%v)^2 = %v (diff %v)", xm, xm, sum, diff)
				}
			}
			negVal, _, errN := evalOp(ctxP1, op, xm.Neg())
			if errN != nil {
				t.Fatalf("%s(-%v) p=%d: %v", opNames[op], xm, p1, errN)
			}
			wantSym := rTE
			if op == 3 {
				wantSym = rTE.Neg()
			}
			if !negVal.Equal(wantSym) {
				t.Fatalf("%s symmetry mismatch for %v p=%d: got %v, want %v", opNames[op], xm, p1, negVal, wantSym)
			}
		case 5: // Atan(-x) == -Atan(x) and Tan(Atan(x)) == x for |x| <= 10
			negVal, _, errN := ctxP1.Atan(xm.Neg())
			if errN != nil || !negVal.Equal(rTE.Neg()) {
				t.Fatalf("Atan(-%v) p=%d = (%v, %v), want %v", xm, p1, negVal, errN, rTE.Neg())
			}
			if !xm.IsZero() && xm.Abs().Compare(decimal.New(10, 0)) <= 0 {
				av, _, errA := ctxP2.Atan(xm)
				if errA == nil {
					tv, _, errT := ctxP2.Tan(av)
					if errT == nil {
						diff, _, _ := ctxP2.Sub(tv, xm)
						scale, _, _ := ctxP2.Mul(xm.Abs(), tol)
						if scale.Compare(tol) < 0 {
							scale = tol
						}
						if diff.Abs().Compare(scale) > 0 {
							t.Fatalf("Tan(Atan(%v)) = %v (diff %v)", xm, tv, diff)
						}
					}
				}
			}
		case 6, 7: // Cosh^2 - Sinh^2 == 1 (for |x| <= 10) and odd/even symmetry
			negVal, _, errN := evalOp(ctxP1, op, xm.Neg())
			if errN != nil {
				t.Fatalf("%s(-%v) p=%d: %v", opNames[op], xm, p1, errN)
			}
			wantSym := rTE
			if op == 6 {
				wantSym = rTE.Neg()
			}
			if !negVal.Equal(wantSym) {
				t.Fatalf("%s symmetry mismatch for %v p=%d: got %v, want %v", opNames[op], xm, p1, negVal, wantSym)
			}
			if xm.Abs().Compare(decimal.New(10, 0)) <= 0 {
				sv, _, errA := ctxP2.Sinh(xm)
				cv, _, errB := ctxP2.Cosh(xm)
				if errA == nil && errB == nil {
					c2, _, _ := ctxP2.Mul(cv, cv)
					s2, _, _ := ctxP2.Mul(sv, sv)
					res, _, _ := ctxP2.Sub(c2, s2)
					diff, _, _ := ctxP2.Sub(res, decimal.One())
					if diff.Abs().Compare(decimal.New(1, -20)) > 0 {
						t.Fatalf("Cosh(%v)^2-Sinh(%v)^2 = %v (diff %v)", xm, xm, res, diff)
					}
				}
			}
		case 8: // Tanh(-x) == -Tanh(x) and Tanh(x) == Sinh(x)/Cosh(x)
			negVal, _, errN := ctxP1.Tanh(xm.Neg())
			if errN != nil || !negVal.Equal(rTE.Neg()) {
				t.Fatalf("Tanh(-%v) p=%d = (%v, %v), want %v", xm, p1, negVal, errN, rTE.Neg())
			}
			if xm.Abs().Compare(decimal.New(200, 0)) <= 0 {
				sv, _, errA := ctxP2.Sinh(xm)
				cv, _, errB := ctxP2.Cosh(xm)
				tv, _, errC := ctxP2.Tanh(xm)
				if errA == nil && errB == nil && errC == nil {
					q, _, errQ := ctxP2.Div(sv, cv)
					if errQ == nil {
						diff, _, _ := ctxP2.Sub(q, tv)
						if diff.Abs().Compare(tol) > 0 {
							t.Fatalf("Sinh(%v)/Cosh(%v) = %v vs Tanh = %v (diff %v)", xm, xm, q, tv, diff)
						}
					}
				}
			}
		}
	})
}

// fuzzInventory reads the package's fuzz targets and TestRegression tests
// from every _test.go file, with the string literals each regression test
// contains.
func fuzzInventory(t *testing.T) (targets map[string]bool, regressions map[string][]string) {
	t.Helper()
	paths, err := filepath.Glob("*_test.go")
	if err != nil {
		t.Fatal(err)
	}
	targets, regressions = map[string]bool{}, map[string][]string{}
	for _, path := range paths {
		file, err := parser.ParseFile(token.NewFileSet(), path, nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		inventoryDecls(file, targets, regressions)
	}
	return targets, regressions
}

func inventoryDecls(file *ast.File, targets map[string]bool, regressions map[string][]string) {
	for _, decl := range file.Decls {
		fn, ok := decl.(*ast.FuncDecl)
		if !ok || fn.Recv != nil {
			continue
		}
		name := fn.Name.Name
		switch {
		case strings.HasPrefix(name, "Fuzz"):
			targets[name] = true
		case strings.HasPrefix(name, "TestRegression"):
			ast.Inspect(fn, func(n ast.Node) bool {
				if lit, ok := n.(*ast.BasicLit); ok && lit.Kind == token.STRING {
					if s, err := strconv.Unquote(lit.Value); err == nil {
						regressions[name] = append(regressions[name], s)
					}
				}
				return true
			})
		}
	}
}

var engineCrasherName = regexp.MustCompile(`^[0-9a-f]{16}$`)

// TestFuzzCorpusPromotion enforces the crasher-promotion contract
// (testdata/fuzz/README.md): every corpus directory names a fuzz target of
// the package; every file there is a native "go test fuzz v1" entry; a file
// the fuzzing engine wrote (a 16-hex-digit name) is an unpromoted crasher
// and fails until it is renamed crasher-<name> and a TestRegression test
// runs it; every crasher- file has such a test, and every TestRegression
// test names a committed crasher. Every fuzz target of the package is also
// in the Makefile's FUZZ_TARGETS, so make fuzz-smoke fuzzes it.
func TestFuzzCorpusPromotion(t *testing.T) {
	t.Parallel()
	targets, regressions := fuzzInventory(t)
	if len(targets) < 10 {
		t.Fatalf("found only %d fuzz targets", len(targets))
	}
	for _, msg := range fuzzCorpusViolations(t, "testdata/fuzz", targets, regressions) {
		t.Error(msg)
	}
	makefile, err := os.ReadFile("Makefile")
	if err != nil {
		t.Fatal(err)
	}
	var listed []string
	for line := range strings.SplitSeq(string(makefile), "\n") {
		if rest, ok := strings.CutPrefix(line, "FUZZ_TARGETS := "); ok {
			listed = strings.Fields(rest)
		}
	}
	for target := range targets {
		if !slices.Contains(listed, target) {
			t.Errorf("fuzz target %s is not in the Makefile's FUZZ_TARGETS", target)
		}
	}
	for _, target := range listed {
		if !targets[target] {
			t.Errorf("FUZZ_TARGETS lists %s, which the package does not define", target)
		}
	}
}

// fuzzCorpusViolations checks a corpus tree against the promotion contract.
func fuzzCorpusViolations(t *testing.T, root string, targets map[string]bool, regressions map[string][]string) []string {
	t.Helper()
	var msgs []string
	crashers := map[string]bool{}
	dirs, err := os.ReadDir(root)
	if err != nil {
		t.Fatal(err)
	}
	for _, dir := range dirs {
		if !dir.IsDir() {
			continue
		}
		if !targets[dir.Name()] {
			msgs = append(msgs, fmt.Sprintf("corpus directory %s names no fuzz target", dir.Name()))
			continue
		}
		files, err := os.ReadDir(filepath.Join(root, dir.Name()))
		if err != nil {
			t.Fatal(err)
		}
		for _, f := range files {
			path := filepath.Join(root, dir.Name(), f.Name())
			data, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			switch {
			case !bytes.HasPrefix(data, []byte("go test fuzz v1\n")):
				msgs = append(msgs, fmt.Sprintf("%s is not a native fuzz corpus entry", path))
			case engineCrasherName.MatchString(f.Name()):
				msgs = append(msgs, fmt.Sprintf("%s is an unpromoted crasher: rename it crasher-%s and add a TestRegression test (testdata/fuzz/README.md)", path, f.Name()))
			case strings.HasPrefix(f.Name(), "crasher-"):
				crashers[dir.Name()+"/"+f.Name()] = true
			}
		}
	}
	named := map[string]bool{}
	for test, lits := range regressions {
		found := false
		for _, lit := range lits {
			if crashers[lit] {
				named[lit], found = true, true
			}
		}
		if !found {
			msgs = append(msgs, fmt.Sprintf("%s names no committed crasher (want a \"<Target>/crasher-<id>\" literal)", test))
		}
	}
	for c := range crashers {
		if !named[c] {
			msgs = append(msgs, fmt.Sprintf("crasher %s has no TestRegression test", c))
		}
	}
	slices.Sort(msgs)
	return msgs
}

// TestFuzzCorpusPromotionControl is the contract's failing control: a
// synthetic corpus holding an engine-named crasher, a crasher without a
// regression test, a non-corpus file and a directory for no target is
// refused on each count, and a promoted crasher with its test is accepted.
func TestFuzzCorpusPromotionControl(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	write := func(path, content string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(filepath.Join(root, path)), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(root, path), []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	entry := "go test fuzz v1\nstring(\"1\")\n"
	write("FuzzA/seed-01", entry)
	write("FuzzA/crasher-0123456789abcdef", entry)
	targets := map[string]bool{"FuzzA": true}
	good := map[string][]string{"TestRegressionA": {"FuzzA/crasher-0123456789abcdef"}}
	if msgs := fuzzCorpusViolations(t, root, targets, good); len(msgs) != 0 {
		t.Fatalf("promoted corpus refused: %v", msgs)
	}
	write("FuzzA/fedcba9876543210", entry)
	write("FuzzA/crasher-1111111111111111", entry)
	write("FuzzA/notes", "free text\n")
	write("FuzzGone/seed-01", entry)
	stale := map[string][]string{"TestRegressionA": {"FuzzA/crasher-0123456789abcdef"}, "TestRegressionB": {"FuzzA/crasher-2222222222222222"}}
	msgs := strings.Join(fuzzCorpusViolations(t, root, targets, stale), "\n")
	for _, want := range []string{"unpromoted crasher", "crasher FuzzA/crasher-1111111111111111 has no TestRegression", "not a native fuzz corpus entry", "names no fuzz target", "TestRegressionB names no committed crasher"} {
		if !strings.Contains(msgs, want) {
			t.Errorf("violation %q not reported in:\n%s", want, msgs)
		}
	}
}

// TestFuzzShapeAcceptsFractionalSeeds checks that the shape filter accepts
// fractional seeds: independent grammar witnesses include every fractional arithmetic and
// quantize seed, and explicit half-way values must reach the oracle.
func TestFuzzShapeAcceptsFractionalSeeds(t *testing.T) {
	t.Parallel()
	for _, s := range []string{"2.5", "-2.5", "1.2345", "-0.005", "123", "9.995", "0.000", "1.25", "2.50", "-0.001", "0.001", "-7.5", "+1.20e-10000", "1E+10000"} {
		if !scanDecimalShape(s) {
			t.Errorf("valid grammar/seed %q rejected", s)
		}
	}
	for _, s := range []string{"", "+", ".5", "1.", "1..2", "1.2.3", "1e", "1e+", "1e10001", "1e-10001", " 1.2", "1.2 ", "1_0.2", "NaN"} {
		if scanDecimalShape(s) {
			t.Errorf("invalid subset grammar %q accepted", s)
		}
	}
	ties := 0
	for _, s := range []string{"2.5", "-2.5", "7.5", "-7.5"} {
		if !scanDecimalShape(s) {
			continue
		}
		r, ok := new(big.Rat).SetString(s)
		if !ok {
			t.Fatal(s)
		}
		_, rem := new(big.Int).QuoRem(r.Num(), r.Denom(), new(big.Int))
		if new(big.Int).Lsh(new(big.Int).Abs(rem), 1).Cmp(r.Denom()) == 0 {
			ties++
		}
	}
	if ties != 4 {
		t.Fatalf("fractional tie coverage %d, want4", ties)
	}
}
