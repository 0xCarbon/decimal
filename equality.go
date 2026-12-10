// SPDX-License-Identifier: Apache-2.0

package decimal

import (
	"encoding/binary"
	"hash/maphash"
	"math"
	"math/bits"

	"github.com/0xCarbon/decimal/core/arith"
	"github.com/0xCarbon/decimal/core/limbs"
)

const (
	decimalLimbBase   = limbs.Base
	decimalLimbDigits = limbs.DigitsPerLimb
)

// Hasher supplies Decimal's numeric equality and seeded hash to consumers.
// It has no seed or mutable state; the caller owns the maphash.Hash.
type Hasher struct{}

// Hash appends a canonical binary encoding of value to h.
// Reduced inline values (< 2^128) are hashed directly as raw binary bytes
// with zero hardware divisions; slow values that reduce below 2^128 normalize
// to the identical inline encoding so Equal(a, b) => Hash(a) == Hash(b)
// across all storage bands.
func (Hasher) Hash(h *maphash.Hash, value Decimal) {
	if value.slow == nil {
		if value.words.hi == 0 {
			w := value.words.lo
			if w == 0 {
				_ = h.WriteByte(0)
				return
			}
			exp := value.exponent()
			if w&1 == 0 && exp != math.MaxInt32 {
				if q := (w >> 1) * inv5Pow1; q <= maxDiv10 {
					w, exp = q, exp+1
					if w&1 == 0 && exp != math.MaxInt32 {
						if q2 := (w >> 1) * inv5Pow1; q2 <= maxDiv10 {
							w, exp = q2, exp+1
							if w&1 == 0 && exp != math.MaxInt32 {
								budget := int(min(int64(math.MaxInt32)-int64(exp), 19))
								var stripped int
								w, stripped = arith.StripTrailingZeros10Word(w, budget)
								exp += int32(stripped)
							}
						}
					}
				}
			}
			var buf [13]byte
			buf[0] = 3
			if value.negative() {
				buf[0] = 4
			}
			binary.BigEndian.PutUint32(buf[1:5], uint32(exp))
			binary.LittleEndian.PutUint64(buf[5:13], w)
			_, _ = h.Write(buf[:])
			return
		}
		w, exp, neg := inlineCanonical(value)
		hashInline(h, w, exp, neg)
		return
	}
	hashSlow(h, value)
}

// inlineCanonical strips all removable trailing decimal zeros from a nonzero
// inline Decimal without raising the exponent above math.MaxInt32, using
// zero hardware divisions.
func inlineCanonical(d Decimal) (w uint128, exp int32, neg bool) {
	w, exp, neg = d.words, d.exponent(), d.negative()
	if w.lo&1 != 0 || exp == math.MaxInt32 {
		return w, exp, neg
	}
	if w.hi == 0 {
		budget := int(min(int64(math.MaxInt32)-int64(exp), 19))
		lo, stripped := arith.StripTrailingZeros10Word(w.lo, budget)
		return uint128{lo: lo}, exp + int32(stripped), neg
	}
	// Fast zero-division divisibility-by-10 check on uint128:
	// w is even; check whether w/2 is divisible by 5 via exact inv5Pow1 mod 2^64.
	uLo := w.lo>>1 | w.hi<<63
	uHi := w.hi >> 1
	qLo := uLo * inv5Pow1
	carry, _ := bits.Mul64(qLo, 5)
	if uHi < carry {
		return w, exp, neg
	}
	qHi := (uHi - carry) * inv5Pow1
	if qHi > math.MaxUint64/5 {
		return w, exp, neg
	}
	return inlineCanonicalWideTail(uint128{lo: qLo, hi: qHi}, exp+1, neg)
}

//go:noinline
func inlineCanonicalWideTail(w uint128, exp int32, neg bool) (uint128, int32, bool) {
	for exp < math.MaxInt32 {
		if w.hi == 0 {
			budget := int(min(int64(math.MaxInt32)-int64(exp), 19))
			lo, stripped := arith.StripTrailingZeros10Word(w.lo, budget)
			return uint128{lo: lo}, exp + int32(stripped), neg
		}
		if w.lo&1 != 0 {
			return w, exp, neg
		}
		budget := int(min(int64(math.MaxInt32)-int64(exp), 19))
		q, low := divPow10Wide(w, 19)
		if low == 0 {
			if budget == 19 {
				w = q
				exp += 19
				continue
			}
			scale := pow10Words[(19-budget)&31]
			c0, lo := bits.Mul64(q.lo, scale)
			return uint128{lo: lo, hi: q.hi*scale + c0}, exp + int32(budget), neg
		}
		lowStripped, m := arith.StripTrailingZeros10Word(low, budget)
		if m == 0 {
			return w, exp, neg
		}
		scale := pow10Words[(19-m)&31]
		hi, lo := bits.Mul64(q.lo, scale)
		lo, c := bits.Add64(lo, lowStripped, 0)
		return uint128{lo: lo, hi: hi + q.hi*scale + c}, exp + int32(m), neg
	}
	return w, exp, neg
}

// hashInline writes Hash's zero-division canonical binary encoding of an
// already-reduced nonzero inline magnitude:
//   - 1-word (w.hi == 0): tag 3 (pos) / 4 (neg), BE int32 exp, LE uint64 w.lo (13B)
//   - 2-word (w.hi != 0): tag 5 (pos) / 6 (neg), BE int32 exp, LE w.lo, LE w.hi (21B)
func hashInline(h *maphash.Hash, w uint128, exp int32, neg bool) {
	if w.hi == 0 {
		var buf [13]byte
		buf[0] = 3
		if neg {
			buf[0] = 4
		}
		binary.BigEndian.PutUint32(buf[1:5], uint32(exp))
		binary.LittleEndian.PutUint64(buf[5:13], w.lo)
		_, _ = h.Write(buf[:])
		return
	}
	var buf [21]byte
	buf[0] = 5
	if neg {
		buf[0] = 6
	}
	binary.BigEndian.PutUint32(buf[1:5], uint32(exp))
	binary.LittleEndian.PutUint64(buf[5:13], w.lo)
	binary.LittleEndian.PutUint64(buf[13:21], w.hi)
	_, _ = h.Write(buf[:])
}

//go:noinline
func hashSlow(h *maphash.Hash, value Decimal) {
	v := coefficientViewOf(value)
	k := removableZeros(&v, value.exponent())
	q, r := int(k/decimalLimbDigits), int(k%decimalLimbDigits)
	count := reducedLimbCount(&v, q, r)
	exp := int32(int64(value.exponent()) + int64(k))
	if count <= 3 {
		var scratch [3]uint64
		reducedFill(scratch[:count], &v, q, r)
		if inline, ok := publishInline(scratch[:count], exp, value.negative()); ok {
			hashInline(h, inline.words, exp, value.negative())
			return
		}
	}
	var buf [hashChunk]byte
	buf[0] = 1
	if value.negative() {
		buf[0] = 2
	}
	binary.BigEndian.PutUint32(buf[1:], uint32(exp))
	n := 5 + binary.PutUvarint(buf[5:], uint64(count))
	cursor := newReducedCursor(&v, q, r)
	for range count {
		if n > len(buf)-8 {
			_, _ = h.Write(buf[:n])
			n = 0
		}
		limb, _ := cursor.next()
		binary.BigEndian.PutUint64(buf[n:], limb)
		n += 8
	}
	_, _ = h.Write(buf[:n])
}

// hashChunk is Hash's stack buffer size for slow-band values.
const hashChunk = 128

// Equal reports numeric equality, independent of cohort scale.
func (Hasher) Equal(x, y Decimal) bool { return x.Equal(y) }

// Reduce returns the unique in-domain member of d's numeric cohort.
// It leaves d and any values sharing d's slow coefficient untouched.
func (d Decimal) Reduce() Decimal {
	if d.slow == nil && d.words.lo&1 != 0 {
		return d
	}
	return d.reduceEven()
}

func (d Decimal) reduceEven() Decimal {
	if d.slow == nil {
		if d.words.lo|d.words.hi == 0 {
			return Decimal{}
		}
		if d.words.hi == 0 {
			w := d.words.lo
			q := (w >> 1) * inv5Pow1
			if q > maxDiv10 {
				return d
			}
			e := d.exponent()
			if e == math.MaxInt32 {
				return d
			}
			e++
			if q&1 != 0 {
				return inlineDecimal(uint128{lo: q}, e, d.negative())
			}
			nextQ := (q >> 1) * inv5Pow1
			if nextQ > maxDiv10 || e == math.MaxInt32 {
				return inlineDecimal(uint128{lo: q}, e, d.negative())
			}
			return inlineReduceTail(nextQ, e+1, d.negative())
		}
		// hi*2^64 + lo is congruent to 6*hi + lo modulo 10, so a nonzero
		// last digit leaves nothing to strip.
		if (6*(d.words.hi%10)+d.words.lo%10)%10 != 0 {
			return d
		}
		if reduced, ok := inlineReduceWide(d); ok {
			return reduced
		}
	}
	return reduceGeneral(d)
}

// inlineReduceWide is Reduce for a two-word coefficient w whose low
// nineteen digits are not all zero; ok is false otherwise.
func inlineReduceWide(d Decimal) (Decimal, bool) {
	q, low := divPow10Wide(d.words, 19)
	if low == 0 {
		return Decimal{}, false
	}
	tail := inlineReduce(inlineDecimal(uint128{lo: low}, d.exponent(), false))
	m := int64(tail.exponent()) - int64(d.exponent())
	if m == 0 {
		return d, true
	}
	scale := pow10Words[19-m]
	hi, lo := bits.Mul64(q.lo, scale)
	lo, carry := bits.Add64(lo, tail.words.lo, 0)
	return inlineDecimal(uint128{lo, hi + q.hi*scale + carry}, tail.exponent(), d.negative()), true
}

// reduceGeneral is Reduce's general path for every nonzero carrier.
func reduceGeneral(d Decimal) Decimal {
	v := coefficientViewOf(d)
	k := removableZeros(&v, d.exponent())
	if k == 0 {
		return d
	}
	q, r := int(k/decimalLimbDigits), int(k%decimalLimbDigits)
	count := reducedLimbCount(&v, q, r)
	exponent := int32(int64(d.exponent()) + int64(k))
	if count <= slowStackLimbs {
		var scratch [slowStackLimbs]uint64
		reducedFill(scratch[:count], &v, q, r)
		return publishScratch(scratch[:count], exponent, d.negative())
	}
	out := make([]uint64, count)
	reducedFill(out, &v, q, r)
	return publishOwned(out, exponent, d.negative())
}

// reducedFill writes the reduced coefficient's limbs, least significant
// first, from the cursor that yields them most significant first.
func reducedFill(out []uint64, v *coefficientView, q, r int) {
	cursor := newReducedCursor(v, q, r)
	for i := len(out) - 1; i >= 0; i-- {
		out[i], _ = cursor.next()
	}
}

// Equal reports whether two Decimals have the same numeric value.
func (d Decimal) Equal(other Decimal) bool { return d.Compare(other) == 0 }

// Compare returns -1, 0, or +1 according to numeric order.
func (d Decimal) Compare(other Decimal) int {
	if (uint64(d.meta^other.meta)|(uint64(d.meta)>>32))|(d.words.hi|other.words.hi) == 0 {
		if d.words.lo < other.words.lo {
			return -1
		}
		if d.words.lo > other.words.lo {
			return 1
		}
		return 0
	}
	return d.compareGeneral(other)
}

// compareSameScaleLimbs orders two trimmed base-10^18 magnitudes.
func compareSameScaleLimbs(a, b []uint64) int {
	if len(a) != len(b) {
		if len(a) < len(b) {
			return -1
		}
		return 1
	}
	for i := len(a); i > 0; i-- {
		av, bv := a[i-1], b[i-1]
		if av != bv {
			if av < bv {
				return -1
			}
			return 1
		}
	}
	return 0
}

// compareGeneral is Compare over every operand pair.
func (d Decimal) compareGeneral(other Decimal) int {
	if d.isZero() {
		if other.isZero() {
			return 0
		}
		if other.negative() {
			return 1
		}
		return -1
	}
	if other.isZero() {
		if d.negative() {
			return -1
		}
		return 1
	}
	if d.negative() != other.negative() {
		if d.negative() {
			return -1
		}
		return 1
	}
	var cmp int
	if d.slow == nil && other.slow == nil {
		cmp = inlineCompareMagnitude(d.words, d.exponent(), other.words, other.exponent())
	} else if d.slow != nil && other.slow != nil && d.exponent() == other.exponent() {
		cmp = compareSameScaleLimbs(d.slowLimbs(), other.slowLimbs())
	} else {
		cmp = d.compareSlow(other)
	}
	if d.negative() {
		return -cmp
	}
	return cmp
}

//go:noinline
func (d Decimal) compareSlow(other Decimal) int {
	a, b := coefficientViewOf(d), coefficientViewOf(other)
	return compareMagnitude(&a, int64(d.exponent()), &b, int64(other.exponent()))
}

// coefficientView reads either storage band without changing its cohort or
// creating a coefficient-sized copy. Inline conversion uses at most three
// base-10^18 limbs (max uint128 = 3.4e38 < 341 * 10^36).
type coefficientView struct {
	inline [3]uint64
	slow   []uint64
	count  int
}

func coefficientViewOf(d Decimal) coefficientView {
	var v coefficientView
	v.load(d)
	return v
}

// load sets an empty view to d's coefficient in place, so a caller that
// embeds the view (an addTerm) avoids copying it.
func (v *coefficientView) load(d Decimal) {
	if d.slow != nil {
		v.slow = d.slowLimbs()
		v.count = len(v.slow)
		return
	}
	v.count = wordLimbs(&v.inline, d.words.hi, d.words.lo)
}

// wordLimbs writes the base-10^18 limbs of hi·2^64 + lo, least significant
// first, and returns their count: zero for zero, at most three.
func wordLimbs(out *[3]uint64, hi, lo uint64) int {
	if hi == 0 {
		if lo == 0 {
			return 0
		}
		if lo < decimalLimbBase {
			out[0] = lo
			return 1
		}
		q, r := divPow10Word(lo, decimalLimbDigits)
		out[0], out[1] = r, q
		return 2
	}
	q, low := divPow10Wide(uint128{lo, hi}, decimalLimbDigits)
	top, mid := divPow10Wide(q, decimalLimbDigits)
	out[0], out[1], out[2] = low, mid, top.lo
	if top.lo != 0 {
		return 3
	}
	return 2
}

func (v *coefficientView) limbs() []uint64 {
	if v.slow != nil {
		return v.slow
	}
	return v.inline[:v.count]
}

func (v *coefficientView) limb(i int) uint64 {
	if v.slow != nil {
		return v.slow[i]
	}
	return v.inline[i]
}

// limbDigits returns the decimal digit count of a single base-10^18 limb
// (1 for 0, up to 18 for 10^18-1, and 19 for 10^18 itself).
func limbDigits(limb uint64) uint32 {
	if limb < 10 {
		return 1
	}
	return uint32(arith.Digits10Word(limb))
}

// adjustedExponent is a signed 128-bit e+digits(c)-1.
type adjustedExponent struct {
	hi int64
	lo uint64
}

func adjusted(v *coefficientView, exponent int64) adjustedExponent {
	hi, lo := bits.Mul64(uint64(v.count-1), decimalLimbDigits)
	var carry uint64
	lo, carry = bits.Add64(lo, uint64(limbDigits(v.limb(v.count-1))-1), 0)
	hi += carry
	if exponent >= 0 {
		lo, carry = bits.Add64(lo, uint64(exponent), 0)
		hi += carry
	} else {
		var borrow uint64
		lo, borrow = bits.Sub64(lo, uint64(-exponent), 0)
		hi -= borrow
	}
	return adjustedExponent{hi: int64(hi), lo: lo}
}

func compareAdjusted(a, b adjustedExponent) int {
	if a.hi < b.hi || a.hi == b.hi && a.lo < b.lo {
		return -1
	}
	if a.hi > b.hi || a.hi == b.hi && a.lo > b.lo {
		return 1
	}
	return 0
}

type digitCursor struct {
	v         *coefficientView
	limbIndex int
	current   uint64
	divisor   uint64
	remaining uint32
}

func newDigitCursor(v *coefficientView) digitCursor {
	return digitCursor{v: v, limbIndex: v.count - 1}
}

func (c *digitCursor) next() (uint32, bool) {
	if c.remaining == 0 {
		if c.limbIndex < 0 {
			return 0, false
		}
		c.current = c.v.limb(c.limbIndex)
		if c.limbIndex == c.v.count-1 {
			c.remaining = limbDigits(c.current)
		} else {
			c.remaining = decimalLimbDigits
		}
		c.divisor = pow10Words[c.remaining-1]
		c.limbIndex--
	}
	digit := uint32(c.current / c.divisor)
	c.current %= c.divisor
	c.divisor /= 10
	c.remaining--
	return digit, true
}

func compareMagnitude(a *coefficientView, ae int64, b *coefficientView, be int64) int {
	if cmp := compareAdjusted(adjusted(a, ae), adjusted(b, be)); cmp != 0 {
		return cmp
	}
	da, oka := arithmeticDigits(a)
	db, okb := arithmeticDigits(b)
	if oka && okb {
		if da == db {
			return compareSameScaleLimbs(a.limbs(), b.limbs())
		}
		sign := 1
		if da > db {
			a, b, da, db, sign = b, a, db, da, -1
		}
		shift := db - da
		whole, rem := shift/decimalLimbDigits, int(shift%decimalLimbDigits)
		as, bs := a.limbs(), b.limbs()
		if rem == 0 {
			w := int(whole)
			for i := len(bs); i > 0; i-- {
				g := i - 1
				var x uint64
				if g >= w {
					x = as[g-w]
				}
				bv := bs[g]
				if x != bv {
					if x < bv {
						return -sign
					}
					return sign
				}
			}
			return 0
		}
		mul := pow10Words[rem]
		idx := len(bs) - 1 - int(whole)
		var loCarry uint64
		if idx < len(as) {
			pHi, pLo := bits.Mul64(as[idx], mul)
			_, loCarry = limbs.DivBase128(pHi, pLo)
		}
		for i := len(bs); i > 0; i-- {
			g := i - 1
			x := loCarry
			idx--
			if idx >= 0 {
				pHi, pLo := bits.Mul64(as[idx], mul)
				hi, lo := limbs.DivBase128(pHi, pLo)
				loCarry = lo
				x += hi
			} else {
				loCarry = 0
			}
			bv := bs[g]
			if x != bv {
				if x < bv {
					return -sign
				}
				return sign
			}
		}
		return 0
	}
	return compareDigits(a, b)
}

// compareDigits is the digit-cursor comparison for equal adjusted exponents.
func compareDigits(a, b *coefficientView) int {
	ac, bc := newDigitCursor(a), newDigitCursor(b)
	for {
		ad, aok := ac.next()
		bd, bok := bc.next()
		if !aok && !bok {
			return 0
		}
		if ad < bd {
			return -1
		}
		if ad > bd {
			return 1
		}
	}
}

// saturatedZeroLimbDigits caps a potentially enormous zero-limb run before
// multiplying it by 18.
func saturatedZeroLimbDigits(zeroLimbs, distance uint64) uint64 {
	if zeroLimbs >= (distance+decimalLimbDigits-1)/decimalLimbDigits {
		return distance
	}
	return zeroLimbs * decimalLimbDigits
}

func removableZeros(v *coefficientView, exponent int32) uint64 {
	distance := uint64(int64(math.MaxInt32) - int64(exponent))
	if distance == 0 {
		return 0
	}
	limit := (distance + decimalLimbDigits - 1) / decimalLimbDigits
	ls := v.limbs()
	maxLimbs := min(limit, uint64(len(ls)))
	var lowZeros uint64
	for lowZeros < maxLimbs && ls[lowZeros] == 0 {
		lowZeros++
	}
	k := saturatedZeroLimbDigits(lowZeros, distance)
	if k == distance {
		return k
	}
	limb := ls[lowZeros] // nonzero by the carrier invariant
	rem := distance - k
	maxStrip := int(min(rem, decimalLimbDigits-1))
	_, stripped := arith.StripTrailingZeros10Word(limb, maxStrip)
	return k + uint64(stripped)
}

func reducedLimbCount(v *coefficientView, q, r int) int {
	count := v.count - q
	if r != 0 && v.limb(v.count-1) < pow10Words[r] {
		count--
	}
	return count
}

type reducedCursor struct {
	limbs []uint64
	index int
	floor int
	scale uint64 // 10^(18-r) when r != 0; 0 when r == 0
	carry uint64
}

func newReducedCursor(v *coefficientView, q, r int) reducedCursor {
	ls := v.limbs()
	idx := len(ls) - 1
	var scale, carry uint64
	if r != 0 {
		scale = pow10Words[decimalLimbDigits-r]
		if top := ls[idx]; top < pow10Words[r] {
			carry = top * scale
			idx--
		}
	}
	return reducedCursor{limbs: ls, index: idx, floor: q, scale: scale, carry: carry}
}

func (c *reducedCursor) next() (uint64, bool) {
	if c.index < c.floor {
		return 0, false
	}
	limb := c.limbs[c.index]
	c.index--
	if c.scale == 0 {
		return limb, true
	}
	pHi, pLo := bits.Mul64(limb, c.scale)
	hi, lo := limbs.DivBase128(pHi, pLo)
	q := c.carry + hi
	c.carry = lo
	return q, true
}
