// SPDX-License-Identifier: Apache-2.0

package fixed

import (
	"math"
	"math/bits"

	"github.com/0xCarbon/decimal/core/arith"
)

// uint320 is a stack-allocated unsigned 320-bit integer (least-significant word first)
// used by zero-alloc exact batch summation.
type uint320 [5]uint64

func isZeroUint320(a uint320) bool {
	return a[0]|a[1]|a[2]|a[3]|a[4] == 0
}

func addUint128To256(dst *arith.Uint256, v arith.Uint128) {
	var c uint64
	dst[0], c = bits.Add64(dst[0], v.Lo, 0)
	dst[1], c = bits.Add64(dst[1], v.Hi, c)
	dst[2], c = bits.Add64(dst[2], 0, c)
	dst[3] += c
}

func addUint256To320(dst *uint320, v arith.Uint256) {
	var c uint64
	dst[0], c = bits.Add64(dst[0], v[0], 0)
	dst[1], c = bits.Add64(dst[1], v[1], c)
	dst[2], c = bits.Add64(dst[2], v[2], c)
	dst[3], c = bits.Add64(dst[3], v[3], c)
	dst[4] += c
}

func mul64Uint320(dst *uint320, m uint64) uint64 {
	var carry uint64
	for i := range dst {
		hi, lo := bits.Mul64(dst[i], m)
		var c uint64
		dst[i], c = bits.Add64(lo, carry, 0)
		carry = hi + c
	}
	return carry
}

func cmpUint320(a, b uint320) int {
	for i := 4; i >= 0; i-- {
		if a[i] != b[i] {
			if a[i] < b[i] {
				return -1
			}
			return 1
		}
	}
	return 0
}

func subAbsUint320(pos, neg uint320) (mag uint320, isNeg bool) {
	cmp := cmpUint320(pos, neg)
	if cmp == 0 {
		return uint320{}, false
	}
	a, b := pos, neg
	if cmp < 0 {
		a, b = neg, pos
		isNeg = true
	}
	var borrow uint64
	for i := range mag {
		mag[i], borrow = bits.Sub64(a[i], b[i], borrow)
	}
	return mag, isNeg
}

// halfClassDiv128 classifies rem / d against 1/2 for 0 <= rem < d (d > 0)
// without overflow.
func halfClassDiv128(rem, d arith.Uint128) arith.HalfClass {
	if rem.IsZero() {
		return arith.HalfExact
	}
	diff, _ := d.Sub(rem)
	switch cmp := rem.Cmp(diff); {
	case cmp < 0:
		return arith.HalfBelow
	case cmp == 0:
		return arith.HalfEqual
	default:
		return arith.HalfAbove
	}
}

// div3by2 divides a normalized 3-word dividend (a2, a1, a0) by a 2-word divisor
// (d1, d0) where d1 >= 2^63 and (a2, a1) < (d1, d0). Returns quotient q and
// 2-word remainder (r1, r0) < (d1, d0).
func div3by2(a2, a1, a0, d1, d0 uint64) (q, r1, r0 uint64) {
	if a2 == d1 {
		q = math.MaxUint64
	} else {
		q, _ = bits.Div64(a2, a1, d1)
	}
	p1Lo, p0 := bits.Mul64(q, d0)
	p2, p1Hi := bits.Mul64(q, d1)
	p1, c := bits.Add64(p1Hi, p1Lo, 0)
	p2 += c

	var b uint64
	r0, b = bits.Sub64(a0, p0, 0)
	r1, b = bits.Sub64(a1, p1, b)
	r2, b := bits.Sub64(a2, p2, b)
	// By Knuth's theorem (d1 >= 2^63), q is never too small and at most 2 too large.
	for b != 0 {
		q--
		var carry uint64
		r0, carry = bits.Add64(r0, d0, 0)
		r1, carry = bits.Add64(r1, d1, carry)
		r2, carry = bits.Add64(r2, 0, carry)
		b -= carry
	}
	return q, r1, r0
}

// div256by128 computes exact (q, rem) = n / d where (n[3], n[2]) < d and d > 0.
func div256by128(n arith.Uint256, d arith.Uint128) (q, rem arith.Uint128) {
	if d.Hi == 0 {
		var r1, r0 uint64
		q.Hi, r1 = bits.Div64(n[2], n[1], d.Lo)
		q.Lo, r0 = bits.Div64(r1, n[0], d.Lo)
		return q, arith.Uint128{Lo: r0}
	}
	s := uint(bits.LeadingZeros64(d.Hi))
	var d1, d0, u3, u2, u1, u0 uint64
	if s == 0 {
		d1, d0 = d.Hi, d.Lo
		u3, u2, u1, u0 = n[3], n[2], n[1], n[0]
	} else {
		rs := 64 - s
		d1 = d.Hi<<s | d.Lo>>rs
		d0 = d.Lo << s
		u3 = n[3]<<s | n[2]>>rs
		u2 = n[2]<<s | n[1]>>rs
		u1 = n[1]<<s | n[0]>>rs
		u0 = n[0] << s
	}
	var t1, t0, r1, r0 uint64
	q.Hi, t1, t0 = div3by2(u3, u2, u1, d1, d0)
	q.Lo, r1, r0 = div3by2(t1, t0, u0, d1, d0)
	if s == 0 {
		return q, arith.Uint128{Lo: r0, Hi: r1}
	}
	return q, arith.Uint128{Lo: r0>>s | r1<<(64-s), Hi: r1 >> s}
}

func div128By64(w arith.Uint128, d uint64) (q arith.Uint128, r uint64) {
	var r1 uint64
	q.Hi, r1 = bits.Div64(0, w.Hi, d)
	q.Lo, r = bits.Div64(r1, w.Lo, d)
	return q, r
}

func leadingZeros128(w arith.Uint128) int {
	if w.Hi != 0 {
		return bits.LeadingZeros64(w.Hi)
	}
	return 64 + bits.LeadingZeros64(w.Lo)
}

func rsh128(w arith.Uint128, s uint) arith.Uint128 {
	if s == 0 {
		return w
	}
	if s >= 64 {
		return arith.Uint128{Lo: w.Hi >> (s - 64)}
	}
	return arith.Uint128{Lo: w.Lo>>s | w.Hi<<(64-s), Hi: w.Hi >> s}
}

func lsh128(w arith.Uint128, s uint) arith.Uint128 {
	if s == 0 {
		return w
	}
	if s >= 64 {
		return arith.Uint128{Hi: w.Lo << (s - 64)}
	}
	return arith.Uint128{Lo: w.Lo << s, Hi: w.Hi<<s | w.Lo>>(64-s)}
}

// stripFactors5Uint128 divides out up to limit factors of 5 from w (w > 0).
func stripFactors5Uint128(w arith.Uint128, limit int) (arith.Uint128, int) {
	if w.IsZero() || limit <= 0 {
		return w, 0
	}
	if w.Hi == 0 {
		lo, n := stripFactors5Word(w.Lo, limit)
		return arith.Uint128{Lo: lo}, n
	}
	count := 0
	for w.Hi != 0 && limit >= 27 {
		q, r := div128By64(w, pow5Words[27])
		if r != 0 {
			break
		}
		w = q
		limit -= 27
		count += 27
	}
	if w.Hi == 0 {
		lo, n := stripFactors5Word(w.Lo, limit)
		return arith.Uint128{Lo: lo}, count + n
	}
	for _, step := range [5]int{16, 8, 4, 2, 1} {
		if limit >= step {
			q, r := div128By64(w, pow5Words[step])
			if r == 0 {
				w = q
				limit -= step
				count += step
				if w.Hi == 0 {
					lo, n := stripFactors5Word(w.Lo, limit)
					return arith.Uint128{Lo: lo}, count + n
				}
			}
		}
	}
	return w, count
}

// Add returns the exact sum d + other at exponent min(d.Exponent(), other.Exponent()).
// It returns ErrOverflow if the exact coefficient exceeds Uint128.
func (d Dec128) Add(other Dec128) (Dec128, error) {
	if d.meta == other.meta {
		sum, carry := d.words.Add(other.words)
		if carry != 0 {
			return Dec128{}, ErrOverflow
		}
		if sum.IsZero() {
			return Dec128{meta: uint64(uint32(d.meta))}, nil
		}
		return Dec128{words: sum, meta: d.meta}, nil
	}
	if uint32(d.meta) == uint32(other.meta) {
		cmp := d.words.Cmp(other.words)
		if cmp == 0 {
			return Dec128{meta: uint64(uint32(d.meta))}, nil
		}
		if cmp > 0 {
			diff, _ := d.words.Sub(other.words)
			return Dec128{words: diff, meta: d.meta}, nil
		}
		diff, _ := other.words.Sub(d.words)
		return Dec128{words: diff, meta: other.meta}, nil
	}
	return addDec128Scaled(d, other)
}

func addDec128Scaled(a, b Dec128) (Dec128, error) {
	ea, eb := a.Exponent(), b.Exponent()
	if ea < eb {
		a, b = b, a
		ea, eb = eb, ea
	}
	// Now ea > eb; target cohort exponent is eb.
	if a.words.IsZero() {
		return b, nil
	}
	diff := int64(ea) - int64(eb)
	if diff > arith.MaxPow10Uint128 {
		// 10^39 - MaxUint128 > MaxUint128, so exact sum always overflows Uint128.
		return Dec128{}, ErrOverflow
	}
	scaled := arith.Mul128(a.words, arith.Pow10Uint128(int(diff)))
	if b.words.IsZero() {
		if scaled[2]|scaled[3] != 0 {
			return Dec128{}, ErrOverflow
		}
		return FromUint128(arith.Uint128{Lo: scaled[0], Hi: scaled[1]}, eb, a.IsNegative()), nil
	}
	b256 := arith.Uint256{b.words.Lo, b.words.Hi, 0, 0}
	negA, negB := a.IsNegative(), b.IsNegative()
	if negA == negB {
		sum, carry := scaled.Add(b256)
		if carry != 0 || sum[2]|sum[3] != 0 {
			return Dec128{}, ErrOverflow
		}
		return FromUint128(arith.Uint128{Lo: sum[0], Hi: sum[1]}, eb, negA), nil
	}
	cmp := scaled.Cmp(b256)
	if cmp == 0 {
		return Dec128{meta: uint64(uint32(eb))}, nil
	}
	var mag arith.Uint256
	var neg bool
	if cmp > 0 {
		mag, _ = scaled.Sub(b256)
		neg = negA
	} else {
		mag, _ = b256.Sub(scaled)
		neg = negB
	}
	if mag[2]|mag[3] != 0 {
		return Dec128{}, ErrOverflow
	}
	return FromUint128(arith.Uint128{Lo: mag[0], Hi: mag[1]}, eb, neg), nil
}

// Sub returns the exact difference d - other at exponent min(d.Exponent(), other.Exponent()).
// It returns ErrOverflow if the exact coefficient exceeds Uint128.
func (d Dec128) Sub(other Dec128) (Dec128, error) {
	return d.Add(other.Neg())
}

// Mul returns the exact product d * other at exponent d.Exponent() + other.Exponent().
// It returns ErrExponentRange if the sum of exponents leaves int32, or ErrOverflow
// if the exact coefficient exceeds Uint128.
func (d Dec128) Mul(other Dec128) (Dec128, error) {
	exp := int64(d.Exponent()) + int64(other.Exponent())
	if exp < math.MinInt32 || exp > math.MaxInt32 {
		return Dec128{}, ErrExponentRange
	}
	if d.words.IsZero() || other.words.IsZero() {
		return Dec128{meta: uint64(uint32(int32(exp)))}, nil
	}
	prod := arith.Mul128(d.words, other.words)
	if prod[2]|prod[3] != 0 {
		return Dec128{}, ErrOverflow
	}
	neg := (d.meta^other.meta)&signBit != 0
	return Dec128{
		words: arith.Uint128{Lo: prod[0], Hi: prod[1]},
		meta:  makeMeta(int32(exp), neg),
	}, nil
}

// Quantize rounds d to targetExp under mode.
// It returns ErrInvalidOperation for an invalid mode, ErrOverflow when scaling
// up exceeds Uint128, or ErrInexact when mode is arith.Exact and nonzero digits
// would be discarded.
func (d Dec128) Quantize(targetExp int32, mode arith.RoundingMode) (Dec128, error) {
	if !mode.Valid() {
		return Dec128{}, ErrInvalidOperation
	}
	curExp := d.Exponent()
	if curExp == targetExp {
		return d, nil
	}
	if d.words.IsZero() {
		return Dec128{meta: uint64(uint32(targetExp))}, nil
	}
	neg := d.IsNegative()
	if targetExp < curExp {
		shift := int64(curExp) - int64(targetExp)
		if shift > arith.MaxPow10Uint128 {
			return Dec128{}, ErrOverflow
		}
		scaled, ok := d.words.ScalePow10(int(shift))
		if !ok {
			return Dec128{}, ErrOverflow
		}
		return FromUint128(scaled, targetExp, neg), nil
	}
	shift := int64(targetExp) - int64(curExp)
	if shift > arith.MaxPow10Uint128 {
		// d.words < 2^128 < 5 * 10^38 = 0.5 * 10^39, so tail is strictly below half.
		if mode == arith.Exact {
			return Dec128{}, ErrInexact
		}
		if mode.RoundIncrement(neg, false, arith.HalfBelow) {
			return FromUint128(arith.Uint128{Lo: 1}, targetExp, neg), nil
		}
		return Dec128{meta: uint64(uint32(targetExp))}, nil
	}
	var q arith.Uint128
	var hc arith.HalfClass
	if shift <= arith.MaxPow10Word {
		var r uint64
		q, r = arith.DivPow10Uint128(d.words, int(shift))
		half := arith.Pow10Word(int(shift)) >> 1
		hc = arith.HalfClassFromRemainder(r, half, false)
	} else {
		// Two-step exact reciprocal division by 10^19 then 10^(shift-19).
		q1, r1 := arith.DivPow10Uint128(d.words, arith.MaxPow10Word)
		remShift := int(shift - arith.MaxPow10Word)
		var r2 uint64
		q, r2 = arith.DivPow10Uint128(q1, remShift)
		half2 := arith.Pow10Word(remShift) >> 1
		hc = arith.HalfClassFromRemainder(r2, half2, r1 != 0)
	}
	if hc != arith.HalfExact && mode == arith.Exact {
		return Dec128{}, ErrInexact
	}
	if mode.RoundIncrement(neg, q.Lo&1 != 0, hc) {
		q, _ = q.Add64(1) // shift >= 1 implies q <= MaxUint128/10, so q+1 cannot overflow.
	}
	return FromUint128(q, targetExp, neg), nil
}

// Round rounds d to places decimal places under mode (equivalent to
// Quantize(-places, mode)). places == math.MinInt32 returns ErrExponentRange.
func (d Dec128) Round(places int32, mode arith.RoundingMode) (Dec128, error) {
	if places == math.MinInt32 {
		return Dec128{}, ErrExponentRange
	}
	return d.Quantize(-places, mode)
}

// Div divides d by other, rounding the exact quotient once to targetExp under mode.
// Returns ErrInvalidOperation for an invalid mode, ErrDivisionUndefined for 0/0,
// ErrDivisionByZero for x/0, ErrInexact when mode is arith.Exact and the quotient
// at targetExp is not exact, or ErrOverflow when the rounded coefficient exceeds Uint128.
func (d Dec128) Div(other Dec128, targetExp int32, mode arith.RoundingMode) (Dec128, error) {
	if !mode.Valid() {
		return Dec128{}, ErrInvalidOperation
	}
	if other.words.IsZero() {
		if d.words.IsZero() {
			return Dec128{}, ErrDivisionUndefined
		}
		return Dec128{}, ErrDivisionByZero
	}
	if d.words.IsZero() {
		return Dec128{meta: uint64(uint32(targetExp))}, nil
	}
	neg := (d.meta^other.meta)&signBit != 0
	k := int64(d.Exponent()) - int64(other.Exponent()) - int64(targetExp)
	if k >= 0 {
		// floor((d.words * 10^k) / other.words) < 2^128 iff d.words * 10^k < 2^128 * other.words < 2^256.
		if k > arith.MaxPow10Uint256 {
			return Dec128{}, ErrOverflow
		}
		var num arith.Uint256
		if k <= arith.MaxPow10Uint128 {
			num = arith.Mul128(d.words, arith.Pow10Uint128(int(k)))
		} else {
			num = arith.Mul128(d.words, arith.Pow10Uint128(arith.MaxPow10Uint128))
			remK := int(k - arith.MaxPow10Uint128)
			if remK <= arith.MaxPow10Uint128 {
				if !num.Mul128InPlace(arith.Pow10Uint128(remK)) {
					return Dec128{}, ErrOverflow
				}
			} else {
				// remK == 39 (k == 77)
				if !num.Mul128InPlace(arith.Pow10Uint128(arith.MaxPow10Uint128)) || num.Mul64InPlace(10) != 0 {
					return Dec128{}, ErrOverflow
				}
			}
		}
		numHi := arith.Uint128{Lo: num[2], Hi: num[3]}
		if numHi.Cmp(other.words) >= 0 {
			return Dec128{}, ErrOverflow
		}
		q, rem := div256by128(num, other.words)
		hc := halfClassDiv128(rem, other.words)
		if hc != arith.HalfExact && mode == arith.Exact {
			return Dec128{}, ErrInexact
		}
		if mode.RoundIncrement(neg, q.Lo&1 != 0, hc) {
			var c uint64
			q, c = q.Add64(1)
			if c != 0 {
				return Dec128{}, ErrOverflow
			}
		}
		return FromUint128(q, targetExp, neg), nil
	}

	// k < 0: compute round(d.words / (other.words * 10^m), mode) where m = -k.
	m := -k
	if m > arith.MaxPow10Uint128 {
		// other.words * 10^39 >= 10^39 > 2 * MaxUint128 >= 2 * d.words.
		if mode == arith.Exact {
			return Dec128{}, ErrInexact
		}
		if mode.RoundIncrement(neg, false, arith.HalfBelow) {
			return FromUint128(arith.Uint128{Lo: 1}, targetExp, neg), nil
		}
		return Dec128{meta: uint64(uint32(targetExp))}, nil
	}
	den := arith.Mul128(other.words, arith.Pow10Uint128(int(m)))
	var q arith.Uint128
	var hc arith.HalfClass
	if den[2]|den[3] == 0 {
		d128 := arith.Uint128{Lo: den[0], Hi: den[1]}
		var rem arith.Uint128
		q, rem = div256by128(arith.Uint256{d.words.Lo, d.words.Hi, 0, 0}, d128)
		hc = halfClassDiv128(rem, d128)
	} else {
		// d.words < 2^128 <= den, so quotient is 0 and rem = d.words.
		twiceRem := arith.Uint256{
			d.words.Lo << 1,
			d.words.Hi<<1 | d.words.Lo>>63,
			d.words.Hi >> 63,
			0,
		}
		switch cmp := twiceRem.Cmp(den); {
		case cmp < 0:
			hc = arith.HalfBelow
		case cmp == 0:
			hc = arith.HalfEqual
		default:
			hc = arith.HalfAbove
		}
	}
	if hc != arith.HalfExact && mode == arith.Exact {
		return Dec128{}, ErrInexact
	}
	if mode.RoundIncrement(neg, q.Lo&1 != 0, hc) {
		q, _ = q.Add64(1) // den >= 10 implies q < MaxUint128.
	}
	return FromUint128(q, targetExp, neg), nil
}

// DivExact returns the exact terminating quotient d / other at the ideal
// exponent d.Exponent() - other.Exponent(), or the largest exponent below it
// that holds the exact quotient. Returns ErrDivisionUndefined for 0/0,
// ErrDivisionByZero for x/0, ErrInexact for non-terminating quotients,
// ErrExponentRange if the result exponent leaves int32, or ErrOverflow if the
// exact coefficient exceeds Uint128.
func (d Dec128) DivExact(other Dec128) (Dec128, error) {
	if other.words.IsZero() {
		if d.words.IsZero() {
			return Dec128{}, ErrDivisionUndefined
		}
		return Dec128{}, ErrDivisionByZero
	}
	ideal := int64(d.Exponent()) - int64(other.Exponent())
	if d.words.IsZero() {
		if ideal < math.MinInt32 || ideal > math.MaxInt32 {
			return Dec128{}, ErrExponentRange
		}
		return Dec128{meta: uint64(uint32(int32(ideal)))}, nil
	}
	// Factor other.words = 2^p2 * 5^p5 * oddCoprime10.
	p2 := trailingZeros2Uint128(other.words)
	rem := rsh128(other.words, uint(p2))
	rem, p5 := stripFactors5Uint128(rem, 55)
	q0 := d.words
	if rem.Hi != 0 || rem.Lo != 1 {
		var r arith.Uint128
		q0, r = div256by128(arith.Uint256{q0.Lo, q0.Hi, 0, 0}, rem)
		if !r.IsZero() {
			return Dec128{}, ErrInexact
		}
	}
	// Cancel common factors of 2 and 5 between q0 and 2^p2 * 5^p5.
	if p2 > 0 {
		c2 := min(trailingZeros2Uint128(q0), p2)
		q0 = rsh128(q0, uint(c2))
		p2 -= c2
	}
	if p5 > 0 {
		var c5 int
		q0, c5 = stripFactors5Uint128(q0, p5)
		p5 -= c5
	}
	extra := max(p2, p5)
	targetExp := ideal - int64(extra)
	if targetExp < math.MinInt32 || targetExp > math.MaxInt32 {
		return Dec128{}, ErrExponentRange
	}
	if p2 > p5 {
		k5 := p2 - p5
		if k5 > 55 {
			return Dec128{}, ErrOverflow
		}
		for k5 > 0 {
			step := min(k5, 27)
			var carry uint64
			q0, carry = q0.Mul64(pow5Words[step])
			if carry != 0 {
				return Dec128{}, ErrOverflow
			}
			k5 -= step
		}
	} else if p5 > p2 {
		k2 := p5 - p2
		if leadingZeros128(q0) < k2 {
			return Dec128{}, ErrOverflow
		}
		q0 = lsh128(q0, uint(k2))
	}
	neg := (d.meta^other.meta)&signBit != 0
	return FromUint128(q0, int32(targetExp), neg), nil
}

// SumDec128 returns the exact sum of vals at the minimum exponent across vals,
// executing with zero heap allocations. Empty input returns 0E0. It returns
// ErrOverflow only when the true exact sum exceeds Uint128 at the cohort exponent.
func SumDec128(vals []Dec128) (Dec128, error) {
	n := len(vals)
	if n == 0 {
		return Dec128{}, nil
	}
	if n == 1 {
		return vals[0], nil
	}
	// Same-scale fast path (hook point for Wave 4 SIMD batch summation).
	// Accumulating into unsigned 256-bit pos/neg totals cannot overflow for any
	// Go slice (len <= 2^63-1 => sum < 2^191 < 2^256).
	exp0 := vals[0].Exponent()
	var pos, neg arith.Uint256
	sameScale := true
	for i := range n {
		v := vals[i]
		if v.Exponent() != exp0 {
			sameScale = false
			break
		}
		if v.words.IsZero() {
			continue
		}
		if v.IsNegative() {
			addUint128To256(&neg, v.words)
		} else {
			addUint128To256(&pos, v.words)
		}
	}
	if sameScale {
		return finalizeSum128From256(pos, neg, exp0)
	}
	return sumDec128Mixed(vals)
}

func finalizeSum128From256(pos, neg arith.Uint256, exp int32) (Dec128, error) {
	cmp := pos.Cmp(neg)
	if cmp == 0 {
		return Dec128{meta: uint64(uint32(exp))}, nil
	}
	var mag arith.Uint256
	var isNeg bool
	if cmp > 0 {
		mag, _ = pos.Sub(neg)
	} else {
		mag, _ = neg.Sub(pos)
		isNeg = true
	}
	if mag[2]|mag[3] != 0 {
		return Dec128{}, ErrOverflow
	}
	return FromUint128(arith.Uint128{Lo: mag[0], Hi: mag[1]}, exp, isNeg), nil
}

func sumDec128Mixed(vals []Dec128) (Dec128, error) {
	minExp := vals[0].Exponent()
	hasNZ := false
	var maxNZExp int32
	for i := range len(vals) {
		v := vals[i]
		e := v.Exponent()
		if e < minExp {
			minExp = e
		}
		if !v.words.IsZero() {
			if !hasNZ || e > maxNZExp {
				maxNZExp = e
				hasNZ = true
			}
		}
	}
	if !hasNZ {
		return Dec128{meta: uint64(uint32(minExp))}, nil
	}
	spread := int64(maxNZExp) - int64(minExp)
	if spread <= arith.MaxPow10Uint128 {
		// Every v.words * 10^k fits in Uint256; summing into uint320 (< 2^319) never overflows.
		var pos, neg uint320
		for i := range len(vals) {
			v := vals[i]
			if v.words.IsZero() {
				continue
			}
			k := int(int64(v.Exponent()) - int64(minExp))
			term := arith.Mul128(v.words, arith.Pow10Uint128(k))
			if v.IsNegative() {
				addUint256To320(&neg, term)
			} else {
				addUint256To320(&pos, term)
			}
		}
		mag, isNeg := subAbsUint320(pos, neg)
		if isZeroUint320(mag) {
			return Dec128{meta: uint64(uint32(minExp))}, nil
		}
		if mag[2]|mag[3]|mag[4] != 0 {
			return Dec128{}, ErrOverflow
		}
		return FromUint128(arith.Uint128{Lo: mag[0], Hi: mag[1]}, minExp, isNeg), nil
	}
	return sumDec128WideWindow(vals, minExp, maxNZExp)
}

func sumDec128WideWindow(vals []Dec128, minExp, maxNZExp int32) (Dec128, error) {
	var res uint320
	resNeg := false
	hasRes := false
	resBase := int64(maxNZExp)
	hiExp := int64(maxNZExp)
	minE := int64(minExp)

	for {
		var winBase int64
		if !hasRes {
			found := false
			var nextHi int64
			for i := range len(vals) {
				v := vals[i]
				if v.words.IsZero() {
					continue
				}
				e := int64(v.Exponent())
				if e <= hiExp && (!found || e > nextHi) {
					nextHi = e
					found = true
				}
			}
			if !found {
				return Dec128{meta: uint64(uint32(minExp))}, nil
			}
			hiExp = nextHi
			winBase = max(minE, hiExp-arith.MaxPow10Uint128)
		} else {
			// Remaining elements below resBase sum to < len(vals) * 2^128 / 10 < 2^191.
			// If |res| >= 2^192, it can never cancel back into Uint128.
			if res[3]|res[4] != 0 {
				return Dec128{}, ErrOverflow
			}
			step := min(resBase-minE, int64(18))
			winBase = resBase - step
			mul64Uint320(&res, arith.Pow10Word(int(step)))
			hiExp = resBase - 1
		}

		var pos, neg uint320
		if hasRes {
			if resNeg {
				neg = res
			} else {
				pos = res
			}
		}
		for i := range len(vals) {
			v := vals[i]
			if v.words.IsZero() {
				continue
			}
			e := int64(v.Exponent())
			if e < winBase || e > hiExp {
				continue
			}
			k := int(e - winBase)
			term := arith.Mul128(v.words, arith.Pow10Uint128(k))
			if v.IsNegative() {
				addUint256To320(&neg, term)
			} else {
				addUint256To320(&pos, term)
			}
		}

		res, resNeg = subAbsUint320(pos, neg)
		hasRes = !isZeroUint320(res)
		resBase = winBase
		hiExp = winBase - 1
		if winBase == minE {
			break
		}
	}
	if !hasRes {
		return Dec128{meta: uint64(uint32(minExp))}, nil
	}
	if res[2]|res[3]|res[4] != 0 {
		return Dec128{}, ErrOverflow
	}
	return FromUint128(arith.Uint128{Lo: res[0], Hi: res[1]}, minExp, resNeg), nil
}
