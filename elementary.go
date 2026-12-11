// SPDX-License-Identifier: Apache-2.0

package decimal

import (
	"math"
	"math/bits"

	"github.com/0xCarbon/decimal/core/ball"
	"github.com/0xCarbon/decimal/core/limbs"
	"github.com/0xCarbon/decimal/internal/tariff"
)

// Certified transcendental driver built on core/ball.
//
// Two execution tiers serve every adaptive function (Exp, Ln, Log10, Sin, Cos,
// Tan, Asin, Acos, Atan, Atan2, Sinh, Cosh, Tanh, Asinh, Acosh, Atanh, and
// PowDecimal's irrational path):
//
//   - Tier 1 (stack-only, 0 heap allocations): Ball128 for p <= 16 and Ball256
//     for p <= 34 on inline operands. If the certified binary enclosure decides
//     the p-digit GDA rounding directly (RoundToDecimalInline), the result is
//     published inline without touching a Workspace.
//   - Tier 2 (arbitrary precision): ball.Workspace with doubling precBits until
//     BallRoundDecimal certifies the rounding prefix, handed once to
//     roundContext. Repeated calls through Session reuse Session.ballWS.
//
// Analytic extreme-exponent shortcuts (IsTinyExp, IsTinyOdd, IsTinyEven,
// IsHugeTanh, and overflow/underflow range filters) resolve extreme exponents
// in O(1) without materializing exponent-sized working precision.

// ballRange reports a certified out-of-range or retry outcome from a Tier-2
// kernel evaluation.
type ballRange uint8

const (
	ballRangeOK           ballRange = iota
	ballRangeHuge                   // |v| >> 10^(MaxInt32 + MaxUint32)
	ballRangeTiny                   // 0 < |v| << 10^(MinInt32 - MaxUint32)
	ballRangeWide                   // enclosure too wide; double precBits and retry
	ballRangeNearOneAbove           // |v| in (1, 1 + 10^(-p-4))
	ballRangeNearOneBelow           // |v| in (1 - 10^(-p-4), 1)
)

// expRangeDigits is the adjusted exponent at which |z| >= 10^11 puts exp(z)
// strictly outside 10^±(4*10^10), far beyond any representable int32 exponent.
const expRangeDigits = 11

// decimalAdjusted returns floor(log10(|x|)) for a nonzero Decimal in O(1).
func decimalAdjusted(x Decimal) int64 {
	if x.slow == nil {
		return int64(x.exponent()) + int64(inlineDigits(x.words)) - 1
	}
	return int64(x.exponent()) + int64(limbsDigits(x.slowLimbs())) - 1
}

// decimalToBall converts a Decimal into a certified Tier-2 ball.Ball at
// precBits bits inside ws.
func decimalToBall(ws *ball.Workspace, x Decimal, precBits int) ball.Ball {
	return decimalToBallShifted(ws, x, 0, precBits)
}

// decimalToBallShifted converts x * 10^shiftExp10 into a certified Tier-2
// ball.Ball at precBits bits inside ws.
func decimalToBallShifted(ws *ball.Workspace, x Decimal, shiftExp10 int64, precBits int) ball.Ball {
	if x.isZero() {
		return ball.Ball{}
	}
	exp10 := int64(x.exponent()) + shiftExp10
	if x.slow != nil {
		return ball.DecimalToBall(ws, x.slowLimbs(), exp10, x.negative(), precBits)
	}
	// Inline uint128 coefficient: convert to up to 3 base-10^18 limbs on stack.
	var c18 [3]uint64
	n := inlineToLimbs18(c18[:], x.words)
	return ball.DecimalToBall(ws, c18[:n], exp10, x.negative(), precBits)
}

// inlineToLimbs18 writes a nonzero uint128 into little-endian base-10^18 limbs
// in dst (len >= 3) and returns the trimmed limb count.
func inlineToLimbs18(dst []uint64, w uint128) int {
	if w.hi == 0 {
		if w.lo < decimalLimbBase {
			dst[0] = w.lo
			return 1
		}
		q, r := divPow10Word(w.lo, decimalLimbDigits)
		dst[0] = r
		dst[1] = q
		return 2
	}
	q, r0 := divPow10Wide(w, decimalLimbDigits)
	dst[0] = r0
	if q.hi == 0 && q.lo < decimalLimbBase {
		dst[1] = q.lo
		return 2
	}
	q2, r1 := divPow10Wide(q, decimalLimbDigits)
	dst[1] = r1
	dst[2] = q2.lo
	return 3
}

// ballFinishInline finalizes a certified Tier-1 RoundToDecimalInline outcome
// (always inexact; exact cases return before entering Tier-1). It returns
// ok=false when the result is guarded subnormal (which escalates to Tier-2 for
// exact Etiny rounding).
func ballFinishInline(lo, hi uint64, exp10 int32, neg bool, dir int8, tierWork uint64, ctx Context, op string) (Decimal, Conditions, error, bool) {
	p := ctx.precision
	if ctx.budget != nil {
		b := *ctx.budget
		if b.MaxDigits != 0 && uint64(p) > b.MaxDigits {
			return Decimal{}, 0, budgetError(op, AxisDigits, b.MaxDigits), true
		}
		if b.MaxWork != 0 {
			m := newEvaluationMeter(b)
			if s := m.phase(tierWork, 0); s.code != 0 {
				return Decimal{}, 0, evaluationFailure(op, s), true
			}
		}
	}
	if ctx.guarded() {
		adj := int64(exp10) + int64(p) - 1
		if adj > int64(ctx.emax) {
			res, cond, err := ballFinishOverflowInline(neg, ctx, op)
			return res, cond, err, true
		}
		if adj < int64(ctx.emin) {
			// Subnormal rounding uses Etiny quantum; escalate to Tier-2.
			return Decimal{}, 0, nil, false
		}
	}
	events := Inexact | Rounded
	if dir > 0 {
		events |= Increased
	} else {
		events |= Decreased
	}
	res := inlineDecimal(uint128{lo: lo, hi: hi}, exp10, neg)
	if ctx.traps == 0 {
		return res, events, nil, true
	}
	r, c, err := contextOutcome(res, events, ctx.traps, op)
	return r, c, err, true
}

// ballFinishOverflowInline publishes a guarded overflow for p <= 38 without
// heap allocations.
func ballFinishOverflowInline(neg bool, ctx Context, op string) (Decimal, Conditions, error) {
	p := ctx.precision
	var nines uint128
	if p <= 19 {
		nines = uint128{lo: pow10Words[p] - 1}
	} else {
		lo, brw := bits.Sub64(pow10Wide[p].lo, 1, 0)
		nines = uint128{lo: lo, hi: pow10Wide[p].hi - brw}
	}
	exp := ctx.emax - int32(p) + 1
	res := inlineDecimal(nines, exp, neg)
	events := Overflow | Inexact | Rounded | roundingDirection(false, neg)
	if ctx.traps == 0 {
		return res, events, nil
	}
	return contextOutcome(res, events, ctx.traps, op)
}

// ballFinishOverflow publishes a guarded overflow for any precision under meter.
func ballFinishOverflow(meter *evaluationMeter, neg bool, ctx Context, op string) (Decimal, Conditions, error) {
	p := uint64(ctx.precision)
	if p <= 38 {
		if s := meter.resultDigits(p); s.code != 0 {
			return Decimal{}, 0, evaluationFailure(op, s)
		}
		if s := meter.phase(p, 0); s.code != 0 {
			return Decimal{}, 0, evaluationFailure(op, s)
		}
		return ballFinishOverflowInline(neg, ctx, op)
	}
	if s := meter.resultDigits(p); s.code != 0 {
		return Decimal{}, 0, evaluationFailure(op, s)
	}
	n18 := int((p + decimalLimbDigits - 1) / decimalLimbDigits)
	var tally tariff.Tally
	heap := publishBytes(&tally, p, uint64(n18))
	if tally.Overflow {
		return Decimal{}, 0, newError(op, ErrInsufficientStorage)
	}
	if heap != 0 && meter.budget.MaxAllocBytes != 0 {
		next, carry := bits.Add64(meter.allocBytes, heap, 0)
		if carry != 0 || next > meter.budget.MaxAllocBytes {
			return Decimal{}, 0, evaluationFailure(op, meter.allocRefusal())
		}
		meter.allocBytes = next
	}
	if s := meter.phase(p, heap); s.code != 0 {
		return Decimal{}, 0, evaluationFailure(op, s)
	}
	if s := meter.physical(uint64(n18)*8 + slowHolderBytes); s.code != 0 {
		return Decimal{}, 0, evaluationFailure(op, s)
	}
	out := make([]uint64, n18)
	for i := range n18 - 1 {
		out[i] = decimalLimbBase - 1
	}
	topDigs := int(1 + (p-1)%decimalLimbDigits)
	out[n18-1] = pow10Words[topDigs] - 1
	exp := int64(ctx.emax) - int64(p) + 1
	if exp < math.MinInt32 || exp > math.MaxInt32 {
		return Decimal{}, 0, newError(op, ErrExponentRange)
	}
	res := publishOwned(out, int32(exp), neg)
	events := Overflow | Inexact | Rounded | roundingDirection(false, neg)
	return contextOutcome(res, events, ctx.traps, op)
}

// ballFinishTinyUnderflow publishes a guarded value strictly in (0, 0.5 * 10^Etiny)
// (with sign neg): rounds to 0E(Etiny) or ±1E(Etiny) with Subnormal|Underflow.
func ballFinishTinyUnderflow(meter *evaluationMeter, neg bool, ctx Context, op string) (Decimal, Conditions, error) {
	if s := meter.phase(4, 0); s.code != 0 {
		return Decimal{}, 0, evaluationFailure(op, s)
	}
	etiny := int64(ctx.emin) - (int64(ctx.precision) - 1)
	var buf [1]uint64
	out, verdict := roundContext(buf[:0], divBelow, etiny, etiny, etiny, neg, &ctx)
	return ballPublishVerdict(meter, out, verdict, neg, ctx, op)
}

// ballFinishExactZero publishes exact 0E0 under budget.
func ballFinishExactZero(budget Budget, op string) (Decimal, Conditions, error) {
	if budget.MaxWork != 0 || budget.MaxDigits != 0 {
		m := newEvaluationMeter(budget)
		if s := m.resultDigits(1); s.code != 0 {
			return Decimal{}, 0, evaluationFailure(op, s)
		}
		if s := m.phase(1, 0); s.code != 0 {
			return Decimal{}, 0, evaluationFailure(op, s)
		}
	}
	return zeroDecimal(0), 0, nil
}

// ballFinishExactOne publishes exact 1E0 under ctx (honoring precision 0,
// guards, traps, and budget).
func ballFinishExactOne(ctx Context, budget Budget, op string) (Decimal, Conditions, error) {
	if ctx.precision == 0 && budget.MaxWork == 0 && budget.MaxDigits == 0 {
		return One(), 0, nil
	}
	m := newEvaluationMeter(budget)
	if ctx.precision == 0 {
		if s := m.resultDigits(1); s.code != 0 {
			return Decimal{}, 0, evaluationFailure(op, s)
		}
		if s := m.phase(1, 0); s.code != 0 {
			return Decimal{}, 0, evaluationFailure(op, s)
		}
		return One(), 0, nil
	}
	var etiny int64
	if ctx.guarded() {
		etiny = int64(ctx.emin) - (int64(ctx.precision) - 1)
	}
	r := [2]uint64{1, 0}
	out, verdict := roundContext(r[:1], divExactClass, 0, etiny, 0, false, &ctx)
	return ballPublishVerdict(&m, out, verdict, false, ctx, op)
}

// ballFinishExactInt64 publishes exact integer k at exponent 0 under ctx.
func ballFinishExactInt64(k int64, ctx Context, budget Budget, op string) (Decimal, Conditions, error) {
	neg := k < 0
	var mag uint64
	if neg {
		mag = uint64(-k)
	} else {
		mag = uint64(k)
	}
	m := newEvaluationMeter(budget)
	var r [3]uint64
	n := inlineToLimbs18(r[:], uint128{lo: mag})
	if ctx.precision == 0 {
		res, err := ballPublish18(&m, r[:n], 0, neg, op)
		return res, 0, err
	}
	var etiny int64
	if ctx.guarded() {
		etiny = int64(ctx.emin) - (int64(ctx.precision) - 1)
	}
	r[n] = 0
	out, verdict := roundContext(r[:n], divExactClass, 0, etiny, 0, neg, &ctx)
	return ballPublishVerdict(&m, out, verdict, neg, ctx, op)
}

// ballFinishNearOne settles a value strictly in (1, 1 + 10^(-p-4)) (above=true)
// or (1 - 10^(-p-4), 1) (above=false), with sign neg, through roundContext.
func ballFinishNearOne(above, neg bool, ctx Context, budget Budget, op string) (Decimal, Conditions, error) {
	m := newEvaluationMeter(budget)
	p := uint64(ctx.precision)
	if s := m.resultDigits(p); s.code != 0 {
		return Decimal{}, 0, evaluationFailure(op, s)
	}
	n18 := int((p + decimalLimbDigits - 1) / decimalLimbDigits)
	var stack [divStackLimbs]uint64
	var buf []uint64
	if n18+1 <= len(stack) {
		buf = stack[:n18+1]
		if s := m.phase(p+4, 0); s.code != 0 {
			return Decimal{}, 0, evaluationFailure(op, s)
		}
	} else {
		ticket, s := m.admitObject(uint64(n18+1) * 8)
		if s.code != 0 {
			return Decimal{}, 0, evaluationFailure(op, s)
		}
		defer m.release(ticket)
		buf = make([]uint64, n18+1)
	}

	var tPrime int64
	var class divHalf
	if above {
		// 1 + eps: prefix is 10^(p-1) at exponent -(p-1), class = HalfBelow.
		clear(buf)
		pos := p - 1
		buf[pos/decimalLimbDigits] = pow10Words[pos%decimalLimbDigits]
		tPrime = -int64(p - 1)
		class = divBelow
	} else {
		// 1 - eps: prefix is 10^p - 1 (p nines) at exponent -p, class = HalfAbove.
		for i := range n18 - 1 {
			buf[i] = decimalLimbBase - 1
		}
		topDigs := int(1 + (p-1)%decimalLimbDigits)
		buf[n18-1] = pow10Words[topDigs] - 1
		buf[n18] = 0
		tPrime = -int64(p)
		class = divAbove
	}
	var etiny int64
	if ctx.guarded() {
		etiny = int64(ctx.emin) - int64(p-1)
	}
	out, verdict := roundContext(buf[:n18], class, tPrime, etiny, tPrime, neg, &ctx)
	return ballPublishVerdict(&m, out, verdict, neg, ctx, op)
}

// canUseTinyOddShortcut reports whether x satisfies both IsTinyOdd and the
// digit-separation condition ensuring |f(x) - x| < 2*|x|^3 cannot cross any
// grid or half-grid point that |x| does not already sit on.
func canUseTinyOddShortcut(x Decimal, adj int64, precision uint32) bool {
	if !ball.IsTinyOdd(adj, precision) {
		return false
	}
	return int64(x.exponent()) >= 3*adj+5
}

// ballFinishTinyOdd settles an odd function f(x) = x ± eps where
// |f(x) - x| < 2*|x|^3 << 10^(min(x.exponent(), adj - p + 1) - 1), with
// |f(x)| > |x| when above=true and |f(x)| < |x| when above=false.
func ballFinishTinyOdd(x Decimal, above bool, ctx Context, budget Budget, op string) (Decimal, Conditions, error) {
	m := newEvaluationMeter(budget)
	p := uint64(ctx.precision)
	neg := x.negative()
	adj := decimalAdjusted(x)
	var etiny int64
	if ctx.guarded() {
		etiny = int64(ctx.emin) - int64(p-1)
		if adj < etiny-1 {
			return ballFinishTinyUnderflow(&m, neg, ctx, op)
		}
	}
	t := adj - int64(p) + 1
	if ctx.guarded() && t < etiny {
		t = etiny
	}
	// Load |x|'s base-10^18 limbs into a mutable buffer with room for p digits + carry.
	var srcLen int
	if x.slow == nil {
		srcLen = 3
	} else {
		srcLen = len(x.slowLimbs())
	}
	n18 := max(srcLen, int((p+decimalLimbDigits-1)/decimalLimbDigits))
	var stack [divStackLimbs]uint64
	var buf []uint64
	if n18+2 <= len(stack) {
		buf = stack[:n18+2]
		if s := m.phase(uint64(n18)+8, 0); s.code != 0 {
			return Decimal{}, 0, evaluationFailure(op, s)
		}
	} else {
		ticket, s := m.admitObject(uint64(n18+2) * 8)
		if s.code != 0 {
			return Decimal{}, 0, evaluationFailure(op, s)
		}
		defer m.release(ticket)
		buf = make([]uint64, n18+2)
	}

	var cur []uint64
	if x.slow == nil {
		n := inlineToLimbs18(buf, x.words)
		cur = buf[:n]
	} else {
		ls := x.slowLimbs()
		copy(buf, ls)
		cur = buf[:len(ls)]
	}

	e := int64(x.exponent())
	var q []uint64
	var fracClass divHalf
	var tPrime int64
	if e >= t {
		// Exact integer multiple of 10^t: shift left by (e - t) digits.
		shift := uint64(e - t)
		q = shiftLeftLimbs18(buf, cur, shift)
		fracClass = divExactClass
		tPrime = t
	} else {
		// Drop (t - e) digits from cur.
		drop := uint64(t - e)
		q, fracClass = dropDigits(cur, divExactClass, drop)
		tPrime = t
	}

	// Perturb (q, fracClass) by infinitesimal +eps (above) or -eps (!above).
	var class divHalf
	if above {
		switch fracClass {
		case divExactClass, divBelow:
			class = divBelow
		default: // divHalfClass, divAbove
			class = divAbove
		}
	} else {
		switch fracClass {
		case divExactClass:
			// |x| == q * 10^tPrime exactly, so |x| - eps lies just below q * 10^tPrime.
			if limbsIsPow10(q, p-1) && (!ctx.guarded() || tPrime > etiny) {
				// Exact power of 10: drops one decade to (10^p - 1) * 10^(tPrime - 1).
				nP := int((p + decimalLimbDigits - 1) / decimalLimbDigits)
				for i := range nP - 1 {
					buf[i] = decimalLimbBase - 1
				}
				topDigs := int(1 + (p-1)%decimalLimbDigits)
				buf[nP-1] = pow10Words[topDigs] - 1
				buf[nP] = 0
				q = buf[:nP]
				tPrime--
			} else {
				q = decrementLimbs18(q)
			}
			class = divAbove
		case divBelow, divHalfClass:
			class = divBelow
		default: // divAbove
			class = divAbove
		}
	}
	if len(q) < cap(q) {
		q[:len(q)+1][len(q)] = 0
	}
	out, verdict := roundContext(q, class, tPrime, etiny, tPrime, neg, &ctx)
	return ballPublishVerdict(&m, out, verdict, neg, ctx, op)
}

// shiftLeftLimbs18 multiplies cur (stored in dst[:len(cur)]) by 10^shift in
// place and returns the trimmed result slice. dst must have room for the
// shifted result plus a spare zero carry limb.
func shiftLeftLimbs18(dst, cur []uint64, shift uint64) []uint64 {
	if shift == 0 || len(cur) == 0 {
		dst[len(cur)] = 0
		return cur
	}
	whole := int(shift / decimalLimbDigits)
	part := int(shift % decimalLimbDigits)
	n := len(cur)
	if part == 0 {
		for i := n - 1; i >= 0; i-- {
			dst[i+whole] = cur[i]
		}
		for i := range whole {
			dst[i] = 0
		}
		dst[n+whole] = 0
		return trimLimbs(dst[:n+whole])
	}
	mul := pow10Words[part]
	div := pow10Words[decimalLimbDigits-part]
	top := cur[n-1] / div
	for i := n - 1; i >= 1; i-- {
		dst[i+whole] = (cur[i]%div)*mul + cur[i-1]/div
	}
	dst[whole] = (cur[0] % div) * mul
	for i := range whole {
		dst[i] = 0
	}
	outLen := n + whole
	if top != 0 {
		dst[outLen] = top
		outLen++
	}
	dst[outLen] = 0
	return trimLimbs(dst[:outLen])
}

// limbsIsPow10 reports whether base-10^18 limbs q equal 10^k exactly.
func limbsIsPow10(q []uint64, k uint64) bool {
	q = trimLimbs(q)
	if len(q) == 0 {
		return false
	}
	whole := int(k / decimalLimbDigits)
	part := int(k % decimalLimbDigits)
	if len(q) != whole+1 || q[whole] != pow10Words[part] {
		return false
	}
	for i := range whole {
		if q[i] != 0 {
			return false
		}
	}
	return true
}

// decrementLimbs18 decrements positive base-10^18 limbs q by 1 in place.
func decrementLimbs18(q []uint64) []uint64 {
	for i := range q {
		if q[i] > 0 {
			q[i]--
			break
		}
		q[i] = decimalLimbBase - 1
	}
	return trimLimbs(q)
}

// compareMagOne compares |x| with 1, charging any multi-limb scan to meter.
func compareMagOne(x Decimal, meter *evaluationMeter) (int, evaluationStatus) {
	if x.isZero() {
		return -1, evaluationStatus{}
	}
	if x.slow == nil {
		d := inlineDigits(x.words)
		adj := int64(x.exponent()) + int64(d) - 1
		if adj < 0 {
			return -1, evaluationStatus{}
		}
		if adj > 0 {
			return 1, evaluationStatus{}
		}
		if meter.budget.MaxWork != 0 {
			if s := meter.phase(d, 0); s.code != 0 {
				return 0, s
			}
		}
		if x.words == pow10Wide[d-1] {
			return 0, evaluationStatus{}
		}
		return 1, evaluationStatus{}
	}
	ls := x.slowLimbs()
	d := limbsDigits(ls)
	adj := int64(x.exponent()) + int64(d) - 1
	if adj < 0 {
		return -1, evaluationStatus{}
	}
	if adj > 0 {
		return 1, evaluationStatus{}
	}
	if s := meter.phase(d, 0); s.code != 0 {
		return 0, s
	}
	if limbsIsPow10(ls, d-1) {
		return 0, evaluationStatus{}
	}
	return 1, evaluationStatus{}
}

// isPowerOf10 reports whether positive x equals 10^k exactly, charging any
// digit scan against meter.
func isPowerOf10(x Decimal, meter *evaluationMeter) (k int64, unit bool, status evaluationStatus) {
	if x.slow == nil {
		d := inlineDigits(x.words)
		if meter.budget.MaxWork != 0 {
			if s := meter.phase(d, 0); s.code != 0 {
				return 0, false, s
			}
		}
		if x.words == pow10Wide[d-1] {
			return int64(x.exponent()) + int64(d) - 1, true, evaluationStatus{}
		}
		return 0, false, evaluationStatus{}
	}
	ls := x.slowLimbs()
	d := limbsDigits(ls)
	top := ls[len(ls)-1]
	topDigs := limbDigits(top)
	lead := top / pow10Words[topDigs-1]
	if lead != 1 {
		return 0, false, evaluationStatus{}
	}
	if s := meter.phase(d, 0); s.code != 0 {
		return 0, false, s
	}
	if limbsIsPow10(ls, d-1) {
		return int64(x.exponent()) + int64(d) - 1, true, evaluationStatus{}
	}
	return 0, false, evaluationStatus{}
}

// nearOneDelta extracts exact delta = x - 1 when positive slow Decimal x is
// very close to 1 (|x - 1| < 10^-12), avoiding catastrophic cancellation in
// binary conversion. It charges the scan of the leading 0/9 run to meter.
func nearOneDelta(x Decimal, meter *evaluationMeter) (delta Decimal, ok bool, status evaluationStatus) {
	if x.slow == nil || x.negative() || x.isZero() {
		return Decimal{}, false, evaluationStatus{}
	}
	ls := x.slowLimbs()
	d := limbsDigits(ls)
	adj := int64(x.exponent()) + int64(d) - 1
	if adj != 0 && adj != -1 {
		return Decimal{}, false, evaluationStatus{}
	}
	top := ls[len(ls)-1]
	topDigs := limbDigits(top)
	lead := top / pow10Words[topDigs-1]

	if adj == 0 {
		if lead != 1 {
			return Decimal{}, false, evaluationStatus{}
		}
		// Charge digit scan matching TestEvaluationLongScanExhaustsUnits.
		if s := meter.phase(d, 0); s.code != 0 {
			return Decimal{}, false, s
		}
		remTop := top - pow10Words[topDigs-1]
		if remTop != 0 {
			// Leading zeros after '1' are fewer than topDigs (< 18).
			if topDigs-limbDigits(remTop) < 12 {
				return Decimal{}, false, evaluationStatus{}
			}
			// Build delta with modified top limb.
			n := len(ls)
			if s := meter.phase(uint64(n), 0); s.code != 0 {
				return Decimal{}, false, s
			}
			out := make([]uint64, n)
			copy(out, ls[:n-1])
			out[n-1] = remTop
			return publishOwned(trimLimbs(out), x.exponent(), false), true, evaluationStatus{}
		}
		// Top limb became 0; find highest nonzero limb below it!
		hi := len(ls) - 2
		for hi >= 0 && ls[hi] == 0 {
			hi--
		}
		if hi < 0 {
			// Exact 1 (already handled by caller, return ok=false).
			return Decimal{}, false, evaluationStatus{}
		}
		kept := ls[:hi+1]
		if limbsDigits(kept) <= 38 {
			return publishInlineArithmetic(kept, x.exponent(), false), true, evaluationStatus{}
		}
		out := make([]uint64, len(kept))
		copy(out, kept)
		return publishOwned(out, x.exponent(), false), true, evaluationStatus{}
	}

	// adj == -1: check for 0.999999999999... (1 - x small positive, delta negative).
	if lead != 9 {
		return Decimal{}, false, evaluationStatus{}
	}
	if s := meter.phase(d, 0); s.code != 0 {
		return Decimal{}, false, s
	}
	allNinesTop := pow10Words[topDigs] - 1
	if top != allNinesTop {
		diffTop := allNinesTop - top
		if topDigs-limbDigits(diffTop) < 12 {
			return Decimal{}, false, evaluationStatus{}
		}
		// Compute 10^d - C directly into out[:len(ls)].
		out := make([]uint64, len(ls))
		complementLimbs18(out, ls, allNinesTop)
		trimmed := trimLimbs(out)
		if limbsDigits(trimmed) <= 38 {
			return publishInlineArithmetic(trimmed, x.exponent(), true), true, evaluationStatus{}
		}
		return publishOwned(trimmed, x.exponent(), true), true, evaluationStatus{}
	}
	// Top limb is all 9s; skip all full-9 limbs below it!
	hi := len(ls) - 2
	for hi >= 0 && ls[hi] == decimalLimbBase-1 {
		hi--
	}
	if hi < 0 {
		// All limbs are 9s: 10^d - (10^d - 1) = 1!
		return inlineDecimal(uint128{lo: 1}, x.exponent(), true), true, evaluationStatus{}
	}
	kept := ls[:hi+1]
	var stack [4]uint64
	var out []uint64
	if len(kept) <= len(stack) {
		out = stack[:len(kept)]
	} else {
		out = make([]uint64, len(kept))
	}
	complementLimbs18(out, kept, decimalLimbBase-1)
	trimmed := trimLimbs(out)
	if limbsDigits(trimmed) <= 38 {
		return publishInlineArithmetic(trimmed, x.exponent(), true), true, evaluationStatus{}
	}
	cp := make([]uint64, len(trimmed))
	copy(cp, trimmed)
	return publishOwned(cp, x.exponent(), true), true, evaluationStatus{}
}

// complementLimbs18 writes (10^(18*(n-1)+topDigs) - src[:n]) into dst[:n],
// where topAllNines is 10^topDigs - 1.
func complementLimbs18(dst, src []uint64, topAllNines uint64) {
	n := len(src)
	carry := uint64(1)
	for i := range n - 1 {
		v := (decimalLimbBase - 1 - src[i]) + carry
		if v >= decimalLimbBase {
			dst[i] = v - decimalLimbBase
			carry = 1
		} else {
			dst[i] = v
			carry = 0
		}
	}
	dst[n-1] = (topAllNines - src[n-1]) + carry
}

// ballPublish18 admits and publishes base-10^18 limbs under meter.
func ballPublish18(meter *evaluationMeter, r []uint64, exponent int64, neg bool, op string) (Decimal, error) {
	if exponent < math.MinInt32 || exponent > math.MaxInt32 {
		return Decimal{}, newError(op, ErrExponentRange)
	}
	r = trimLimbs(r)
	n := max(limbsDigits(r), 1)
	if s := meter.resultDigits(n); s.code != 0 {
		return Decimal{}, evaluationFailure(op, s)
	}
	var tally tariff.Tally
	heap := publishBytes(&tally, n, uint64(len(r)))
	if tally.Overflow {
		return Decimal{}, newError(op, ErrInsufficientStorage)
	}
	if heap != 0 && meter.budget.MaxAllocBytes != 0 {
		next, carry := bits.Add64(meter.allocBytes, heap, 0)
		if carry != 0 || next > meter.budget.MaxAllocBytes {
			return Decimal{}, evaluationFailure(op, meter.allocRefusal())
		}
		meter.allocBytes = next
	}
	if s := meter.phase(n, heap); s.code != 0 {
		return Decimal{}, evaluationFailure(op, s)
	}
	if heap != 0 {
		if s := meter.physical(uint64(len(r))*8 + slowHolderBytes); s.code != 0 {
			return Decimal{}, evaluationFailure(op, s)
		}
	}
	if len(r) == 0 {
		return zeroDecimal(int32(exponent)), nil
	}
	if n <= 38 {
		return publishInlineArithmetic(r, int32(exponent), neg), nil
	}
	return publishScratch(r, int32(exponent), neg), nil
}

// ballPublishVerdict converts a roundContext outcome and verdict into the
// final public (Decimal, Conditions, error) triple.
func ballPublishVerdict(meter *evaluationMeter, out divOutcome, verdict contextVerdict, neg bool, ctx Context, op string) (Decimal, Conditions, error) {
	switch verdict {
	case contextOverflows:
		return ballFinishOverflow(meter, neg, ctx, op)
	case contextRefusesExact:
		return contextExactRefusal(op)
	case contextBroken:
		return Decimal{}, 0, newError(op, ErrInsufficientStorage)
	}
	res, err := ballPublish18(meter, out.r, out.exponent, neg, op)
	if err != nil {
		return Decimal{}, 0, err
	}
	return contextOutcome(res, out.events, ctx.traps, op)
}

// ballWorkspaceBytes is the conservative Go object size of a minimal
// heap-allocated ball.Workspace (inline [32]uint64 plus header and cache fields).
const ballWorkspaceBytes = 512

func opBaseName(op string) string {
	for i := len(op) - 1; i >= 0; i-- {
		if op[i] == '.' {
			return op[i+1:]
		}
	}
	return op
}

func intSqrt(n int) int {
	if n <= 0 {
		return 0
	}
	x := 1 << ((bits.Len(uint(n)) + 1) / 2)
	for {
		y := (x + n/x) / 2
		if y >= x {
			return x
		}
		x = y
	}
}

// ballStageWords estimates the peak Workspace uint64 word capacity needed for
// one Tier-2 certification stage at precBits for op, sized to avoid repeated
// doubling reallocations while keeping per-call memory tight.
func ballStageWords(precBits int, op string) int {
	wp := precBits/64 + 4
	if precBits <= 192 {
		return min(448, wp*40)
	}
	var balls int
	switch opBaseName(op) {
	case "Exp", "Sinh", "Cosh", "Tanh":
		s := min(40, max(4, intSqrt(precBits/2)))
		n := precBits/(s+4) + 8
		balls = 2*n + s + 28
	case "Sin", "Cos", "Tan":
		s := min(40, max(4, intSqrt(precBits/2)))
		n := precBits/(2*s+8) + 6
		balls = 4*n + 3*s + 40
	case "Ln", "Log10", "PowDecimal":
		if precBits < 1536 {
			r := min(8, max(4, precBits/100+4))
			n := (precBits+64)/(2*r-3) + 4
			balls = 2*n + 6*r + 16
		} else {
			balls = 128
		}
	case "Acos", "Atan2", "Asinh", "Acosh":
		h := min(7, max(2, bits.Len(uint(precBits))-6))
		n := (precBits+64)/(2*h+2) + 8
		balls = 2*n + 12*h + 48
	default: // Atan, Asin, Atanh
		h := min(7, max(2, bits.Len(uint(precBits))-6))
		n := (precBits+64)/(2*h+3) + 6
		balls = 2*n + 10*h + 36
	}
	if precBits > 4096 {
		// Ensure room for Chudnovsky pi binary-splitting scratch (~16 * wp)
		// alongside the caller's working balls.
		balls = max(balls, 96)
	}
	if balls > math.MaxInt/wp {
		return math.MaxInt / 8
	}
	return balls * wp
}

// ballCacheReserveBytes returns a conservative byte allowance for Workspace
// constant caches (pi, ln2, ln10) populated when precBits exceeds the 4096-bit
// precomputed tables.
func ballCacheReserveBytes(precBits int) uint64 {
	if precBits <= 4000 {
		return 0
	}
	words := uint64((precBits+192)/64 + 4)
	return words * 8 * 3
}

// ballApproxAdj returns floor(bitPos * log10(2)) within +-1 for |bitPos| <= 2^62.
func ballApproxAdj(bitPos int64) int64 {
	const log10Of2Q64 uint64 = 0x4d104d427de7fbcc
	if bitPos >= 0 {
		hi, _ := bits.Mul64(uint64(bitPos), log10Of2Q64)
		return int64(hi)
	}
	hi, lo := bits.Mul64(uint64(-bitPos), log10Of2Q64)
	adj := -int64(hi)
	if lo != 0 {
		adj--
	}
	return adj
}

// ballCertify executes the Tier-2 arbitrary-precision certification loop.
// Working precision starts at max(initPrec, 4*p + 96) bits and doubles until
// BallRoundDecimal certifies the rounding prefix (no iteration cap).
// If ws is non-nil (from Session.ballWS), its scratch and cached constants are
// reused across calls; otherwise a local Workspace is allocated lazily after
// initial budget admission.
func ballCertify(
	ws *ball.Workspace,
	ctx Context,
	budget Budget,
	op string,
	initPrec int,
	rangeNeg bool,
	eval func(ws *ball.Workspace, precBits int) (ball.Ball, ballRange),
) (Decimal, Conditions, error) {
	meter := newEvaluationMeter(budget)
	if s := meter.resultDigits(uint64(ctx.precision)); s.code != 0 && !ctx.guarded() {
		return Decimal{}, 0, evaluationFailure(op, s)
	}

	var etiny int64
	if ctx.guarded() {
		etiny = int64(ctx.emin) - (int64(ctx.precision) - 1)
	}

	// Choose starting precision: 4*p + 96 covers p decimal digits (~3.32*p bits)
	// plus generous guard margin so stage 1 certifies >99.9999% of inputs.
	p64 := uint64(ctx.precision)
	if p64 > uint64(math.MaxInt/8) {
		if budget.MaxWork != 0 {
			return Decimal{}, 0, evaluationFailure(op, meter.unitRefusal())
		}
		return Decimal{}, 0, newError(op, ErrInsufficientStorage)
	}
	precBits := max(128, int(p64)*4+96)
	if initPrec > precBits {
		precBits = initPrec
	}
	precBits = (precBits + 63) &^ 63

	if precBits <= 0 || precBits > math.MaxInt/64 {
		return Decimal{}, 0, newError(op, ErrInsufficientStorage)
	}
	initWords := ballStageWords(precBits, op)

	budgeted := budget.MaxWork != 0 || budget.MaxAllocBytes != 0
	var wsTicket evaluationAllocation
	hasWSTicket := false
	if ws == nil {
		if budgeted {
			wsBytes := ball.WorkspaceAllocBytes(initWords)
			ticket, s := meter.admitObject(wsBytes)
			if s.code != 0 {
				return Decimal{}, 0, evaluationFailure(op, s)
			}
			wsTicket, hasWSTicket = ticket, true
			if cacheBytes := ballCacheReserveBytes(precBits); cacheBytes > 0 {
				ct, cs := meter.admitObject(cacheBytes)
				if cs.code != 0 {
					return Decimal{}, 0, evaluationFailure(op, cs)
				}
				meter.release(ct)
			}
		}
		ws = ball.NewWorkspace(initWords)
	} else {
		ws.ChargeFunc = nil
		ws.MaxSteps = 0
	}
	defer func() {
		if hasWSTicket {
			meter.release(wsTicket)
		}
		ws.MaxSteps = 0
	}()

	var liveTicket evaluationAllocation
	hasTicket := false
	defer func() {
		if hasTicket {
			meter.release(liveTicket)
		}
	}()

	for {
		if precBits <= 0 || precBits > math.MaxInt/64 {
			return Decimal{}, 0, newError(op, ErrInsufficientStorage)
		}
		needWords := ballStageWords(precBits, op)
		if needWords > ws.ScratchLen() {
			if budgeted {
				bytes, ok := arithmeticMul(uint64(needWords), 8)
				if ok {
					bytes, ok = arithmeticAdd(bytes, ballCacheReserveBytes(precBits))
				}
				if !ok {
					if budget.MaxWork != 0 {
						return Decimal{}, 0, evaluationFailure(op, meter.unitRefusal())
					}
					return Decimal{}, 0, newError(op, ErrInsufficientStorage)
				}
				ticket, s := meter.admitObject(bytes)
				if s.code != 0 {
					return Decimal{}, 0, evaluationFailure(op, s)
				}
				if hasTicket {
					meter.release(liveTicket)
				}
				liveTicket, hasTicket = ticket, true
			}
			ws.Prealloc(needWords)
		}
		if budgeted {
			if cacheBytes := ballCacheReserveBytes(precBits); cacheBytes > 0 && needWords > initWords {
				ct, cs := meter.admitObject(cacheBytes)
				if cs.code != 0 {
					return Decimal{}, 0, evaluationFailure(op, cs)
				}
				meter.release(ct)
			}
			if radixWords := limbs.FromWords64ArenaLimbs((precBits+128)/64 + 4); radixWords > 0 {
				if rb, ok := arithmeticMul(uint64(radixWords), 8); ok {
					rt, rs := meter.admitObject(rb)
					if rs.code != 0 {
						return Decimal{}, 0, evaluationFailure(op, rs)
					}
					meter.release(rt)
				}
			}
			wordsPerBall := (precBits+128)/64 + 4
			if s := meter.phase(uint64(wordsPerBall), 0); s.code != 0 {
				return Decimal{}, 0, evaluationFailure(op, s)
			}
		}

		ws.Reset()
		if budget.MaxWork != 0 {
			if meter.remaining == 0 {
				return Decimal{}, 0, evaluationFailure(op, meter.unitRefusal())
			}
			ws.MaxSteps = meter.remaining
		} else {
			ws.MaxSteps = 0
		}

		b, rng := eval(ws, precBits)
		if ws.Aborted() {
			if budget.MaxWork != 0 {
				return Decimal{}, 0, evaluationFailure(op, meter.unitRefusal())
			}
			return Decimal{}, 0, newError(op, ErrInsufficientStorage)
		}
		if budget.MaxWork != 0 && ws.Steps > 0 {
			if s := meter.phase(ws.Steps, 0); s.code != 0 {
				return Decimal{}, 0, evaluationFailure(op, s)
			}
		}

		switch rng {
		case ballRangeHuge:
			if ctx.guarded() {
				return ballFinishOverflow(&meter, rangeNeg, ctx, op)
			}
			return contextFailure(op, ErrExponentRange)
		case ballRangeTiny:
			if ctx.guarded() {
				return ballFinishTinyUnderflow(&meter, rangeNeg, ctx, op)
			}
			return contextFailure(op, ErrExponentRange)
		case ballRangeWide:
			precBits *= 2
			continue
		case ballRangeNearOneAbove:
			return ballFinishNearOne(true, rangeNeg, ctx, budget, op)
		case ballRangeNearOneBelow:
			return ballFinishNearOne(false, rangeNeg, ctx, budget, op)
		}

		if b.IsWide() {
			precBits *= 2
			continue
		}

		// O(1) certified out-of-range check before decimal scaling so extreme
		// results (e.g. exp(5e9) or (-2)^4294967297) settle without Pow10.
		if topBit, bNeg, ok := ballCertifiedTopBit(b); ok {
			approxAdj := ballApproxAdj(topBit)
			if ctx.guarded() {
				if approxAdj > int64(ctx.emax)+3 {
					return ballFinishOverflow(&meter, bNeg, ctx, op)
				}
				if approxAdj < etiny-3 {
					return ballFinishTinyUnderflow(&meter, bNeg, ctx, op)
				}
			} else {
				approxExp10 := approxAdj - int64(ctx.precision) + 1
				if approxExp10 > math.MaxInt32+3 || approxExp10 < math.MinInt32-3 {
					return contextFailure(op, ErrExponentRange)
				}
			}
		}

		ws.Steps = 0
		if budget.MaxWork != 0 {
			if meter.remaining == 0 {
				return Decimal{}, 0, evaluationFailure(op, meter.unitRefusal())
			}
			ws.MaxSteps = meter.remaining
		}
		limbs18, exp10, hc, neg, decided := ball.BallRoundDecimal(ws, b, ctx.precision, etiny, ctx.guarded())
		if ws.Aborted() {
			if budget.MaxWork != 0 {
				return Decimal{}, 0, evaluationFailure(op, meter.unitRefusal())
			}
			return Decimal{}, 0, newError(op, ErrInsufficientStorage)
		}
		if budget.MaxWork != 0 && ws.Steps > 0 {
			if s := meter.phase(ws.Steps, 0); s.code != 0 {
				return Decimal{}, 0, evaluationFailure(op, s)
			}
		}
		if decided {
			if cap(limbs18) == 0 {
				var z [1]uint64
				limbs18 = z[:0]
			}
			out, verdict := roundContext(limbs18, divHalf(hc), exp10, etiny, exp10, neg, &ctx)
			return ballPublishVerdict(&meter, out, verdict, neg, ctx, op)
		}
		precBits *= 2
	}
}

// ballMagLowerSigned reports whether Tier-2 Ball b has a certified nonzero sign
// (interval excludes 0) and returns an estimate of floor(log2(|b|)).
func ballCertifiedTopBit(b ball.Ball) (topBit int64, neg bool, ok bool) {
	if b.IsWide() || b.IsZero() {
		return 0, false, false
	}
	pb := b.PrecisionBits()
	if pb == 0 {
		return 0, false, false
	}
	midTop := b.Exp + int64(pb) // 2^(midTop-1) <= |mid| < 2^midTop
	if b.RadMant != 0 {
		radTop := b.RadExp + int64(bits.Len32(b.RadMant))
		// Require rad < |mid| / 4 so sign and magnitude are tightly certified.
		if radTop >= midTop-2 {
			return 0, false, false
		}
	}
	return midTop - 1, b.Negative, true
}

// ballAdmitExtraBits checks that a range-reduction precision of extraBits
// beyond precBits is admissible under budget before allocating scratch.
func ballAdmitExtraBits(meter *evaluationMeter, extraBits int64, op string) error {
	if extraBits <= 0 {
		return nil
	}
	if extraBits > int64(math.MaxInt/64) {
		if meter.budget.MaxWork != 0 {
			return evaluationFailure(op, meter.unitRefusal())
		}
		return newError(op, ErrInsufficientStorage)
	}
	if meter.budget.MaxWork == 0 && meter.budget.MaxAllocBytes == 0 {
		return nil
	}
	words := uint64((extraBits+63)/64 + 8)
	bytes, ok := arithmeticMul(words, 128*8)
	if ok {
		bytes, ok = arithmeticAdd(bytes, 16<<10)
	}
	if !ok {
		if meter.budget.MaxWork != 0 {
			return evaluationFailure(op, meter.unitRefusal())
		}
		return newError(op, ErrInsufficientStorage)
	}
	ticket, s := meter.admitObject(bytes)
	if s.code != 0 {
		return evaluationFailure(op, s)
	}
	meter.release(ticket)
	return nil
}

// ballTrigExtraBits returns the extra binary bits needed to preserve all
// fractional bits of a large trig argument |x| >= 1 before pi/2 reduction.
func ballTrigExtraBits(adj int64) int64 {
	if adj <= 0 {
		return 0
	}
	// ceil(adj * log2(10)) + 96
	if adj > 1<<30 {
		return (1 << 30) * 4
	}
	return adj*3322/1000 + 128
}
