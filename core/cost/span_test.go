// SPDX-License-Identifier: Apache-2.0

package cost

import (
	"math"
	"math/rand/v2"
	"testing"

	"github.com/0xCarbon/decimal/core/arith"
)

func reduceTestShape(r *rand.Rand, other Shape, p int64) Shape {
	s := Shape{Digits: uint64(1 + r.IntN(40)), Negative: r.IntN(2) == 0}
	if r.IntN(5) == 0 {
		s.Digits, s.Negative = 0, false
	}
	adj := int64(other.Exponent) + int64(max(other.Digits, 1)) - 1
	anchor := []int64{int64(other.Exponent), adj - p, adj - p - int64(s.Digits), int64(other.Exponent) - int64(s.Digits)}[r.IntN(4)]
	s.Exponent = int32(max(min(anchor+int64(r.IntN(9)-4), math.MaxInt32), math.MinInt32))
	return s
}

// TestSpanTariffsMatchShapeTariffs pins FMA's span estimators to the Add/Sub
// estimators they restate: over shape pairs, both effective sign relations and
// guards, addSubTariffSpan equals addSubTariff, estimateAddSubSpans equals
// estimateAddSub, and contextAddSubEstimate over the span planner's reduction
// equals estimateContextAddSub, value and error, including refusals.
func TestSpanTariffsMatchShapeTariffs(t *testing.T) {
	t.Parallel()
	r := rand.New(rand.NewPCG(53, 68))
	var refused, reduced int
	for range 100000 {
		p := int64(1 + r.IntN(40))
		ctx := arith.ContextSpec{Precision: uint32(p), Rounding: arith.TiesToEven}
		if r.IntN(3) == 0 {
			emin := int32(-r.IntN(60))
			ctx.Emin = emin
			ctx.Emax = emin + int32(r.IntN(80))
			ctx.Guarded = true
		}
		x := Shape{Digits: uint64(1 + r.IntN(40)), Exponent: int32(r.IntN(81) - 40), Negative: r.IntN(2) == 0}
		y := reduceTestShape(r, x, p)
		if r.IntN(20) == 0 {
			// Digit counts whose charges leave uint64: the refusals.
			x.Digits, y.Digits = 1<<62, 1<<62+uint64(r.IntN(9))
		}
		subtract := r.IntN(2) == 0
		ey := spanOf(y)
		ey.negative = y.Negative != subtract
		var t1, t2 costTally
		w1, d1 := addSubTariff(&t1, x, y, subtract)
		w2, d2 := addSubTariffSpan(&t2, spanOf(x), ey)
		if w1 != w2 || d1 != d2 || t1.overflow != t2.overflow {
			t.Fatalf("tariff %+v %+v sub=%v: shape %d %d, span %d %d", x, y, subtract, w1, d1, w2, d2)
		}
		want, wantErr := estimateAddSub(x, y, subtract)
		got, err := estimateAddSubSpans(spanOf(x), ey)
		if got != want || (err == nil) != (wantErr == nil) {
			t.Fatalf("bare %+v %+v sub=%v: span %+v %v, shape %+v %v", x, y, subtract, got, err, want, wantErr)
		}
		want, wantErr = estimateContextAddSub(x, y, ctx, subtract)
		rx, ry := contextReduceSpans(spanOf(x), ey, ctx)
		got, err = contextAddSubEstimate(rx, ry, 0, ctx)
		if got != want || (err == nil) != (wantErr == nil) || err != nil && err.Error() != wantErr.Error() {
			t.Fatalf("context %+v %+v sub=%v %+v: span %+v %v, shape %+v %v", x, y, subtract, ctx, got, err, want, wantErr)
		}
		if err != nil {
			refused++
		}
		if rx != spanOf(x) || ry != ey {
			reduced++
		}
	}
	if refused < 100 || reduced < 10000 {
		t.Fatalf("vacuous: %d refusals, %d reductions", refused, reduced)
	}
}
