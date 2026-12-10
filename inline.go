// SPDX-License-Identifier: Apache-2.0

package decimal

import (
	"math"
	"math/bits"
)

// Inline fast paths. A Decimal stores its coefficient inline exactly when the
// magnitude is below 2^128 and in slow base-10^9 limbs otherwise; every
// constructor and publisher preserves that canonical split. The helpers below
// operate on the two inline words directly and report ok=false whenever an
// intermediate would leave 128 bits, so callers fall back to the general limb
// path, which remains the single source of the documented semantics.

// pow10Words holds 10^0 through 10^19, padded to 32 entries so masked
// indexing eliminates bounds checks on hot paths.
var pow10Words = [32]uint64{
	1, 10, 100, 1_000, 10_000, 100_000, 1_000_000, 10_000_000, 100_000_000,
	1_000_000_000, 10_000_000_000, 100_000_000_000, 1_000_000_000_000,
	10_000_000_000_000, 100_000_000_000_000, 1_000_000_000_000_000,
	10_000_000_000_000_000, 100_000_000_000_000_000,
	1_000_000_000_000_000_000, 10_000_000_000_000_000_000,
}

// pow10Reciprocal holds exact unsigned reciprocal constants for dividing by 10^k
// (1 <= k <= 19) without hardware DIVQ:
//   - single word: q = mulhi(x>>k, mul) >> shift (exact for all uint64 x);
//   - multi-word: Möller–Granlund normalized 2-by-1 step for norm = 10^k<<lz
//     with inv = floor((2^128-1)/norm) - 2^64.
type pow10Reciprocal struct {
	mul   uint64
	norm  uint64
	inv   uint64
	shift uint8
	lz    uint8
}

// pow10Reciprocals is padded to 32 entries so masked indexing avoids bounds checks.
var pow10Reciprocals = [32]pow10Reciprocal{
	1:  {0xcccccccccccccccd, 0xa000000000000000, 0x9999999999999999, 2, 60},
	2:  {0xa3d70a3d70a3d70b, 0xc800000000000000, 0x47ae147ae147ae14, 4, 57},
	3:  {0x83126e978d4fdf3c, 0xfa00000000000000, 0x0624dd2f1a9fbe76, 6, 54},
	4:  {0xd1b71758e219652c, 0x9c40000000000000, 0xa36e2eb1c432ca57, 9, 50},
	5:  {0xa7c5ac471b478424, 0xc350000000000000, 0x4f8b588e368f0846, 11, 47},
	6:  {0x8637bd05af6c69b6, 0xf424000000000000, 0x0c6f7a0b5ed8d36b, 13, 44},
	7:  {0xd6bf94d5e57a42bd, 0x9896800000000000, 0xad7f29abcaf48578, 16, 40},
	8:  {0xabcc77118461cefd, 0xbebc200000000000, 0x5798ee2308c39df9, 18, 37},
	9:  {0x89705f4136b4a598, 0xee6b280000000000, 0x12e0be826d694b2e, 20, 34},
	10: {0xdbe6fecebdedd5bf, 0x9502f90000000000, 0xb7cdfd9d7bdbab7d, 23, 30},
	11: {0xafebff0bcb24aaff, 0xba43b74000000000, 0x5fd7fe17964955fd, 25, 27},
	12: {0x8cbccc096f5088cc, 0xe8d4a51000000000, 0x19799812dea11197, 27, 24},
	13: {0xe12e13424bb40e14, 0x9184e72a00000000, 0xc25c268497681c26, 30, 20},
	14: {0xb424dc35095cd810, 0xb5e620f480000000, 0x6849b86a12b9b01e, 32, 17},
	15: {0x901d7cf73ab0acda, 0xe35fa931a0000000, 0x203af9ee756159b2, 34, 14},
	16: {0xe69594bec44de15c, 0x8e1bc9bf04000000, 0xcd2b297d889bc2b6, 37, 10},
	17: {0xb877aa3236a4b44a, 0xb1a2bc2ec5000000, 0x70ef54646d496892, 39, 7},
	18: {0x9392ee8e921d5d08, 0xde0b6b3a76400000, 0x2725dd1d243aba0e, 41, 4},
	19: {0xec1e4a7db69561a6, 0x8ac7230489e80000, 0xd83c94fb6d2ac34a, 44, 0},
}

// divPow10Word divides x by 10^k (1 <= k <= 19) using a precomputed reciprocal.
func divPow10Word(x uint64, k int) (q, r uint64) {
	m := k & 31
	e := pow10Reciprocals[m]
	q, _ = bits.Mul64(x>>uint(m), e.mul)
	q >>= e.shift
	return q, x - q*pow10Words[m]
}

// divPow10Step is Möller–Granlund Algorithm 4 for normalized d >= 2^63 and
// u1 < d: exact (q, r) for (u1*2^64 + u0) / d with one 128-bit multiply and
// one 64-bit low multiply.
func divPow10Step(u1, u0, d, inv uint64) (q, r uint64) {
	q1, q0 := bits.Mul64(inv, u1)
	var c uint64
	q0, c = bits.Add64(q0, u0, 0)
	q1, _ = bits.Add64(q1, u1, c)
	q1++
	r = u0 - q1*d
	if r > q0 {
		q1--
		r += d
	}
	if r >= d {
		q1++
		r -= d
	}
	return q1, r
}

// divPow10Wide divides a two-word magnitude by 10^k (1 <= k <= 19) without DIVQ.
func divPow10Wide(w uint128, k int) (q uint128, r uint64) {
	m := k & 31
	e := pow10Reciprocals[m]
	d := pow10Words[m]
	if w.hi == 0 {
		q.lo, _ = bits.Mul64(w.lo>>uint(m), e.mul)
		q.lo >>= e.shift
		return q, w.lo - q.lo*d
	}
	q.hi, _ = bits.Mul64(w.hi>>uint(m), e.mul)
	q.hi >>= e.shift
	r1 := w.hi - q.hi*d
	lz := uint(e.lz)
	u1 := r1<<lz | w.lo>>(64-lz)
	q.lo, r = divPow10Step(u1, w.lo<<lz, e.norm, e.inv)
	return q, r >> lz
}

// inlineScale returns w*10^k when the product stays below 2^128.
func inlineScale(w uint128, k uint64) (uint128, bool) {
	if w.lo|w.hi == 0 || k == 0 {
		return w, true
	}
	if k > 38 {
		return w, false // a nonzero value times 10^39 exceeds 2^128
	}
	if w.hi == 0 {
		if k <= 19 {
			// Both factors fit in one word; their exact product fits in two.
			high, low := bits.Mul64(w.lo, pow10Words[k&31])
			return uint128{low, high}, true
		}
		p := pow10Wide[k&63]
		carry, low := bits.Mul64(w.lo, p.lo)
		overflow, high := bits.Mul64(w.lo, p.hi)
		high, c := bits.Add64(high, carry, 0)
		if overflow|c != 0 {
			return w, false
		}
		return uint128{low, high}, true
	}
	if k > 19 {
		return w, false // w >= 2^64 > 10^19, so w*10^20 > 2^128
	}
	m := pow10Words[k&31]
	carry, low := bits.Mul64(w.lo, m)
	overflow, high := bits.Mul64(w.hi, m)
	high, c := bits.Add64(high, carry, 0)
	if overflow|c != 0 {
		return w, false
	}
	return uint128{low, high}, true
}

func inlineCompare(a, b uint128) int {
	switch {
	case a.hi != b.hi:
		if a.hi < b.hi {
			return -1
		}
		return 1
	case a.lo < b.lo:
		return -1
	case a.lo > b.lo:
		return 1
	}
	return 0
}

// inlineCompareMagnitude orders two nonzero inline magnitudes numerically.
func inlineCompareMagnitude(a uint128, ae int32, b uint128, be int32) int {
	switch {
	case ae == be:
		return inlineCompare(a, b)
	case ae > be:
		scaled, ok := inlineScale(a, uint64(int64(ae)-int64(be)))
		if !ok {
			return 1 // a*10^k is at least 2^128 and b is below it
		}
		return inlineCompare(scaled, b)
	default:
		scaled, ok := inlineScale(b, uint64(int64(be)-int64(ae)))
		if !ok {
			return -1
		}
		return inlineCompare(a, scaled)
	}
}

// inlineAddSub computes the exact Add/Sub result at the minimum exponent,
// or reports false for a limb operand or a sum that leaves 128 bits; the
// sum is addSubExact's, the bare Add/Sub fast path.
func inlineAddSub(d, other Decimal, subtract bool) (Decimal, bool) {
	result, ok, _ := d.addSubExact(other, addSubMode(subtract))
	return result, ok
}

// inlineMul computes an exact product whose magnitude stays below 2^128 at
// an int32 exponent sum, or reports false; the product is mulExact's, the
// bare Mul fast path.
func inlineMul(d, other Decimal) (Decimal, bool) {
	result, ok, _ := d.mulExact(other, 0)
	return result, ok
}

// pow10Wide holds 10^0 through 10^38, padded to 64 entries for BCE-free masking.
var pow10Wide = func() (table [64]uint128) {
	table[0] = uint128{1, 0}
	for k := 1; k <= 38; k++ {
		high, low := bits.Mul64(table[k-1].lo, 10)
		table[k] = uint128{low, table[k-1].hi*10 + high}
	}
	return table
}()

// inlineDigits is the decimal digit count of a nonzero inline magnitude.
func inlineDigits(w uint128) uint64 {
	// 1233/4096 approximates log10(2); the estimate is exact or one low.
	if w.hi == 0 {
		n := uint64(bits.Len64(w.lo)) * 1233 >> 12
		if w.lo >= pow10Words[n&31] {
			n++
		}
		return max(n, 1)
	}
	n := (uint64(bits.Len64(w.hi)) + 64) * 1233 >> 12
	p := pow10Wide[n&63]
	if w.hi > p.hi || w.hi == p.hi && w.lo >= p.lo {
		n++
	}
	return n
}

// inlineQuantize serves unguarded, unlimited-precision, unbudgeted target
// rounding. It returns ok=false for shifts it does not cover.
func inlineQuantize(d Decimal, target int32, mode RoundingMode) (result Decimal, events Conditions, exactRefusal, ok bool) {
	switch difference := int64(d.exponent()) - int64(target); {
	case difference == 0:
		return d, 0, false, true
	case difference > 0:
		if d.words.hi == 0 && difference <= 19 {
			high, low := bits.Mul64(d.words.lo, pow10Words[difference&31])
			return inlineDecimal(uint128{low, high}, target, d.negative()), 0, false, true
		}
		w, fits := inlineScale(d.words, uint64(difference))
		if !fits {
			return Decimal{}, 0, false, false
		}
		return inlineDecimal(w, target, d.negative()), 0, false, true
	case difference < -19:
		return inlineQuantizeFar(d, target, mode, uint64(-difference))
	default:
		cut := int(-difference) & 31
		var q uint128
		var remainder, half uint64
		if d.words.hi == 0 {
			w := d.words.lo
			switch cut {
			case 1:
				q.lo = w / 10
				remainder = w - q.lo*10
				half = 5
			case 2:
				q.lo = w / 100
				remainder = w - q.lo*100
				half = 50
			default:
				q.lo, remainder = divPow10Word(w, cut)
				half = pow10Words[cut] >> 1
			}
		} else {
			divisor := pow10Words[cut]
			e := pow10Reciprocals[cut]
			q.hi, _ = bits.Mul64(d.words.hi>>uint(cut), e.mul)
			q.hi >>= e.shift
			r1 := d.words.hi - q.hi*divisor
			lz := uint(e.lz)
			q.lo, remainder = divPow10Step(r1<<lz|d.words.lo>>(64-lz), d.words.lo<<lz, e.norm, e.inv)
			remainder >>= lz
			half = divisor >> 1
		}
		if remainder == 0 {
			return inlineDecimal(q, target, d.negative()), Rounded, false, true
		}
		if mode == Exact {
			return Decimal{}, 0, true, true
		}
		// All divisors are even, so half = divisor/2 is exact without 2*remainder overflow.
		negative := d.negative()
		var up bool
		switch mode {
		case TiesToEven:
			_, borrow := bits.Sub64(half, remainder+(q.lo&1), 0)
			up = borrow != 0
		case TiesAwayFromZero:
			up = remainder >= half
		default:
			guard, sticky := uint32(1), false
			if remainder >= half {
				guard, sticky = 5, remainder > half
			}
			up = contextRoundUp(mode, negative, guard, sticky, uint32(q.lo&1))
		}
		events = Rounded | Inexact | roundingDirection(up, negative)
		if up {
			var carry uint64
			q.lo, carry = bits.Add64(q.lo, 1, 0)
			q.hi += carry // q < 2^128/10, so this cannot overflow
		}
		if q.lo|q.hi == 0 {
			return zeroDecimal(target), events, false, true
		}
		return inlineDecimal(q, target, negative), events, false, true
	}
}

// inlineQuantizeFar is inlineQuantize for a nonzero d and a cut of more
// than 19 digits. Up to 38 digits are dropped in two steps, the low 19
// feeding only the sticky bit; a cut of 39 leaves the leading digit of a
// 39-digit coefficient as the guard; a longer cut discards every digit
// below the guard position. The retained coefficient fits one word.
func inlineQuantizeFar(d Decimal, target int32, mode RoundingMode, cut uint64) (result Decimal, events Conditions, exactRefusal, ok bool) {
	var q uint64
	var guard uint32
	sticky := true
	switch {
	case d.words.hi == 0:
		// Any nonzero one-word coefficient is below 2^64 < 0.5*10^20 <= 0.5*10^cut,
		// so the quotient is 0 and the discarded tail lies strictly below half.
		guard = 1
	case cut <= 38:
		w, low := divPow10Wide(d.words, 19)
		rest := int(cut - 19)
		// w < 2^128/10^19 < 2^65, so q fits in one word.
		qw, r := divPow10Wide(w, rest)
		q = qw.lo
		if r == 0 && low == 0 {
			return inlineDecimal(uint128{lo: q}, target, d.negative()), Rounded, false, true
		}
		half := pow10Words[rest] >> 1
		switch {
		case r < half:
			guard, sticky = 1, true
		case r == half && low == 0:
			guard, sticky = 5, false
		default:
			guard, sticky = 5, true
		}
	case cut == 39:
		w := d.words
		for inlineCompare(w, pow10Wide[38]) >= 0 { // at most three times
			var borrow uint64
			w.lo, borrow = bits.Sub64(w.lo, pow10Wide[38].lo, 0)
			w.hi, _ = bits.Sub64(w.hi, pow10Wide[38].hi, borrow)
			guard++
		}
		sticky = w.lo|w.hi != 0
	}
	negative := d.negative()
	inexact := guard != 0 || sticky
	events = Rounded
	if inexact {
		if mode == Exact {
			return Decimal{}, 0, true, true
		}
		events |= Inexact
	}
	up := contextRoundUp(mode, negative, guard, sticky, uint32(q&1))
	if inexact {
		events |= roundingDirection(up, negative)
	}
	if up {
		q++ // q < 2^65/10
	}
	if q == 0 {
		return zeroDecimal(target), events, false, true
	}
	return inlineDecimal(uint128{lo: q}, target, negative), events, false, true
}

// Exact odd-factor modular inverses mod 2^64 for 5^k. For an integer w
// divisible by 2^k, (w>>k)*inv5PowK <= floor((2^64-1)/10^k) holds iff 10^k
// divides w, and equals w/10^k.
const (
	inv5Pow1  = uint64(0xcccccccccccccccd)
	inv5Pow2  = uint64(0x8f5c28f5c28f5c29)
	inv5Pow4  = uint64(0xd288ce703afb7e91)
	inv5Pow8  = uint64(0xc767074b22e90e21)
	inv5Pow16 = uint64(0xe4a4d1417cd9a041)
	maxDiv10  = math.MaxUint64 / 10
)

// inlineReduce strips trailing zeros from a nonzero one-word coefficient
// without raising the exponent above MaxInt32. It removes exactly
// m = min(t, MaxInt32-e) zeros, where t <= 19 counts the trailing zeros.
func inlineReduce(d Decimal) Decimal {
	w := d.words.lo
	if w&1 != 0 {
		return d
	}
	q := (w >> 1) * inv5Pow1
	if q > maxDiv10 {
		return d
	}
	e := d.exponent()
	if e == math.MaxInt32 {
		return d
	}
	return inlineReduceTail(q, e+1, d.negative())
}

// inlineReduceTail strips any remaining trailing zeros from a nonzero
// one-word coefficient w at exponent e <= MaxInt32.
func inlineReduceTail(w uint64, e int32, negative bool) Decimal {
	budget := math.MaxInt32 - int64(e)
	if w&1 == 0 && budget != 0 {
		tz := bits.TrailingZeros64(w) // w != 0 && w&1 == 0 => tz >= 1
		if tz >= 4 {
			if tz >= 16 && budget >= 16 {
				if q := (w >> 16) * inv5Pow16; q <= math.MaxUint64/10_000_000_000_000_000 {
					w, budget, tz = q, budget-16, tz-16
				}
			}
			if tz >= 8 && budget >= 8 {
				if q := (w >> 8) * inv5Pow8; q <= math.MaxUint64/100_000_000 {
					w, budget, tz = q, budget-8, tz-8
				}
			}
			if tz >= 4 && budget >= 4 {
				if q := (w >> 4) * inv5Pow4; q <= math.MaxUint64/10_000 {
					w, budget, tz = q, budget-4, tz-4
				}
			}
		}
		if tz >= 2 && budget >= 2 {
			if q := (w >> 2) * inv5Pow2; q <= math.MaxUint64/100 {
				w, budget, tz = q, budget-2, tz-2
			}
		}
		if tz >= 1 && budget >= 1 {
			if q := (w >> 1) * inv5Pow1; q <= maxDiv10 {
				w, budget = q, budget-1
			}
		}
	}
	return inlineDecimal(uint128{lo: w}, int32(math.MaxInt32-budget), negative)
}

// wide256 is an unsigned 256-bit intermediate, least significant word
// first. It holds the exact product of two inline coefficients and their
// exact sum across an exponent gap of up to 38, both below 10^77 < 2^256,
// so context arithmetic on decimal128-sized operands rounds once from the
// exact result without a limb conversion.
type wide256 [4]uint64

// pow10Wide256 holds 10^0 through 10^77, padded to 128 entries for BCE-free masking.
var pow10Wide256 = func() (table [128]wide256) {
	table[0][0] = 1
	for k := 1; k <= 77; k++ {
		table[k] = table[k-1]
		table[k].mulSmall(10)
	}
	return table
}()

// pow10Recip128Entry holds a 128-bit reciprocal M = floor(2^S / 10^k) with
// S = 127 + bitlen(10^k) for k in 1..38. For any w < 10^38 * 10^k,
// q_hat = floor(w * M / 2^S) satisfies q_hat in {q-1, q} and w - q_hat*10^k < 2^128.
type pow10Recip128Entry struct {
	mLo, mHi uint64
	shift    uint8
}

// pow10Recip128 is padded to 64 entries so &63 masking eliminates bounds checks.
var pow10Recip128 = [64]pow10Recip128Entry{
	1:  {0xcccccccccccccccc, 0xcccccccccccccccc, 131},
	2:  {0x3d70a3d70a3d70a3, 0xa3d70a3d70a3d70a, 134},
	3:  {0x645a1cac083126e9, 0x83126e978d4fdf3b, 137},
	4:  {0xd3c36113404ea4a8, 0xd1b71758e219652b, 141},
	5:  {0x0fcf80dc33721d53, 0xa7c5ac471b478423, 144},
	6:  {0xa63f9a49c2c1b10f, 0x8637bd05af6c69b5, 147},
	7:  {0x3d32907604691b4c, 0xd6bf94d5e57a42bc, 151},
	8:  {0xfdc20d2b36ba7c3d, 0xabcc77118461cefc, 154},
	9:  {0x31680a88f8953030, 0x89705f4136b4a597, 157},
	10: {0xb573440e5a884d1b, 0xdbe6fecebdedd5be, 161},
	11: {0xf78f69a51539d748, 0xafebff0bcb24aafe, 164},
	12: {0xf93f87b7442e45d3, 0x8cbccc096f5088cb, 167},
	13: {0x2865a5f206b06fb9, 0xe12e13424bb40e13, 171},
	14: {0x538484c19ef38c94, 0xb424dc35095cd80f, 174},
	15: {0x0f9d37014bf60a10, 0x901d7cf73ab0acd9, 177},
	16: {0x4c2ebe687989a9b3, 0xe69594bec44de15b, 181},
	17: {0x09befeb9fad487c2, 0xb877aa3236a4b449, 184},
	18: {0x3aff322e62439fcf, 0x9392ee8e921d5d07, 187},
	19: {0x2b31e9e3d06c32e5, 0xec1e4a7db69561a5, 191},
	20: {0x88f4bb1ca6bcf584, 0xbce5086492111aea, 194},
	21: {0xd3f6fc16ebca5e03, 0x971da05074da7bee, 197},
	22: {0x5324c68b12dd6338, 0xf1c90080baf72cb1, 201},
	23: {0x75b7053c0f178293, 0xc16d9a0095928a27, 204},
	24: {0xc4926a9672793542, 0x9abe14cd44753b52, 207},
	25: {0x3a83ddbd83f52204, 0xf79687aed3eec551, 211},
	26: {0x95364afe032a819d, 0xc612062576589dda, 214},
	27: {0x775ea264cf55347d, 0x9e74d1b791e07e48, 217},
	28: {0x8bca9d6e188853fc, 0xfd87b5f28300ca0d, 221},
	29: {0x096ee45813a04330, 0xcad2f7f5359a3b3e, 224},
	30: {0xa1258379a94d028d, 0xa2425ff75e14fc31, 227},
	31: {0x80eacf948770ced7, 0x81ceb32c4b43fcf4, 230},
	32: {0x67de18eda5814af2, 0xcfb11ead453994ba, 234},
	33: {0xecb1ad8aeacdd58e, 0xa6274bbdd0fadd61, 237},
	34: {0xbd5af13bef0b113e, 0x84ec3c97da624ab4, 240},
	35: {0x955e4ec64b44e864, 0xd4ad2dbfc3d07787, 244},
	36: {0xdde50bd1d5d0b9e9, 0xaa242499697392d2, 247},
	37: {0x7e50d64177da2e54, 0x881cea14545c7575, 250},
	38: {0x96e7bd358c904a21, 0xd9c7dced53c72255, 254},
}

// mulWide64 returns the exact 256-bit product of a uint128 and a uint64 (2 MULQs).
func mulWide64(a uint128, m uint64) (z wide256) {
	h0, l0 := bits.Mul64(a.lo, m)
	h1, l1 := bits.Mul64(a.hi, m)
	z[0] = l0
	var c uint64
	z[1], c = bits.Add64(h0, l1, 0)
	z[2] = h1 + c
	return z
}

// divPow10Cut divides w by 10^k (1 <= k <= 38) in a single 128-bit reciprocal
// pass when w < 10^38 * 10^k (guaranteed whenever w's quotient has <= 38 digits).
func (w wide256) divPow10Cut(k int) (q, r uint128) {
	m := k & 63
	e := pow10Recip128[m]
	d := pow10Wide[m]
	// Pass 1: a[1..4] = high words of w * mLo.
	h0, _ := bits.Mul64(w[0], e.mLo)
	h1, l1 := bits.Mul64(w[1], e.mLo)
	a1, c := bits.Add64(l1, h0, 0)
	h2, l2 := bits.Mul64(w[2], e.mLo)
	a2, c := bits.Add64(l2, h1, c)
	h3, l3 := bits.Mul64(w[3], e.mLo)
	a3, c := bits.Add64(l3, h2, c)
	a4 := h3 + c
	// Pass 2: b[0..4] = w * mHi (contributes to product words 1..5).
	bh0, b0 := bits.Mul64(w[0], e.mHi)
	bh1, bl1 := bits.Mul64(w[1], e.mHi)
	b1, c := bits.Add64(bl1, bh0, 0)
	bh2, bl2 := bits.Mul64(w[2], e.mHi)
	b2, c := bits.Add64(bl2, bh1, c)
	bh3, bl3 := bits.Mul64(w[3], e.mHi)
	b3, c := bits.Add64(bl3, bh2, c)
	b4 := bh3 + c
	// Sum product words P[2..5].
	_, c = bits.Add64(a1, b0, 0)
	p2, c := bits.Add64(a2, b1, c)
	p3, c := bits.Add64(a3, b2, c)
	p4, c := bits.Add64(a4, b3, c)
	p5 := b4 + c
	if e.shift < 192 {
		s := uint(e.shift - 128)
		q = uint128{
			lo: p2>>s | p3<<(64-s),
			hi: p3>>s | p4<<(64-s),
		}
	} else {
		s := uint(e.shift - 192)
		q = uint128{
			lo: p3>>s | p4<<(64-s),
			hi: p4>>s | p5<<(64-s),
		}
	}
	// Exact remainder r = w - q*d fits in 128 bits (r < 2*d < 2^128).
	qh, ql := bits.Mul64(q.lo, d.lo)
	qh += q.lo*d.hi + q.hi*d.lo
	var borrow uint64
	r.lo, borrow = bits.Sub64(w[0], ql, 0)
	r.hi, _ = bits.Sub64(w[1], qh, borrow)
	if r.hi > d.hi || (r.hi == d.hi && r.lo >= d.lo) {
		r.lo, borrow = bits.Sub64(r.lo, d.lo, 0)
		r.hi -= d.hi + borrow
		var carry uint64
		q.lo, carry = bits.Add64(q.lo, 1, 0)
		q.hi += carry
	}
	return q, r
}

// mulWide is the exact product of two inline coefficients.
func mulWide(a, b uint128) (z wide256) {
	h00, l00 := bits.Mul64(a.lo, b.lo)
	h01, l01 := bits.Mul64(a.lo, b.hi)
	h10, l10 := bits.Mul64(a.hi, b.lo)
	h11, l11 := bits.Mul64(a.hi, b.hi)
	z[0] = l00
	t, c1 := bits.Add64(h00, l01, 0)
	z[1], t = bits.Add64(t, l10, 0)
	c1 += t
	t, c2 := bits.Add64(h01, h10, 0)
	t, c3 := bits.Add64(t, l11, 0)
	z[2], t = bits.Add64(t, c1, 0)
	z[3] = h11 + c2 + c3 + t
	return z
}

// mulSmall multiplies in place; the caller keeps the product below 2^256.
func (z *wide256) mulSmall(m uint64) {
	var carry uint64
	for i := range z {
		hi, lo := bits.Mul64(z[i], m)
		var c uint64
		z[i], c = bits.Add64(lo, carry, 0)
		carry = hi + c
	}
}

// mulWords multiplies in place by a two-word factor and reports whether the
// product stays below 2^256; z is unspecified when it does not. The product
// is z·m.lo plus z·m.hi shifted up one word, each formed with its carry
// out.
func (z *wide256) mulWords(m uint128) bool {
	var low, high wide256
	var carryLow, carryHigh uint64
	for i := range z {
		hi, lo := bits.Mul64(z[i], m.lo)
		var c uint64
		low[i], c = bits.Add64(lo, carryLow, 0)
		carryLow = hi + c
		hi, lo = bits.Mul64(z[i], m.hi)
		high[i], c = bits.Add64(lo, carryHigh, 0)
		carryHigh = hi + c
	}
	var carry uint64
	low[1], carry = bits.Add64(low[1], high[0], 0)
	low[2], carry = bits.Add64(low[2], high[1], carry)
	low[3], carry = bits.Add64(low[3], high[2], carry)
	*z = low
	return carryLow|carryHigh|high[3]|carry == 0
}

// sqrWide is the exact square of an inline coefficient, using three 64x64
// multiplies instead of four.
func sqrWide(a uint128) (z wide256) {
	h00, l00 := bits.Mul64(a.lo, a.lo)
	h01, l01 := bits.Mul64(a.lo, a.hi)
	h11, l11 := bits.Mul64(a.hi, a.hi)
	// Double the cross product (h01:l01).
	c2 := h01 >> 63
	h01 = h01<<1 | l01>>63
	l01 <<= 1
	z[0] = l00
	var c1, c3 uint64
	z[1], c1 = bits.Add64(h00, l01, 0)
	z[2], c3 = bits.Add64(l11, h01, c1)
	z[3] = h11 + c2 + c3
	return z
}

// divPow10 divides z in place by 10^k (1 <= k <= 19) using the precomputed
// reciprocal and skipping leading zero words, returning the remainder.
func (z *wide256) divPow10(k int) uint64 {
	if z[3]|z[2] == 0 {
		q, r := divPow10Wide(uint128{z[0], z[1]}, k)
		z[0], z[1] = q.lo, q.hi
		return r
	}
	e := pow10Reciprocals[k&31]
	if e.lz == 0 {
		var r uint64
		if z[3] != 0 {
			if z[3] >= e.norm {
				r = z[3] - e.norm
				z[3] = 1
			} else {
				r = z[3]
				z[3] = 0
			}
		}
		z[2], r = divPow10Step(r, z[2], e.norm, e.inv)
		z[1], r = divPow10Step(r, z[1], e.norm, e.inv)
		z[0], r = divPow10Step(r, z[0], e.norm, e.inv)
		return r
	}
	lz := uint(e.lz)
	var r uint64
	if z[3] != 0 {
		r = z[3] >> (64 - lz)
		z[3], r = divPow10Step(r, z[3]<<lz|z[2]>>(64-lz), e.norm, e.inv)
	} else {
		r = z[2] >> (64 - lz)
	}
	z[2], r = divPow10Step(r, z[2]<<lz|z[1]>>(64-lz), e.norm, e.inv)
	z[1], r = divPow10Step(r, z[1]<<lz|z[0]>>(64-lz), e.norm, e.inv)
	z[0], r = divPow10Step(r, z[0]<<lz, e.norm, e.inv)
	return r >> lz
}

// divSmall divides in place by a nonzero d and returns the remainder.
func (z *wide256) divSmall(d uint64) (r uint64) {
	for i := len(z) - 1; i >= 0; i-- {
		z[i], r = bits.Div64(r, z[i], d)
	}
	return r
}

func (z wide256) cmp(o wide256) int {
	for i := len(z) - 1; i >= 0; i-- {
		if z[i] != o[i] {
			if z[i] < o[i] {
				return -1
			}
			return 1
		}
	}
	return 0
}

func (z wide256) atLeast(o wide256) bool {
	for i := 3; i >= 0; i-- {
		if z[i] != o[i] {
			return z[i] > o[i]
		}
	}
	return true
}

// digits is the decimal digit count of a nonzero value.
func (z wide256) digits() uint64 {
	if z[3] != 0 {
		n := (192 + uint64(bits.Len64(z[3]))) * 1233 >> 12
		p := pow10Wide256[n&127]
		if z[3] > p[3] || z[3] == p[3] && (z[2] > p[2] || z[2] == p[2] && (z[1] > p[1] || z[1] == p[1] && z[0] >= p[0])) {
			n++
		}
		return n
	}
	if z[2] != 0 {
		n := (128 + uint64(bits.Len64(z[2]))) * 1233 >> 12
		p := pow10Wide256[n&127]
		if z[2] > p[2] || z[2] == p[2] && (z[1] > p[1] || z[1] == p[1] && z[0] >= p[0]) {
			n++
		}
		return n
	}
	return inlineDigits(uint128{z[0], z[1]})
}

// addWide and subWide return a + b and a − b for a ≥ b, without overflow
// for the values a wide256 is used for.
func addWide(a, b wide256) (z wide256) {
	var carry uint64
	for i := range z {
		z[i], carry = bits.Add64(a[i], b[i], carry)
	}
	return z
}

func subWide(a, b wide256) (z wide256) {
	var borrow uint64
	for i := range z {
		z[i], borrow = bits.Sub64(a[i], b[i], borrow)
	}
	return z
}
