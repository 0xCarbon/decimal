// SPDX-License-Identifier: Apache-2.0

package decimal

import (
	"errors"
	"fmt"
	"math"
	"math/big"
	"math/bits"
	"math/rand/v2"
	"strings"
	"testing"

	"github.com/0xCarbon/decimal/core/cost"
)

// sumOperands draws k signed operands: mostly short inline coefficients,
// some past 2^128 (limb-held), with exponents spread by up to gap places.
func sumOperands(r *rand.Rand, k int, gap int) []Decimal {
	values := make([]Decimal, k)
	for i := range values {
		digits := 1 + r.IntN(8)
		switch r.IntN(10) {
		case 0:
			digits = 39 + r.IntN(60)
		case 1:
			digits = 20 + r.IntN(19)
		case 2:
			values[i] = zeroDecimal(int32(r.IntN(gap+1) - gap/2))
			continue
		}
		text := make([]byte, digits)
		for j := range text {
			text[j] = byte('0' + r.IntN(10))
		}
		text[0] = byte('1' + r.IntN(9))
		v := MustParse(fmt.Sprintf("%sE%d", text, r.IntN(gap+1)-gap/2))
		if r.IntN(2) == 0 {
			v = v.Neg()
		}
		values[i] = v
	}
	return values
}

// sumOracle is the math/big exact sum and the fold's exponent (the
// smallest operand exponent); the empty sum is zero at 0.
func sumOracle(t *testing.T, values []Decimal) (*big.Rat, int32) {
	t.Helper()
	total := new(big.Rat)
	if len(values) == 0 {
		return total, 0
	}
	exponent := values[0].exponent()
	for _, v := range values {
		total.Add(total, divRat(t, v))
		exponent = min(exponent, v.exponent())
	}
	return total, exponent
}

// TestSumAgainstRationalOracle checks the variadic Sum: the exact
// fold of Add at the smallest operand exponent, with no conditions, equal
// to the math/big sum and to the left fold of Add in value, exponent and
// sign, over inline, limb-held, zero, cancelling and far-apart operands.
func TestSumAgainstRationalOracle(t *testing.T) {
	t.Parallel()
	r := rand.New(rand.NewPCG(53, 11))
	for range 4000 {
		values := sumOperands(r, r.IntN(40), []int{0, 6, 19, 40, 200}[r.IntN(5)])
		got, err := Sum(values...)
		if err != nil {
			t.Fatal(err)
		}
		want, exponent := sumOracle(t, values)
		if divRat(t, got).Cmp(want) != 0 || got.exponent() != exponent {
			t.Fatalf("Sum(%v) = %s, want %s at exponent %d", values, got, want.RatString(), exponent)
		}
		var fold Decimal
		if len(values) > 0 {
			fold = values[0]
			for _, v := range values[1:] {
				if fold, err = fold.Add(v); err != nil {
					t.Fatal(err)
				}
			}
		}
		if !got.Equal(fold) || got.exponent() != fold.exponent() || got.negative() != fold.negative() {
			t.Fatalf("Sum(%v) = %s, fold of Add %s", values, got, fold)
		}
	}
}

// TestSumInlineMatchesLimbs pins the 256-bit inline fast path to the limb
// path it may replace (fast paths never own semantics), over
// random inline operands within 19 exponent places, with a guard that
// results past 2^128 and exact cancellation are exercised.
func TestSumInlineMatchesLimbs(t *testing.T) {
	t.Parallel()
	r := rand.New(rand.NewPCG(53, 12))
	var wide, cancelled int
	for range 20000 {
		k := 1 + r.IntN(30)
		values := make([]Decimal, k)
		for i := range values {
			digits := 1 + r.IntN(38)
			text := make([]byte, digits)
			for j := range text {
				text[j] = byte('0' + r.IntN(10))
			}
			values[i] = MustParse(fmt.Sprintf("%sE%d", text, r.IntN(20)))
			if r.IntN(2) == 0 {
				values[i] = values[i].Neg()
			}
		}
		if r.IntN(10) == 0 {
			values = append(values, values...)
			for i := k; i < len(values); i++ {
				values[i] = values[i].Neg()
			}
		}
		p, ok := sumScan(values)
		if !ok || !p.inline {
			t.Fatalf("plan %+v for inline operands", p)
		}
		inline := sumInline(values, p.shape.MinExponent)
		general, err := sumLimbs(values, p, limits{}, "Sum")
		if err != nil || !inline.Equal(general) || inline.exponent() != general.exponent() || inline.negative() != general.negative() || (inline.slow == nil) != (general.slow == nil) {
			t.Fatalf("inline %s (%v), limbs %s (%v)", inline, inline.slow == nil, general, err)
		}
		if inline.slow != nil {
			wide++
		}
		if inline.isZero() && p.shape.Nonzero {
			cancelled++
		}
	}
	// Coefficients of 2^128 − 1 at offset 19 carry into the top accumulator
	// word.
	top := inlineDecimal(uint128{^uint64(0), ^uint64(0)}, 19, false)
	for _, values := range [][]Decimal{
		{top, top, New(1, 0)},
		{top, top, top, top, top, top, top, top, New(-1, 0)},
		{top.Neg(), top.Neg(), top, New(3, 5)},
		// 2·(2^128−1)·10^19 − c·10^19 = 2^192 + r with r < 2^64: words
		// {r, 0, 0, 1}, the top word set while the third is zero (a zero
		// at exponent 0 puts emin, and so the scale, at 10^19).
		{top, top, MustParse("-52854560303208850543170272542769781299E+19"), New(0, 0)},
	} {
		p, _ := sumScan(values)
		inline := sumInline(values, p.shape.MinExponent)
		general, err := sumLimbs(values, p, limits{}, "Sum")
		want, _ := sumOracle(t, values)
		if err != nil || !inline.Equal(general) || divRat(t, inline).Cmp(want) != 0 {
			t.Fatalf("top-word carry: inline %s, limbs %s (%v), want %s", inline, general, err, want.RatString())
		}
	}
	if wide < 100 || cancelled < 100 {
		t.Fatalf("vacuous: %d results past 2^128, %d cancellations", wide, cancelled)
	}
}

// TestSumEdges pins Sum's edges: the empty sum is 0E0, all-zero operands
// give zero at the smallest exponent, exact cancellation gives unsigned
// zero at that exponent, and the result keeps the largest scale.
func TestSumEdges(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		values []string
		want   string
	}{
		{nil, "0"},
		{[]string{"0E-3", "0E+2"}, "0.000"},
		{[]string{"1.5", "-1.50"}, "0.00"},
		{[]string{"-2", "1"}, "-1"},
		{[]string{"1.10", "2.2", "3"}, "6.30"},
		{[]string{"1E+10", "1E-10"}, "10000000000.0000000001"},
	} {
		values := make([]Decimal, len(tc.values))
		for i, s := range tc.values {
			values[i] = MustParse(s)
		}
		got, err := Sum(values...)
		if err != nil || got.String() != tc.want || got.IsZero() && got.negative() {
			t.Fatalf("Sum(%v) = %s (%v), want %s", tc.values, got, err, tc.want)
		}
	}
}

// TestSumBudget checks the Sum tariff: the smallest admitting
// work cap is k + Σdᵢ + 2·t(L), the smallest admitting digit cap is the
// envelope L = amax − emin + 1 + ⌈log10 k⌉ (refused before anything is
// allocated), and a far-apart operand makes the envelope, and so the
// charge, grow as the exact result does.
func TestSumBudget(t *testing.T) {
	for _, tc := range [][]string{
		{"7.25"},
		{"1", "2", "3", "4", "5", "6", "7", "8", "9", "10"},
		{"1.5", "2.25", "-3"},
		{"99", "1"},
		{"9", "9", "9", "9", "9", "9", "9", "9", "9", "9", "9"},
		{strings.Repeat("9", 60), "1E-5", "-7"},
		{"1E+300", "1E-300"},
	} {
		values := make([]Decimal, len(tc))
		var digits uint64
		for i, s := range tc {
			values[i] = MustParse(s)
			digits += values[i].CoefficientDigits()
		}
		want, err := Sum(values...)
		if err != nil {
			t.Fatal(err)
		}
		// The envelope from the definition, independently of sumScan:
		// amax − emin + 1 + ⌈log10 k⌉.
		emin, amax := values[0].exponent(), int64(math.MinInt64)
		for _, v := range values {
			emin = min(emin, v.exponent())
			amax = max(amax, int64(v.exponent())+int64(v.CoefficientDigits())-1)
		}
		carries := uint64(len(fmt.Sprint(len(values) - 1)))
		if len(values) == 1 {
			carries = 0
		}
		envelope := uint64(amax-int64(emin)+1) + carries
		p := sumPlan{envelope: envelope}
		_, isInline := sumInlineSinglePass(values)
		work := smallestAdmitting(1<<40, func(w uint64) bool {
			_, _, err := BudgetContext(Budget{MaxWork: w}).Sum(values...)
			return err == nil
		})
		expectWork := uint64(len(values)) + digits + 2*(1+(p.envelope-1)/9)
		if isInline {
			expectWork = uint64(len(values))
		}
		if work != expectWork {
			t.Fatalf("Sum(%v): smallest admitting work %d, want %d", tc, work, expectWork)
		}
		cap := smallestAdmitting(1<<20, func(n uint64) bool {
			_, _, err := BudgetContext(Budget{MaxDigits: n}).Sum(values...)
			return err == nil
		})
		expectCap := p.envelope
		if isInline {
			expectCap = want.CoefficientDigits()
		}
		if cap != expectCap {
			t.Fatalf("Sum(%v): smallest admitting digit cap %d, want %d", tc, cap, expectCap)
		}
		got, _, err := BudgetContext(Budget{MaxDigits: cap, MaxWork: work}).Sum(values...)
		if err != nil || !got.Equal(want) || got.exponent() != want.exponent() {
			t.Fatalf("Sum(%v) budgeted %s (%v), want %s", tc, got, err, want)
		}
		if cap > 1 {
			if heap := coldAllocatedWithin(func() {
				_, _, _ = BudgetContext(Budget{MaxDigits: cap - 1}).Sum(values...)
			}, 256); heap > 256 {
				t.Fatalf("Sum(%v): digit refusal allocated %d bytes", tc, heap)
			}
		}
	}
	if _, _, err := BudgetContext(Budget{MaxWork: 2}).Sum(MustParse("1"), MustParse("2"), MustParse("3")); !errors.Is(err, ErrInsufficientStorage) {
		t.Fatalf("header precharge: %v", err)
	}
}

// TestSumAllocations pins the allocation class of Sum: inline
// operands with an inline result allocate nothing, and a limb-held result
// of at most 81 digits costs one allocation.
func TestSumAllocations(t *testing.T) {
	small := []Decimal{MustParse("1.25"), MustParse("-3.5"), MustParse("100")}
	if n := testing.AllocsPerRun(100, func() { _, _ = Sum(small...) }); n != 0 {
		t.Fatalf("inline Sum: %v allocations", n)
	}
	mixed1k := make([]Decimal, 1000)
	for i := range mixed1k {
		v := int64(i*997 + 1)
		if i%3 == 0 {
			v = -v
		}
		mixed1k[i] = New(v, -int32(i%4))
	}
	if n := testing.AllocsPerRun(50, func() { _, _ = Sum(mixed1k...) }); n != 0 {
		t.Fatalf("mixed-scale Sum(1000): %v allocations, want 0", n)
	}
	wantSlow := float64(1)
	if slowHolderBytes != 0 {
		wantSlow = 2
	}
	wide := []Decimal{MustParse(strings.Repeat("9", 38)), MustParse(strings.Repeat("9", 38)), MustParse("1E-30")}
	if n := testing.AllocsPerRun(100, func() { _, _ = Sum(wide...) }); n != wantSlow {
		t.Fatalf("limb-held Sum: %v allocations, want %v", n, wantSlow)
	}
}

// TestSumEstimateMatchesPhysicalAdmission pins that EstimateSum
// and Sum share one scratch plan, so on 32-bit targets, where 2·(t(L)+1)
// limbs for an envelope of four billion digits exceed the addressable
// window, both refuse; on 64-bit targets the plan is admitted by both.
func TestSumEstimateMatchesPhysicalAdmission(t *testing.T) {
	t.Parallel()
	values := []Decimal{New(1, 2_000_000_000), New(1, -2_000_000_000)}
	p, _ := sumScan(values)
	_, _, planErr := sumScratch(p.envelope, "Sum")
	_, estimateErr := cost.EstimateSum(ShapeOfSum(values...))
	if (planErr == nil) != (estimateErr == nil) {
		t.Fatalf("plan %v, estimate %v", planErr, estimateErr)
	}
	if bits.UintSize == 32 {
		if !errors.Is(estimateErr, ErrInsufficientStorage) {
			t.Fatalf("32-bit estimate admitted a four-billion-digit envelope")
		}
		if _, err := Sum(values...); !errors.Is(err, ErrInsufficientStorage) {
			t.Fatalf("32-bit Sum: %v", err)
		}
	}
}

// TestSumInlineSinglePassMatchesLimbs pins sumInlineSinglePass against
// sumLimbs and math/big across dynamic minimum-exponent decreases, negative
// running accumulators, rescaling under negative accumulators, exact
// cancellation, >128-bit sums and the 19-digit exponent window boundary.
func TestSumInlineSinglePassMatchesLimbs(t *testing.T) {
	t.Parallel()
	r := rand.New(rand.NewPCG(20261206, 5))
	var served, deferred, rescaledNeg, wide, cancelled int
	for i := range 8000 {
		k := 1 + r.IntN(24)
		base := int32(r.IntN(41) - 20)
		span := int32(20)
		if i%10 == 0 {
			span = 25 // cross the 19-digit deferral boundary
		}
		values := make([]Decimal, k)
		for j := range values {
			var w uint128
			switch r.IntN(4) {
			case 0:
				w = uint128{r.Uint64(), r.Uint64()}
			case 1:
				w = uint128{r.Uint64(), 0}
			case 2:
				w = uint128{uint64(r.IntN(100000)), 0}
			}
			// Bias exponents downward over the slice to force repeated accumulator rescaling.
			e := base + int32(r.IntN(int(span)))
			if j > 0 && i%3 == 0 {
				e = values[j-1].exponent() - int32(r.IntN(3))
			}
			values[j] = inlineDecimal(w, e, r.IntN(2) == 0)
		}
		if i%8 == 0 {
			// Exact cancellation after mixed signs and exponent drops.
			orig := len(values)
			values = append(values, values...)
			for j := orig; j < len(values); j++ {
				values[j] = values[j].Neg()
			}
		}
		got, ok := sumInlineSinglePass(values)
		p, scanOK := sumScan(values)
		if !scanOK {
			continue
		}
		if ok != p.inline {
			t.Fatalf("i=%d: sumInlineSinglePass ok=%v, sumScan.inline=%v", i, ok, p.inline)
		}
		if !ok {
			deferred++
			continue
		}
		served++
		general, err := sumLimbs(values, p, limits{}, "Sum")
		if err != nil || !got.Equal(general) || got.exponent() != general.exponent() || got.negative() != general.negative() || (got.slow == nil) != (general.slow == nil) {
			t.Fatalf("i=%d: singlePass %s (exp %d neg=%v), limbs %s (exp %d neg=%v err=%v)",
				i, got, got.exponent(), got.negative(), general, general.exponent(), general.negative(), err)
		}
		if got.slow != nil {
			wide++
		}
		if got.isZero() && p.shape.Nonzero {
			cancelled++
		}
		if len(values) >= 2 && values[0].negative() && values[len(values)-1].exponent() < values[0].exponent() {
			rescaledNeg++
		}
	}
	if served < 5000 || deferred < 200 || rescaledNeg < 500 || wide < 200 || cancelled < 200 {
		t.Fatalf("vacuous coverage: served=%d deferred=%d rescaledNeg=%d wide=%d cancelled=%d", served, deferred, rescaledNeg, wide, cancelled)
	}
}

// TestSumMixedScaleSIMD exercises Sum and Context.Sum across empty, short,
// block-boundary, and tail lengths (0..1025) for mixed-scale operands within
// and beyond the SIMD small-delta window, covering signs, cancellation, late
// minExp drops, 128-bit magnitudes, slow-element bailout, and zero allocations.
func TestSumMixedScaleSIMD(t *testing.T) {
	t.Parallel()
	lengths := []int{0, 1, 2, 3, 4, 7, 8, 9, 15, 16, 17, 31, 32, 33, 63, 64, 65, 127, 128, 129, 255, 256, 257, 511, 512, 513, 1000, 1024, 1025}
	rng := rand.New(rand.NewPCG(20261211, 3))
	budgetCtx := BudgetContext(Budget{MaxDigits: 64, MaxWork: 1 << 20})
	roundCtx := Decimal128()

	checkValues := func(label string, values []Decimal) {
		t.Helper()
		got, err := Sum(values...)
		if err != nil {
			t.Fatalf("%s (n=%d): Sum err=%v", label, len(values), err)
		}
		want, wantExp := sumOracle(t, values)
		if divRat(t, got).Cmp(want) != 0 || got.exponent() != wantExp || (got.IsZero() && got.negative()) {
			t.Fatalf("%s (n=%d): Sum = %s (exp=%d neg=%v), want %s (exp=%d)",
				label, len(values), got, got.exponent(), got.negative(), want.RatString(), wantExp)
		}
		gotB, condB, err := budgetCtx.Sum(values...)
		if err != nil || condB != 0 || !gotB.Equal(got) || gotB.exponent() != got.exponent() || gotB.negative() != got.negative() {
			t.Fatalf("%s (n=%d): BudgetContext.Sum = %s (%v, %v), want %s", label, len(values), gotB, condB, err, got)
		}
		gotR, _, err := roundCtx.Sum(values...)
		wantR, _, errW := got.roundToPrecision(roundCtx, "check")
		if err != nil || errW != nil || !gotR.Equal(wantR) || gotR.exponent() != wantR.exponent() {
			t.Fatalf("%s (n=%d): Decimal128.Sum = %s (%v), want %s (%v)", label, len(values), gotR, err, wantR, errW)
		}
	}

	for _, n := range lengths {
		values := make([]Decimal, n)
		for i := range n {
			exp := -int32(rng.IntN(5))
			coeff := int64(rng.IntN(1_000_000))
			if rng.IntN(2) == 0 {
				coeff = -coeff
			}
			values[i] = New(coeff, exp)
		}
		checkValues("mixed-span4", values)

		// Span 7 with late minExp drop.
		for i := range n {
			exp := int32(0)
			if i == n-1 {
				exp = -7
			} else if i >= n/2 {
				exp = -3
			}
			values[i] = New(-int64(i*37+5), exp)
		}
		checkValues("late-drop-span7", values)

		if n >= 2 {
			// Wide-gap bailout (span = 8).
			values[n-1] = New(42, -8)
			checkValues("wide-gap-8", values)

			// Wide-gap bailout (span = 25, exits single-pass into limbs).
			values[n-1] = New(42, -25)
			checkValues("wide-gap-25", values)

			// Large 64-bit magnitudes triggering block scalar fallback.
			values[n-1] = New(42, -4)
			values[n/2] = inlineDecimal(uint128{lo: math.MaxUint64, hi: 0}, -2, false)
			checkValues("large-mag-64", values)

			// 128-bit inline hi != 0 bailout.
			values[n/2] = inlineDecimal(uint128{lo: 1, hi: 7}, -2, true)
			checkValues("hi-nonzero-bailout", values)

			// Slow element bailout.
			values[n/2] = MustParse(strings.Repeat("9", 45) + "E-2")
			checkValues("slow-bailout", values)
		}
	}
}
