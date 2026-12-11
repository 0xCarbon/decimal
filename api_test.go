// SPDX-License-Identifier: Apache-2.0

package decimal_test

import (
	"database/sql/driver"
	"encoding"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"hash/maphash"
	"io"
	"math"
	"math/big"
	"math/rand"
	"reflect"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	decimal "github.com/0xCarbon/decimal"
)

// TestAccessorsReportStoredScale checks that the stored scale is reported
// as constructed: 1.10 keeps exponent -2 and three coefficient digits, and
// normalization happens only through Reduce.
func TestAccessorsReportStoredScale(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		text     string
		exponent int32
		digits   uint64
	}{
		{"1.10", -2, 3},
		{"0", 0, 1},
		{"0.000", -3, 1},
		{"-5E+3", 3, 1},
		{"100", 0, 3},
		{"340282366920938463463374607431768211455", 0, 39}, // 2^128-1, inline
		{"340282366920938463463374607431768211456", 0, 39}, // 2^128, slow band
		{strings.Repeat("9", 100) + "E-7", -7, 100},
	} {
		d := decimal.MustParse(tc.text)
		if d.Exponent() != tc.exponent || d.CoefficientDigits() != tc.digits {
			t.Errorf("%s: Exponent %d CoefficientDigits %d; want %d, %d", tc.text, d.Exponent(), d.CoefficientDigits(), tc.exponent, tc.digits)
		}
	}
	reduced := decimal.MustParse("1.10").Reduce()
	if reduced.Exponent() != -1 || reduced.CoefficientDigits() != 2 {
		t.Fatalf("Reduce(1.10) accessors = %d, %d; want -1, 2", reduced.Exponent(), reduced.CoefficientDigits())
	}
}

// TestAccessorsStableAcrossInternalPaths checks that accessors are stable
// across internal paths: one value built by parsing, by constructor, by
// inline arithmetic and by slow-band arithmetic that cancels back below
// 2^128 has identical text, accessors, equality, order and hash.
func TestAccessorsStableAcrossInternalPaths(t *testing.T) {
	t.Parallel()
	big := decimal.MustParse("1" + strings.Repeat("0", 60))
	viaSlow, err := big.Add(decimal.MustParse("12.345"))
	if err != nil {
		t.Fatal(err)
	}
	viaSlow, err = viaSlow.Sub(big)
	if err != nil {
		t.Fatal(err)
	}
	viaMul, err := decimal.New(12345, -4).Mul(decimal.New(1, 1))
	if err != nil {
		t.Fatal(err)
	}
	paths := []decimal.Decimal{
		decimal.MustParse("12.345"),
		decimal.New(12345, -3),
		viaSlow,
		viaMul,
	}
	seed := maphash.MakeSeed()
	digest := func(d decimal.Decimal) uint64 {
		var h maphash.Hash
		h.SetSeed(seed)
		decimal.Hasher{}.Hash(&h, d)
		return h.Sum64()
	}
	first := paths[0]
	for i, d := range paths {
		if d.String() != "12.345" || d.Exponent() != -3 || d.CoefficientDigits() != 5 ||
			!d.Equal(first) || d.Compare(first) != 0 || digest(d) != digest(first) {
			t.Errorf("path %d: %s exponent %d digits %d", i, d, d.Exponent(), d.CoefficientDigits())
		}
	}
}

// boxOnly has Decimal's size and a Format that writes a constant, so
// formatting it measures only fmt's operand boxing.
type boxOnly struct{ words [6]uint64 }

func (boxOnly) Format(state fmt.State, _ rune) { _, _ = io.WriteString(state, "x") }

type jsonOnly struct{ words [6]uint64 }

func (jsonOnly) MarshalJSON() ([]byte, error) { return []byte{'1'}, nil }

// TestAllocationBudgets pins the per-call heap allocation count of the
// outbound text paths for inline values. Owned result bytes or strings cost
// exactly one allocation; formatting into a caller's fmt.State adds only
// the owned text string beyond fmt's argument boxing, measured by a baseline.
func TestAllocationBudgets(t *testing.T) {
	value := decimal.MustParse("-12345.6789")
	sink := 0
	for _, tc := range []struct {
		name string
		want float64
		fn   func()
	}{
		{"Text", 1, func() { s, _ := value.Text(); sink += len(s) }},
		{"String", 1, func() { sink += len(value.String()) }},
		{"MarshalText", 1, func() { b, _ := value.MarshalText(); sink += len(b) }},
		{"MarshalJSON", 1, func() { b, _ := value.MarshalJSON(); sink += len(b) }},
		{"AppendText", 0, func() {
			var buf [64]byte
			b, _ := value.AppendText(buf[:0])
			sink += len(b)
		}},
	} {
		if got := testing.AllocsPerRun(200, tc.fn); got != tc.want {
			t.Errorf("%s allocations = %v, want %v", tc.name, got, tc.want)
		}
	}
	// Inbound byte parsing must not copy the caller's bytes on success.
	for _, raw := range []string{"-12345.6789", `"-12345.6789"`, " 1E+5 "} {
		text, target := []byte(raw), decimal.Decimal{}
		got := testing.AllocsPerRun(200, func() {
			if raw[0] == '-' {
				_ = target.UnmarshalText(text)
			}
			_ = target.UnmarshalJSON(text)
		})
		if got != 0 {
			t.Errorf("UnmarshalText/UnmarshalJSON(%s) allocations = %v, want 0", raw, got)
		}
	}
	// encoding/json adds its own boxing and result copy; MarshalJSON must add
	// no more than a same-size marshaler returning one fresh byte slice.
	var marshal jsonOnly
	jsonBaseline := testing.AllocsPerRun(200, func() {
		marshal.words[0]++
		b, _ := json.Marshal(marshal)
		sink += len(b)
	})
	if got := testing.AllocsPerRun(200, func() { b, _ := json.Marshal(value); sink += len(b) }); got > jsonBaseline {
		t.Errorf("json.Marshal allocations = %v, want <= %v", got, jsonBaseline)
	}
	// fmt boxes the Decimal operand once; Format itself must add nothing,
	// with or without width padding and for every supported verb.
	var box boxOnly
	baseline := testing.AllocsPerRun(200, func() {
		box.words[0]++ // a runtime value, so fmt must box a copy
		fmt.Fprintf(io.Discard, "%v", box)
	})
	for _, format := range []string{"%v", "%s", "%20v", "%-20s", "%.2f", "%.3e", "%f", "%e"} {
		got := testing.AllocsPerRun(200, func() { fmt.Fprintf(io.Discard, format, value) })
		limit := baseline + 1 // Text, Fixed and Scientific return an owned string
		if got > limit {
			t.Errorf("Fprintf(%q) allocations = %v, want <= %v", format, got, limit)
		}
	}
	_ = sink
}

// TestTextRefusalIsTypedOperationError checks that a Text
// refusal must carry the same typed error as every other checked operation.
func TestTextRefusalIsTypedOperationError(t *testing.T) {
	t.Parallel()
	_, err := decimal.BudgetContext(decimal.Budget{MaxOutputBytes: 3}).Text(decimal.MustParse("12345"))
	var operation *decimal.Error
	if !errors.As(err, &operation) || operation.Op != "Context.Text" || operation.Condition != decimal.InsufficientStorage ||
		operation.Resource != decimal.AxisOutputBytes || operation.Limit != 3 ||
		!errors.Is(err, decimal.ErrInsufficientStorage) || err.Error() != "decimal: Context.Text: insufficient storage" {
		t.Fatalf("Text(3) error = %#v", err)
	}
}

// TestContextSubnormalCarryKeepsEtiny checks that a tiny result rounded at
// the Etiny quantum that carries through all nines keeps the Etiny
// exponent. Python
// decimal and decNumber agree: 0.00999 at p=3, Emin=-2 rounds to 0.0100.
func TestContextSubnormalCarryKeepsEtiny(t *testing.T) {
	t.Parallel()
	ctx, err := decimal.NewContext(decimal.ContextConfig{Precision: 3, Rounding: decimal.TiesToEven, Guards: &decimal.ExponentGuards{Emin: -2, Emax: 5}, Traps: 0})
	if err != nil {
		t.Fatal(err)
	}
	const want = "0.0100"
	// Increased: 0.0100 is greater than the exact 0.00999.
	const flags = decimal.Subnormal | decimal.Underflow | decimal.Inexact | decimal.Rounded | decimal.Increased
	for _, tc := range []struct {
		name string
		run  func() (decimal.Decimal, decimal.Conditions, error)
	}{
		{"0.00999+0", func() (decimal.Decimal, decimal.Conditions, error) {
			return ctx.Add(decimal.MustParse("0.00999"), decimal.MustParse("0"))
		}},
		{"0.00999-0", func() (decimal.Decimal, decimal.Conditions, error) {
			return ctx.Sub(decimal.MustParse("0.00999"), decimal.MustParse("0"))
		}},
		{"0.0999*0.1", func() (decimal.Decimal, decimal.Conditions, error) {
			return ctx.Mul(decimal.MustParse("0.0999"), decimal.MustParse("0.1"))
		}},
	} {
		got, conditions, err := tc.run()
		text, _ := got.Text()
		if err != nil || text != want || conditions != flags {
			t.Errorf("%s = %q, %b, %v; want %q, %b, nil", tc.name, text, conditions, err, want, flags)
		}
	}
}

// TestContextSubnormalRoundsOnceAtEtiny checks that subnormal results
// round once at Etiny. At p=3,
// Emin=-2 the Etiny quantum is 10^(Emin-(p-1)) = 10^-4, so a nonzero result
// below Emin rounds once at 1E-4 under the context mode, may keep fewer than
// three digits, and is an ordinary finite Decimal. Hand-derived vectors:
// 0.00123 = 12.3E-4 gives 0.0012 (Decreased); 0.00129 = 12.9E-4 gives 0.0013
// under TiesToEven and 0.0012 under TowardZero; 0.001250001 = 12.50001E-4
// gives 0.0013, where rounding first to three digits (0.00125) and then at
// Etiny would tie to 0.0012; the exact 0.0012 reports Subnormal alone.
func TestContextSubnormalRoundsOnceAtEtiny(t *testing.T) {
	t.Parallel()
	const inexact = decimal.Subnormal | decimal.Underflow | decimal.Inexact | decimal.Rounded
	for _, tc := range []struct {
		input, want string
		mode        decimal.RoundingMode
		conditions  decimal.Conditions
	}{
		{"0.00123", "0.0012", decimal.TiesToEven, inexact | decimal.Decreased},
		{"0.00129", "0.0013", decimal.TiesToEven, inexact | decimal.Increased},
		{"0.00129", "0.0012", decimal.TowardZero, inexact | decimal.Decreased},
		{"0.001250001", "0.0013", decimal.TiesToEven, inexact | decimal.Increased},
		{"0.0012", "0.0012", decimal.TiesToEven, decimal.Subnormal},
	} {
		ctx, err := decimal.NewContext(decimal.ContextConfig{Precision: 3, Rounding: tc.mode, Guards: &decimal.ExponentGuards{Emin: -2, Emax: 2}, Traps: 0})
		if err != nil {
			t.Fatal(err)
		}
		for _, op := range []struct {
			name string
			run  func(decimal.Decimal) (decimal.Decimal, decimal.Conditions, error)
		}{
			{"Mul", func(x decimal.Decimal) (decimal.Decimal, decimal.Conditions, error) {
				return ctx.Mul(x, decimal.One())
			}},
			{"Add", func(x decimal.Decimal) (decimal.Decimal, decimal.Conditions, error) {
				return ctx.Add(x, decimal.Zero())
			}},
			{"RoundToPrecision", func(x decimal.Decimal) (decimal.Decimal, decimal.Conditions, error) {
				return ctx.RoundToPrecision(x)
			}},
		} {
			got, conditions, err := op.run(decimal.MustParse(tc.input))
			text, textErr := got.Text()
			if err != nil || textErr != nil || text != tc.want || got.Exponent() != -4 || conditions != tc.conditions {
				t.Errorf("%s(%s) mode %v = %q e%d, %v, %v/%v; want %q e-4, %v", op.name, tc.input, tc.mode, text, got.Exponent(), conditions, err, textErr, tc.want, tc.conditions)
			}
		}
	}
}

// TestEngineRulesComposeFromCoreOperations checks that database engine
// rules compose from core operations and SQL scale domains stay out of the
// core: no engine-fidelity
// profile exists, so a caller applies an engine's result scale with a
// Context and Quantize, or a division rounded to the engine's exponent.
// Hand-derived vectors: SQL Server's decimal(38,6) quotient 1/3 = 0.333333;
// MySQL's division scale with div_precision_increment 4 gives 2/3 = 0.6667
// (half away from zero); PostgreSQL's 16383-digit dscale limit applied to
// 15E-16384 gives 2E-16383 under TiesToEven. The exported surface has no
// profile or engine identifier and Context has no exported field.
func TestEngineRulesComposeFromCoreOperations(t *testing.T) {
	t.Parallel()
	ctx38, err := decimal.NewContext(decimal.ContextConfig{Precision: 38, Rounding: decimal.TiesAwayFromZero, Guards: nil, Traps: 0})
	if err != nil {
		t.Fatal(err)
	}
	wide, _, err := ctx38.Div(decimal.MustParse("1"), decimal.MustParse("3"))
	if err != nil {
		t.Fatal(err)
	}
	sqlServer, _, err := wide.Quantize(-6, decimal.TiesAwayFromZero)
	if text, _ := sqlServer.Text(); err != nil || text != "0.333333" {
		t.Errorf("SQL Server decimal(38,6) 1/3 = %q, %v; want 0.333333", text, err)
	}
	mysql, conditions, err := decimal.MustNewContext(decimal.ContextConfig{Rounding: decimal.TiesAwayFromZero}).DivToExponent(decimal.MustParse("2"), decimal.MustParse("3"), -4)
	if text, _ := mysql.Text(); err != nil || text != "0.6667" || conditions != decimal.Inexact|decimal.Rounded|decimal.Increased {
		t.Errorf("MySQL 2/3 at scale 4 = %q, %v, %v; want 0.6667, Inexact|Rounded|Increased", text, conditions, err)
	}
	postgres, conditions, err := decimal.New(15, -16384).Quantize(-16383, decimal.TiesToEven)
	if err != nil || postgres.Exponent() != -16383 || !postgres.Equal(decimal.New(2, -16383)) || conditions != decimal.Inexact|decimal.Rounded|decimal.Increased {
		t.Errorf("PostgreSQL dscale 16383 of 15E-16384 = %v, %v, %v; want 2E-16383, Inexact|Rounded|Increased", postgres, conditions, err)
	}
	surface := parseExportedSurface(t)
	engine := regexp.MustCompile(`Profile|Dialect|Postgres|MySQL|SQLServer|Engine($|[A-Z])`)
	for name, want := range map[string]bool{
		"EngineProfile": true, "Decimal.WithEngine": true, "MySQLDivScale": true, "Decimal.Engineering": false, "EstimateEngineering": false, "Quantize": false,
	} {
		if engine.MatchString(name) != want {
			t.Fatalf("engine pattern on %s = %v, want %v", name, !want, want)
		}
	}
	for name := range surface.funcs {
		if engine.MatchString(name) {
			t.Errorf("exported function %s names an engine profile", name)
		}
	}
	for name := range surface.types {
		if engine.MatchString(name) {
			t.Errorf("exported type %s names an engine profile", name)
		}
	}
	contextType := reflect.TypeFor[decimal.Context]()
	for field := range contextType.Fields() {
		if field.IsExported() {
			t.Errorf("Context has exported field %s", field.Name)
		}
	}
}

// TestContextRoundingAgainstBigIntOracle compares guarded and unguarded
// context Add/Sub/Mul with an independent math/big implementation of the GDA
// rounding rules: round once at max(length-p, Etiny-exponent) digits, shift
// the exponent only when the rounded coefficient exceeds p digits, and raise
// Subnormal (plus Underflow when inexact) for tiny exact results. The
// direction bit is the sign of the oracle's rounded value minus the exact
// result. Overflowing results are outside this oracle and are skipped.
func TestContextRoundingAgainstBigIntOracle(t *testing.T) {
	t.Parallel()
	r := rand.New(rand.NewSource(20260929))
	modes := []decimal.RoundingMode{
		decimal.TiesToEven, decimal.TiesAwayFromZero, decimal.TiesTowardZero, decimal.TowardZero,
		decimal.AwayFromZero, decimal.TowardPositiveInfinity, decimal.TowardNegativeInfinity,
	}
	operand := func() (*big.Int, int64) {
		digits := 1 + r.Intn(12)
		coefficient := new(big.Int)
		switch r.Intn(3) {
		case 0: // runs of nines provoke carries through the retained digits
			coefficient.Sub(pow10Big(int64(digits)), big.NewInt(int64(r.Intn(3))))
		default:
			coefficient.Rand(r, pow10Big(int64(digits)))
		}
		if r.Intn(2) == 0 {
			coefficient.Neg(coefficient)
		}
		return coefficient, int64(r.Intn(21) - 14)
	}
	checked := 0
	for range 60_000 {
		p := int64(1 + r.Intn(8))
		mode := modes[r.Intn(len(modes))]
		guarded := r.Intn(4) != 0
		emin := int64(-r.Intn(8))
		emax := emin + 3 + int64(r.Intn(12))
		var guards *decimal.ExponentGuards
		if guarded {
			guards = &decimal.ExponentGuards{Emin: int32(emin), Emax: int32(emax)}
		}
		ctx, err := decimal.NewContext(decimal.ContextConfig{Precision: uint32(p), Rounding: mode, Guards: guards, Traps: 0})
		if err != nil {
			t.Fatal(err)
		}
		ac, ae := operand()
		bc, be := operand()
		a, b := decimal.MustParse(ac.String()+"E"+strconv.FormatInt(ae, 10)), decimal.MustParse(bc.String()+"E"+strconv.FormatInt(be, 10))
		var exact *big.Int
		var exponent int64
		var got decimal.Decimal
		var conditions decimal.Conditions
		switch op := r.Intn(3); op {
		case 0, 1:
			exponent = min(ae, be)
			x := new(big.Int).Mul(ac, pow10Big(ae-exponent))
			y := new(big.Int).Mul(bc, pow10Big(be-exponent))
			if op == 0 {
				exact = x.Add(x, y)
				got, conditions, err = ctx.Add(a, b)
			} else {
				exact = x.Sub(x, y)
				got, conditions, err = ctx.Sub(a, b)
			}
		default:
			exponent = ae + be
			exact = new(big.Int).Mul(ac, bc)
			got, conditions, err = ctx.Mul(a, b)
		}
		want, wantConditions, ok := oracleContextRound(exact, exponent, p, guarded, emin, emax, mode)
		if !ok {
			continue
		}
		checked++
		text, _ := got.Text()
		if err != nil || text != want || conditions != wantConditions {
			t.Fatalf("p=%d mode=%d guards=%v [%d,%d]: %s op %s = %q, %b, %v; oracle %q, %b",
				p, mode, guarded, emin, emax, a, b, text, conditions, err, want, wantConditions)
		}
	}
	if checked < 30_000 {
		t.Fatalf("oracle checked only %d cases", checked)
	}
}

func pow10Big(n int64) *big.Int { return new(big.Int).Exp(big.NewInt(10), big.NewInt(n), nil) }

func oracleContextRound(exact *big.Int, exponent, p int64, guarded bool, emin, emax int64, mode decimal.RoundingMode) (string, decimal.Conditions, bool) {
	negative := exact.Sign() < 0
	magnitude := new(big.Int).Abs(exact)
	if magnitude.Sign() == 0 {
		return decimal.MustParse("0E" + strconv.FormatInt(exponent, 10)).String(), 0, true
	}
	length := int64(len(magnitude.String()))
	adjusted := exponent + length - 1
	if guarded && adjusted > emax {
		return "", 0, false
	}
	cut := max(0, length-p)
	tiny := guarded && adjusted < emin
	if tiny {
		cut = max(cut, emin-(p-1)-exponent)
	}
	var conditions decimal.Conditions
	if cut > 0 {
		source, sourceExponent := new(big.Int).Set(magnitude), exponent
		quotient, remainder := new(big.Int).QuoRem(magnitude, pow10Big(cut), new(big.Int))
		half := new(big.Int).Mul(remainder, big.NewInt(2))
		tie := half.Cmp(pow10Big(cut))
		inexact := remainder.Sign() != 0
		odd := quotient.Bit(0) == 1
		var up bool
		switch mode {
		case decimal.TiesToEven:
			up = tie > 0 || tie == 0 && odd
		case decimal.TiesAwayFromZero:
			up = tie >= 0
		case decimal.TiesTowardZero:
			up = tie > 0
		case decimal.AwayFromZero:
			up = inexact
		case decimal.TowardPositiveInfinity:
			up = inexact && !negative
		case decimal.TowardNegativeInfinity:
			up = inexact && negative
		}
		if up {
			quotient.Add(quotient, big.NewInt(1))
		}
		magnitude, exponent = quotient, exponent+cut
		if int64(len(magnitude.String())) > p {
			magnitude.Quo(magnitude, big.NewInt(10))
			exponent++
		}
		conditions |= decimal.Rounded
		if inexact {
			conditions |= decimal.Inexact
		}
		if tiny && inexact {
			conditions |= decimal.Underflow
		}
		if inexact {
			// Scale the rounded magnitude back to the exact exponent; the sign
			// of the value difference is the magnitude difference's sign
			// flipped for negative results.
			rounded := new(big.Int).Mul(magnitude, pow10Big(exponent-sourceExponent))
			difference := rounded.Cmp(source)
			if negative {
				difference = -difference
			}
			if difference > 0 {
				conditions |= decimal.Increased
			} else {
				conditions |= decimal.Decreased
			}
		}
	}
	if tiny {
		conditions |= decimal.Subnormal
	}
	if magnitude.Sign() == 0 {
		return decimal.MustParse("0E" + strconv.FormatInt(exponent, 10)).String(), conditions, true
	}
	if guarded && exponent+int64(len(magnitude.String()))-1 > emax {
		return "", 0, false
	}
	text := magnitude.String() + "E" + strconv.FormatInt(exponent, 10)
	if negative {
		text = "-" + text
	}
	return decimal.MustParse(text).String(), conditions, true
}

// TestContextAddRemoteOperandIsSticky checks that, with a
// finite precision, an operand entirely below the rounding position only
// supplies a sticky digit, so an unbudgeted context Add must not do work
// proportional to the exponent gap, here 4e8.
func TestContextAddRemoteOperandIsSticky(t *testing.T) {
	var err error
	big, tiny := decimal.MustParse("1E+200000000"), decimal.MustParse("1E-200000000")
	start := time.Now()
	for _, tc := range []struct {
		mode      decimal.RoundingMode
		sub       bool
		want      string
		direction decimal.Conditions // sign of result − (1E+200000000 ± 1E-200000000).
	}{
		{decimal.TiesToEven, false, "1.000000000000000E+200000000", decimal.Decreased},
		{decimal.TowardPositiveInfinity, false, "1.000000000000001E+200000000", decimal.Increased},
		{decimal.TowardZero, true, "9.999999999999999E+199999999", decimal.Decreased},
		{decimal.TiesToEven, true, "1.000000000000000E+200000000", decimal.Increased},
	} {
		c, _ := decimal.NewContext(decimal.ContextConfig{Precision: 16, Rounding: tc.mode, Guards: nil, Traps: 0})
		var got decimal.Decimal
		var conditions decimal.Conditions
		if tc.sub {
			got, conditions, err = c.Sub(big, tiny)
		} else {
			got, conditions, err = c.Add(big, tiny)
		}
		if err != nil || got.String() != tc.want || conditions != decimal.Inexact|decimal.Rounded|tc.direction {
			t.Errorf("mode %v sub %v: %s, %v, %v; want %s", tc.mode, tc.sub, got, conditions, err, tc.want)
		}
	}
	if elapsed := time.Since(start); elapsed > 200*time.Millisecond {
		t.Fatalf("four remote-operand context additions took %v", elapsed)
	}
}

// TestContextBudgetCountsCarriedEtinyDigit pins the budget consequence of
// the subnormal carry: the correct subnormal carry keeps Etiny with one more coefficient
// digit, so a digit cap one below that length refuses.
func TestContextBudgetCountsCarriedEtinyDigit(t *testing.T) {
	t.Parallel()
	ctx, err := decimal.NewContext(decimal.ContextConfig{Precision: 34, Rounding: decimal.TiesAwayFromZero, Guards: &decimal.ExponentGuards{Emin: -17, Emax: 66}, Traps: 0})
	if err != nil {
		t.Fatal(err)
	}
	a, b := decimal.MustParse("999E-56"), decimal.MustParse("-99999999999999999999E-54")
	got, _, err := ctx.Add(a, b)
	if err != nil || got.String() != "-1.0000000000000000E-34" || got.Exponent() != -50 {
		t.Fatalf("unbudgeted = %s (exponent %d), %v", got, got.Exponent(), err)
	}
	if _, _, err := ctx.WithBudget(decimal.Budget{MaxDigits: 16}).Add(a, b); !errors.Is(err, decimal.ErrInsufficientStorage) {
		t.Fatalf("16-digit cap: %v, want ErrInsufficientStorage", err)
	}
	if _, _, err := ctx.WithBudget(decimal.Budget{MaxDigits: 17}).Add(a, b); err != nil {
		t.Fatalf("17-digit cap: %v", err)
	}
}

type outboundFixture struct {
	name, input, coefficient, want string
	exponent                       int32
	negative                       bool
	newMinInt64                    bool
}

func outboundFixtures(t *testing.T) []outboundFixture {
	t.Helper()
	return []outboundFixture{
		{name: "scale-2", input: "1.10", coefficient: "110", exponent: -2, want: "1.10"},
		{name: "zero-scale-2", input: "0.00", coefficient: "0", exponent: -2, want: "0.00"},
		{name: "zero-positive-exponent", input: "0E+2", coefficient: "0", exponent: 2, want: "0E+2"},
		{name: "negative-cohort", input: "-12.300", coefficient: "12300", exponent: -3, negative: true, want: "-12.300"},
		{name: "scientific", input: "1E-7", coefficient: "1", exponent: -7, want: "1E-7"},
		{name: "negative-zero", input: "-0.00", coefficient: "0", exponent: -2, want: "0.00"},
		{name: "min-int64", coefficient: "9223372036854775808", exponent: -2, negative: true, want: "-92233720368547758.08", newMinInt64: true},
		{name: "slow-integer", input: "1234567890123456789012345678901234567890", coefficient: "1234567890123456789012345678901234567890", exponent: 0, want: "1234567890123456789012345678901234567890"},
		{name: "slow-equal-different-cohort", input: "1.1" + strings.Repeat("0", 38), coefficient: "11" + strings.Repeat("0", 38), exponent: -39, want: "1.1" + strings.Repeat("0", 38)},
	}
}

func outboundValue(t *testing.T, f outboundFixture) decimal.Decimal {
	t.Helper()
	if f.newMinInt64 {
		return decimal.New(-1<<63, f.exponent)
	}
	d, err := decimal.Parse(f.input)
	if err != nil {
		t.Fatalf("Parse(%q): %v", f.input, err)
	}
	return d
}

// The expected rational comes from fixture coefficient/exponent fields, not
// Decimal.Parse, Text, String, or the methods under test.
func outboundRat(t *testing.T, f outboundFixture) *big.Rat {
	t.Helper()
	coefficient, ok := new(big.Int).SetString(f.coefficient, 10)
	if !ok {
		t.Fatalf("invalid fixture coefficient %q", f.coefficient)
	}
	if f.negative {
		coefficient.Neg(coefficient)
	}
	ten := big.NewInt(10)
	if f.exponent >= 0 {
		coefficient.Mul(coefficient, new(big.Int).Exp(ten, big.NewInt(int64(f.exponent)), nil))
		return new(big.Rat).SetInt(coefficient)
	}
	denominator := new(big.Int).Exp(ten, big.NewInt(-int64(f.exponent)), nil)
	return new(big.Rat).SetFrac(coefficient, denominator)
}

func TestInteropValuerCanonicalScaleAndKind(t *testing.T) {
	t.Parallel()
	for _, f := range outboundFixtures(t) {
		d := outboundValue(t, f)
		t.Run(f.name+"/kind", func(t *testing.T) {
			got, err := d.Value()
			if err != nil {
				t.Fatal(err)
			}
			if _, ok := got.(string); !ok {
				t.Fatalf("Value payload kind = %T, want string", got)
			}
		})
		t.Run(f.name+"/bytes", func(t *testing.T) {
			got, err := d.Value()
			if err != nil {
				t.Fatal(err)
			}
			if got != f.want {
				t.Fatalf("Value payload = %q, want %q", got, f.want)
			}
		})
		t.Run(f.name+"/numeric", func(t *testing.T) {
			got, err := d.Value()
			if err != nil {
				t.Fatal(err)
			}
			value, ok := got.(string)
			if !ok {
				t.Fatalf("Value payload kind = %T, want string", got)
			}
			actual, ok := new(big.Rat).SetString(value)
			if !ok || actual.Cmp(outboundRat(t, f)) != 0 {
				t.Fatalf("Value numeric = %q, want coefficient %s exponent %d", value, f.coefficient, f.exponent)
			}
		})
	}
}

func TestInteropTextMarshalerCanonicalBytes(t *testing.T) {
	t.Parallel()
	for _, f := range outboundFixtures(t) {
		d := outboundValue(t, f)
		t.Run(f.name+"/bytes", func(t *testing.T) {
			got, err := d.MarshalText()
			if err != nil {
				t.Fatal(err)
			}
			if string(got) != f.want {
				t.Fatalf("MarshalText bytes = %q, want %q", got, f.want)
			}
		})
		t.Run(f.name+"/numeric", func(t *testing.T) {
			got, err := d.MarshalText()
			if err != nil {
				t.Fatal(err)
			}
			actual, ok := new(big.Rat).SetString(string(got))
			if !ok || actual.Cmp(outboundRat(t, f)) != 0 {
				t.Fatalf("MarshalText numeric = %q, want coefficient %s exponent %d", got, f.coefficient, f.exponent)
			}
		})
		t.Run(f.name+"/owned-bytes", func(t *testing.T) {
			got, err := d.MarshalText()
			if err != nil {
				t.Fatal(err)
			}
			if len(got) == 0 {
				t.Fatal("MarshalText returned no bytes")
			}
			got[0] = '!'
			again, err := d.MarshalText()
			if err != nil || string(again) != f.want {
				t.Fatalf("MarshalText result aliases Decimal: %q, %v", again, err)
			}
		})
	}
}

func TestInteropReadInterfaceSets(t *testing.T) {
	t.Parallel()
	var _ driver.Valuer = decimal.Decimal{}
	var _ encoding.TextMarshaler = decimal.Decimal{}
	value := decimal.New(110, -2)
	var valuer driver.Valuer = value
	var marshaler encoding.TextMarshaler = value
	if got, err := valuer.Value(); err != nil || got != "1.10" {
		t.Fatalf("value receiver Valuer = %q, %v", got, err)
	}
	if got, err := marshaler.MarshalText(); err != nil || string(got) != "1.10" {
		t.Fatalf("value receiver TextMarshaler = %q, %v", got, err)
	}
}

// TestAppendTextMatchesMarshalText requires AppendText to append exactly the
// MarshalText bytes after an existing prefix, for inline, slow-band, zero
// and exponent-form values, without touching the prefix.
func TestAppendTextMatchesMarshalText(t *testing.T) {
	t.Parallel()
	for _, text := range []string{
		"0", "0E+5", "-1.10", "1E-12", "123456789012345678901234567890123456789",
		"340282366920938463463374607431768211456", "-" + strings.Repeat("9", 120) + "E-60",
		strings.Repeat("7", 90) + "E+7",
	} {
		d := decimal.MustParse(text)
		want, err := d.MarshalText()
		if err != nil {
			t.Fatal(err)
		}
		prefix := []byte("value=")
		got, err := d.AppendText(prefix)
		if err != nil || string(got) != "value="+string(want) || string(prefix) != "value=" {
			t.Fatalf("AppendText(%s) = %q, %v; want value=%s", text, got, err, want)
		}
	}
}

// TestConditionAndModeNames checks that conditions, rounding
// modes and trapped-condition errors name what happened.
func TestConditionAndModeNames(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		got  fmt.Stringer
		want string
	}{
		{decimal.Conditions(0), "0"},
		{decimal.Inexact, "Inexact"},
		{decimal.Inexact | decimal.Rounded | decimal.Subnormal, "Inexact|Rounded|Subnormal"},
		{decimal.Rounded | decimal.Underflow, "Rounded|Underflow"},
		{decimal.Conditions(1 << 15), "Conditions(0x8000)"},
		{decimal.Rounded | decimal.Conditions(1<<15), "Rounded|Conditions(0x8000)"},
		{decimal.TiesToEven, "TiesToEven"},
		{decimal.TowardNegativeInfinity, "TowardNegativeInfinity"},
		{decimal.Exact, "Exact"},
		{decimal.RoundingMode(99), "RoundingMode(99)"},
	} {
		if s := tc.got.String(); s != tc.want {
			t.Errorf("String() = %q, want %q", s, tc.want)
		}
	}
}

// TestConditionErrorNamesTrapped requires a trapped-condition error to name
// its conditions instead of a generic "decimal condition" message.
func TestConditionErrorNamesTrapped(t *testing.T) {
	t.Parallel()
	ctx, err := decimal.NewContext(decimal.ContextConfig{Precision: 2, Rounding: decimal.TiesToEven, Guards: nil, Traps: decimal.Inexact | decimal.Rounded})
	if err != nil {
		t.Fatal(err)
	}
	_, _, err = ctx.Add(decimal.MustParse("1.25"), decimal.Zero())
	if err == nil || err.Error() != "decimal: Context.Add: condition Inexact|Rounded" {
		t.Fatalf("trapped error = %v", err)
	}
	_, _, err = decimal.MustParse("1.25").Quantize(-1, decimal.Exact)
	if err == nil || err.Error() != "decimal: Quantize: condition Inexact" {
		t.Fatalf("Exact refusal error = %v", err)
	}
}

func TestZeroValueEqualityHashCohort(t *testing.T) {
	t.Parallel()
	var zero decimal.Decimal
	seed := maphash.MakeSeed()
	digest := func(value decimal.Decimal) uint64 {
		var h maphash.Hash
		h.SetSeed(seed)
		(decimal.Hasher{}).Hash(&h, value)
		return h.Sum64()
	}
	wantHash := digest(zero)
	for _, tc := range []struct{ input, text string }{
		{"0", "0"}, {"0.0", "0.0"}, {"0.00", "0.00"}, {"0E+9", "0E+9"}, {"-0", "0"},
	} {
		value := decimal.MustParse(tc.input)
		if !zero.Equal(value) || zero.Compare(value) != 0 || !(decimal.Hasher{}).Equal(zero, value) || digest(value) != wantHash {
			t.Fatalf("zero value disagrees with cohort %q", tc.input)
		}
		text, err := value.Text()
		if err != nil || text != tc.text || value.Reduce().String() != "0" {
			t.Fatalf("zero cohort %q emitted %q, error %v", tc.input, text, err)
		}
	}
	if zero.String() != "0" || zero.Reduce().String() != "0" {
		t.Fatal("zero value public methods are unusable")
	}
}

// TestZeroValueBehavesAsZero checks that the zero value is usable: an
// uninitialized Decimal, used without any initialization step in every
// operation and conversion family, gives the hand-derived results of the
// finite value 0 and exactly what decimal.Zero() and MustParse("0") give.
func TestZeroValueBehavesAsZero(t *testing.T) {
	t.Parallel()
	show := func(v any, err error) string {
		if d, ok := v.(decimal.Decimal); ok {
			v = d.String()
		}
		return fmt.Sprintf("%v|%v", v, err)
	}
	ops := []struct {
		name string
		run  func(decimal.Decimal) string
		want string
	}{
		{"String", func(z decimal.Decimal) string { return z.String() }, "0"},
		{"IsZero/Sign/Exponent/Digits", func(z decimal.Decimal) string {
			return fmt.Sprint(z.IsZero(), z.Sign(), z.Exponent(), z.CoefficientDigits())
		}, "true 0 0 1"},
		{"Add", func(z decimal.Decimal) string { return show(z.Add(decimal.MustParse("1.5"))) }, "1.5|<nil>"},
		{"Sub", func(z decimal.Decimal) string { return show(z.Sub(decimal.MustParse("1.5"))) }, "-1.5|<nil>"},
		{"Mul", func(z decimal.Decimal) string { return show(z.Mul(decimal.MustParse("1.5"))) }, "0.0|<nil>"},
		{"Div", func(z decimal.Decimal) string { return show(z.Div(decimal.MustParse("4"))) }, "0|<nil>"},
		{"Quantize", func(z decimal.Decimal) string {
			q, c, err := z.Quantize(-2, decimal.TiesToEven)
			return fmt.Sprintf("%s %d %v", q, c, err)
		}, "0.00 0 <nil>"},
		{"Neg/Abs/Reduce", func(z decimal.Decimal) string { return z.Neg().String() + z.Abs().String() + z.Reduce().String() }, "000"},
		{"Sqrt", func(z decimal.Decimal) string { return show(z.Sqrt()) }, "0|<nil>"},
		{"Pow0", func(z decimal.Decimal) string { return show(z.Pow(0)) }, "1|<nil>"},
		{"Int64", func(z decimal.Decimal) string { return show(z.Int64()) }, "0|<nil>"},
		{"Uint64", func(z decimal.Decimal) string { return show(z.Uint64()) }, "0|<nil>"},
		{"BigInt", func(z decimal.Decimal) string { return show(z.BigInt(nil)) }, "0|<nil>"},
		{"Rat", func(z decimal.Decimal) string { return show(z.Rat(nil)) }, "0/1|<nil>"},
		{"Float64", func(z decimal.Decimal) string { f, c := z.Float64(); return fmt.Sprint(f, c) }, "0 0"},
		{"Text", func(z decimal.Decimal) string { return show(z.Text()) }, "0|<nil>"},
		{"Fixed", func(z decimal.Decimal) string { return show(z.Fixed(2, decimal.TiesToEven)) }, "0.00|<nil>"},
		{"Engineering", func(z decimal.Decimal) string { return show(z.Engineering()) }, "0E+0|<nil>"},
		{"MarshalJSON", func(z decimal.Decimal) string { b, err := z.MarshalJSON(); return show(string(b), err) }, "0|<nil>"},
		{"Value", func(z decimal.Decimal) string { return show(z.Value()) }, "0|<nil>"},
		{"Compare/Equal", func(z decimal.Decimal) string {
			return fmt.Sprint(z.Compare(decimal.MustParse("0.00")), z.Equal(decimal.MustParse("0E+9")), z.Compare(decimal.One()))
		}, "0 true -1"},
	}
	var zero decimal.Decimal
	for _, op := range ops {
		for _, z := range []decimal.Decimal{zero, decimal.Zero(), decimal.MustParse("0")} {
			if got := op.run(z); got != op.want {
				t.Errorf("%s on zero = %q, want %q", op.name, got, op.want)
			}
		}
	}
	if _, err := zero.Pow(-1); !errors.Is(err, decimal.ErrDivisionByZero) {
		t.Errorf("zero value Pow(-1) error = %v, want ErrDivisionByZero", err)
	}
}

// TestConstructorsNeverPanic checks that constructors never panic on input
// values: every exported constructor except MustParse,
// including each budgeted and context form, fed non-finite
// floats, nil sources, an invalid mode, a nil byte order, empty and hostile
// bytes and 4,000 seeded random byte strings, returns a value or an error
// and never panics. Hand-derived identities pin the defined refusals, and a
// failed constructor returns the zero Decimal.
func TestConstructorsNeverPanic(t *testing.T) {
	t.Parallel()
	call := func(name string, run func() (decimal.Decimal, error), want error) {
		t.Helper()
		var d decimal.Decimal
		var err error
		func() {
			defer func() {
				if r := recover(); r != nil {
					t.Errorf("%s panicked: %v", name, r)
				}
			}()
			d, err = run()
		}()
		if want != nil && !errors.Is(err, want) {
			t.Errorf("%s error = %v, want %v", name, err, want)
		}
		if err != nil && !d.Equal(decimal.Decimal{}) || err != nil && d.Exponent() != 0 {
			t.Errorf("%s failed with a nonzero value %s", name, d)
		}
	}
	drop := func(d decimal.Decimal, _ decimal.Conditions, err error) (decimal.Decimal, error) { return d, err }
	badMode := decimal.RoundingMode(200)
	ctx := decimal.Decimal128()
	for _, f := range []float64{math.NaN(), math.Inf(1), math.Inf(-1)} {
		call("FromFloat64", func() (decimal.Decimal, error) { return decimal.FromFloat64(f) }, decimal.ErrConversionSyntax)
		call("FromFloat64Exact", func() (decimal.Decimal, error) { return decimal.FromFloat64Exact(f) }, decimal.ErrConversionSyntax)
		call("FromFloat64ToExponent", func() (decimal.Decimal, error) {
			return drop(decimal.MustNewContext(decimal.ContextConfig{Rounding: decimal.TiesToEven}).FromFloat64ToExponent(f, 0))
		}, decimal.ErrConversionSyntax)
		call("Context.FromFloat64ToExponent", func() (decimal.Decimal, error) {
			return drop(decimal.MustNewContext(decimal.ContextConfig{Rounding: decimal.TiesToEven, Budget: decimal.Budget{}}).FromFloat64ToExponent(f, 0))
		}, decimal.ErrConversionSyntax)
		call("Context.FromFloat64", func() (decimal.Decimal, error) { return drop(ctx.FromFloat64(f)) }, decimal.ErrConversionSyntax)
	}
	call("FromFloat64ToExponent bad mode", func() (decimal.Decimal, error) {
		_, err := decimal.NewContext(decimal.ContextConfig{Rounding: badMode})
		return decimal.Decimal{}, err
	}, decimal.ErrInvalidContext)
	call("FromBigInt nil", func() (decimal.Decimal, error) { return decimal.FromBigInt(nil) }, decimal.ErrConversionSyntax)
	call("Context.FromBigInt nil", func() (decimal.Decimal, error) {
		return decimal.BudgetContext(decimal.Budget{}).FromBigInt(nil)
	}, decimal.ErrConversionSyntax)
	call("FromRat nil", func() (decimal.Decimal, error) { return decimal.FromRat(nil) }, decimal.ErrConversionSyntax)
	call("FromRatWithContext at Context{} with a budget, nil", func() (decimal.Decimal, error) {
		res, _, resErr := (decimal.Context{}.WithBudget(decimal.Budget{})).FromRat(nil)
		return res, resErr
	}, decimal.ErrConversionSyntax)
	call("FromRatWithContext nil", func() (decimal.Decimal, error) { return drop(ctx.FromRat(nil)) }, decimal.ErrConversionSyntax)
	call("FromRatToExponent nil", func() (decimal.Decimal, error) {
		return drop(decimal.MustNewContext(decimal.ContextConfig{Rounding: decimal.TiesToEven}).FromRatToExponent(nil, 0))
	}, decimal.ErrConversionSyntax)
	call("FromRatToExponent bad mode", func() (decimal.Decimal, error) {
		_, err := decimal.NewContext(decimal.ContextConfig{Rounding: badMode})
		return decimal.Decimal{}, err
	}, decimal.ErrInvalidContext)
	call("FromRatWithContext with a budget, nil", func() (decimal.Decimal, error) {
		return drop(ctx.WithBudget(decimal.Budget{}).FromRat(nil))
	}, decimal.ErrConversionSyntax)
	call("FromRatToExponentWithBudget nil", func() (decimal.Decimal, error) {
		return drop(decimal.MustNewContext(decimal.ContextConfig{Rounding: decimal.TiesToEven, Budget: decimal.Budget{}}).FromRatToExponent(nil, 0))
	}, decimal.ErrConversionSyntax)
	call("Context.FromRatToExponent bad mode", func() (decimal.Decimal, error) {
		_, err := decimal.NewContext(decimal.ContextConfig{Rounding: badMode, Budget: decimal.Budget{}})
		return decimal.Decimal{}, err
	}, decimal.ErrInvalidContext)
	call("Context.NewTwosComplement nil order", func() (decimal.Decimal, error) {
		return decimal.BudgetContext(decimal.Budget{}).NewTwosComplement([]byte{1}, nil, 0)
	}, decimal.ErrInvalidOperation)
	call("ParseToExponent bad mode with budget", func() (decimal.Decimal, error) {
		_, err := decimal.NewContext(decimal.ContextConfig{Rounding: badMode, Budget: decimal.Budget{}})
		return decimal.Decimal{}, err
	}, decimal.ErrInvalidContext)
	call("NewTwosComplement nil bytes", func() (decimal.Decimal, error) { return decimal.NewTwosComplement(nil, binary.BigEndian, 0) }, decimal.ErrConversionSyntax)
	call("NewTwosComplement nil order", func() (decimal.Decimal, error) { return decimal.NewTwosComplement([]byte{1}, nil, 0) }, decimal.ErrInvalidOperation)
	call("Context.ParseJSON nil", func() (decimal.Decimal, error) { return decimal.BudgetContext(decimal.Budget{}).ParseJSON(nil) }, decimal.ErrConversionSyntax)
	call("ParseToExponent bad mode", func() (decimal.Decimal, error) {
		_, err := decimal.NewContext(decimal.ContextConfig{Rounding: badMode})
		return decimal.Decimal{}, err
	}, decimal.ErrInvalidContext)
	for _, n := range []struct {
		hi  int64
		lo  uint64
		exp int32
	}{{math.MinInt64, 0, math.MinInt32}, {-1, math.MaxUint64, math.MaxInt32}, {math.MaxInt64, math.MaxUint64, 0}} {
		call("NewInt128", func() (decimal.Decimal, error) { return decimal.NewInt128(n.hi, n.lo, n.exp), nil }, nil)
	}
	call("New extremes", func() (decimal.Decimal, error) { return decimal.New(math.MinInt64, math.MinInt32), nil }, nil)
	call("FromUint64 max", func() (decimal.Decimal, error) { return decimal.FromUint64(math.MaxUint64), nil }, nil)
	call("FromInt64 min", func() (decimal.Decimal, error) { return decimal.FromInt64(math.MinInt64), nil }, nil)
	call("Zero/One", func() (decimal.Decimal, error) { return decimal.Zero().Add(decimal.One()) }, nil)
	rng := rand.New(rand.NewSource(20260928))
	const alphabet = "0123456789+-.eE_ \"\\nNaIiFf\x00\xff\u00e9"
	for i := range 4000 {
		b := make([]byte, rng.Intn(64))
		for j := range b {
			if i%2 == 0 {
				b[j] = alphabet[rng.Intn(len(alphabet))]
			} else {
				b[j] = byte(rng.Intn(256))
			}
		}
		call("Parse", func() (decimal.Decimal, error) { return decimal.Parse(b) }, nil)
		call("Context.ParseJSON", func() (decimal.Decimal, error) { return decimal.BudgetContext(decimal.Budget{}).ParseJSON(b) }, nil)
		call("ParseContext", func() (decimal.Decimal, error) { return drop(decimal.ParseContext(ctx, b)) }, nil)
		call("ParseToExponent", func() (decimal.Decimal, error) {
			return drop(decimal.ParseToExponent(decimal.MustNewContext(decimal.ContextConfig{Rounding: decimal.TiesToEven}), b, -2))
		}, nil)
		call("NewTwosComplement", func() (decimal.Decimal, error) {
			return decimal.NewTwosComplement(b, binary.LittleEndian, int32(rng.Uint32()))
		}, nil)
		call("Context.NewTwosComplement", func() (decimal.Decimal, error) {
			return decimal.BudgetContext(decimal.Budget{MaxInputDigits: 40}).NewTwosComplement(b, binary.BigEndian, int32(rng.Uint32()))
		}, nil)
		call("ParseContext", func() (decimal.Decimal, error) {
			res, _, resErr := decimal.ParseContext(decimal.Context{}.WithBudget(decimal.Budget{MaxInputBytes: 32}), b)
			return res, resErr
		}, nil)
		call("ParseContext", func() (decimal.Decimal, error) {
			return drop(decimal.ParseContext(ctx.WithBudget(decimal.Budget{MaxInputBytes: 32}), b))
		}, nil)
		call("ParseToExponent", func() (decimal.Decimal, error) {
			return drop(decimal.ParseToExponent(decimal.MustNewContext(decimal.ContextConfig{Rounding: decimal.TowardZero, Budget: decimal.Budget{MaxInputBytes: 32, MaxDigits: 64}}), b, int32(rng.Uint32())))
		}, nil)
	}
}

// TestChainingSelectionIsErrorFreeGrowthIsChecked checks that chaining
// respects resource errors: the selection and no-growth methods
// return a bare Decimal, so a chain of them needs no per-step handling and
// yields the hand-derived value, while growth-capable aggregation returns
// (Decimal, error) and a checked resource refusal stays observable as
// Decimal{} with an ErrInsufficientStorage.
func TestChainingSelectionIsErrorFreeGrowthIsChecked(t *testing.T) {
	t.Parallel()
	var (
		_ func(decimal.Decimal) decimal.Decimal                           = decimal.Decimal.Neg
		_ func(decimal.Decimal) decimal.Decimal                           = decimal.Decimal.Abs
		_ func(decimal.Decimal) decimal.Decimal                           = decimal.Decimal.Reduce
		_ func(decimal.Decimal, decimal.Decimal) decimal.Decimal          = decimal.Decimal.Min
		_ func(decimal.Decimal, decimal.Decimal) decimal.Decimal          = decimal.Decimal.Max
		_ func(decimal.Decimal, decimal.Decimal) (decimal.Decimal, error) = decimal.Decimal.Add
		_ func(...decimal.Decimal) (decimal.Decimal, error)               = decimal.Sum
	)
	got := decimal.MustParse("-12.30").Neg().Abs().Max(decimal.MustParse("4.5")).Min(decimal.MustParse("100")).Reduce()
	if got.String() != "12.3" || got.Exponent() != -1 {
		t.Fatalf("selection chain = %s at exponent %d, want 12.3 at -1", got, got.Exponent())
	}
	nines, one := decimal.MustParse("999"), decimal.One()
	tight := decimal.Budget{MaxDigits: 3}
	for name, run := range map[string]func() (decimal.Decimal, error){
		"Context.Sum": func() (decimal.Decimal, error) {
			res, _, err := decimal.BudgetContext(tight).Sum(nines, one)
			return res, err
		},
		"Context.Add": func() (decimal.Decimal, error) {
			res, _, resErr := (decimal.Context{}.WithBudget(tight)).Add(nines, one)
			return res, resErr
		},
	} {
		d, err := run()
		var opErr *decimal.Error
		if !errors.Is(err, decimal.ErrInsufficientStorage) || !errors.As(err, &opErr) || opErr.Op != name ||
			!d.Equal(decimal.Decimal{}) || d.Exponent() != 0 {
			t.Errorf("%s(999, 1) at 3 digits = %s, %v; want Decimal{} and %s ErrInsufficientStorage", name, d, err, name)
		}
	}
	if sum, _, err := decimal.BudgetContext(decimal.Budget{MaxDigits: 4}).Sum(nines, one); err != nil || sum.String() != "1000" {
		t.Errorf("Context.Sum(999, 1) at 4 digits = %s, %v; want 1000", sum, err)
	}
}

// TestNonFiniteTextRefusedAtEveryCarrier checks that non-finite text is
// refused with a typed error at every boundary: NaN, Infinity, -Infinity, .nan and .inf (plus sign and case
// variants) through Parse (string and []byte), UnmarshalText (the raw-scalar
// contract a YAML decoder calls), database/sql Scan (string and []byte),
// quoted JSON (UnmarshalJSON and ParseJSONWithBudget) and bare JSON tokens
// return a Conversion-syntax error assertable through errors.Is; no value is
// constructed, and a receiver holding 7.5 keeps it.
func TestNonFiniteTextRefusedAtEveryCarrier(t *testing.T) {
	t.Parallel()
	specials := []string{"NaN", "Infinity", "-Infinity", ".nan", ".inf", "+Inf", "-inf", "nan", "sNaN", "-.inf"}
	for _, text := range specials {
		check := func(carrier string, got decimal.Decimal, err error) {
			t.Helper()
			var parseErr *decimal.Error
			if !errors.Is(err, decimal.ErrConversionSyntax) {
				t.Errorf("%s(%q) error = %v, want ErrConversionSyntax", carrier, text, err)
			}
			if errors.As(err, &parseErr) && parseErr.Condition != decimal.ConversionSyntax {
				t.Errorf("%s(%q) condition = %v, want ConversionSyntax", carrier, text, parseErr.Condition)
			}
			if got.String() != "7.5" && got.String() != "0" {
				t.Errorf("%s(%q) constructed %s", carrier, text, got)
			}
		}
		d, err := decimal.Parse(text)
		check("Parse string", d, err)
		d, err = decimal.Parse([]byte(text))
		check("Parse []byte", d, err)
		d, err = decimal.BudgetContext(decimal.Budget{}).ParseJSON([]byte(strconv.Quote(text)))
		check("ParseJSONWithBudget quoted", d, err)
		d, err = decimal.BudgetContext(decimal.Budget{}).ParseJSON([]byte(text))
		check("ParseJSONWithBudget bare", d, err)
		receivers := map[string]func(*decimal.Decimal) error{
			"UnmarshalText": func(r *decimal.Decimal) error { return r.UnmarshalText([]byte(text)) },
			"UnmarshalJSON": func(r *decimal.Decimal) error { return r.UnmarshalJSON([]byte(strconv.Quote(text))) },
			"Scan string":   func(r *decimal.Decimal) error { return r.Scan(text) },
			"Scan []byte":   func(r *decimal.Decimal) error { return r.Scan([]byte(text)) },
		}
		for carrier, run := range receivers {
			r := decimal.MustParse("7.5")
			err := run(&r)
			check(carrier, r, err)
			if r.String() != "7.5" || r.Exponent() != -1 {
				t.Errorf("%s(%q) changed the receiver to %s", carrier, text, r)
			}
		}
	}
}

// TestScanDriverStandInRefused checks that a foreign driver's
// coefficient/scale value needs an explicit wrapper and is not a text hook.
func TestScanDriverStandInRefused(t *testing.T) {
	t.Parallel()
	var d decimal.Decimal
	var e *decimal.Error
	if err := d.Scan(driverDecimal{Width: 3, Scale: 2, Value: big.NewInt(110)}); !errors.As(err, &e) || !strings.HasPrefix(e.Remedy, "unsupported source ") || strings.Contains(e.Remedy, ": ") {
		t.Fatalf("stand-in refusal: %v", err)
	}
	var wrapper driverDecimalScanner
	if err := wrapper.Scan(driverDecimal{Width: 3, Scale: 2, Value: big.NewInt(110)}); err != nil || wrapper.Decimal.String() != "1.10" {
		t.Fatalf("wrapper: %s %v", wrapper.Decimal, err)
	}
	if err := wrapper.Scan(driverDecimal{}); err == nil || wrapper.Decimal.String() != "1.10" {
		t.Fatal("nil coefficient must refuse atomically")
	}
	if err := wrapper.Scan(nil); err != nil || wrapper.Valid {
		t.Fatal("NULL wrapper", err)
	}
}

// ratOfText is the math/big reading of a decimal's canonical text: the
// independent oracle side of the exactness checks below.
func ratOfText(t *testing.T, d decimal.Decimal) *big.Rat {
	t.Helper()
	r, ok := new(big.Rat).SetString(d.String())
	if !ok {
		t.Fatalf("math/big cannot read %q", d.String())
	}
	return r
}

// terminates reports whether a reduced rational has a finite decimal
// expansion: its denominator has no prime factor other than 2 and 5.
func terminates(r *big.Rat) bool {
	den := new(big.Int).Set(r.Denom())
	for _, p := range []int64{2, 5} {
		q, m, bp := new(big.Int), new(big.Int), big.NewInt(p)
		for {
			q.QuoRem(den, bp, m)
			if m.Sign() != 0 {
				break
			}
			den.Set(q)
		}
	}
	return den.Cmp(big.NewInt(1)) == 0
}

// requireInexactRefusal checks the bare-form refusal: Decimal{} and a
// *Error for op trapping exactly Inexact, visible as ErrInexact.
func requireInexactRefusal(t *testing.T, op string, got decimal.Decimal, err error) {
	t.Helper()
	var ce *decimal.Error
	if !reflect.DeepEqual(got, decimal.Decimal{}) || !errors.Is(err, decimal.ErrInexact) || !errors.As(err, &ce) || ce.Code != 0 || ce.Op != op || ce.Condition != decimal.Inexact {
		t.Errorf("%s = %s, %v; want Decimal{} and a %s Error trapping Inexact", op, got, err, op)
	}
}

// TestBareFormsNeverRoundSilently checks that bare forms never round
// silently, over every bare public form whose
// exact result can fail to be a finite decimal: Div, Sqrt, Pow with a
// negative exponent, FromRat, Exp, Ln, Log10, PowDecimal, the twelve
// trigonometric and hyperbolic functions and Atan2 refuse an inexact result
// with Decimal{} and an Inexact Error, and return the exact value
// when it exists (hand-derived twins, so the refusal is not vacuous); the
// integer egress forms Int64, Uint64 and BigInt refuse a fraction with
// ErrNonIntegral instead of truncating. A seeded sweep checks Div, Pow(-n),
// FromRat and Sqrt against math/big: the bare form succeeds exactly when
// the rational result terminates (or, for Sqrt, is a rational square) and
// then equals it, and refuses otherwise, with both outcomes observed.
// Forms that take a rounding mode, precision, exponent or context carry
// their instruction; FromFloat64 is the named shortest-round-trip regime
// and FromFloat64Exact is always exact, so neither belongs to the set.
func TestBareFormsNeverRoundSilently(t *testing.T) {
	t.Parallel()
	d := decimal.MustParse[string]
	half, two, three := d("0.5"), d("2"), d("3")
	type unary = func(decimal.Decimal) (decimal.Decimal, error)
	exactCtx := decimal.ExactContext()
	wrapCtx := func(fn func(decimal.Context, decimal.Decimal) (decimal.Decimal, decimal.Conditions, error)) unary {
		return func(x decimal.Decimal) (decimal.Decimal, error) {
			res, _, err := fn(exactCtx, x)
			return res, err
		}
	}
	for _, tc := range []struct {
		op             string
		f              unary
		inexact, exact decimal.Decimal
		want           string
	}{
		{"Div", func(x decimal.Decimal) (decimal.Decimal, error) { return decimal.One().Div(x) }, three, d("8"), "0.125"},
		{"Sqrt", decimal.Decimal.Sqrt, two, d("2.25"), "1.5"},
		{"Pow", func(x decimal.Decimal) (decimal.Decimal, error) { return x.Pow(-3) }, three, two, "0.125"},
		{"Context.Exp", wrapCtx(decimal.Context.Exp), half, decimal.Zero(), "1"},
		{"Context.Ln", wrapCtx(decimal.Context.Ln), two, decimal.One(), "0"},
		{"Context.Log10", wrapCtx(decimal.Context.Log10), two, d("0.001"), "-3"},
		{"Context.PowDecimal", func(x decimal.Decimal) (decimal.Decimal, error) {
			res, _, err := exactCtx.PowDecimal(x, half)
			return res, err
		}, two, d("4"), "2"},
		{"Context.Sin", wrapCtx(decimal.Context.Sin), half, decimal.Zero(), "0"},
		{"Context.Cos", wrapCtx(decimal.Context.Cos), half, decimal.Zero(), "1"},
		{"Context.Tan", wrapCtx(decimal.Context.Tan), half, decimal.Zero(), "0"},
		{"Context.Asin", wrapCtx(decimal.Context.Asin), half, decimal.Zero(), "0"},
		{"Context.Acos", wrapCtx(decimal.Context.Acos), half, decimal.One(), "0"},
		{"Context.Atan", wrapCtx(decimal.Context.Atan), half, decimal.Zero(), "0"},
		{"Context.Sinh", wrapCtx(decimal.Context.Sinh), half, decimal.Zero(), "0"},
		{"Context.Cosh", wrapCtx(decimal.Context.Cosh), half, decimal.Zero(), "1"},
		{"Context.Tanh", wrapCtx(decimal.Context.Tanh), half, decimal.Zero(), "0"},
		{"Context.Asinh", wrapCtx(decimal.Context.Asinh), half, decimal.Zero(), "0"},
		{"Context.Acosh", wrapCtx(decimal.Context.Acosh), d("1.5"), decimal.One(), "0"},
		{"Context.Atanh", wrapCtx(decimal.Context.Atanh), half, decimal.Zero(), "0"},
		{"Context.Atan2", func(y decimal.Decimal) (decimal.Decimal, error) {
			res, _, err := exactCtx.Atan2(y, decimal.One())
			return res, err
		}, half, decimal.Zero(), "0"},
	} {
		got, err := tc.f(tc.inexact)
		requireInexactRefusal(t, tc.op, got, err)
		if got, err := tc.f(tc.exact); err != nil || got.String() != tc.want {
			t.Errorf("%s(%s) = %s, %v; want the exact %s", tc.op, tc.exact, got, err, tc.want)
		}
	}
	got, err := decimal.FromRat(big.NewRat(1, 3))
	requireInexactRefusal(t, "FromRat", got, err)
	for _, tc := range []struct {
		op   string
		call func() error
	}{
		{"Int64", func() error { _, err := half.Int64(); return err }},
		{"Uint64", func() error { _, err := half.Uint64(); return err }},
		{"BigInt", func() error { _, err := d("-7.5").BigInt(nil); return err }},
	} {
		var oe *decimal.Error
		if err := tc.call(); !errors.Is(err, decimal.ErrNonIntegral) || !errors.As(err, &oe) || oe.Op != tc.op {
			t.Errorf("%s of a fraction: %v; want a %s ErrNonIntegral refusal, not a truncation", tc.op, err, tc.op)
		}
	}

	rng := rand.New(rand.NewSource(20260929))
	factors := []int64{1, 2, 3, 4, 5, 7, 8, 10, 11, 16, 25, 40, 49, 125, 3 * 5, 9}
	pick := func() *big.Int {
		v := big.NewInt(1 + rng.Int63n(9))
		for range rng.Intn(4) {
			v.Mul(v, big.NewInt(factors[rng.Intn(len(factors))]))
		}
		return v
	}
	cohorts := map[string][2]int{}
	check := func(op string, got decimal.Decimal, err error, want *big.Rat, representable bool) {
		t.Helper()
		c := cohorts[op]
		if representable {
			c[0]++
		} else {
			c[1]++
		}
		cohorts[op] = c
		if !representable {
			requireInexactRefusal(t, op, got, err)
			return
		}
		if err != nil || ratOfText(t, got).Cmp(want) != 0 {
			t.Errorf("%s = %s, %v; want the exact %s", op, got, err, want.RatString())
		}
	}
	for range 400 {
		num, den := pick(), pick()
		if rng.Intn(2) == 0 {
			num.Neg(num)
		}
		q := new(big.Rat).SetFrac(num, den)
		x, y := decimal.MustParse(num.String()), decimal.MustParse(den.String())
		got, err := x.Div(y)
		check("Div", got, err, q, terminates(q))
		got, err = decimal.FromRat(q)
		check("FromRat", got, err, q, terminates(q))

		base := decimal.MustParse(new(big.Rat).SetFrac(num, big.NewInt(int64(1+rng.Intn(3))*10)).FloatString(3))
		n := int32(1 + rng.Intn(4))
		br := ratOfText(t, base)
		want := new(big.Rat).SetInt64(1)
		for range n {
			want.Mul(want, br)
		}
		if want.Sign() != 0 {
			want.Inv(want)
		}
		got, err = base.Pow(-n)
		check("Pow", got, err, want, base.IsZero() || terminates(want))

		sq := new(big.Rat).Abs(q)
		if rng.Intn(2) == 0 {
			sq.Mul(sq, sq)
		}
		if !terminates(sq) {
			continue
		}
		root := decimal.MustParse(sq.FloatString(40)).Reduce()
		if ratOfText(t, root).Cmp(sq) != 0 {
			t.Fatalf("radicand %s lost digits in its 40-place text", sq.RatString())
		}
		rn, rd := new(big.Int).Sqrt(sq.Num()), new(big.Int).Sqrt(sq.Denom())
		isSquare := new(big.Int).Mul(rn, rn).Cmp(sq.Num()) == 0 && new(big.Int).Mul(rd, rd).Cmp(sq.Denom()) == 0
		got, err = root.Sqrt()
		check("Sqrt", got, err, new(big.Rat).SetFrac(rn, rd), isSquare)
	}
	for _, op := range []string{"Div", "FromRat", "Pow", "Sqrt"} {
		if c := cohorts[op]; c[0] < 20 || c[1] < 20 {
			t.Errorf("%s sweep saw %d exact and %d refused results; want both cohorts populated", op, c[0], c[1])
		}
	}
	t.Logf("cohorts (exact, refused): %v", cohorts)
}

// TestMathBigBoundaryConversionsAreExact checks boundary conversions:
// every crossing of the
// math/big boundary is exact or refuses, and shares no storage. Seeded
// big.Int values up to 4000 bits enter through FromBigInt and Scan with
// math/big's own decimal text and leave through BigInt equal to the source;
// terminating big.Rat values enter through FromRat and Scan equal to the
// source and leave through Rat equal to math/big's reading of the decimal
// text, while a non-terminating one refuses with Inexact; finite big.Float
// values cross only through their exact big.Rat (always terminating) and
// equal it, and Scan refuses a *big.Float as an unsupported source
// instead of rounding it. Mutating a source after entry or a result after
// exit never changes the Decimal (no carrier coupling).
func TestMathBigBoundaryConversionsAreExact(t *testing.T) {
	t.Parallel()
	rng := rand.New(rand.NewSource(4))
	for i := range 300 {
		x := new(big.Int).Rand(rng, new(big.Int).Lsh(big.NewInt(1), uint(1+rng.Intn(4000))))
		if i%2 == 1 {
			x.Neg(x)
		}
		want := x.String()
		got, err := decimal.FromBigInt(x)
		if err != nil || got.String() != want || got.Exponent() != 0 {
			t.Fatalf("FromBigInt(%s) = %s, %v", want, got, err)
		}
		var scanned decimal.Decimal
		if err := scanned.Scan(x); err != nil || !scanned.Equal(got) {
			t.Fatalf("Scan(*big.Int %s) = %s, %v", want, scanned, err)
		}
		x.Add(x, big.NewInt(1))
		back, err := got.BigInt(nil)
		if err != nil || back.String() != want || got.String() != want {
			t.Fatalf("BigInt round trip of %s = %v, %v; decimal now %s", want, back, err, got)
		}
		back.SetInt64(7)
		if got.String() != want {
			t.Fatalf("mutating the BigInt result changed the Decimal to %s", got)
		}
	}
	if b, err := decimal.MustParse("-12E+3").BigInt(nil); err != nil || b.Cmp(big.NewInt(-12000)) != 0 {
		t.Errorf("BigInt(-12E+3) = %v, %v; want -12000", b, err)
	}

	for i := range 300 {
		num := new(big.Int).Rand(rng, new(big.Int).Lsh(big.NewInt(1), uint(1+rng.Intn(300))))
		if i%3 == 0 {
			num.Neg(num)
		}
		den := new(big.Int).Exp(big.NewInt(2), big.NewInt(int64(rng.Intn(80))), nil)
		den.Mul(den, new(big.Int).Exp(big.NewInt(5), big.NewInt(int64(rng.Intn(80))), nil))
		r := new(big.Rat).SetFrac(num, den)
		src := new(big.Rat).Set(r)
		got, err := decimal.FromRat(src)
		if err != nil || ratOfText(t, got).Cmp(r) != 0 {
			t.Fatalf("FromRat(%s) = %s, %v", r.RatString(), got, err)
		}
		var scanned decimal.Decimal
		if err := scanned.Scan(src); err != nil || !scanned.Equal(got) {
			t.Fatalf("Scan(*big.Rat %s) = %s, %v", r.RatString(), scanned, err)
		}
		text := got.String()
		src.SetInt64(3)
		out, err := got.Rat(nil)
		if err != nil || out.Cmp(r) != 0 || got.String() != text {
			t.Fatalf("Rat of %s = %v, %v; decimal now %s", text, out, err, got)
		}
		out.SetInt64(9)
		if got.String() != text {
			t.Fatalf("mutating the Rat result changed the Decimal to %s", got)
		}
	}
	var scanned decimal.Decimal
	requireInexactRefusal(t, "Scan", scanned, scanned.Scan(big.NewRat(2, 7)))

	for range 300 {
		f := new(big.Float).SetPrec(uint(1 + rng.Intn(500)))
		f.SetMantExp(big.NewFloat(rng.NormFloat64()), rng.Intn(400)-200)
		r, acc := f.Rat(nil)
		if acc != big.Exact {
			t.Fatalf("math/big.Float.Rat of %s was not exact", f.Text('g', -1))
		}
		got, err := decimal.FromRat(r)
		if err != nil || ratOfText(t, got).Cmp(r) != 0 {
			t.Fatalf("FromRat(Float %s) = %s, %v", f.Text('g', -1), got, err)
		}
		var target decimal.Decimal
		var unsupported *decimal.Error
		if err := target.Scan(f); !errors.As(err, &unsupported) || !strings.HasPrefix(unsupported.Remedy, "unsupported source *big.Float") || !target.IsZero() {
			t.Fatalf("Scan(*big.Float %s) = %s, %v; want an unsupported-source refusal", f.Text('g', -1), target, err)
		}
	}
}
