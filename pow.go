// SPDX-License-Identifier: Apache-2.0

package decimal

import (
	"math"
	"math/bits"

	"github.com/0xCarbon/decimal/core/arith"
	"github.com/0xCarbon/decimal/core/limbs"
)

// How Pow computes integer powers: write the operand's
// coefficient as C = c·10^z with c free of trailing zeros, and m = |n|.
//
//   - The exact path multiplies c by binary exponentiation over exact
//     base-10⁹ limbs, sized from a digit bracket of c^m computed in 64-bit
//     fixed point. The bare form appends the m·z zeros of the
//     repeated-multiplication cohort; at finite precision they are an
//     exponent shift.
//   - At finite precision p, when c^m certainly has more than p+1 digits,
//     a Ziv loop brackets C^m between a truncated power rounded down (L)
//     and one rounded up (U) at w digits, and accepts when both share the
//     (p+1)-digit prefix at U's fixed exponent. The true value then has
//     that prefix and a nonzero tail, so the context finisher rounds it
//     once in any mode. Otherwise w doubles; once w reaches the bracket's
//     upper bound the exact path decides.
//
// Correctness never rests on an approximation: the bracket and the
// interval are rigorous bounds, and every rounding is decided from an
// exact prefix and an exact class; the kernel uses no math/big.

const powRemedy = "non-terminating power: supply a finite-precision context (Context.Pow)"

// Pow returns x^n exactly. For n ≥ 0 the result is the
// repeated-multiplication cohort: C^n at exponent n·e, so 1.10² is
// 1.2100. 0⁰ is 1, the empty product (GDA's power gives NaN; a documented
// deviation). For n < 0 the result is the reciprocal of x^|n| when it
// terminates, at the reciprocal-then-multiply exponent (2⁻³ is 0.125);
// otherwise, as for 3⁻¹, Pow returns a *Error with Condition Inexact
// and a remedy naming Context.Pow. 0ⁿ with n < 0 returns
// ErrDivisionByZero, and an exponent outside int32 returns
// ErrExponentRange.
func (d Decimal) Pow(n int32) (Decimal, error) {
	result, _, err := d.powUnlimited(n, limits{}, "Pow", nil)
	return result, err
}

// Pow rounds d^n once to c's precision in c's mode, with guards and traps. An
// exact power keeps the exponent nearest the cohort's that fits the precision,
// reporting Rounded when only zeros are dropped. n = 1 is RoundToPrecision and
// n = −1 is Div of one by d. ExactContext behaves as Decimal.Pow.
func (c Context) Pow(d Decimal, n int32) (Decimal, Conditions, error) {
	return d.powContext(n, c, c.limits(), "Context.Pow", nil)
}

// powCount records kernel work for the counted-loop tests and carries the
// package-internal test seam. Production calls pass nil.
type powCount struct {
	work     uint64   // Mul-family units: t(a)·t(b)+a+b per multiply, digit reads, appended zeros
	div      divCount // Div-family units of the reciprocal divisions
	levels   []uint64 // widths of the truncated levels run
	exact    bool     // the exact power ran
	escalate bool     // seam: reject every truncated level (forces the exact fallback)
}

func (c *powCount) add(n uint64) {
	if c != nil {
		c.work += n
	}
}

func (c *powCount) divCounter() *divCount {
	if c == nil {
		return nil
	}
	return &c.div
}

// powMagnitude is |n| without overflow at MinInt32.
func powMagnitude(n int32) uint64 {
	if n < 0 {
		return uint64(-int64(n))
	}
	return uint64(n)
}

// powLog10Two is ⌊log10(2)·2⁶⁴⌋; the next integer is an upper bound.
const powLog10Two = 5553023288523357132

// powLog2 brackets log2(y) for y ∈ [1, 2) held in Q1.63 as Y = y·2⁶³, in
// Q0.62: the bits of the repeated-squaring expansion under rounding down
// give a lower bound B (log2 y ≥ B·2⁻⁶²), and under rounding up an upper
// bound (log2 y < (B+1)·2⁻⁶²). Each process keeps y^(2^k)/2^(B_k) between
// 1 and 2 on its side of the true value, so the bounds are rigorous.
func powLog2(y uint64, up bool) uint64 {
	var b uint64
	for range 62 {
		hi, lo := bits.Mul64(y, y) // y²·2¹²⁶
		var bit uint64
		switch {
		case hi >= 1<<63: // y² ≥ 2: halve
			bit, y = 1, hi // ⌊y²·2⁶²⌋
			if up && lo != 0 {
				y++ // y < 2 keeps hi+1 below 2⁶⁴
			}
		case up:
			v, carry := bits.Add64(hi<<1|lo>>63, 0, 0)
			if lo<<1 != 0 {
				v, carry = bits.Add64(v, 1, 0)
			}
			if carry != 0 { // ⌈y²⌉ is exactly 2
				bit, y = 1, 1<<63
			} else {
				y = v
			}
		default:
			y = hi<<1 | lo>>63
		}
		b = b<<1 | bit
	}
	return b
}

// powLog is a bracket of λ = log10(M/10¹⁸) for the leading 19 digits M of
// c in Q0.64: lo ≤ λ(M) and hi ≥ λ(M′), with M′ = M+1 when M truncates c
// (one reports hi ≥ 1). It is computed once per call.
type powLog struct {
	lo, hi uint64
	one    bool
}

// powLog10 is log10(M/10¹⁸) for M ∈ [10¹⁸, 10¹⁹] in Q0.64, rounded down
// or up; one reports an upward value of at least 1.
// Uses math.Log10 with a rigorous ±4 ULP (±2^-50) enclosure so every digit
// bracket stays mathematically certified without the 62-step powLog2 loop.
func powLog10(m uint64, up bool) (uint64, bool) {
	const ten18 = 1_000_000_000_000_000_000
	const ten19 = 10_000_000_000_000_000_000
	if m <= ten18 {
		return 0, false
	}
	if m >= ten19 {
		if up {
			return 0, true
		}
		return math.MaxUint64, false
	}
	v := math.Log10(float64(m) * 1e-18)
	const margin = 0x1p-50 // > 4 ULPs of 1.0, covers float64(m), *1e-18, and math.Log10 error
	if !up {
		lo := v - margin
		if lo <= 0 {
			return 0, false
		}
		return uint64(lo * 0x1p64), false
	}
	hi := v + margin
	if hi >= 1.0 {
		return 0, true
	}
	u := uint64(hi * 0x1p64)
	if u == math.MaxUint64 {
		return 0, true
	}
	return u + 1, false
}

func newPowLog(m uint64, exact bool) powLog {
	lo, _ := powLog10(m, false)
	if !exact {
		m++
	}
	hi, one := powLog10(m, true)
	return powLog{lo: lo, hi: hi, one: one}
}

// powLogFull is the bracket the estimators use when only the digit count
// is known: every partial power is bounded by k·d digits.
var powLogFull = powLog{one: true}

// digits brackets D = digits(c^k) for a d-digit c: D = k(d−1) +
// ⌊k·log10 m′⌋ + 1 with m′ ∈ [M, M+1)/10¹⁸, so lo uses λ.lo and hi uses
// λ.hi. With λ.hi < 1, ⌊k·λ.hi⌋ ≤ k−1 keeps hi ≤ k·d (c < 10^d); λ.hi ≥ 1
// (one) gives k·d itself. Every product is checked; ok is false when k·d
// leaves the int64/4 range the exponent arithmetic needs.
func (l powLog) digits(d, k uint64) (lo, hi uint64, ok bool) {
	if k == 0 {
		return 1, 1, true
	}
	cap, ok1 := arithmeticMul(k, d)
	if !ok1 || cap > math.MaxInt64/4 {
		return 0, 0, false
	}
	base := cap - k // k(d−1)
	f, _ := bits.Mul64(k, l.lo)
	lo = base + f + 1
	hi = cap
	if !l.one {
		g, _ := bits.Mul64(k, l.hi)
		hi = base + g + 1
	}
	return lo, hi, true
}

// powPlan is the exact binary-exponentiation plan of c^m (left to right:
// square, then multiply by c on a set bit): its charge Σ t(a)·t(b)+a+b over
// the steps with a and b from the bracket of each partial power, the limb
// capacity each product buffer needs, and the bracket of the result.
type powPlan struct {
	charge, limbs uint64
	lo, hi        uint64
	ok            bool
}

func powStepCharge(a, b uint64) (uint64, bool) {
	ta, tb := tariffTiles(a), tariffTiles(b)
	tiles, ok1 := arithmeticMul(ta, tb)
	total, ok2 := checkedSum(tiles, a, b)
	return total, ok1 && ok2
}

func newPowPlan(l powLog, d, m uint64) powPlan {
	p := powPlan{limbs: digitLimbs(d), ok: true}
	td := digitLimbs(d)
	k := uint64(1)
	for i := bits.Len64(m) - 2; i >= 0; i-- {
		_, h, _ := l.digits(d, k) // fails only if the final bracket does (k ≤ m)
		sq, ok2 := powStepCharge(h, h)
		var ok bool
		p.charge, ok = checkedSum(p.charge, sq)
		p.ok = p.ok && ok && ok2
		p.limbs = max(p.limbs, 2*digitLimbs(h))
		k *= 2
		if m>>uint(i)&1 == 1 {
			_, h, _ = l.digits(d, k)
			mul, ok2 := powStepCharge(h, d)
			p.charge, ok = checkedSum(p.charge, mul)
			p.ok = p.ok && ok && ok2
			p.limbs = max(p.limbs, digitLimbs(h)+td)
			k++
		}
	}
	var ok bool
	p.lo, p.hi, ok = l.digits(d, m)
	p.ok = p.ok && ok
	return p
}

// newPowPlanBound bounds newPowPlan(l, d, m) for every m ≤ mMax: the step
// i places from the end squares c^k with k ≤ ⌊mMax/2^(i+1)⌋ and may
// multiply c^k′ by c with k′ < ⌊mMax/2^i⌋, and the bracket is monotone in
// k. The estimators use it where the exponent is known only by a bound.
func newPowPlanBound(l powLog, d, mMax uint64) powPlan {
	p := powPlan{limbs: digitLimbs(d), ok: true}
	td := digitLimbs(d)
	for i := bits.Len64(mMax) - 2; i >= 0; i-- {
		_, hs, ok1 := l.digits(d, mMax>>uint(i+1))
		_, hm, ok2 := l.digits(d, mMax>>uint(i))
		sq, ok3 := powStepCharge(hs, hs)
		mul, ok4 := powStepCharge(hm, d)
		var ok5 bool
		p.charge, ok5 = checkedSum(p.charge, sq, mul)
		p.ok = p.ok && ok1 && ok2 && ok3 && ok4 && ok5
		p.limbs = max(p.limbs, 2*digitLimbs(hs), digitLimbs(hm)+td)
	}
	var ok bool
	p.lo, p.hi, ok = l.digits(d, mMax)
	p.ok = p.ok && ok
	return p
}

// powStackLimbs holds the scratch of every Decimal128 truncated level and
// of exact powers of up to about 250 digits.
const powStackLimbs = 80

// powArena hands out consecutive, capacity-bounded slices of one scratch
// buffer, so a kernel's buffers are one allocation (or the caller's stack).
type powArena struct{ buf []uint64 }

func (a *powArena) take(n uint64) []uint64 {
	s := a.buf[:n:n]
	a.buf = a.buf[n:]
	return s
}

// powScratch returns total limbs from the caller's stack when they fit,
// after physical admission of the heap plan and a result of resultDigits.
func powScratch(stack *[powStackLimbs]uint64, total, resultDigits uint64) (powArena, bool) {
	if !divAdmitted(total, resultDigits) {
		return powArena{}, false
	}
	if total <= powStackLimbs {
		buf := stack[:total]
		clear(buf)
		return powArena{buf: buf}, true
	}
	return powArena{buf: make([]uint64, total)}, true
}

// powView is a read-only view of trimmed limbs.
func powView(r []uint64) coefficientView { return coefficientView{slow: r, count: len(r)} }

// powTop returns the leading 19 digits of a dfull-digit coefficient,
// padded with zeros when it is shorter.
func powTop(v *coefficientView, dfull uint64) uint64 {
	ls := v.limbs()
	i := len(ls) - 1
	m := ls[i]
	digits := int(limbDigits(ls[i]))
	if i--; i >= 0 {
		if digits+decimalLimbDigits <= 19 {
			m = m*decimalLimbBase + ls[i]
			digits += decimalLimbDigits
		} else {
			keep := 19 - digits
			q, _ := divPow10Word(ls[i], decimalLimbDigits-keep)
			return m*pow10Words[keep] + q
		}
	}
	if digits < 19 {
		m *= pow10Words[19-digits]
	}
	return m
}

// powTruncate writes ⌊v/10^s⌋ into out (which has room for it) and returns
// it trimmed.
func powTruncate(v *coefficientView, s uint64, out []uint64) []uint64 {
	clear(out)
	return trimLimbs(out[:shiftLimbsRight(out, v.limbs(), s)])
}

// powStrip is c = C/10^z as a view: a subslice of C's limbs when z is a
// whole number of limbs, otherwise a shifted copy in buf.
func powStrip(v *coefficientView, z uint64, buf []uint64) coefficientView {
	if z == 0 {
		return *v
	}
	if z%decimalLimbDigits == 0 && v.slow != nil {
		s := v.slow[z/decimalLimbDigits:]
		return coefficientView{slow: s, count: len(s)}
	}
	return powView(powTruncate(v, z, buf))
}

// powStripLimbs is the scratch powStrip needs.
func powStripLimbs(v *coefficientView, z, dc uint64) uint64 {
	if z == 0 || z%decimalLimbDigits == 0 && v.slow != nil {
		return 0
	}
	return digitLimbs(dc)
}

// powMultiply writes a·b into out (cleared, len(a)+len(b) limbs), counts
// t(a)·t(b)+a+b and returns the trimmed product.
func powMultiply(out []uint64, a, b *coefficientView, cnt *powCount) []uint64 {
	return powMultiplyWithScratch(out, a, b, nil, cnt)
}

func powMultiplyWithScratch(out []uint64, a, b *coefficientView, scratch []uint64, cnt *powCount) []uint64 {
	out = out[:a.count+b.count]
	clear(out)
	fillMultiplyWithScratch(out, a, b, scratch)
	if cnt != nil {
		da, _ := arithmeticDigits(a)
		db, _ := arithmeticDigits(b)
		cnt.add(uint64(a.count*b.count) + da + db)
	}
	return trimLimbs(out)
}

// powExact computes c^m for m ≥ 1 by left-to-right binary exponentiation
// over exact limbs. x and y hold the plan's limbs plus one spare each; the
// result, trimmed, keeps a zero limb beyond its length for a rounding
// carry.
func powExact(c *coefficientView, m uint64, x, y []uint64, cnt *powCount) []uint64 {
	cur := x[:c.count]
	for i := range cur {
		cur[i] = c.limb(i)
	}
	var scratch []uint64
	if maxHalf := len(x) / 2; maxHalf > 180 {
		need := max(limbs.SqrScratch(maxHalf), limbs.MulScratch(len(x), c.count))
		if need > 512 {
			scratch = make([]uint64, need)
		}
	}
	for i := bits.Len64(m) - 2; i >= 0; i-- {
		v := powView(cur)
		cur = powMultiplyWithScratch(y, &v, &v, scratch, cnt)
		x, y = y, x
		if m>>uint(i)&1 == 1 {
			v = powView(cur)
			cur = powMultiplyWithScratch(y, &v, c, scratch, cnt)
			x, y = y, x
		}
	}
	// The product buffers are one limb longer than any product.
	clear(x[len(cur):])
	return cur
}

// powPublish publishes an exact coefficient r followed by zeros trailing
// zeros, at exponent, after the final digit cap. W = B was admitted before
// the work. The result never aliases scratch.
func powPublish(r []uint64, zeros uint64, exponent int64, negative bool, budget limits, op string, cnt *powCount) (Decimal, error) {
	if exponent < math.MinInt32 || exponent > math.MaxInt32 {
		return arithmeticFailure(op, ErrExponentRange)
	}
	n, ok := arithmeticAdd(limbsDigits(r), zeros)
	if !ok || !admitted(budget.MaxDigits, n, true) {
		return arithmeticFailure(op, ErrInsufficientStorage)
	}
	e := int32(exponent)
	if zeros == 0 {
		if n <= 38 {
			return publishInlineArithmetic(r, e, negative), nil
		}
		return publishScratch(r, e, negative), nil
	}
	cnt.add(zeros)
	count := digitLimbs(n)
	if n <= 38 {
		var inline [3]uint64
		out := inline[:count]
		powShiftLeft(out, r, zeros)
		return publishInlineArithmetic(out, e, negative), nil
	}
	if count <= slowStackLimbs {
		var small [slowStackLimbs]uint64
		out := small[:count]
		powShiftLeft(out, r, zeros)
		return publishScratch(out, e, negative), nil
	}
	if _, err := arithmeticLimbCount(n, op); err != nil {
		return Decimal{}, err
	}
	out := make([]uint64, count)
	powShiftLeft(out, r, zeros)
	return publishOwned(out, e, negative), nil
}

// powShiftLeft writes r·10^k into out, which holds exactly that many limbs.
func powShiftLeft(out, r []uint64, k uint64) {
	clear(out)
	whole, part := k/decimalLimbDigits, k%decimalLimbDigits
	if part == 0 {
		copy(out[whole:], r)
		return
	}
	factor := pow10Words[part]
	var carry uint64
	for i, limb := range r {
		hi, lo := bits.Mul64(limb, factor)
		lo, c := bits.Add64(lo, carry, 0)
		hi += c
		q, rem := limbs.DivBase128(hi, lo)
		out[whole+uint64(i)] = rem
		carry = q
	}
	if carry != 0 {
		out[whole+uint64(len(r))] = carry
	}
}

// powOperand is the reduced operand: C = c·10^z with d = digits(c), and
// its leading-digit bracket. scan is the work of finding z: the ⌊z/9⌋
// zero limbs and the limb holding c's last digit, at most t(dfull).
type powOperand struct {
	v        coefficientView // C
	dfull, z uint64
	d        uint64 // digits(c)
	scan     uint64
	log      powLog
}

func newPowOperand(x Decimal) powOperand {
	o := powOperand{v: coefficientViewOf(x)}
	o.dfull, _ = arithmeticDigits(&o.v)
	o.z = countTrailingZeros(&o.v)
	o.d = o.dfull - o.z
	o.scan = o.z/9 + 1
	o.log = newPowLog(powTop(&o.v, o.dfull), o.d <= 19)
	return o
}

// lastDigit is c's lowest digit.
func (o *powOperand) lastDigit() uint32 { return quantizeDigit(&o.v, o.z) }

// powZero is x^n for a zero x and n ≠ 0: an unsigned zero at n·e, or
// ErrDivisionByZero for n < 0. finalWork is W for one digit.
func powZero(n int32, e int32, finalWork uint64, budget limits, op string) (Decimal, Conditions, error) {
	if n < 0 {
		return contextFailure(op, ErrDivisionByZero)
	}
	exponent := int64(n) * int64(e)
	if exponent < math.MinInt32 || exponent > math.MaxInt32 {
		return contextFailure(op, ErrExponentRange)
	}
	if !admitted(budget.MaxDigits, 1, true) || !admitted(budget.MaxWork, finalWork, true) {
		return contextFailure(op, ErrInsufficientStorage)
	}
	return zeroDecimal(int32(exponent)), 0, nil
}

// powUnlimited is bare Pow and a context with unlimited precision.
func (d Decimal) powUnlimited(n int32, budget limits, op string, cnt *powCount) (Decimal, Conditions, error) {
	switch {
	case n == 0:
		if !admitted(budget.MaxDigits, 1, true) || !admitted(budget.MaxWork, 1, true) {
			return contextFailure(op, ErrInsufficientStorage)
		}
		return New(1, 0), 0, nil
	case d.isZero():
		return powZero(n, d.exponent(), 1, budget, op)
	case n == 1:
		return d.roundToPrecision(Context{}.withLimits(budget), op)
	case n == -1:
		result, conditions, err := One().divUnlimited(d, budget, op)
		if ce, ok := err.(*Error); ok && ce.Remedy == divRemedy {
			ce.Remedy = powRemedy
		}
		return result, conditions, err
	}
	if cnt == nil && budget.MaxWork == 0 && d.slow == nil {
		if n > 1 {
			if a, b, ok := powInlineFactors(d, n); ok {
				if result, ok := inlineMul(a, b); ok {
					if budget.MaxDigits != 0 && result.CoefficientDigits() > budget.MaxDigits {
						return Decimal{}, 0, budgetError(op, AxisDigits, budget.MaxDigits)
					}
					return result, 0, nil
				}
			}
		} else if n < -1 && d.words.hi == 0 {
			if result, ok := powInlineReciprocal(d, powMagnitude(n), budget); ok {
				return result, 0, nil
			}
		}
	}
	o := newPowOperand(d)
	cnt.add(o.scan)
	m := powMagnitude(n)
	negative := d.negative() && n&1 != 0
	var result Decimal
	var err error
	if n > 0 {
		result, err = o.powPositive(m, d.exponent(), negative, budget, op, cnt)
	} else {
		result, err = o.powReciprocal(m, d.exponent(), negative, budget, op, cnt)
	}
	return result, 0, err
}

// powInlineReciprocal computes x^(-m) (m >= 2) inline for a 1-word nonzero x
// when the exact terminating reciprocal fits in uint128. Defers on non-terminating,
// overflow, or budget refusal.
func powInlineReciprocal(d Decimal, m uint64, budget limits) (Decimal, bool) {
	w, z := arith.StripTrailingZeros10Word(d.words.lo, 19)
	neg := d.negative() && m&1 != 0
	var coeff uint128
	var a uint64
	switch {
	case w == 1:
		coeff = uint128{lo: 1}
	case w&(w-1) == 0:
		a = uint64(bits.TrailingZeros64(w))
		power, ok := arithmeticMul(a, m)
		if !ok || power > 27 {
			return Decimal{}, false
		}
		coeff = uint128{lo: pow5Words[power]}
	default:
		cur := w
		for cur > 1 {
			q5 := cur * inv5Pow1
			if q5 > math.MaxUint64/5 {
				return Decimal{}, false
			}
			cur = q5
			a++
		}
		power, ok := arithmeticMul(a, m)
		if !ok || power >= 128 {
			return Decimal{}, false
		}
		if power < 64 {
			coeff = uint128{lo: 1 << power}
		} else {
			coeff = uint128{hi: 1 << (power - 64)}
		}
	}
	shift, ok1 := arithmeticAdd(uint64(z), a)
	scale, ok2 := arithmeticMul(m, shift)
	if !ok1 || !ok2 || scale > math.MaxInt64/2 {
		return Decimal{}, false
	}
	exp := -int64(m)*int64(d.exponent()) - int64(scale)
	if exp < math.MinInt32 || exp > math.MaxInt32 {
		return Decimal{}, false
	}
	res := inlineDecimal(coeff, int32(exp), neg)
	if budget.MaxDigits != 0 && res.CoefficientDigits() > budget.MaxDigits {
		return Decimal{}, false
	}
	return res, true
}

// powInlineFactors returns inline a and b with a·b = x^n exactly, in the
// repeated-multiplication cohort (coefficient C^n at exponent n·e), for a
// nonzero inline x and n ≥ 2: left-to-right binary exponentiation whose
// every multiplication but the last is an exact inline product. The last
// is left to the caller, who may round it. ok is false when a partial
// power leaves 128 bits or its exponent leaves int32.
func powInlineFactors(x Decimal, n int32) (a, b Decimal, ok bool) {
	acc := x
	for bit := bits.Len32(uint32(n)) - 2; ; bit-- {
		odd := n>>uint(bit)&1 != 0
		if bit == 0 && !odd {
			return acc, acc, true
		}
		if acc, ok = inlineMul(acc, acc); !ok {
			return Decimal{}, Decimal{}, false
		}
		if odd {
			if bit == 0 {
				return acc, x, true
			}
			if acc, ok = inlineMul(acc, x); !ok {
				return Decimal{}, Decimal{}, false
			}
		}
	}
}

// powWideOdd returns the coefficient C^n and the cohort exponent n·e of a
// nonzero inline x for an odd n ≥ 3 that powInlineFactors declines: the
// partial power C^((n−1)/2) is inline but its square is not, and the square
// times C still fits 256 bits. With powInlineFactors, whose final product
// of two inline factors covers every even n and every odd n with an inline
// square, this serves every power below 2^256. ok is false for an even n,
// a wider partial power, a product of 2^256 or more and a partial exponent
// outside int32.
//
//go:noinline
func powWideOdd(x Decimal, n int32) (power wide256, exponent int64, ok bool) {
	if n&1 == 0 {
		return wide256{}, 0, false
	}
	half := x
	if h := n >> 1; h > 1 {
		a, b, ok := powInlineFactors(x, h)
		if !ok {
			return wide256{}, 0, false
		}
		if half, ok = inlineMul(a, b); !ok {
			return wide256{}, 0, false
		}
	}
	power = sqrWide(half.words)
	if !power.mulWords(x.words) {
		return wide256{}, 0, false
	}
	return power, int64(n) * int64(x.exponent()), true
}

// powPositive is the bare exact power for n = m ≥ 2: c^m followed by m·z
// zeros at exponent m·e.
func (o *powOperand) powPositive(m uint64, e int32, negative bool, budget limits, op string, cnt *powCount) (Decimal, error) {
	exponent := int64(m) * int64(e)
	if exponent < math.MinInt32 || exponent > math.MaxInt32 {
		return arithmeticFailure(op, ErrExponentRange)
	}
	plan := newPowPlan(o.log, o.d, m)
	zeros, ok1 := arithmeticMul(m, o.z)
	lo, ok2 := arithmeticAdd(plan.lo, zeros)
	hi, ok3 := arithmeticAdd(plan.hi, zeros)
	charge, ok4 := checkedSum(plan.charge, zeros, o.scan)
	if !plan.ok || !ok1 || !ok2 || !ok3 || !ok4 {
		return arithmeticFailure(op, ErrInsufficientStorage)
	}
	if !admitted(budget.MaxDigits, lo, true) || !admitted(budget.MaxWork, charge, true) {
		return arithmeticFailure(op, ErrInsufficientStorage)
	}
	strip := powStripLimbs(&o.v, o.z, o.d)
	total, ok := checkedSum(2*(plan.limbs+1), strip)
	var stack [powStackLimbs]uint64
	arena, admittedPlan := powScratch(&stack, total, hi)
	if !ok || !admittedPlan {
		return arithmeticFailure(op, ErrInsufficientStorage)
	}
	x, y := arena.take(plan.limbs+1), arena.take(plan.limbs+1)
	c := powStrip(&o.v, o.z, arena.take(strip))
	if cnt != nil {
		cnt.exact = true
	}
	r := powExact(&c, m, x, y, cnt)
	return powPublish(r, zeros, exponent, negative, budget, op, cnt)
}

// powPredicateSteps is the base and the power removed per pass of the
// terminating-reciprocal test: 2²⁹ and 5¹² fit one limb.
func powPredicateSteps(five bool) (base, q, step uint64) {
	if five {
		return 5, 244_140_625, 12
	}
	return 2, 1 << 29, 29
}

// powPredicateMax bounds the exponent a of a d-digit c = 2^a (a <
// d·log2 10) or c = 5^a (a < d·log5 10).
func powPredicateMax(d uint64, five bool) uint64 {
	if five {
		return d/1000*1431 + d%1000*1431/1000
	}
	return d/1000*3322 + d%1000*3322/1000
}

// powPredicateCharge is the test's work bound t(d)·(1 + ⌊a_max/step⌋):
// each pass that divides by 2²⁹ (or 5¹²) touches at most t(d) limbs, and
// at most one pass fails or finishes on a single limb.
func powPredicateCharge(d uint64, five bool) (uint64, bool) {
	_, _, step := powPredicateSteps(five)
	return arithmeticMul(tariffTiles(d), 1+powPredicateMax(d, five)/step)
}

// powPredicate reports whether the trimmed limbs v (destroyed) are 2^a (or
// 5^a when five), and a.
func powPredicate(v []uint64, five bool, cnt *powCount) (uint64, bool) {
	base, q, step := powPredicateSteps(five)
	var a uint64
	for {
		cnt.add(uint64(len(v)))
		if len(v) == 1 && v[0] < q {
			x := v[0]
			for x > 1 {
				if x%base != 0 {
					return 0, false
				}
				x /= base
				a++
			}
			return a, x == 1
		}
		var r uint64
		for i := len(v) - 1; i >= 0; i-- {
			hi, lo := bits.Mul64(r, decimalLimbBase)
			lo, c := bits.Add64(lo, v[i], 0)
			hi += c
			v[i], r = bits.Div64(hi, lo, q)
		}
		if r != 0 {
			return 0, false
		}
		v = trimLimbs(v)
		a += step
	}
}

// powReciprocal is the bare exact power for n = −m ≤ −2. 1/x^m terminates
// iff c = 2^a or c = 5^b (Div's predicate on C); the value is then
// 5^(a·m) (or 2^(b·m)) at exponent −m·(e+z+a) (or +b), the cohort of
// Div(1, x)^m and of Div(1, x^m) alike.
func (o *powOperand) powReciprocal(m uint64, e int32, negative bool, budget limits, op string, cnt *powCount) (Decimal, error) {
	var five bool
	switch digit := o.lastDigit(); {
	case o.d == 1 && digit == 1:
	case digit%2 == 0:
	case digit == 5:
		five = true
	default:
		return Decimal{}, conditionError(op, Inexact, powRemedy)
	}
	var stack [powStackLimbs]uint64
	var a uint64
	prior := o.scan
	if o.d > 1 || o.lastDigit() != 1 {
		test, ok1 := powPredicateCharge(o.d, five)
		charge, ok2 := arithmeticAdd(prior, test)
		if !admitted(budget.MaxWork, charge, ok1 && ok2) {
			return arithmeticFailure(op, ErrInsufficientStorage)
		}
		prior = charge
		limbs := digitLimbs(o.d)
		arena, admittedCopy := powScratch(&stack, limbs, 0)
		if !admittedCopy {
			return arithmeticFailure(op, ErrInsufficientStorage)
		}
		v := powTruncate(&o.v, o.z, arena.take(limbs))
		var terminates bool
		if a, terminates = powPredicate(v, five, cnt); !terminates {
			return Decimal{}, conditionError(op, Inexact, powRemedy)
		}
	}
	shift, ok1 := arithmeticAdd(o.z, a)
	scale, ok2 := arithmeticMul(m, shift)
	if !ok1 || !ok2 || scale > math.MaxInt64/2 {
		return arithmeticFailure(op, ErrExponentRange)
	}
	exponent := -int64(m)*int64(e) - int64(scale)
	if exponent < math.MinInt32 || exponent > math.MaxInt32 {
		return arithmeticFailure(op, ErrExponentRange)
	}
	power, ok := arithmeticMul(a, m)
	if !ok {
		return arithmeticFailure(op, ErrInsufficientStorage)
	}
	// c = 2^a gives 5^(a·m), c = 5^b gives 2^(b·m), and c = 1 gives 1.
	base := uint64(5)
	if five {
		base = 2
	}
	if a == 0 {
		base = 1
	}
	bv := coefficientView{inline: [3]uint64{base}, count: 1}
	plan := newPowPlan(newPowLog(base*1_000_000_000_000_000_000, true), 1, power)
	charge, ok := arithmeticAdd(prior, plan.charge)
	if !plan.ok || !admitted(budget.MaxDigits, plan.lo, true) || !admitted(budget.MaxWork, charge, ok) {
		return arithmeticFailure(op, ErrInsufficientStorage)
	}
	arena, admittedPlan := powScratch(&stack, 2*(plan.limbs+1), plan.hi)
	if !admittedPlan {
		return arithmeticFailure(op, ErrInsufficientStorage)
	}
	x, y := arena.take(plan.limbs+1), arena.take(plan.limbs+1)
	if cnt != nil {
		cnt.exact = true
	}
	r := x[:1]
	r[0] = 1
	if power != 0 {
		r = powExact(&bv, power, x, y, cnt)
	}
	return powPublish(r, 0, exponent, negative, budget, op, cnt)
}

// powGuard is the guard digit count g = ⌈log10(2m)⌉ + 2.
func powGuard(m uint64) uint64 {
	g := uint64(0)
	for p := uint64(1); p < 2*m; p *= 10 {
		g++
	}
	return g + 2
}

// powDivCharge bounds the Div-kernel charge of 1 divided by a dy-digit
// integer at a numerator of at most dy+p+1 digits (the Div plan's reads +
// dy + 1, the normalization 2(tn+n+1) and the loop 2(tn−n+1)(n+1), with
// tn − n ≤ ⌈(p+1)/9⌉ for every divisor of at most dy digits).
func powDivCharge(dy, p uint64) (uint64, bool) {
	n := tariffTiles(dy)
	tn := tariffTiles(dy + p + 1)
	base, ok1 := checkedSum(dy+p+1, dy, 1)
	loop, ok2 := arithmeticMul((p+9)/9+1, n+1)
	loop, ok3 := arithmeticMul(loop, 2)
	norm, ok4 := arithmeticMul(tn+n+1, 2)
	total, ok5 := checkedSum(base, loop, norm)
	return total, ok1 && ok2 && ok3 && ok4 && ok5 && dy+p+1 > dy
}

// powDivLimbs is the division scratch for such a quotient: the numerator
// with its spare limb, the divisor, and a quotient with its carry limb.
func powDivLimbs(dy, p uint64) (num, den, quot uint64) {
	tn := digitLimbs(dy + p + 1)
	return tn + 1, digitLimbs(dy), tn + 1
}

// powLevelCharge is one truncated level's charge: two
// truncated exponentiations of at most 2⌈log2 m⌉ products each at
// t(w)²+2w, plus two reciprocal divisions for n < 0.
func powLevelCharge(w, m, p uint64, reciprocal bool) (uint64, bool) {
	tw := tariffTiles(w)
	product, ok1 := arithmeticMul(tw, tw)
	product, ok2 := checkedSum(product, w, w)
	steps, ok3 := arithmeticMul(4, uint64(bits.Len64(m-1)))
	charge, ok4 := arithmeticMul(steps, product)
	ok := ok1 && ok2 && ok3 && ok4
	if reciprocal {
		div, ok5 := powDivCharge(w, p)
		div, ok6 := arithmeticMul(div, 2)
		charge, ok = checkedSum(charge, div)
		ok = ok && ok5 && ok6
	}
	return charge, ok
}

// powLevelLimbs is one level's scratch: the two truncated bases and two
// running powers of w digits (each with a spare limb), one product buffer,
// and for n < 0 the division numerator, divisor and two quotients.
func powLevelLimbs(w, p uint64, reciprocal bool) uint64 {
	tw := digitLimbs(w)
	total := 4*(tw+1) + 2*tw + 1
	if reciprocal {
		num, den, quot := powDivLimbs(w, p)
		total += num + den + 2*quot
	}
	return total
}

// powExactLimbs is the context exact path's scratch: the plan's two
// product buffers, the stripped copy of c, the padded result of at most
// pad digits (n > 0) or the reciprocal division (n < 0). The path sizes
// pad by the result it can publish, min(p, Dhi + m·z); the estimator,
// which sees only a shape, passes p.
func powExactLimbs(plan powPlan, strip, pad, p uint64, reciprocal bool) uint64 {
	total := 2*(plan.limbs+1) + strip
	if reciprocal {
		num, den, quot := powDivLimbs(plan.hi, p)
		return total + num + den + quot
	}
	return total + digitLimbs(pad) + 1
}

// powTruncProduct multiplies a and b into prod, truncates the product to
// at most w digits (rounding up when up and a nonzero digit was dropped),
// and writes it into dst (cleared). It returns the result and the number
// of digits dropped.
func powTruncProduct(dst, prod []uint64, a, b *coefficientView, w uint64, up bool, cnt *powCount) ([]uint64, int64) {
	r := powMultiply(prod, a, b, cnt)
	var k uint64
	if dp := limbsDigits(r); dp > w {
		k = dp - w
		var droppedNonzero bool
		if up {
			v := powView(r)
			guard, sticky, _ := quantizeDiscard(&v, k)
			droppedNonzero = guard != 0 || sticky
		}
		shiftRightDigits(r, k)
		r = trimLimbs(r)
		if droppedNonzero {
			// A carry past r's top limb needs r = 10^(18·len(r)) − 1, so
			// w = 18·len(r) < dp and the product's cleared limbs hold it.
			r = incrementLimbs(r)
			if limbsDigits(r) > w { // exactly 10^w
				shiftRightDigits(r, 1)
				r = trimLimbs(r)
				k++
			}
		}
	}
	clear(dst)
	copy(dst, r)
	return dst[:len(r)], int64(k)
}

// powTruncPower brackets base^m at w digits from one side: base holds the
// truncated base at scale s (its value is base·10^s), and the result is
// r·10^scale.
func powTruncPower(base []uint64, s int64, m, w uint64, up bool, cur, prod []uint64, cnt *powCount) ([]uint64, int64) {
	clear(cur)
	r := cur[:copy(cur, base)]
	scale := s
	bv := powView(base)
	for i := bits.Len64(m) - 2; i >= 0; i-- {
		v := powView(r)
		var k int64
		r, k = powTruncProduct(cur, prod, &v, &v, w, up, cnt)
		scale = 2*scale + k
		if m>>uint(i)&1 == 1 {
			v = powView(r)
			r, k = powTruncProduct(cur, prod, &v, &bv, w, up, cnt)
			scale += s + k
		}
	}
	return r, scale
}

// powBounds brackets C^m at width w from both sides (U is a second
// truncated exponentiation, rounded up): lower·10^scaleL ≤ C^m ≤
// upper·10^scaleU, each of at most w digits.
func (o *powOperand) powBounds(m, w uint64, arena *powArena, cnt *powCount) (lower []uint64, scaleL int64, upper []uint64, scaleU int64) {
	tw := digitLimbs(w)
	baseL, baseU := arena.take(tw+1), arena.take(tw+1)
	curL, curU := arena.take(tw+1), arena.take(tw+1)
	prod := arena.take(2*tw + 1)
	// The truncated base: c itself when it has at most w digits, else its
	// leading w digits at scale dfull−w; the dropped part then contains
	// c's nonzero last digit, so the upward base is one unit more.
	var bl, bu []uint64
	var sl, su int64
	if o.d <= w {
		sl, su = int64(o.z), int64(o.z)
		bl = powTruncate(&o.v, o.z, baseL)
		bu = baseU[:copy(baseU, bl)]
		cnt.add(o.d)
	} else {
		s := o.dfull - w
		sl, su = int64(s), int64(s)
		bl = powTruncate(&o.v, s, baseL)
		copy(baseU, bl)
		bu = incrementLimbs(baseU[:len(bl)])
		if limbsDigits(bu) > w { // exactly 10^w
			shiftRightDigits(bu, 1)
			bu = trimLimbs(bu)
			su++
		}
		cnt.add(w)
	}
	lower, scaleL = powTruncPower(bl, sl, m, w, false, curL, prod, cnt)
	upper, scaleU = powTruncPower(bu, su, m, w, true, curU, prod, cnt)
	return lower, scaleL, upper, scaleU
}

// powLevel is one truncated Ziv level at width w. It returns the (p+1)-digit
// prefix Q of the value's magnitude at exponent f (relative to C^m, or to
// 1/C^m for n < 0), with the value strictly inside (Q, Q+1)·10^f, or ok =
// false when the level cannot decide.
func (o *powOperand) powLevel(m, w, p uint64, reciprocal bool, arena *powArena, cnt *powCount) (q []uint64, f int64, ok bool) {
	lower, scaleL, upper, scaleU := o.powBounds(m, w, arena, cnt)
	dl, du := limbsDigits(lower), limbsDigits(upper)
	if !reciprocal {
		// f is the exponent of U's (p+1)th digit.
		f = scaleU + int64(du) - 1 - int64(p)
		dropU, dropL := int64(du)-int64(p)-1, f-scaleL
		if dropU < 1 || dropL < 0 || dropL > int64(dl) {
			return nil, 0, false
		}
		cnt.add(du + dl)
		shiftRightDigits(upper, uint64(dropU))
		shiftRightDigits(lower, uint64(dropL))
		qu, ql := trimLimbs(upper), trimLimbs(lower)
		if sqrtCompare(qu, ql) != 0 || cnt != nil && cnt.escalate {
			return nil, 0, false
		}
		return qu, f, true
	}
	// 1/C^m ∈ [1/U, 1/L]: both quotients at the exponent f of the (p+1)th
	// digit of 1/L.
	num, den, quot := powDivLimbs(w, p)
	nb, db := arena.take(num), arena.take(den)
	qL, qU := arena.take(quot), arena.take(quot)
	one := coefficientView{inline: [3]uint64{1}, count: 1}
	f = -scaleL - int64(dl) - int64(p)
	sL := divSource{x: one, y: powView(lower), dx: 1, dy: dl, ideal: -scaleL}
	pl := sL.plan(f)
	sU := divSource{x: one, y: powView(upper), dx: 1, dy: du, ideal: -scaleU}
	pu := sU.plan(f)
	if !pl.ok || !pu.ok || pl.path != divDivide || pu.path != divDivide || pl.dn > w+p+1 || pu.dn > w+p+1 {
		return nil, 0, false
	}
	rl, _ := sL.divDigits(pl, nb, db, qL, cnt.divCounter())
	ru, classU := sU.divDigits(pu, nb, db, qU, cnt.divCounter())
	if limbsDigits(ru) != p+1 || classU == divExactClass || sqrtCompare(rl, ru) != 0 || cnt != nil && cnt.escalate {
		return nil, 0, false
	}
	return ru, f, true
}

// powContext is PowWithContext: the special cases, then the exact path
// when c^m may have at most p+1 digits, and the Ziv loop otherwise.
func (d Decimal) powContext(n int32, ctx Context, budget limits, op string, cnt *powCount) (Decimal, Conditions, error) {
	if ctx.precision == 0 {
		return d.powUnlimited(n, budget, op, cnt)
	}
	var etiny int64
	if ctx.guarded() {
		etiny = int64(ctx.emin) - (int64(ctx.precision) - 1)
	}
	switch {
	case n == 0:
		one := [2]uint64{1}
		return finishContext(one[:1:2], divExactClass, 0, etiny, 0, false, &ctx, 1, budget, op)
	case d.isZero():
		work, _ := contextFinalCharge(1, 1)
		return powZero(n, d.exponent(), work, budget, op)
	case n == 1:
		return d.roundToPrecision(ctx.withLimits(budget), op)
	case n == -1:
		return One().divContext(d, ctx, budget, op)
	}
	if cnt == nil && d.slow == nil && (budget.MaxWork == 0 || budget.MaxWork >= 1) {
		if n > 1 {
			// Skip exact 128/256-bit factor paths when d^n certainly exceeds 256 bits
			// (avoids wasted overflow trials on large powers like pow365-d128).
			var bitLen uint64
			if d.words.hi == 0 {
				bitLen = uint64(bits.Len64(d.words.lo))
			} else {
				bitLen = 64 + uint64(bits.Len64(d.words.hi))
			}
			// (bitLen - 1) * n < 256 is necessary for d^n < 2^256 (since d >= 2^(bitLen-1)).
			if bitLen <= 1 || (bitLen-1)*uint64(n) < 256 {
				if a, b, ok := powInlineFactors(d, n); ok {
					if exact, ok := inlineMul(a, b); ok {
						if contextExactFits(exact, ctx) {
							if budget.MaxDigits != 0 && exact.CoefficientDigits() > budget.MaxDigits {
								return Decimal{}, 0, budgetError(op, AxisDigits, budget.MaxDigits)
							}
							return exact, 0, nil
						}
						if rounded, events, ok := contextRoundInline(exact, ctx); ok {
							if budget.MaxDigits != 0 && rounded.CoefficientDigits() > budget.MaxDigits {
								return Decimal{}, 0, budgetError(op, AxisDigits, budget.MaxDigits)
							}
							return contextOutcome(rounded, events, ctx.traps, op)
						}
					} else if rounded, events, ok := contextRoundWide(mulWide(a.words, b.words), int64(a.exponent())+int64(b.exponent()), a.negative() != b.negative(), ctx); ok {
						if budget.MaxDigits != 0 && rounded.CoefficientDigits() > budget.MaxDigits {
							return Decimal{}, 0, budgetError(op, AxisDigits, budget.MaxDigits)
						}
						return contextOutcome(rounded, events, ctx.traps, op)
					}
				} else if power, exponent, ok := powWideOdd(d, n); ok {
					if rounded, events, ok := contextRoundWide(power, exponent, d.negative(), ctx); ok {
						if budget.MaxDigits != 0 && rounded.CoefficientDigits() > budget.MaxDigits {
							return Decimal{}, 0, budgetError(op, AxisDigits, budget.MaxDigits)
						}
						return contextOutcome(rounded, events, ctx.traps, op)
					}
				}
			}
		}
		if budget.MaxWork == 0 && ctx.precision <= 37 && ctx.rounding != Exact {
			if result, conditions, err, ok := d.powContextInline192(n, &ctx, etiny, budget.MaxDigits, op); ok {
				return result, conditions, err
			}
		}
	}
	o := newPowOperand(d)
	cnt.add(o.scan)
	m := powMagnitude(n)
	negative := d.negative() && n&1 != 0
	reciprocal := n < 0
	p := uint64(ctx.precision)
	dlo, dhi, ok := o.log.digits(o.d, m)
	zeros, ok2 := arithmeticMul(m, o.z)
	if !ok || !ok2 || zeros > math.MaxInt64/4 {
		return contextFailure(op, ErrInsufficientStorage)
	}
	me := int64(m) * int64(d.exponent()) // |m·e| ≤ 2⁶²
	mE := me + int64(zeros)              // the exponent of c^m
	if dlo <= p+1 {
		return o.powContextExact(m, me, mE, negative, reciprocal, &ctx, etiny, o.scan, budget, op, cnt)
	}
	// Here c^m has more than p+1 digits and a nonzero last digit: the value
	// needs more than p digits, except that 1/5^(b·m) = 2^(b·m)·10^(−b·m)
	// may be short (so a reciprocal of a c ending in 5 is decided below).
	shortReciprocal := reciprocal && o.lastDigit() == 5
	if ctx.rounding == Exact && !shortReciprocal {
		return contextExactRefusal(op)
	}
	// The value's adjusted exponent lies in [adjLo, adjHi].
	adjLo, adjHi := mE+int64(dlo)-1, mE+int64(dhi)-1
	if reciprocal {
		adjLo, adjHi = -mE-int64(dhi), -mE-int64(dlo)
	}
	precision := int64(p)
	if ctx.guarded() {
		if adjLo > int64(ctx.emax) {
			if ctx.rounding == Exact {
				return contextExactRefusal(op)
			}
			return contextOverflow(o.scan, negative, ctx, budget, op)
		}
		if adjHi < etiny-1 {
			// Below a tenth of the Etiny quantum: 0 or one quantum.
			empty := [1]uint64{}
			return finishContext(empty[:0:1], divBelow, etiny-1, etiny, etiny, negative, &ctx, o.scan, budget, op)
		}
	} else if !shortReciprocal && (adjLo-precision+1 > math.MaxInt32 || adjHi-precision+2 < math.MinInt32) ||
		shortReciprocal && ctx.rounding != Exact && adjLo-precision+1 > math.MaxInt32 {
		// A result exponent certainly outside int32. A short reciprocal may
		// be exact with fewer than p digits, so its exponent can sit above
		// adj − p + 1: only the upper edge is certain. Under Exact it is
		// not pre-decided at all, so an inexact value still reports the
		// Exact refusal first, as for n > 0 and Div.
		return contextFailure(op, ErrExponentRange)
	}
	charge := o.scan
	chargeOK := true
	w := p + 1 + powGuard(m)
	var stack [powStackLimbs]uint64
	for w < dhi {
		level, ok := powLevelCharge(w, m, p, reciprocal)
		charge, ok2 = arithmeticAdd(charge, level)
		chargeOK = chargeOK && ok && ok2
		if err := budget.checkWork(op, charge, chargeOK); err != nil {
			return Decimal{}, 0, err
		}
		levelLimbs := powLevelLimbs(w, p, reciprocal)
		if levelLimbs > powStackLimbs {
			if err := budget.checkAlloc(op, levelLimbs*8); err != nil {
				return Decimal{}, 0, err
			}
		}
		arena, admittedLevel := powScratch(&stack, levelLimbs, p+1)
		if !admittedLevel {
			return contextFailure(op, ErrInsufficientStorage)
		}
		if cnt != nil {
			cnt.levels = append(cnt.levels, w)
		}
		if q, f, accepted := o.powLevel(m, w, p, reciprocal, &arena, cnt); accepted {
			tPrime := f + me // Q is relative to C^m, and the value is C^m·10^(m·e)
			if reciprocal {
				tPrime = f - me
			}
			return finishContext(q, divBelow, tPrime, etiny, tPrime, negative, &ctx, charge, budget, op)
		}
		if w > math.MaxUint64/2 {
			break
		}
		w *= 2
	}
	if !chargeOK {
		charge = math.MaxUint64
	}
	return o.powContextExact(m, me, mE, negative, reciprocal, &ctx, etiny, charge, budget, op, cnt)
}

// powContextExact rounds the exact c^m (or its reciprocal) once. prior is
// the charge of the truncated levels already run.
func (o *powOperand) powContextExact(m uint64, me, mE int64, negative, reciprocal bool, ctx *Context, etiny int64, prior uint64, budget limits, op string, cnt *powCount) (Decimal, Conditions, error) {
	p := uint64(ctx.precision)
	plan := newPowPlan(o.log, o.d, m)
	charge, ok := arithmeticAdd(prior, plan.charge)
	ok = ok && plan.ok && prior != math.MaxUint64
	if reciprocal {
		div, ok2 := powDivCharge(plan.hi, p)
		charge, ok = arithmeticAdd(charge, div)
		ok = ok && ok2
	}
	if !plan.ok {
		return contextFailure(op, ErrInsufficientStorage)
	}
	if err := budget.checkWork(op, charge, ok); err != nil {
		return Decimal{}, 0, err
	}
	strip := powStripLimbs(&o.v, o.z, o.d)
	// A guarded overflow is already certain from the exact power's lower
	// digit bound. Apply the same finisher, charge and Exact precedence
	// before restoring any cohort zeros.
	if !reciprocal && ctx.guarded() && mE+int64(plan.lo)-1 > int64(ctx.emax) {
		if ctx.rounding == Exact {
			return contextExactRefusal(op)
		}
		return contextOverflow(charge, negative, *ctx, budget, op)
	}
	// Restore only cohort zeros that survive precision and Etiny. Zeros
	// below Etiny are discarded exactly; finishContext still records
	// Rounded from the original ideal exponent me.
	zeros := uint64(mE - me)
	if !reciprocal && ctx.guarded() {
		zeros = min(zeros, uint64(max(int64(0), mE-etiny)))
	}
	pad := p
	if !reciprocal && plan.hi <= p && zeros <= p-plan.hi {
		pad = plan.hi + zeros
	}
	// Only pre-decide the publication cap when every possible power fits
	// exactly, avoids guarded overflow and has a representable cohort
	// exponent. Exact/range refusals stay ahead of publication quotas.
	if !reciprocal && plan.hi <= p && budget.MaxDigits != 0 {
		loExponent := mE - int64(min(zeros, p-plan.lo))
		hiExponent := mE - int64(min(zeros, p-plan.hi))
		exact := !ctx.guarded() || mE >= etiny && mE+int64(plan.hi)-1 <= int64(ctx.emax)
		least := plan.lo + min(zeros, p-plan.lo)
		if exact && loExponent >= math.MinInt32 && hiExponent <= math.MaxInt32 && least > budget.MaxDigits {
			return Decimal{}, 0, budgetError(op, AxisDigits, budget.MaxDigits)
		}
	}
	var stack [powStackLimbs]uint64
	limbs, resultBound := powExactLimbs(plan, strip, pad, p, reciprocal), p+1
	if reciprocal {
		// Size the power independently of unused quotient precision.
		limbs, resultBound = 2*(plan.limbs+1)+strip, 0
	}
	if limbs > powStackLimbs {
		if err := budget.checkAlloc(op, limbs*8); err != nil {
			return Decimal{}, 0, err
		}
	}
	arena, admittedPlan := powScratch(&stack, limbs, resultBound)
	if !admittedPlan {
		return contextFailure(op, ErrInsufficientStorage)
	}
	x, y := arena.take(plan.limbs+1), arena.take(plan.limbs+1)
	c := powStrip(&o.v, o.z, arena.take(strip))
	if cnt != nil {
		cnt.exact = true
	}
	r := powExact(&c, m, x, y, cnt)
	if !reciprocal {
		// The cohort C^m·10^(m·e) = c^m·10^(mE): pad at most p − D of the
		// m·z zeros back, so an exact power that fits keeps the exponent
		// nearest m·e.
		dr := limbsDigits(r)
		var k uint64
		if dr < p {
			k = min(zeros, p-dr)
		}
		if k > 0 {
			count := digitLimbs(dr + k)
			buf := arena.take(digitLimbs(pad) + 1)
			powShiftLeft(buf[:count], r, k)
			r = buf[:count]
		}
		return finishContext(r, divExactClass, mE-int64(k), etiny, me, negative, ctx, charge, budget, op)
	}
	// 1/(c^m·10^mE) through the Div context kernel; its exact quotient is
	// stripped toward −mE, which leaves the reciprocal cohort.
	dr := limbsDigits(r)
	one := coefficientView{inline: [3]uint64{1}, count: 1}
	s := divSource{x: one, y: powView(r), dx: 1, dy: dr, ideal: -mE, negative: negative}
	tPrime, _ := divContextTarget(1, dr, -mE, *ctx)
	dp := s.plan(tPrime)
	live, ok := divScratchHeap(limbs, powStackLimbs)
	if !ok {
		return contextFailure(op, ErrInsufficientStorage)
	}
	return s.contextQuotient(dp, tPrime, etiny, ctx, charge, budget, op, cnt.divCounter(), live, true)
}

// fp192 is a normalized 192-bit unsigned binary floating-point number m * 2^exp
// with 2^191 <= m < 2^192 (MSB of m[2] set). Paired with an error bound err,
// it certifies the true value lies inside [m, m + err] * 2^exp.
type fp192 struct {
	m   [3]uint64
	exp int64
}

// pow10BinPos[k] = floor(10^(2^k) * 2^(-exp)) normalized to [2^191, 2^192).
// Padded to 32 entries so &31 indexing eliminates bounds checks.
var pow10BinPos = [32]fp192{
	0:  {[3]uint64{0x0000000000000000, 0x0000000000000000, 0xa000000000000000}, -188},
	1:  {[3]uint64{0x0000000000000000, 0x0000000000000000, 0xc800000000000000}, -185},
	2:  {[3]uint64{0x0000000000000000, 0x0000000000000000, 0x9c40000000000000}, -178},
	3:  {[3]uint64{0x0000000000000000, 0x0000000000000000, 0xbebc200000000000}, -165},
	4:  {[3]uint64{0x0000000000000000, 0x0000000000000000, 0x8e1bc9bf04000000}, -138},
	5:  {[3]uint64{0x0000000000000000, 0xf020000000000000, 0x9dc5ada82b70b59d}, -85},
	6:  {[3]uint64{0x50f8080000000000, 0x3cbf6b71c76b25fb, 0xc2781f49ffcfa6d5}, 21},
	7:  {[3]uint64{0x0234f3fd7b08dd39, 0xc66f336c36b10137, 0x93ba47c980e98cdf}, 234},
	8:  {[3]uint64{0x851e4cbf3de2f98a, 0xddbb901b98feeab7, 0xaa7eebfb9df9de8d}, 659},
	9:  {[3]uint64{0x9c6583981d134cba, 0xcc655c54bc5058f8, 0xe319a0aea60e91c6}, 1509},
	10: {[3]uint64{0x526b988275249b0f, 0x650d3d28f18b50ce, 0xc976758681750c17}, 3210},
	11: {[3]uint64{0x6a3197bbebe3034f, 0xa74d28ce329ace52, 0x9e8b3b5dc53d5de4}, 6612},
	12: {[3]uint64{0x65761fb2444e2267, 0xc94c153f804a4a92, 0xc46052028a20979a}, 13415},
	13: {[3]uint64{0x072b211aceb5055e, 0x0c7c2892305f4e12, 0x96a3a1d17faf211a}, 27022},
	14: {[3]uint64{0xeea4a43b2888144a, 0x6226e1134dc6c888, 0xb1485471f16603b5}, 54235},
	15: {[3]uint64{0xa3a3210f13afdf93, 0xb3c1068fdbaa558b, 0xf58a326a5783a749}, 108661},
	16: {[3]uint64{0x4ba19289c718ebe1, 0x71cf55536ae2e412, 0xeb81cf19f0160e7f}, 217514},
	17: {[3]uint64{0x1cd54215cfa3bc72, 0x084da5a21ee8580d, 0xd8a7940bfe7769bd}, 435220},
	18: {[3]uint64{0xf662839762ea5dc8, 0xe01ab22ec1c080a6, 0xb75b3786baad6104}, 870632},
	19: {[3]uint64{0x7c8bc2d930803234, 0x672f8d86f5c3f7ea, 0x835389e324b7c316}, 1741456},
	20: {[3]uint64{0xf3b04ad448277f26, 0x802f75412922cc45, 0x86bd34c256458f50}, 3483103},
	21: {[3]uint64{0x6b770ccd9d7b65fc, 0x078f5c33212ebf2b, 0x8dd53e24c84776a2}, 6966397},
	22: {[3]uint64{0x5e7e637731b66934, 0xe8682d57028ebfdd, 0x9d293029f9d3abca}, 13932985},
	23: {[3]uint64{0x31b4e55be541c7d7, 0x842994ac3a7f0e40, 0xc0f71767e5ded62a}, 27866161},
	24: {[3]uint64{0xd308a9f0af9b56fc, 0xde7dce55439ec3c6, 0x9173919a056faab9}, 55732514},
	25: {[3]uint64{0x0099d93c6a2fe470, 0xf5cbd79dd8115a6a, 0xa5483e393ab27119}, 111465219},
	26: {[3]uint64{0xbefbb783ddfb4c63, 0x6a4e9db45ff0f81a, 0xd56c6931a9f59ec9}, 222930629},
	27: {[3]uint64{0x665437e408132aa3, 0x21f6be61a5acca51, 0xb1ed94f591f3e887}, 445861450},
	28: {[3]uint64{0x577dc17bc51d745e, 0x38333bb05d10664c, 0xf754c8f17260c2f4}, 891723091},
	29: {[3]uint64{0xf745eb5a01133b5d, 0xf29eb8a3aabb8161, 0xeef4b7d666e3ee22}, 1783446374},
	30: {[3]uint64{0xa4b3c640be17a887, 0xfaa023e0df9e8a3c, 0xdf0befc19c082bf0}, 3566892940},
}

// pow10BinNeg[k] = floor(10^(-2^k) * 2^(-exp)) normalized to [2^191, 2^192).
// Padded to 32 entries so &31 indexing eliminates bounds checks.
var pow10BinNeg = [32]fp192{
	0:  {[3]uint64{0xcccccccccccccccc, 0xcccccccccccccccc, 0xcccccccccccccccc}, -195},
	1:  {[3]uint64{0xd70a3d70a3d70a3d, 0x3d70a3d70a3d70a3, 0xa3d70a3d70a3d70a}, -198},
	2:  {[3]uint64{0xc154c985f06f6944, 0xd3c36113404ea4a8, 0xd1b71758e219652b}, -205},
	3:  {[3]uint64{0x3d4d3d758161697c, 0xfdc20d2b36ba7c3d, 0xabcc77118461cefc}, -218},
	4:  {[3]uint64{0xbf716c1add27f085, 0x4c2ebe687989a9b3, 0xe69594bec44de15b}, -245},
	5:  {[3]uint64{0x0b5b1aa028ccd99e, 0x67de18eda5814af2, 0xcfb11ead453994ba}, -298},
	6:  {[3]uint64{0x2a1fee40d90aab31, 0x3f2398d747b36224, 0xa87fea27a539e9a5}, -404},
	7:  {[3]uint64{0xe26ca6063461fffa, 0xac7cb3f6d05ddbde, 0xddd0467c64bce4a0}, -617},
	8:  {[3]uint64{0xa23e2ed27766e8cc, 0xfa911155fefb5308, 0xc0314325637a1939}, -1042},
	9:  {[3]uint64{0xe7317d62209b6a93, 0x7132d332e3f204d4, 0x9049ee32db23d21c}, -1892},
	10: {[3]uint64{0xf53e94d1b2357c32, 0x87a601586bd3f698, 0xa2a682a5da57c0bd}, -3593},
	11: {[3]uint64{0x8263ca5cbc774bd9, 0x492512d4f2ead2cb, 0xceae534f34362de4}, -6995},
	12: {[3]uint64{0x20305d0244e091ba, 0x2de38123a1c3cffc, 0xa6dd04c8d2ce9fde}, -13798},
	13: {[3]uint64{0xeef183849aee88f7, 0x5d1d4fd85b05f4c2, 0xd986c20b686da869}, -27405},
	14: {[3]uint64{0x538a30f4bfe56662, 0x456e9e094283bb25, 0xb8d5bbe70e108517}, -54618},
	15: {[3]uint64{0xd2b17e716f5893a0, 0x718e8c4ea73abf7c, 0x8573f08e5ca085e5}, -109044},
	16: {[3]uint64{0x99f6b65165d787bf, 0x2591506b30320e73, 0x8b2358ebdc628061}, -217897},
	17: {[3]uint64{0xfb30d3b4168e9301, 0x586003998e195e6d, 0x973ecee321687655}, -435603},
	18: {[3]uint64{0x4b17aa38482448ca, 0xc34ec2f101cf3b1e, 0xb2b64ef19d3f7af4}, -871015},
	19: {[3]uint64{0xc6f9d80bb630b0f5, 0xa9519efc0abb2f92, 0xf9840f38ad1ffa36}, -1741839},
	20: {[3]uint64{0xa8630850b3e120a3, 0x50237f6053c66c1f, 0xf33229bbf4226e8e}, -3483486},
	21: {[3]uint64{0x3fc4acdcfcdff49b, 0xf64372a3e9a3ec8f, 0xe708450f25b27986}, -6966780},
	22: {[3]uint64{0x581ed04f436faed8, 0xced72f3a6e270b32, 0xd07fece5b99b9db0}, -13933368},
	23: {[3]uint64{0x9c87cd6a054df827, 0x47434a707b36c936, 0xa9d020e234c36502}, -27866544},
	24: {[3]uint64{0x6af9b938d7657503, 0x65d30b482a519e33, 0xe148e9403af21be6}, -55732897},
	25: {[3]uint64{0xc57687f85d2f8ba3, 0xee0032b56fd0d410, 0xc6413ec6f044b8a4}, -111465602},
	26: {[3]uint64{0xf82ce6290efe214e, 0xb927999a85047278, 0x9988fdbcac15477e}, -222931012},
	27: {[3]uint64{0xf0531f32363d806e, 0x64684b3a6d019783, 0xb82a1134334d7a81}, -445861833},
	28: {[3]uint64{0x284cc701083cc9bc, 0x5ed1c885cab1ea5a, 0x847c7fa4b0082efb}, -891723474},
	29: {[3]uint64{0x61fe85a5efaf4abc, 0xbee21a0cee2e5c96, 0x8921405b796f91f5}, -1783446757},
	30: {[3]uint64{0x67c7f67619951275, 0xff2105db099b2c56, 0x92e936671f792cc7}, -3566893323},
}

const fp192MaxErr = uint64(1) << 56

func fp192FromUint128(w uint128) fp192 {
	if w.hi == 0 {
		lz := uint(bits.LeadingZeros64(w.lo))
		return fp192{m: [3]uint64{0, 0, w.lo << lz}, exp: -128 - int64(lz)}
	}
	lz := uint(bits.LeadingZeros64(w.hi))
	if lz == 0 {
		return fp192{m: [3]uint64{0, w.lo, w.hi}, exp: -64}
	}
	return fp192{
		m:   [3]uint64{0, w.lo << lz, w.hi<<lz | w.lo>>(64-lz)},
		exp: -64 - int64(lz),
	}
}

func (a *fp192) sqr(eA uint64) (uint64, bool) {
	a0, a1, a2 := a.m[0], a.m[1], a.m[2]
	// Symmetric 3x3 squaring: 6 MULQs.
	h00, _ := bits.Mul64(a0, a0)
	h11, l11 := bits.Mul64(a1, a1)
	h22, l22 := bits.Mul64(a2, a2)
	h01, l01 := bits.Mul64(a0, a1)
	h02, l02 := bits.Mul64(a0, a2)
	h12, l12 := bits.Mul64(a1, a2)
	// Accumulate cross terms c[1..5] = (a0*a1)*B + (a0*a2)*B^2 + (a1*a2)*B^3, then double.
	var c1, c2, c3, c4, c5, cy uint64
	c1 = l01
	c2, cy = bits.Add64(h01, l02, 0)
	c3, cy = bits.Add64(h02, l12, cy)
	c4, cy = bits.Add64(h12, 0, cy)
	c5 = cy
	// Double c[1..5].
	c5 = c5<<1 | c4>>63
	c4 = c4<<1 | c3>>63
	c3 = c3<<1 | c2>>63
	c2 = c2<<1 | c1>>63
	c1 <<= 1
	// Add diagonal terms: h00 at pos 1, l11 at pos 2, h11 at pos 3, l22 at pos 4, h22 at pos 5.
	_, cy = bits.Add64(c1, h00, 0)
	p2, cy := bits.Add64(c2, l11, cy)
	p3, cy := bits.Add64(c3, h11, cy)
	p4, cy := bits.Add64(c4, l22, cy)
	p5 := c5 + h22 + cy
	if p5 >= 1<<63 {
		eNew := 2*eA + 2
		if eNew >= fp192MaxErr {
			return 0, false
		}
		a.m[0], a.m[1], a.m[2] = p3, p4, p5
		a.exp = 2*a.exp + 192
		return eNew, true
	}
	eNew := 3*eA + 2
	if eNew >= fp192MaxErr {
		return 0, false
	}
	a.m[0] = p3<<1 | p2>>63
	a.m[1] = p4<<1 | p3>>63
	a.m[2] = p5<<1 | p4>>63
	a.exp = 2*a.exp + 191
	return eNew, true
}

func (a *fp192) mul(eA uint64, b *fp192, eB uint64) (uint64, bool) {
	a0, a1, a2 := a.m[0], a.m[1], a.m[2]
	b0, b1, b2 := b.m[0], b.m[1], b.m[2]
	var p2, p3, p4, p5 uint64
	if b0 == 0 && b1 == 0 {
		// 3x1 fast path (1-word base, e.g. pow365-d128 rates): 3 MULQs.
		h0, l0 := bits.Mul64(a0, b2)
		h1, l1 := bits.Mul64(a1, b2)
		h2, l2 := bits.Mul64(a2, b2)
		p2 = l0
		var c uint64
		p3, c = bits.Add64(l1, h0, 0)
		p4, c = bits.Add64(l2, h1, c)
		p5 = h2 + c
	} else {
		// Full 3x3 multiply into p[1..5] (p[0] cannot carry past p[1]).
		var s1, s2, s3, s4 uint64
		if b0 != 0 {
			h0, _ := bits.Mul64(a0, b0)
			h1, l1 := bits.Mul64(a1, b0)
			var c uint64
			s1, c = bits.Add64(l1, h0, 0)
			h2, l2 := bits.Mul64(a2, b0)
			s2, c = bits.Add64(l2, h1, c)
			s3 = h2 + c
		}
		if b1 != 0 {
			h0, l0 := bits.Mul64(a0, b1)
			h1, l1 := bits.Mul64(a1, b1)
			var c1, c2 uint64
			t1, c1 := bits.Add64(l1, h0, 0)
			h2, l2 := bits.Mul64(a2, b1)
			t2, c1 := bits.Add64(l2, h1, c1)
			t3 := h2 + c1
			s1, c2 = bits.Add64(s1, l0, 0)
			s2, c2 = bits.Add64(s2, t1, c2)
			s3, c2 = bits.Add64(s3, t2, c2)
			s4 = t3 + c2
		}
		h0, l0 := bits.Mul64(a0, b2)
		h1, l1 := bits.Mul64(a1, b2)
		var c1, c2 uint64
		t1, c1 := bits.Add64(l1, h0, 0)
		h2, l2 := bits.Mul64(a2, b2)
		t2, c1 := bits.Add64(l2, h1, c1)
		t3 := h2 + c1
		p2, c2 = bits.Add64(s2, l0, 0)
		p3, c2 = bits.Add64(s3, t1, c2)
		p4, c2 = bits.Add64(s4, t2, c2)
		p5 = t3 + c2
		_ = s1
	}
	if p5 >= 1<<63 {
		eNew := eA + eB + 2
		if eNew >= fp192MaxErr {
			return 0, false
		}
		a.m[0], a.m[1], a.m[2] = p3, p4, p5
		a.exp += b.exp + 192
		return eNew, true
	}
	eNew := 2*eA + 2*eB + 2
	if eNew >= fp192MaxErr {
		return 0, false
	}
	a.m[0] = p3<<1 | p2>>63
	a.m[1] = p4<<1 | p3>>63
	a.m[2] = p5<<1 | p4>>63
	a.exp += b.exp + 191
	return eNew, true
}

// fp192Inv computes a certified 192-bit interval for 1 / ([a, a+eA] * 2^a.exp).
func fp192Inv(a fp192, eA uint64) (fp192, uint64, bool) {
	// Exact floor(2^382 / a.m) via 3 normalized Knuth/2-by-1 steps.
	d0, d1, d2 := a.m[0], a.m[1], a.m[2]
	inv, _ := bits.Div64(^d2, ^uint64(0), d2)
	u := [6]uint64{0, 0, 0, 0, 0, 1 << 62}
	var q [3]uint64
	for i := 2; i >= 0; i-- {
		u3, u2 := u[i+3], u[i+2]
		var qh uint64
		if u3 >= d2 {
			qh = ^uint64(0)
		} else {
			qh, _ = divPow10Step(u3, u2, d2, inv)
		}
		// Multiply qh * (d2, d1, d0) into (p3, p2, p1, p0).
		h0, p0 := bits.Mul64(qh, d0)
		h1, l1 := bits.Mul64(qh, d1)
		p1, c := bits.Add64(l1, h0, 0)
		h2, l2 := bits.Mul64(qh, d2)
		p2, c := bits.Add64(l2, h1, c)
		p3 := h2 + c
		var b uint64
		u[i], b = bits.Sub64(u[i], p0, 0)
		u[i+1], b = bits.Sub64(u[i+1], p1, b)
		u[i+2], b = bits.Sub64(u[i+2], p2, b)
		u[i+3], b = bits.Sub64(u[i+3], p3, b)
		for b != 0 {
			qh--
			var cy uint64
			u[i], cy = bits.Add64(u[i], d0, 0)
			u[i+1], cy = bits.Add64(u[i+1], d1, cy)
			u[i+2], cy = bits.Add64(u[i+2], d2, cy)
			u[i+3], cy = bits.Add64(u[i+3], 0, cy)
			b -= cy
		}
		q[i] = qh
	}
	// Subtract eA+1 so lower bound is strictly <= 2^382 / (a.m + eA).
	sub := eA + 1
	var b uint64
	q[0], b = bits.Sub64(q[0], sub, 0)
	q[1], b = bits.Sub64(q[1], 0, b)
	q[2], b = bits.Sub64(q[2], 0, b)
	if b != 0 || q[2] < 1<<62 {
		return fp192{}, 0, false
	}
	if q[2] >= 1<<63 {
		eNew := eA + 2
		if eNew >= fp192MaxErr {
			return fp192{}, 0, false
		}
		return fp192{m: q, exp: -382 - a.exp}, eNew, true
	}
	eNew := 2 * (eA + 2)
	if eNew >= fp192MaxErr {
		return fp192{}, 0, false
	}
	return fp192{
		m:   [3]uint64{q[0] << 1, q[1]<<1 | q[0]>>63, q[2]<<1 | q[1]>>63},
		exp: -383 - a.exp,
	}, eNew, true
}

func fp192MulPow10(cur *fp192, e uint64, shift int64) (uint64, bool) {
	if shift == 0 {
		return e, true
	}
	if shift > 0 {
		k := uint64(shift)
		if k >= 1<<31 {
			return 0, false
		}
		for k != 0 {
			bit := bits.TrailingZeros64(k)
			entry := pow10BinPos[bit&31]
			var ok bool
			e, ok = cur.mul(e, &entry, 1)
			if !ok {
				return 0, false
			}
			k &= k - 1
		}
		return e, true
	}
	k := uint64(-shift)
	if k >= 1<<31 {
		return 0, false
	}
	for k != 0 {
		bit := bits.TrailingZeros64(k)
		entry := pow10BinNeg[bit&31]
		var ok bool
		e, ok = cur.mul(e, &entry, 1)
		if !ok {
			return 0, false
		}
		k &= k - 1
	}
	return e, true
}

// fp192ExtractCertified extracts q = floor(v) into uint128 when the interval
// [m, m + e] * 2^exp lies strictly inside (q, q + 1) — proving both the exact
// integer prefix q and a strictly nonzero fractional tail (divBelow).
func fp192ExtractCertified(v fp192, e uint64) (q uint128, certified bool) {
	// We need q < 2^128 and at least 64 fractional bits (so v.exp in [-191, -65]).
	if v.exp >= -64 || v.exp < -191 {
		return uint128{}, false
	}
	frac := uint(-v.exp) // in [65, 191]
	// Check that low `frac` bits are nonzero AND adding `e` does not carry into bit `frac`.
	var f0, f1, f2 uint64
	if frac < 128 {
		s := frac - 64 // in [1, 63]
		mask := (uint64(1) << s) - 1
		f0 = v.m[0]
		f1 = v.m[1] & mask
		if f0|f1 == 0 {
			return uint128{}, false
		}
		_, c0 := bits.Add64(f0, e, 0)
		sum1 := f1 + c0
		if sum1 > mask {
			return uint128{}, false
		}
		q = uint128{
			lo: v.m[1]>>s | v.m[2]<<(64-s),
			hi: v.m[2] >> s,
		}
		return q, true
	}
	// frac in [128, 191]
	s := frac - 128 // in [0, 63]
	mask := (uint64(1) << s) - 1
	f0, f1, f2 = v.m[0], v.m[1], v.m[2]&mask
	if f0|f1|f2 == 0 {
		return uint128{}, false
	}
	_, c0 := bits.Add64(f0, e, 0)
	_, c1 := bits.Add64(f1, 0, c0)
	if f2+c1 > mask {
		return uint128{}, false
	}
	q = uint128{lo: v.m[2] >> s}
	return q, true
}

// powContextInline192 computes d^n (|n| >= 2) rounded once to ctx.precision <= 37
// using certified 192-bit binary interval exponentiation and finishContextInline.
// Any exact power, subnormal/overflow boundary, or rare interval ambiguity returns
// ok=false so powContext falls back cleanly to the general engine.
func (d Decimal) powContextInline192(n int32, ctx *Context, etiny int64, maxDigits uint64, op string) (Decimal, Conditions, error, bool) {
	m := powMagnitude(n)
	base := fp192FromUint128(d.words)
	cur := base
	var curErr uint64
	for bit := bits.Len64(m) - 2; bit >= 0; bit-- {
		var ok bool
		curErr, ok = cur.sqr(curErr)
		if !ok {
			return Decimal{}, 0, nil, false
		}
		if (m>>uint(bit))&1 != 0 {
			curErr, ok = cur.mul(curErr, &base, 0)
			if !ok {
				return Decimal{}, 0, nil, false
			}
		}
	}
	reciprocal := n < 0
	if reciprocal {
		var ok bool
		cur, curErr, ok = fp192Inv(cur, curErr)
		if !ok {
			return Decimal{}, 0, nil, false
		}
	}
	// Estimate floor(log10(cur)) using top 64 bits and exponent.
	const log10Two = 0.30102999566398119521
	log2Val := float64(cur.exp+192) + math.Log2(float64(cur.m[2])*0x1p-64)
	p := int64(ctx.precision)
	f := int64(math.Floor(log2Val*log10Two)) - p
	scaled := cur
	sErr, ok := fp192MulPow10(&scaled, curErr, -f)
	if !ok {
		return Decimal{}, 0, nil, false
	}
	q, certified := fp192ExtractCertified(scaled, sErr)
	if !certified {
		return Decimal{}, 0, nil, false
	}
	loBound := pow10Wide[p&63]
	hiBound := pow10Wide[(p+1)&63]
	if inlineCompare(q, hiBound) >= 0 {
		f++
		scaled = cur
		sErr, ok = fp192MulPow10(&scaled, curErr, -f)
		if !ok {
			return Decimal{}, 0, nil, false
		}
		q, certified = fp192ExtractCertified(scaled, sErr)
		if !certified || inlineCompare(q, loBound) < 0 || inlineCompare(q, hiBound) >= 0 {
			return Decimal{}, 0, nil, false
		}
	} else if inlineCompare(q, loBound) < 0 {
		f--
		scaled = cur
		sErr, ok = fp192MulPow10(&scaled, curErr, -f)
		if !ok {
			return Decimal{}, 0, nil, false
		}
		q, certified = fp192ExtractCertified(scaled, sErr)
		if !certified || inlineCompare(q, loBound) < 0 || inlineCompare(q, hiBound) >= 0 {
			return Decimal{}, 0, nil, false
		}
	}
	me := int64(m) * int64(d.exponent())
	tPrime := f + me
	if reciprocal {
		tPrime = f - me
	}
	// Fast direct finish for normal in-range results (avoids finishContextInline
	// + inlineDigits re-computation when q is already known to have p+1 digits).
	target := tPrime + 1
	adjusted := target + p - 1
	if target < math.MinInt32 || target > math.MaxInt32 {
		return Decimal{}, 0, nil, false
	}
	if ctx.guarded() && (adjusted < int64(ctx.emin) || adjusted > int64(ctx.emax)) {
		return Decimal{}, 0, nil, false
	}
	if maxDigits != 0 && uint64(p) > maxDigits {
		return Decimal{}, 0, budgetError(op, AxisDigits, maxDigits), true
	}
	// q has p+1 digits and true value is strictly inside (q, q+1)*10^tPrime:
	// drop 1 digit (rem = guard digit, sticky = true).
	q, guard := divPow10Wide(q, 1)
	negative := d.negative() && n&1 != 0
	var up bool
	if ctx.rounding == TiesToEven {
		up = guard >= 5 // sticky is strictly true, so guard==5 is strictly > half!
	} else {
		up = contextRoundUp(ctx.rounding, negative, uint32(guard), true, uint32(q.lo&1))
	}
	events := Rounded | Inexact | roundingDirection(up, negative)
	if up {
		var carry uint64
		q.lo, carry = bits.Add64(q.lo, 1, 0)
		q.hi += carry
		if q == loBound {
			q = pow10Wide[(p-1)&63]
			target++
			if target > math.MaxInt32 || (ctx.guarded() && target+p-1 > int64(ctx.emax)) {
				return Decimal{}, 0, nil, false
			}
		}
	}
	res := inlineDecimal(q, int32(target), negative)
	if ctx.traps == 0 {
		return res, events, nil, true
	}
	res, events, err := contextOutcome(res, events, ctx.traps, op)
	return res, events, err, true
}
