// SPDX-License-Identifier: Apache-2.0

package decimal

import (
	"math"
	"math/bits"
	"slices"

	"github.com/0xCarbon/decimal/core/limbs"
)

// Sqrt is exact-then-round: the integer root r = ⌊√N⌋ of the scaled coefficient
// N is computed exactly, in machine words when N fits 256 bits and by integer
// Newton on base-10⁹ limbs otherwise, and the rounding class of the true root
// against r is decided exactly from the remainder N − r² (and the dropped
// input digits), never from an approximation. The context finisher then rounds
// once in the context's mode.

const sqrtRemedy = "non-terminating square root: supply a finite-precision context (Context.Sqrt)"

// Sqrt returns the exact square root at the ideal exponent ⌊e/2⌋: √4 is 2
// and √0.25 is 0.5. A root that is not a finite decimal, such as √2,
// returns a *Error with Condition Inexact and a remedy naming
// Context.Sqrt, never a silently rounded value. A negative nonzero
// operand returns ErrInvalidOperation; zero returns an unsigned zero at
// ⌊e/2⌋.
func (d Decimal) Sqrt() (Decimal, error) {
	result, _, err := d.sqrtUnlimited(limits{}, "Sqrt", nil)
	return result, err
}

// Sqrt rounds the square root of d once to c's precision in c's mode, with
// guards and traps. An exact root keeps the exponent nearest ⌊e/2⌋ that fits
// the precision; one that needs a higher exponent reports Rounded but not
// Inexact, which Exact permits: √1E+10 at precision 3 is 1.00E+5. A negative
// nonzero operand returns ErrInvalidOperation in every mode. ExactContext
// behaves as Decimal.Sqrt.
func (c Context) Sqrt(d Decimal) (Decimal, Conditions, error) {
	return d.sqrtContext(c, c.limits(), "Context.Sqrt", nil)
}

// sqrtCount records work units, the Newton iterations from the float seed
// and the most iterations any seeded level ran, for the counted-loop tests.
// Production calls pass nil.
type sqrtCount struct {
	work       divCount
	iterations uint64
	levelSteps uint64
}

func (c *sqrtCount) divCounter() *divCount {
	if c == nil {
		return nil
	}
	return &c.work
}

// sqrtIterations is the planned Newton count max(1, ⌈log2(R/15)⌉) + 3
// for an R-digit root started from the float seed. The charge plans every
// one at full width; a root that sqrtNewton seeds from its top half does
// less work than planned.
func sqrtIterations(r uint64) uint64 {
	j := uint64(0)
	for j < 60 && uint64(15)<<j < r {
		j++
	}
	return max(1, j) + 3
}

// sqrtCharge is the precharge B = n + I(r)·D(2r, r) + t(r)² for an input
// of n digits and a planned root of r digits, where D is the Div family's
// charge for dividing a 2r-digit numerator by an r-digit divisor.
func sqrtCharge(n, r uint64) (uint64, bool) {
	s := divSource{dx: 2 * r, dy: r}
	p := s.plan(0)
	loop, ok1 := arithmeticMul(sqrtIterations(r), p.charge)
	t := tariffTiles(r)
	square, ok2 := arithmeticMul(t, t)
	total, ok3 := checkedSum(n, loop, square)
	return total, p.ok && r <= math.MaxUint64/4 && ok1 && ok2 && ok3
}

// sqrtLayout sizes the scratch for an s-digit N with an r-digit root, in
// base-10^18 limbs: N with the limb the shifted build may write, the division
// numerator (which also holds r² and N − r²), and two buffers that
// alternate as the current root and the next quotient. A root of one limb
// has N of at most two, so w also holds the one-limb divisor's quotient.
type sqrtLayout struct {
	n, u, w uint64
}

func newSqrtLayout(s, r uint64) sqrtLayout {
	tn, tr := digitLimbs(s), digitLimbs(r)
	return sqrtLayout{
		n: tn + 1,
		u: max(tn+1, tr+2, 2*tr),
		w: max(tn-tr+1, tr+2),
	}
}

func (l sqrtLayout) total() (uint64, bool) {
	twice, ok1 := arithmeticMul(l.w, 2)
	total, ok2 := checkedSum(l.n, l.u, twice)
	return total, ok1 && ok2
}

// sqrtStackLimbs holds the scratch of every root of up to ~300 digits on the
// stack, so moderate slow roots allocate only their published backing slice.
const sqrtStackLimbs = 128

// sqrtScratch returns the plan's scratch, from the caller's stack array
// when it fits, after physical admission of the heap plan and a result of
// resultDigits digits.
func sqrtScratch(stack *[sqrtStackLimbs]uint64, l sqrtLayout, resultDigits uint64) ([]uint64, bool) {
	total, ok := l.total()
	if !ok || !divAdmitted(total, resultDigits) {
		return nil, false
	}
	if total <= sqrtStackLimbs {
		return stack[:total], true
	}
	return make([]uint64, total), true
}

// sqrtPlan is the scaled problem: the root of N = C·10^k (k ≥ 0), or of
// ⌊C/10^−k⌋ with the dropped digits read for the class (k < 0), whose
// s-digit value has an r-digit integer root.
type sqrtPlan struct {
	k    int64
	s, r uint64
}

func newSqrtPlan(dx uint64, k int64) sqrtPlan {
	p := sqrtPlan{k: k}
	if k < 0 && uint64(-k) >= dx {
		return p // every digit is dropped: N = 0
	}
	if k >= 0 {
		p.s = dx + uint64(k)
	} else {
		p.s = dx - uint64(-k)
	}
	p.r = (p.s + 1) / 2
	return p
}

// sqrtDigits returns r = ⌊√X⌋ for the scaled value X of the plan, and the
// class of √X − r against one half, decided exactly. With N = ⌊X⌋, δ =
// X − N and rem = N − r²: rem < r gives below (exact when rem = 0 and
// δ = 0), rem > r gives above, and rem = r compares δ with 1/4, since
// (r + 1/2)² = r² + r + 1/4. scratch must hold the plan's layout; r keeps
// a spare zero limb for the finisher's rounding carry.
func sqrtDigits(v *coefficientView, dx uint64, p sqrtPlan, scratch []uint64, c *sqrtCount) ([]uint64, divHalf) {
	dc := c.divCounter()
	dc.add(dx)
	tailNonzero, tailCmp := false, -1
	if p.k < 0 {
		tailNonzero, tailCmp = sqrtTail(v, uint64(-p.k))
	}
	if p.s == 0 {
		// X = δ < 1: r = 0 and rem = r.
		return scratch[:0], sqrtTieClass(tailCmp)
	}
	l := newSqrtLayout(p.s, p.r)
	n := scratch[:l.n:l.n]
	u := scratch[l.n : l.n+l.u : l.n+l.u]
	xb := scratch[l.n+l.u : l.n+l.u+l.w : l.n+l.u+l.w]
	qb := scratch[l.n+l.u+l.w : l.n+l.u+2*l.w : l.n+l.u+2*l.w]
	src := divSource{x: *v}
	un := src.buildNumerator(divPlan{k: p.k}, n, nil)
	nl := trimLimbs(n[:un])
	if c == nil {
		k := (len(nl) + 1) / 2
		r, rem := limbs.SqrtRem(xb[:k], u[:k+1], nl, nil)
		var class divHalf
		switch cmp := limbs.Compare(rem, r); {
		case cmp < 0 && len(rem) == 0 && !tailNonzero:
			class = divExactClass
		case cmp < 0:
			class = divBelow
		case cmp > 0:
			class = divAbove
		default:
			class = sqrtTieClass(tailCmp)
		}
		if len(r) < cap(r) {
			r[:len(r)+1][len(r)] = 0
		}
		return r, class
	}
	r := sqrtNewton(nl, p.r, u, xb, qb, c)
	// rem = N − r², in u.
	clear(u)
	rv := coefficientView{slow: r, count: len(r)}
	fillMultiply(u[:2*len(r)], &rv, &rv)
	var borrow int64
	for i := range nl {
		t := int64(nl[i]) - int64(u[i]) - borrow
		borrow = 0
		if t < 0 {
			t += int64(decimalLimbBase)
			borrow = 1
		}
		u[i] = uint64(t)
	}
	dc.add(uint64(len(r)*len(r) + len(nl)))
	rem := trimLimbs(u[:len(nl)])
	var class divHalf
	switch cmp := compareLimbs(rem, &rv); {
	case cmp < 0 && len(rem) == 0 && !tailNonzero:
		class = divExactClass
	case cmp < 0:
		class = divBelow
	case cmp > 0:
		class = divAbove
	default:
		class = sqrtTieClass(tailCmp)
	}
	dc.add(uint64(len(r)))
	// The root buffer's tail is zero for the finisher's carry.
	full := r[:cap(r)]
	clear(full[len(r):])
	return r, class
}

// sqrtTieClass classifies √X against r + 1/2 when rem = r, from the sign
// of δ − 1/4.
func sqrtTieClass(tailCmp int) divHalf {
	switch {
	case tailCmp < 0:
		return divBelow
	case tailCmp == 0:
		return divHalfClass
	default:
		return divAbove
	}
}

// sqrtTail reads the j ≥ 1 dropped low digits of C as the fraction δ =
// (C mod 10^j)/10^j: whether it is nonzero, and the sign of δ − 1/4 from
// its first two digits and the sticky rest.
func sqrtTail(v *coefficientView, j uint64) (nonzero bool, cmp int) {
	top := quantizeDigit(v, j-1) * 10
	if j >= 2 {
		top += quantizeDigit(v, j-2)
	}
	rest := false
	if j >= 3 {
		below := j - 2 // digits at positions [0, below)
		whole, part := below/decimalLimbDigits, below%decimalLimbDigits
		for i := uint64(0); i < whole && i < uint64(v.count) && !rest; i++ {
			rest = v.limb(int(i)) != 0
		}
		if !rest && part != 0 && whole < uint64(v.count) {
			_, rem := divPow10Word(v.limb(int(whole)), int(part))
			rest = rem != 0
		}
	}
	nonzero = top != 0 || rest
	switch {
	case top < 25:
		cmp = -1
	case top > 25 || rest:
		cmp = 1
	}
	return nonzero, cmp
}

// sqrtLevelLimbs is the root length, in base-10^18 limbs, from which
// sqrtNewton seeds a root from the root of the operand's top half.
const sqrtLevelLimbs = 4

// sqrtNewton returns ⌊√N⌋ for a nonzero trimmed N whose root has rootDigits
// digits, in xb or qb. Newton's iteration x ← ⌊(x + ⌊N/x⌋)/2⌋ from a seed
// x₀ ≥ ⌊√N⌋ decreases monotonically to ⌊√N⌋ and stops at the first step
// that does not decrease.
func sqrtNewton(n []uint64, rootDigits uint64, u, xb, qb []uint64, c *sqrtCount) []uint64 {
	var drops [64]int // the m of each level, outermost first
	levels, low := 0, 0
	for {
		t := (len(n) - low + 1) / 2
		if t < sqrtLevelLimbs {
			break
		}
		m := (t - 2) / 2
		drops[levels] = m
		levels++
		low += 2 * m
	}
	top := n[low:]
	if levels > 0 {
		rootDigits = (limbsDigits(top) + 1) / 2
	}
	x := sqrtSeed(top, rootDigits, xb)
	x, xb, qb, steps := sqrtDescend(top, x, u, xb, qb, c.divCounter())
	if c != nil {
		c.iterations = steps
	}
	for i := levels - 1; i >= 0; i-- {
		m := drops[i]
		low -= 2 * m
		// x₀ = (s+1)·B^m, built in place: xb is zero beyond x.
		size := len(x)
		copy(xb[m:], x)
		clear(xb[:m])
		xb[m+size] = 0
		for k := m; ; k++ {
			if xb[k]++; xb[k] < decimalLimbBase {
				break
			}
			xb[k] = 0
		}
		x, xb, qb, steps = sqrtDescend(n[low:], trimLimbs(xb[:m+size+1]), u, xb, qb, c.divCounter())
		if c != nil {
			c.levelSteps = max(c.levelSteps, steps)
		}
	}
	return x
}

// sqrtDescend runs Newton's iteration on N from x ≥ ⌊√N⌋, held in xb, and
// returns ⌊√N⌋ with its buffer, the spare one and the steps taken.
func sqrtDescend(n, x, u, xb, qb []uint64, dc *divCount) (root, held, spare []uint64, steps uint64) {
	for {
		steps++
		vn := len(x)
		work := u[:max(len(n), vn)+1]
		clear(work)
		copy(work, n)
		q, _ := divideLimbs(work, len(n), x, qb, dc)
		y := sqrtAverage(qb, x, q)
		dc.add(uint64(len(n) + 2*(max(len(x), len(q))+1)))
		if sqrtCompare(y, x) >= 0 {
			return x, xb, qb, steps
		}
		xb, qb = qb, xb
		x = y
	}
}

// sqrtAverage writes ⌊(x + q)/2⌋ into dst, which may alias q and has a limb
// beyond both operands.
func sqrtAverage(dst, x, q []uint64) []uint64 {
	n := max(len(x), len(q))
	var carry uint64
	for i := range n {
		s := carry
		if i < len(x) {
			s += x[i]
		}
		if i < len(q) {
			s += q[i]
		}
		if s >= decimalLimbBase {
			dst[i] = s - decimalLimbBase
			carry = 1
		} else {
			dst[i] = s
			carry = 0
		}
	}
	dst[n] = carry
	var rem uint64
	for i := n; i >= 0; i-- {
		cur := rem*decimalLimbBase + dst[i]
		dst[i] = cur >> 1
		rem = cur & 1
	}
	clear(dst[n+1:])
	return trimLimbs(dst[:n+1])
}

// sqrtCompare compares two trimmed limb slices.
func sqrtCompare(a, b []uint64) int {
	if len(a) != len(b) {
		if len(a) < len(b) {
			return -1
		}
		return 1
	}
	for i := range slices.Backward(a) {
		if a[i] != b[i] {
			if a[i] < b[i] {
				return -1
			}
			return 1
		}
	}
	return 0
}

// sqrtSeed writes x₀ = lead·10^z ≥ ⌊√N⌋ into xb.
func sqrtSeed(n []uint64, rootDigits uint64, xb []uint64) []uint64 {
	tn := len(n)
	var f float64
	for i := tn - 1; i >= max(0, tn-2); i-- {
		f = f*float64(decimalLimbBase) + float64(n[i])
	}
	e := decimalLimbDigits * max(0, tn-2) // always even
	lead := min(rootDigits, 17)
	h := e/2 - int(rootDigits-lead)
	g := math.Sqrt(f) * math.Pow10(h)
	seed := uint64(g * (1 + 2e-15))
	z := rootDigits - lead
	clear(xb)
	whole, part := z/decimalLimbDigits, z%decimalLimbDigits
	factor := pow10Words[part]
	hi, lo := bits.Mul64(seed, factor)
	q, rem := limbs.DivBase128(hi, lo)
	xb[whole] = rem
	i := whole + 1
	if q != 0 {
		xb[i] = q
		i++
	}
	return trimLimbs(xb[:i])
}

// sqrtUnlimited is bare Sqrt and a context with unlimited precision: the
// integer root of the full parity-adjusted coefficient at exponent ⌊e/2⌋,
// refused unless exact.
func (d Decimal) sqrtUnlimited(budget limits, op string, c *sqrtCount) (Decimal, Conditions, error) {
	if d.negative() && !d.isZero() {
		return contextFailure(op, ErrInvalidOperation)
	}
	ideal := d.exponent() >> 1
	if d.isZero() {
		if !admitted(budget.MaxDigits, 1, true) || !admitted(budget.MaxWork, 1, true) {
			return contextFailure(op, ErrInsufficientStorage)
		}
		return zeroDecimal(ideal), 0, nil
	}
	if c == nil && d.slow == nil {
		if root, exact, ok := d.sqrtExactInline(ideal, budget); ok {
			if !exact {
				return Decimal{}, 0, conditionError(op, Inexact, sqrtRemedy)
			}
			return root, 0, nil
		}
	}
	v := coefficientViewOf(d)
	dx, ok := arithmeticDigits(&v)
	k := int64(d.exponent()) - 2*int64(ideal)
	p := newSqrtPlan(dx, k)
	if !ok || !admitted(budget.MaxDigits, p.r, true) {
		return contextFailure(op, ErrInsufficientStorage)
	}
	if budget.MaxWork != 0 {
		charge, ok2 := sqrtCharge(p.s, p.r)
		if !admitted(budget.MaxWork, charge, ok2) {
			return contextFailure(op, ErrInsufficientStorage)
		}
	}
	var stack [sqrtStackLimbs]uint64
	scratch, admittedPlan := sqrtScratch(&stack, newSqrtLayout(p.s, p.r), p.r)
	if !admittedPlan {
		return contextFailure(op, ErrInsufficientStorage)
	}
	r, class := sqrtDigits(&v, dx, p, scratch, c)
	if class != divExactClass {
		return Decimal{}, 0, conditionError(op, Inexact, sqrtRemedy)
	}
	if p.r <= 38 {
		return publishInlineArithmetic(r, ideal, false), 0, nil
	}
	return publishScratch(r, ideal, false), 0, nil
}

// sqrtExactInline is sqrtUnlimited for a positive inline operand: the
// parity-adjusted coefficient N = C·10^k, k = 0 or 1, is below 2^132, and
// its integer root is the result exactly when the root's square is N.
// Otherwise exact is false: the remainder N − r² is not zero, which is
// sqrtUnlimited's Inexact refusal once the budget is admitted. A budget is
// priced as sqrtUnlimited prices it before it takes the root, by the
// planned root digits and the precharge of the same plan. ok is false for
// a refused budget, which sqrtUnlimited owns.
func (d Decimal) sqrtExactInline(ideal int32, budget limits) (root Decimal, exact, ok bool) {
	k := int64(d.exponent()) - 2*int64(ideal)
	if budget != (limits{}) {
		p := newSqrtPlan(inlineDigits(d.words), k)
		if charge, ok := sqrtCharge(p.s, p.r); !ok || !budget.admits(p.r, charge) {
			return Decimal{}, false, false
		}
	}
	if k == 0 && d.words.hi == 0 {
		r := sqrtWords(d.words)
		hi, lo := bits.Mul64(r, r)
		if hi != 0 || lo != d.words.lo {
			return Decimal{}, false, true
		}
		return inlineDecimal(uint128{lo: r}, ideal, false), true, true
	}
	n := wide256{d.words.lo, d.words.hi}
	if k != 0 {
		n.mulSmall(10)
	}
	r, rem, ok := sqrtWideRem(n)
	if !ok {
		return Decimal{}, false, false
	}
	if rem != (wide256{}) {
		return Decimal{}, false, true
	}
	return inlineDecimal(r, ideal, false), true, true
}

// sqrtInlineMaxPrecision bounds the precision the word path serves: its
// p+1-digit root stays below 10^38.
const sqrtInlineMaxPrecision = 37

// sqrtContextInline is sqrtContext for a positive inline operand whose
// scaled value N = C·10^k (k >= 0, up to 76 digits) or N = floor(C / 10^-k)
// (k < 0) stays inline: the exact integer root and its rounding class from the
// remainder (and dropped tail when k < 0), handed to the word finisher.
func (d Decimal) sqrtContextInline(ctx *Context, maxDigits uint64, op string) (Decimal, Conditions, error, bool) {
	dx := inlineDigits(d.words)
	tPrime, etiny := sqrtContextTarget(dx, d.exponent(), ctx)
	k := int64(d.exponent()) - 2*tPrime
	if k < 0 {
		j := uint64(-k)
		if j >= dx || j > 38 {
			return Decimal{}, 0, nil, false
		}
		var q, tail uint128
		if j <= 19 {
			var rem64 uint64
			q, rem64 = divPow10Wide(d.words, int(j))
			tail = uint128{lo: rem64}
		} else {
			q, tail = wide256{d.words.lo, d.words.hi}.divPow10Cut(int(j))
		}
		if q == (uint128{}) {
			return Decimal{}, 0, nil, false
		}
		r := sqrtWords(q)
		sqHi, sqLo := bits.Mul64(r, r)
		remLo, borrow := bits.Sub64(q.lo, sqLo, 0)
		remHi := q.hi - sqHi - borrow
		root := uint128{lo: r}
		var class divHalf
		switch {
		case remHi != 0 || remLo > r:
			class = divAbove
		case remLo < r:
			if remLo == 0 && tail == (uint128{}) {
				class = divExactClass
			} else {
				class = divBelow
			}
		default:
			// rem == r: compare delta = tail / 10^j against 1/4.
			if j == 1 {
				if tail.lo <= 2 {
					class = divBelow
				} else {
					class = divAbove
				}
			} else {
				p10 := pow10Wide[j&63]
				quarter := uint128{lo: p10.lo>>2 | p10.hi<<62, hi: p10.hi >> 2}
				switch inlineCompare(tail, quarter) {
				case -1:
					class = divBelow
				case 0:
					class = divHalfClass
				default:
					class = divAbove
				}
			}
		}
		return finishContextInline(root, class, tPrime, etiny, int64(d.exponent()>>1), false, ctx, maxDigits, op)
	}
	if int64(dx)+k > 76 {
		return Decimal{}, 0, nil, false
	}
	var n wide256
	if d.words.hi == 0 {
		n = pow10Wide256[k&127]
		n.mulSmall(d.words.lo)
	} else {
		n = mulWide(d.words, pow10Wide[min(k, 38)&63])
		for rest := uint64(max(k, 38)) - 38; rest > 0; {
			step := min(rest, 19)
			n.mulSmall(pow10Words[step&31])
			rest -= step
		}
	}
	root, rem, ok := sqrtWideRem(n)
	if !ok {
		return Decimal{}, 0, nil, false
	}
	// rem = N − r² ≤ 2r: below a half when rem ≤ r (r + 1/2 squared is
	// r² + r + 1/4), exact when zero, above otherwise.
	class := divBelow
	switch {
	case rem == (wide256{}):
		class = divExactClass
	case rem[2]|rem[3] != 0 || inlineCompare(uint128{rem[0], rem[1]}, root) > 0:
		class = divAbove
	}
	return finishContextInline(root, class, tPrime, etiny, int64(d.exponent()>>1), false, ctx, maxDigits, op)
}

// sqrtWideRem returns r = ⌊√n⌋ and rem = n − r² for 0 < n < 2^253. The
// candidate is one Newton step from the root of the top 128 bits, rounded up;
// exactness rests only on the closing invariant 0 ≤ n − r² ≤ 2r, maintained
// incrementally from one sqrWide call.
func sqrtWideRem(n wide256) (uint128, wide256, bool) {
	if n[2]|n[3] == 0 {
		r := sqrtWords(uint128{n[0], n[1]})
		sqHi, sqLo := bits.Mul64(r, r)
		rlo, borrow := bits.Sub64(n[0], sqLo, 0)
		rhi, _ := bits.Sub64(n[1], sqHi, borrow)
		return uint128{lo: r}, wide256{rlo, rhi}, true
	}
	top := 3
	if n[3] == 0 {
		top = 2
	}
	bitLength := top*64 + bits.Len64(n[top])
	if bitLength > 253 {
		return uint128{}, wide256{}, false
	}
	shift := uint((bitLength+1)&^1) - 128 // even, so the root shifts by half
	var head uint128
	switch {
	case shift >= 64:
		head = uint128{n[1]>>(shift-64) | n[2]<<(128-shift), n[2]>>(shift-64) | n[3]<<(128-shift)}
	default:
		head = uint128{n[0]>>shift | n[1]<<(64-shift), n[1]>>shift | n[2]<<(64-shift)}
	}
	// x = (⌊√head⌋ + 1)·2^(shift/2) > √n, at most 2^127.
	r, carry := bits.Add64(sqrtWords(head), 1, 0)
	j := shift / 2
	x := uint128{r << j, r>>(64-j) | carry<<j}
	q, _, ok := divWide(n, x)
	if !ok {
		return uint128{}, wide256{}, false
	}
	var c uint64
	x.lo, c = bits.Add64(x.lo, q.lo, 0)
	x.hi, _ = bits.Add64(x.hi, q.hi, c)
	x = uint128{x.lo>>1 | x.hi<<63, x.hi >> 1}
	sq := sqrWide(x)
	// Decrement x while x² > n using (x-1)² = x² - 2x + 1.
	for sq.cmp(n) > 0 {
		// delta = 2x - 1
		var b uint64
		x.lo, b = bits.Sub64(x.lo, 1, 0)
		x.hi -= b
		// (x_new + 1)² - x_new² = 2*x_new + 1
		d0 := x.lo<<1 | 1
		d1 := x.hi<<1 | x.lo>>63
		d2 := x.hi >> 63
		sq = subWide(sq, wide256{d0, d1, d2, 0})
	}
	rem := subWide(n, sq)
	// Increment x while n - x² >= 2x + 1, i.e., (x+1)² <= n.
	for {
		d0 := x.lo<<1 | 1
		d1 := x.hi<<1 | x.lo>>63
		d2 := x.hi >> 63
		step := wide256{d0, d1, d2, 0}
		if rem.cmp(step) < 0 {
			return x, rem, true
		}
		rem = subWide(rem, step)
		x.lo, c = bits.Add64(x.lo, 1, 0)
		x.hi += c
	}
}

// sqrtWords returns ⌊√n⌋ for a two-word n. A binary64 square root seeds
// the candidate and one Newton step sharpens a two-word one; the closing
// comparisons make the result exact whatever the seed.
func sqrtWords(n uint128) uint64 {
	if n.hi == 0 {
		x := min(uint64(math.Sqrt(float64(n.lo))), math.MaxUint32)
		for x*x > n.lo {
			x--
		}
		for x < math.MaxUint32 && (x+1)*(x+1) <= n.lo {
			x++
		}
		return x
	}
	x := ^uint64(0)
	if s := math.Sqrt(float64(n.hi)*0x1p64 + float64(n.lo)); s < 0x1p64 {
		x = uint64(s)
	}
	if n.hi < x {
		q, _ := bits.Div64(n.hi, n.lo, x)
		x = x/2 + q/2 + x&q&1
	}
	for {
		hi, lo := bits.Mul64(x, x)
		if hi < n.hi || hi == n.hi && lo <= n.lo {
			break
		}
		x--
	}
	for x != ^uint64(0) {
		hi, lo := bits.Mul64(x+1, x+1)
		if hi > n.hi || hi == n.hi && lo > n.lo {
			break
		}
		x++
	}
	return x
}

// sqrtContextTarget is the root's exponent t′ = ⌊(d + e − 2p − 1)/2⌋,
// which leaves p+1 root digits, raised to Etiny under guards.
func sqrtContextTarget(dx uint64, e int32, ctx *Context) (tPrime, etiny int64) {
	precision := int64(ctx.precision)
	sum := int64(dx) + int64(e) - 2*precision - 1
	tPrime = sum >> 1 // floor division by 2
	if ctx.guarded() {
		etiny = int64(ctx.emin) - (precision - 1)
		tPrime = max(tPrime, etiny)
	}
	return tPrime, etiny
}

func (d Decimal) sqrtContext(ctx Context, budget limits, op string, c *sqrtCount) (Decimal, Conditions, error) {
	if ctx.precision == 0 {
		return d.sqrtUnlimited(budget, op, c)
	}
	if d.negative() && !d.isZero() {
		return contextFailure(op, ErrInvalidOperation)
	}
	ideal := int64(d.exponent() >> 1)
	if d.isZero() {
		if err := budget.checkDigits(op, 1, true); err != nil {
			return Decimal{}, 0, err
		}
		if !contextFinalWork(1, 1, budget.MaxWork) {
			return Decimal{}, 0, budgetError(op, AxisWork, budget.MaxWork)
		}
		return zeroDecimal(int32(ideal)), 0, nil
	}
	if c == nil && d.slow == nil && ctx.precision <= sqrtInlineMaxPrecision && (budget.MaxWork == 0 || budget.MaxWork >= 1) {
		if result, conditions, err, ok := d.sqrtContextInline(&ctx, budget.MaxDigits, op); ok {
			return result, conditions, err
		}
	}
	if c == nil && budget == (limits{}) {
		if res, cond, err, ok := d.sqrtContextFast(&ctx, ideal, op); ok {
			return res, cond, err
		}
	}
	v := coefficientViewOf(d)
	dx, ok := arithmeticDigits(&v)
	precision := uint64(ctx.precision)
	if !ok {
		return contextFailure(op, ErrInsufficientStorage)
	}
	var charge uint64
	if budget.MaxWork != 0 {
		var ok2 bool
		charge, ok2 = sqrtCharge(dx, precision+1)
		if err := budget.checkWork(op, charge, ok2); err != nil {
			return Decimal{}, 0, err
		}
	}
	tPrime, etiny := sqrtContextTarget(dx, d.exponent(), &ctx)
	p := newSqrtPlan(dx, int64(d.exponent())-2*tPrime)
	var stack [sqrtStackLimbs]uint64
	var scratch []uint64
	if p.s == 0 {
		scratch = stack[:2] // an empty root and its carry limb
	} else {
		layout := newSqrtLayout(p.s, p.r)
		if total, ok := layout.total(); ok && total > sqrtStackLimbs {
			if err := budget.checkAlloc(op, total*8); err != nil {
				return Decimal{}, 0, err
			}
		}
		var admittedPlan bool
		scratch, admittedPlan = sqrtScratch(&stack, layout, precision+1)
		if !admittedPlan {
			return contextFailure(op, ErrInsufficientStorage)
		}
	}
	r, class := sqrtDigits(&v, dx, p, scratch, c)
	return finishContext(r, class, tPrime, etiny, ideal, false, &ctx, charge, budget, op)
}

// sqrtContextFast serves unbudgeted Context.Sqrt for moderate precisions
// (p <= ~320) directly via core/limbs.Sqrt / SqrtRem with tight stack buffers
// sized to the operand so SqrtRem never clears its 4 KB internal fallback stack.
func (d Decimal) sqrtContextFast(ctx *Context, ideal int64, op string) (Decimal, Conditions, error, bool) {
	v := coefficientViewOf(d)
	dx := uint64(v.count-1)*decimalLimbDigits + uint64(limbDigits(v.limb(v.count-1)))
	tPrime, etiny := sqrtContextTarget(dx, d.exponent(), ctx)
	k := int64(d.exponent()) - 2*tPrime
	p := newSqrtPlan(dx, k)
	if p.s == 0 {
		return Decimal{}, 0, nil, false
	}
	// Pad p.s up by an even number of decimal digits (2*extra) to fill an even
	// number of base-10^18 limbs so limbs.Sqrt runs without odd-limb scaling or
	// remainder unscaling; finishContext drops the extra digits in one pass.
	tn := int(digitLimbs(p.s))
	evenLimbs := (tn + 1) &^ 1
	extra := (uint64(evenLimbs)*decimalLimbDigits - p.s) / 2
	if extra > 0 {
		tPrime -= int64(extra)
		k += 2 * int64(extra)
		p = newSqrtPlan(dx, k)
		tn = evenLimbs
	}
	rk := (tn + 1) / 2
	remNeed := limbs.SqrtRemScratch(tn)
	total := (tn + 1) + (rk + 2) + remNeed
	if extra == 0 {
		total += rk + 1
	}
	if total <= 96 {
		return d.sqrtContextFastSmall(&v, p, tn, rk, extra, tPrime, etiny, ideal, ctx, op)
	}
	if total <= 240 {
		return d.sqrtContextFastMed(&v, p, tn, rk, extra, tPrime, etiny, ideal, ctx, op)
	}
	return Decimal{}, 0, nil, false
}

//go:noinline
func (d Decimal) sqrtContextFastSmall(v *coefficientView, p sqrtPlan, tn, rk int, extra uint64, tPrime, etiny, ideal int64, ctx *Context, op string) (Decimal, Conditions, error, bool) {
	var stack [96]uint64
	return sqrtContextFastRun(stack[:], v, p, tn, rk, extra, tPrime, etiny, ideal, ctx, op)
}

//go:noinline
func (d Decimal) sqrtContextFastMed(v *coefficientView, p sqrtPlan, tn, rk int, extra uint64, tPrime, etiny, ideal int64, ctx *Context, op string) (Decimal, Conditions, error, bool) {
	var stack [240]uint64
	return sqrtContextFastRun(stack[:], v, p, tn, rk, extra, tPrime, etiny, ideal, ctx, op)
}

func sqrtContextFastRun(buf []uint64, v *coefficientView, p sqrtPlan, tn, rk int, extra uint64, tPrime, etiny, ideal int64, ctx *Context, op string) (Decimal, Conditions, error, bool) {
	tailNonzero, tailCmp := false, -1
	if p.k < 0 {
		tailNonzero, tailCmp = sqrtTail(v, uint64(-p.k))
	}
	off := 0
	n := buf[off : off+tn+1]
	off += tn + 1
	dstRoot := buf[off : off+rk+2 : off+rk+2]
	off += rk + 2

	src := divSource{x: *v}
	un := src.buildNumerator(divPlan{k: p.k}, n, nil)
	nl := trimLimbs(n[:un])
	kr := (len(nl) + 1) / 2

	var r []uint64
	var class divHalf
	if extra > 0 {
		var exact bool
		r, exact = limbs.Sqrt(dstRoot[:kr], nl, buf[off:])
		if exact && !tailNonzero {
			class = divExactClass
		} else {
			class = divBelow
		}
	} else {
		dstRem := buf[off : off+rk+1]
		off += rk + 1
		var rem []uint64
		r, rem = limbs.SqrtRem(dstRoot[:kr], dstRem[:kr+1], nl, buf[off:])
		switch cmp := limbs.Compare(rem, r); {
		case cmp < 0 && len(rem) == 0 && !tailNonzero:
			class = divExactClass
		case cmp < 0:
			class = divBelow
		case cmp > 0:
			class = divAbove
		default:
			class = sqrtTieClass(tailCmp)
		}
	}
	if len(r) < cap(r) {
		r[:len(r)+1][len(r)] = 0
	}
	res, cond, err := finishContext(r, class, tPrime, etiny, ideal, false, ctx, 0, limits{}, op)
	return res, cond, err, true
}
