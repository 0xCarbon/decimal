// SPDX-License-Identifier: Apache-2.0

package ball

import (
	"math"
	"math/bits"

	"github.com/0xCarbon/decimal/core/arith"
	"github.com/0xCarbon/decimal/internal/tables"
)

// wideRadThreshold128 is the radius above which a Ball128 has fewer than 68
// bits of certified accuracy and should escalate to Tier-2.
const wideRadThreshold128 = uint64(1) << 60

// Ball128 represents a stack-allocated certified real enclosure [mid - rad, mid + rad]
// in 128-bit binary floating-point:
//
//	mid = (-1)^Neg * (M1*2^64 + M0) * 2^Exp
//	rad = Rad * 2^Exp
//
// Invariants:
//   - When M1|M0 != 0, the significand is normalized so M1 >= 1<<63.
//   - When M1|M0 == 0 and Rad == 0, the ball is identically exact zero (Exp == 0, Neg == false).
//   - Rad == math.MaxUint64 marks an unusable/wide enclosure that must escalate to Tier-2.
type Ball128 struct {
	M0   uint64
	M1   uint64
	Exp2 int64
	Rad  uint64
	Neg  bool
}

// WideBall128 returns an unusable Ball128 that signals Tier-2 escalation.
func WideBall128() Ball128 {
	return Ball128{Rad: math.MaxUint64}
}

// Ball128FromUint64 returns an exact Ball128 equal to (-1)^neg * v.
func Ball128FromUint64(v uint64, neg bool) Ball128 {
	if v == 0 {
		return Ball128{}
	}
	lz := bits.LeadingZeros64(v)
	return Ball128{
		M1:   v << uint(lz),
		Exp2: -64 - int64(lz),
		Neg:  neg,
	}
}

// Ball128FromInt64 returns an exact Ball128 equal to v.
func Ball128FromInt64(v int64) Ball128 {
	if v == 0 {
		return Ball128{}
	}
	if v < 0 {
		return Ball128FromUint64(uint64(-v), true)
	}
	return Ball128FromUint64(uint64(v), false)
}

// Ball128One returns exact 1 as a Ball128.
func Ball128One() Ball128 {
	return Ball128{M1: 1 << 63, Exp2: -127}
}

// IsZero reports whether b is identically exact zero.
func (b Ball128) IsZero() bool {
	return b.M0|b.M1 == 0 && b.Rad == 0
}

// IsExact reports whether b has zero error radius.
func (b Ball128) IsExact() bool {
	return b.Rad == 0
}

// IsWide reports whether b's certified radius is too wide for Tier-1 decisions.
func (b Ball128) IsWide() bool {
	return b.Rad >= wideRadThreshold128
}

// Negate returns -b.
func (b Ball128) Negate() Ball128 {
	if b.M0|b.M1 != 0 {
		b.Neg = !b.Neg
	}
	return b
}

// Abs returns |b| (when b does not straddle zero; if b straddles zero, returns
// an enclosure of [0, |mid|+rad]).
func (b Ball128) Abs() Ball128 {
	b.Neg = false
	return b
}

// ScalePow2 returns b * 2^shift exactly.
func (b Ball128) ScalePow2(shift int64) Ball128 {
	if b.IsZero() || b.Rad == math.MaxUint64 {
		return b
	}
	b.Exp2 += shift
	return b
}

// Pi128 returns a certified Ball128 enclosing pi.
func Pi128() Ball128 {
	c := tables.Pi256()
	return Ball128{M0: c[2], M1: c[3], Exp2: -126, Rad: 1}
}

// PiHalf128 returns a certified Ball128 enclosing pi/2.
func PiHalf128() Ball128 {
	c := tables.Pi256()
	return Ball128{M0: c[2], M1: c[3], Exp2: -127, Rad: 1}
}

// Ln2_128 returns a certified Ball128 enclosing ln(2).
func Ln2_128() Ball128 {
	c := tables.Ln2_256()
	return Ball128{M0: c[2], M1: c[3], Exp2: -128, Rad: 1}
}

// Ln10_128 returns a certified Ball128 enclosing ln(10).
func Ln10_128() Ball128 {
	c := tables.Ln10_256()
	return Ball128{M0: c[2], M1: c[3], Exp2: -126, Rad: 1}
}

// InvLn10_128 returns a certified Ball128 enclosing 1/ln(10).
func InvLn10_128() Ball128 {
	c := tables.InvLn10_256()
	return Ball128{M0: c[2], M1: c[3], Exp2: -129, Rad: 1}
}

func satAdd64(a, b uint64) uint64 {
	s, c := bits.Add64(a, b, 0)
	if c != 0 {
		return math.MaxUint64
	}
	return s
}

func satMulSmall64(a, k uint64) uint64 {
	hi, lo := bits.Mul64(a, k)
	if hi != 0 {
		return math.MaxUint64
	}
	return lo
}

func shrCeil64(v uint64, s uint) uint64 {
	if v == 0 || s == 0 {
		return v
	}
	if s >= 64 {
		return 1
	}
	res := v >> s
	if v&((uint64(1)<<s)-1) != 0 {
		res++
	}
	return res
}

func shlSat64(v uint64, s uint) uint64 {
	if v == 0 || s == 0 {
		return v
	}
	if s >= 64 || bits.LeadingZeros64(v) < int(s) {
		return math.MaxUint64
	}
	return v << s
}

// normBall128 normalizes an unnormalized (m1, m0) significand with exponent exp and radius rad.
func normBall128(m0, m1 uint64, exp int64, rad uint64, neg bool) Ball128 {
	if m1 == 0 {
		if m0 == 0 {
			if rad == 0 {
				return Ball128{}
			}
			return Ball128{Exp2: exp, Rad: rad}
		}
		lz := uint(bits.LeadingZeros64(m0))
		shift := 64 + lz
		if rad != 0 && shlSat64(rad, shift) >= wideRadThreshold128 {
			if sum, ov := bits.Add64(m0, rad, 0); ov == 0 && sum < wideRadThreshold128 {
				return Ball128{Exp2: exp, Rad: sum}
			}
		}
		return Ball128{
			M1:   m0 << lz,
			Exp2: exp - int64(shift),
			Rad:  shlSat64(rad, shift),
			Neg:  neg,
		}
	}
	lz := uint(bits.LeadingZeros64(m1))
	if lz == 0 {
		return Ball128{M0: m0, M1: m1, Exp2: exp, Rad: rad, Neg: neg}
	}
	return Ball128{
		M1:   m1<<lz | m0>>(64-lz),
		M0:   m0 << lz,
		Exp2: exp - int64(lz),
		Rad:  shlSat64(rad, lz),
		Neg:  neg,
	}
}

// Add returns a certified Ball128 enclosing a + b.
func (a Ball128) Add(b Ball128) Ball128 {
	if a.Rad == math.MaxUint64 || b.Rad == math.MaxUint64 {
		return WideBall128()
	}
	if a.IsZero() {
		return b
	}
	if b.IsZero() {
		return a
	}
	// Handle zero-midpoint error balls cleanly.
	if a.M1 == 0 && b.M1 == 0 {
		if a.Exp2 >= b.Exp2 {
			diff := a.Exp2 - b.Exp2
			if diff >= 64 {
				return Ball128{Exp2: a.Exp2, Rad: satAdd64(a.Rad, 1)}
			}
			return Ball128{Exp2: a.Exp2, Rad: satAdd64(a.Rad, shrCeil64(b.Rad, uint(diff)))}
		}
		diff := b.Exp2 - a.Exp2
		if diff >= 64 {
			return Ball128{Exp2: b.Exp2, Rad: satAdd64(b.Rad, 1)}
		}
		return Ball128{Exp2: b.Exp2, Rad: satAdd64(b.Rad, shrCeil64(a.Rad, uint(diff)))}
	}
	if a.M1 == 0 {
		a, b = b, a
	}
	if b.M1 == 0 {
		// a has nonzero midpoint, b is 0 ± b.Rad * 2^b.Exp2.
		if a.Exp2 >= b.Exp2 {
			diff := a.Exp2 - b.Exp2
			if diff >= 64 {
				return Ball128{M0: a.M0, M1: a.M1, Exp2: a.Exp2, Rad: satAdd64(a.Rad, 1), Neg: a.Neg}
			}
			return Ball128{M0: a.M0, M1: a.M1, Exp2: a.Exp2, Rad: satAdd64(a.Rad, shrCeil64(b.Rad, uint(diff))), Neg: a.Neg}
		}
		diff := b.Exp2 - a.Exp2
		if diff >= 64 {
			return WideBall128()
		}
		return Ball128{M0: a.M0, M1: a.M1, Exp2: a.Exp2, Rad: satAdd64(a.Rad, shlSat64(b.Rad, uint(diff))), Neg: a.Neg}
	}

	// Both a and b have normalized nonzero midpoints.
	// Order so a has >= magnitude than b.
	if a.Exp2 < b.Exp2 || (a.Exp2 == b.Exp2 && (a.M1 < b.M1 || (a.M1 == b.M1 && a.M0 < b.M0))) {
		a, b = b, a
	}
	diff := a.Exp2 - b.Exp2
	if diff >= 128 {
		// |b.Mid| < 2^128 * 2^(a.Exp2 - diff) <= 1 ULP of a.
		bRadS := uint64(0)
		if b.Rad != 0 {
			bRadS = 1
		}
		return Ball128{M0: a.M0, M1: a.M1, Exp2: a.Exp2, Rad: satAdd64(a.Rad, 1+bRadS), Neg: a.Neg}
	}

	bRadS := shrCeil64(b.Rad, uint(diff))
	// Shift b right by diff bits, tracking shifted-out sticky bit and guard bit (for diff == 1).
	var bm0, bm1, sticky, guard uint64
	switch {
	case diff == 0:
		bm0, bm1 = b.M0, b.M1
	case diff < 64:
		s := uint(diff)
		bm1 = b.M1 >> s
		bm0 = b.M1<<(64-s) | b.M0>>s
		low := b.M0 & ((uint64(1) << s) - 1)
		if diff == 1 {
			guard = low
		} else if low != 0 {
			sticky = 1
		}
	case diff == 64:
		bm0 = b.M1
		if b.M0 != 0 {
			sticky = 1
		}
	default: // 65..127
		s := uint(diff - 64)
		bm0 = b.M1 >> s
		if b.M0 != 0 || b.M1&((uint64(1)<<s)-1) != 0 {
			sticky = 1
		}
	}

	if a.Neg == b.Neg {
		// Same sign: add magnitudes.
		r0, c := bits.Add64(a.M0, bm0, 0)
		r1, c := bits.Add64(a.M1, bm1, c)
		rad := satAdd64(a.Rad, satAdd64(bRadS, sticky+guard))
		if c != 0 {
			lowBit := r0 & 1
			r0 = r1<<63 | r0>>1
			r1 = (1 << 63) | r1>>1
			rad = shrCeil64(satAdd64(rad, lowBit), 1)
			return Ball128{M0: r0, M1: r1, Exp2: a.Exp2 + 1, Rad: rad, Neg: a.Neg}
		}
		return Ball128{M0: r0, M1: r1, Exp2: a.Exp2, Rad: rad, Neg: a.Neg}
	}

	// Opposite sign: subtract |b| from |a|.
	// If diff == 1 and guard == 1, keep exact 129-bit subtraction to preserve Sterbenz precision!
	if diff == 1 && guard == 1 {
		// Compute (2*a - b) at exp = a.Exp2 - 1.
		// 2*a has bits (a.M1>>63, a.M1<<1|a.M0>>63, a.M0<<1).
		// b has bits (0, b.M1, b.M0).
		a2_0 := a.M0 << 1
		a2_1 := a.M1<<1 | a.M0>>63
		a2_2 := a.M1 >> 63
		d0, brw := bits.Sub64(a2_0, b.M0, 0)
		d1, brw := bits.Sub64(a2_1, b.M1, brw)
		d2 := a2_2 - brw
		rad := satAdd64(shlSat64(a.Rad, 1), b.Rad)
		if d2 != 0 {
			lowBit := d0 & 1
			d0 = d1<<63 | d0>>1
			d1 = d2<<63 | d1>>1
			return Ball128{M0: d0, M1: d1, Exp2: a.Exp2, Rad: shrCeil64(satAdd64(rad, lowBit), 1), Neg: a.Neg}
		}
		return normBall128(d0, d1, a.Exp2-1, rad, a.Neg)
	}

	d0, brw := bits.Sub64(a.M0, bm0, 0)
	d1, _ := bits.Sub64(a.M1, bm1, brw)
	rad := satAdd64(a.Rad, satAdd64(bRadS, sticky))
	return normBall128(d0, d1, a.Exp2, rad, a.Neg)
}

// Sub returns a certified Ball128 enclosing a - b.
func (a Ball128) Sub(b Ball128) Ball128 {
	return a.Add(b.Negate())
}

// Mul returns a certified Ball128 enclosing a * b.
func (a Ball128) Mul(b Ball128) Ball128 {
	if a.Rad == math.MaxUint64 || b.Rad == math.MaxUint64 {
		return WideBall128()
	}
	if a.M1 == 0 || b.M1 == 0 {
		if a.IsZero() || b.IsZero() {
			return Ball128{}
		}
		if a.M1 == 0 && b.M1 == 0 {
			hi, lo := bits.Mul64(a.Rad, b.Rad)
			if hi == 0 {
				return Ball128{Exp2: a.Exp2 + b.Exp2, Rad: lo}
			}
			lz := uint(bits.LeadingZeros64(hi))
			shift := 64 - lz
			r := shrCeil64(lo, shift)
			r = satAdd64(r, hi<<lz)
			return Ball128{Exp2: a.Exp2 + b.Exp2 + int64(shift), Rad: r}
		}
		// One midpoint is zero, the other is normalized nonzero.
		if b.M1 == 0 {
			a, b = b, a
		}
		// |a| <= a.Rad * 2^a.Exp2, |b| < (2^128 + b.Rad) * 2^b.Exp2 < 2 * 2^128 * 2^b.Exp2.
		return Ball128{Exp2: a.Exp2 + b.Exp2 + 128, Rad: shlSat64(a.Rad, 1)}
	}

	// Inline 128x128 -> 256 multiply to avoid cross-package arith.Mul128 call overhead on hot paths.
	h00, l00 := bits.Mul64(a.M0, b.M0)
	h01, l01 := bits.Mul64(a.M0, b.M1)
	h10, l10 := bits.Mul64(a.M1, b.M0)
	h11, l11 := bits.Mul64(a.M1, b.M1)
	p0 := l00
	t, c1 := bits.Add64(h00, l01, 0)
	p1, t2 := bits.Add64(t, l10, 0)
	c1 += t2
	t, c2 := bits.Add64(h01, h10, 0)
	t, c3 := bits.Add64(t, l11, 0)
	p2, t4 := bits.Add64(t, c1, 0)
	p3 := h11 + c2 + c3 + t4

	neg := a.Neg != b.Neg
	if p3>>63 != 0 {
		var trunc uint64
		if p0|p1 != 0 {
			trunc = 1
		}
		var rad uint64
		if a.Rad|b.Rad == 0 {
			rad = trunc
		} else {
			rad = satAdd64(satAdd64(a.Rad, b.Rad), trunc+1)
		}
		return Ball128{M0: p2, M1: p3, Exp2: a.Exp2 + b.Exp2 + 128, Rad: rad, Neg: neg}
	}
	m1 := p3<<1 | p2>>63
	m0 := p2<<1 | p1>>63
	var trunc uint64
	if p0|(p1&((1<<63)-1)) != 0 {
		trunc = 1
	}
	var rad uint64
	if a.Rad|b.Rad == 0 {
		rad = trunc
	} else {
		rad = satAdd64(shlSat64(satAdd64(a.Rad, b.Rad), 1), trunc+2)
	}
	return Ball128{M0: m0, M1: m1, Exp2: a.Exp2 + b.Exp2 + 127, Rad: rad, Neg: neg}
}

// Sqr returns a certified Ball128 enclosing a * a using 3 64x64 multiplies.
func (a Ball128) Sqr() Ball128 {
	if a.Rad == math.MaxUint64 {
		return WideBall128()
	}
	if a.M1 == 0 {
		return a.Mul(a)
	}
	p := arith.Sqr128(arith.Uint128{Lo: a.M0, Hi: a.M1})
	if p[3]>>63 != 0 {
		var trunc uint64
		if p[0]|p[1] != 0 {
			trunc = 1
		}
		var rad uint64
		if a.Rad == 0 {
			rad = trunc
		} else {
			rad = satAdd64(shlSat64(a.Rad, 1), trunc+1)
		}
		return Ball128{M0: p[2], M1: p[3], Exp2: 2*a.Exp2 + 128, Rad: rad}
	}
	m1 := p[3]<<1 | p[2]>>63
	m0 := p[2]<<1 | p[1]>>63
	var trunc uint64
	if p[0]|(p[1]&((1<<63)-1)) != 0 {
		trunc = 1
	}
	var rad uint64
	if a.Rad == 0 {
		rad = trunc
	} else {
		rad = satAdd64(shlSat64(a.Rad, 2), trunc+2)
	}
	return Ball128{M0: m0, M1: m1, Exp2: 2*a.Exp2 + 127, Rad: rad}
}

// MulUint64 returns a certified Ball128 enclosing a * k.
func (a Ball128) MulUint64(k uint64) Ball128 {
	if k == 0 {
		if a.Rad == math.MaxUint64 {
			return WideBall128()
		}
		return Ball128{}
	}
	if k == 1 {
		return a
	}
	if a.Rad == math.MaxUint64 {
		return WideBall128()
	}
	if a.M1 == 0 {
		if a.Rad == 0 {
			return Ball128{}
		}
		hi, lo := bits.Mul64(a.Rad, k)
		if hi == 0 {
			return Ball128{Exp2: a.Exp2, Rad: lo}
		}
		lz := uint(bits.LeadingZeros64(hi))
		shift := 64 - lz
		return Ball128{Exp2: a.Exp2 + int64(shift), Rad: satAdd64(hi<<lz, shrCeil64(lo, shift))}
	}
	c0, p0 := bits.Mul64(a.M0, k)
	c1, p1 := bits.Mul64(a.M1, k)
	p1, c2 := bits.Add64(p1, c0, 0)
	p2 := c1 + c2
	// (p2, p1, p0) is a 192-bit integer with p2 != 0 (since a.M1 >= 2^63 and k >= 2).
	bl := uint(bits.Len64(p2)) // 1..64
	shift := bl                // shift right by bl bits so MSB is bit 63 of m1
	var m1, m0, rem uint64
	if shift == 64 {
		m1 = p2
		m0 = p1
		rem = p0
	} else {
		m1 = p2<<(64-shift) | p1>>shift
		m0 = p1<<(64-shift) | p0>>shift
		rem = p0 & ((uint64(1) << shift) - 1)
	}
	var trunc uint64
	if rem != 0 {
		trunc = 1
	}
	// Propagated error: ceil(a.Rad * k / 2^shift).
	hi, lo := bits.Mul64(a.Rad, k)
	var prop uint64
	if shift == 64 {
		prop = hi
		if lo != 0 {
			prop = satAdd64(prop, 1)
		}
	} else {
		if hi >= (uint64(1) << shift) {
			prop = math.MaxUint64
		} else {
			prop = hi<<(64-shift) | lo>>shift
			if lo&((uint64(1)<<shift)-1) != 0 {
				prop = satAdd64(prop, 1)
			}
		}
	}
	return Ball128{M0: m0, M1: m1, Exp2: a.Exp2 + int64(shift), Rad: satAdd64(prop, trunc), Neg: a.Neg}
}

// div256by128 computes q = floor((u3:u2:u1:u0) / (b1:b0)) where (u3, u2) < (b1, b0)
// and b1 >= 2^63. Returns (q0, q1, remNonZero).
func div256by128(u3, u2, u1, u0, b1, b0 uint64) (q0, q1 uint64, remNonZero bool) {
	inv, _ := bits.Div64(^b1, ^uint64(0), b1)

	// High quotient word q1 from (u3, u2, u1) / (b1, b0).
	if u3 == b1 {
		q1 = ^uint64(0)
	} else {
		q1, _ = arith.DivMod2By1(u3, u2, b1, inv)
	}
	// Subtract q1 * (b1, b0) from (u3, u2, u1).
	p1h, p1l := bits.Mul64(q1, b0)
	p2h, p2l := bits.Mul64(q1, b1)
	p2l, c := bits.Add64(p2l, p1h, 0)
	p2h += c
	r0, brw := bits.Sub64(u1, p1l, 0)
	r1, brw := bits.Sub64(u2, p2l, brw)
	r2, brw := bits.Sub64(u3, p2h, brw)
	for brw != 0 {
		q1--
		var cr uint64
		r0, cr = bits.Add64(r0, b0, 0)
		r1, cr = bits.Add64(r1, b1, cr)
		r2, cr = bits.Add64(r2, 0, cr)
		brw -= cr
	}
	_ = r2

	// Low quotient word q0 from (r1, r0, u0) / (b1, b0).
	if r1 == b1 {
		q0 = ^uint64(0)
	} else {
		q0, _ = arith.DivMod2By1(r1, r0, b1, inv)
	}
	p1h, p1l = bits.Mul64(q0, b0)
	p2h, p2l = bits.Mul64(q0, b1)
	p2l, c = bits.Add64(p2l, p1h, 0)
	p2h += c
	s0, brw := bits.Sub64(u0, p1l, 0)
	s1, brw := bits.Sub64(r0, p2l, brw)
	s2, brw := bits.Sub64(r1, p2h, brw)
	for brw != 0 {
		q0--
		var cr uint64
		s0, cr = bits.Add64(s0, b0, 0)
		s1, cr = bits.Add64(s1, b1, cr)
		s2, cr = bits.Add64(s2, 0, cr)
		brw -= cr
	}
	return q0, q1, (s0 | s1 | s2) != 0
}

// Div returns a certified Ball128 enclosing a / b.
func (a Ball128) Div(b Ball128) Ball128 {
	if a.Rad == math.MaxUint64 || b.M1 == 0 || b.Rad >= wideRadThreshold128 {
		return WideBall128()
	}
	if a.IsZero() {
		return Ball128{}
	}
	if a.M1 == 0 {
		// |a| <= a.Rad * 2^a.Exp2, |b| >= (2^127 - b.Rad) * 2^b.Exp2 > 2^126 * 2^b.Exp2.
		return Ball128{Exp2: a.Exp2 - b.Exp2 - 126, Rad: a.Rad}
	}
	var u3, u2, u1 uint64
	var exp int64
	if a.M1 > b.M1 || (a.M1 == b.M1 && a.M0 >= b.M0) {
		u3 = a.M1 >> 1
		u2 = a.M1<<63 | a.M0>>1
		u1 = a.M0 << 63
		exp = a.Exp2 - b.Exp2 - 127
	} else {
		u3 = a.M1
		u2 = a.M0
		exp = a.Exp2 - b.Exp2 - 128
	}
	q0, q1, rem := div256by128(u3, u2, u1, 0, b.M1, b.M0)
	var trunc uint64
	if rem {
		trunc = 1
	}
	rad := satAdd64(satAdd64(satMulSmall64(a.Rad, 3), satMulSmall64(b.Rad, 3)), trunc)
	return Ball128{M0: q0, M1: q1, Exp2: exp, Rad: rad, Neg: a.Neg != b.Neg}
}

// Inv returns a certified Ball128 enclosing 1 / b.
func (b Ball128) Inv() Ball128 {
	return Ball128One().Div(b)
}

// Sqrt returns a certified Ball128 enclosing sqrt(a) for a >= 0.
func (a Ball128) Sqrt() Ball128 {
	if a.Rad == math.MaxUint64 {
		return WideBall128()
	}
	if a.IsZero() {
		return Ball128{}
	}
	if a.Neg || a.M1 == 0 || a.Rad >= wideRadThreshold128 {
		return WideBall128()
	}
	var x3, x2, x1 uint64
	var outExp int64
	if a.Exp2&1 == 0 {
		x3 = a.M1
		x2 = a.M0
		outExp = a.Exp2/2 - 64
	} else {
		x3 = a.M1 >> 1
		x2 = a.M1<<63 | a.M0>>1
		x1 = a.M0 << 63
		outExp = (a.Exp2-1)/2 - 63
	}
	// 52-bit float64 seed for top 64 bits of sqrt(x3:x2:x1:0), guarded against uint64 overflow when x3 == ^0.
	fSeed := math.Sqrt(float64(x3>>1)) * 0x1p32 * math.Sqrt2
	var s1 uint64
	if fSeed >= 0x1p64 {
		s1 = ^uint64(0)
	} else {
		s1 = uint64(fSeed)
		if s1 < 1<<63 {
			s1 = 1 << 63
		}
	}
	// Refine s1 to 64 bits via one 128/64 Newton step (overflow-safe).
	q, _ := bits.Div64(x3>>1, x3<<63|x2>>1, s1)
	if sum, cy := bits.Add64(s1>>1, q, 0); cy != 0 {
		s1 = ^uint64(0)
	} else {
		s1 = sum
	}
	if s1 < 1<<63 {
		s1 = 1 << 63
	}
	// One 256/128 Newton step from (s1, s0Init).
	var s0 uint64
	if x3 == ^uint64(0) && x2 == ^uint64(0) {
		// X >= 2^256 - 2^128 > (2^128 - 1)^2 => floor(sqrt(X)) == 2^128 - 1 exactly.
		s1, s0 = ^uint64(0), ^uint64(0)
	} else {
		var s0Init uint64
		if x3 >= s1 {
			if s1 < ^uint64(0) {
				s1++
			} else {
				s0Init = ^uint64(0) // (x3, x2) < (^0, ^0) guaranteed
			}
		}
		q0, q1, _ := div256by128(x3, x2, x1, 0, s1, s0Init)
		sum0, c0 := bits.Add64(s0Init, q0, 0)
		sum1, carry := bits.Add64(s1, q1, c0)
		s0 = sum1<<63 | sum0>>1
		s1 = carry<<63 | sum1>>1
	}

	// Self-certify exact floor(sqrt(X)) using Sqr128!
	X := arith.Uint256{0, x1, x2, x3}
	sq := arith.Sqr128(arith.Uint128{Lo: s0, Hi: s1})
	for sq.Cmp(X) > 0 {
		// s--
		if s0 == 0 {
			s1--
		}
		s0--
		sq = arith.Sqr128(arith.Uint128{Lo: s0, Hi: s1})
	}
	for {
		// Check if (s+1)^2 <= X. (s+1)^2 = sq + 2*s + 1.
		ns0, c := bits.Add64(s0, 1, 0)
		ns1, ov := bits.Add64(s1, 0, c)
		if ov != 0 {
			break
		}
		nsq := arith.Sqr128(arith.Uint128{Lo: ns0, Hi: ns1})
		if nsq.Cmp(X) > 0 {
			break
		}
		s0, s1, sq = ns0, ns1, nsq
	}
	var trunc uint64
	if sq.Cmp(X) != 0 {
		trunc = 1
	}
	rad := satAdd64(a.Rad, trunc)
	return Ball128{M0: s0, M1: s1, Exp2: outExp, Rad: rad}
}

// Pow10Ball128 returns a certified Ball128 enclosing 10^k for any int32 k.
func Pow10Ball128(k int32) Ball128 {
	if k >= tables.Pow10BinFineMin && k <= tables.Pow10BinFineMax {
		e := tables.Pow10BinFine(int(k))
		var rad uint64
		if !e.Exact || e.M[0]|e.M[1] != 0 {
			rad = 1
		}
		return Ball128{M0: e.M[2], M1: e.M[3], Exp2: e.Exp + 128, Rad: rad}
	}
	// Coarse + fine for |k| <= 8192 (covers all Decimal128 exponents in 1 mul!).
	if k >= tables.Pow10BinCoarseMin*tables.Pow10BinCoarseStep && k <= tables.Pow10BinCoarseMax*tables.Pow10BinCoarseStep {
		j := k / tables.Pow10BinCoarseStep
		rem := k - j*tables.Pow10BinCoarseStep
		ec := tables.Pow10BinCoarse(int(j))
		ef := tables.Pow10BinFine(int(rem))
		bc := Ball128{M0: ec.M[2], M1: ec.M[3], Exp2: ec.Exp + 128, Rad: 1}
		var radF uint64
		if !ef.Exact || ef.M[0]|ef.M[1] != 0 {
			radF = 1
		}
		bf := Ball128{M0: ef.M[2], M1: ef.M[3], Exp2: ef.Exp + 128, Rad: radF}
		return bc.Mul(bf)
	}
	// Arbitrary int32 exponent via binary powering of precomputed 10^(±2^i) table.
	var absK uint64
	neg := k < 0
	if neg {
		absK = uint64(-int64(k))
	} else {
		absK = uint64(k)
	}
	res := Ball128One()
	for i := 0; absK != 0 && i < tables.Pow10BinPow2Count; i++ {
		if absK&1 != 0 {
			var e tables.Pow10BinEntry
			if neg {
				e = tables.Pow10BinNegPow2(i)
			} else {
				e = tables.Pow10BinPosPow2(i)
			}
			var rad uint64
			if !e.Exact || e.M[0]|e.M[1] != 0 {
				rad = 1
			}
			res = res.Mul(Ball128{M0: e.M[2], M1: e.M[3], Exp2: e.Exp + 128, Rad: rad})
		}
		absK >>= 1
	}
	// Handle k == math.MinInt32 (absK == 1<<31, one bit above table index 30).
	if absK != 0 {
		e := tables.Pow10BinNegPow2(30)
		b30 := Ball128{M0: e.M[2], M1: e.M[3], Exp2: e.Exp + 128, Rad: 1}
		res = res.Mul(b30).Mul(b30)
	}
	return res
}

// FromDecimalInline128 converts an inline decimal (-1)^neg * (hi*2^64 + lo) * 10^exp10
// into a certified Ball128 with zero heap allocations.
func FromDecimalInline128(lo, hi uint64, exp10 int32, neg bool) Ball128 {
	if lo|hi == 0 {
		return Ball128{}
	}
	b := normBall128(lo, hi, 0, 0, neg)
	if exp10 == 0 {
		return b
	}
	return b.Mul(Pow10Ball128(exp10))
}

// RoundToDecimalInline rounds b to p significant decimal digits (1 <= p <= 18)
// under mode. When decided is true, the returned (lo, hi, exp10, neg, inexact, dir)
// is mathematically certified to be the exact GDA single-rounded result, with
// dir = +1 (Increased), -1 (Decreased), or 0 (exact).
// When decided is false (TMD boundary, zero straddle, exponent out of int32 range,
// or insufficient precision), the caller must escalate to Tier-2.
func (b Ball128) RoundToDecimalInline(p uint32, mode arith.RoundingMode) (lo, hi uint64, exp10 int32, neg bool, inexact bool, dir int8, decided bool) {
	if p == 0 || p > 18 || !mode.Valid() {
		return 0, 0, 0, false, false, 0, false
	}
	if b.IsZero() {
		return 0, 0, 0, false, false, 0, true
	}
	if b.M1 == 0 || b.Rad >= wideRadThreshold128 {
		return 0, 0, 0, false, false, 0, false
	}
	neg = b.Neg
	pos := b
	pos.Neg = false

	// Estimate decimal adjusted exponent adj = floor(log10(|mid|)).
	// |mid| = M * 2^Exp with 2^127 <= M < 2^128, so 2^(Exp+127) <= |mid| < 2^(Exp+128).
	bitPos := pos.Exp2 + 127
	// floor(bitPos * log10(2)) using 78913 / 2^18 = 0.3010292053...
	var adj int64
	if bitPos >= 0 {
		adj = (bitPos * 78913) >> 18
	} else {
		adj = -(((-bitPos)*78913 + (1<<18 - 1)) >> 18)
	}
	scale := int64(p-1) - adj
	if scale < math.MinInt32 || scale > math.MaxInt32 {
		return 0, 0, 0, false, false, 0, false
	}
	y := pos.Mul(Pow10Ball128(int32(scale)))
	if y.M1 == 0 || y.Rad >= wideRadThreshold128 {
		return 0, 0, 0, false, false, 0, false
	}

	// Extract certified lower and upper bounds of y as (intPart, fracPart) in fixed-point.
	// We need y in [10^(p-1), 10^p) where 10^p <= 10^18 < 2^60.
	pLo := arith.Pow10Word(int(p - 1))
	pHi := arith.Pow10Word(int(p))

	// Adjust scale by at most ±1 if estimate was off by 1.
	for range 2 {
		intLo, fracLo, intHi, fracHi, ok := splitBall128IntFrac(y)
		if !ok {
			return 0, 0, 0, false, false, 0, false
		}
		if intLo >= pHi {
			adj++
			scale--
			if scale < math.MinInt32 {
				return 0, 0, 0, false, false, 0, false
			}
			y = pos.Mul(Pow10Ball128(int32(scale)))
			continue
		}
		if intHi < pLo {
			adj--
			scale++
			if scale > math.MaxInt32 {
				return 0, 0, 0, false, false, 0, false
			}
			y = pos.Mul(Pow10Ball128(int32(scale)))
			continue
		}
		// Must not straddle 10^(p-1) or 10^p.
		if intLo < pLo || intHi >= pHi {
			return 0, 0, 0, false, false, 0, false
		}
		// Classify [intLo + fracLo/2^64, intHi + fracHi/2^64] against grid points and half-points.
		const half = uint64(1) << 63
		var hc arith.HalfClass
		switch {
		case y.Rad == 0 && intLo == intHi && fracLo == 0 && fracHi == 0:
			hc = arith.HalfExact
		case intLo == intHi && fracLo > 0 && fracHi < half:
			hc = arith.HalfBelow
		case intLo == intHi && fracLo > half:
			hc = arith.HalfAbove
		default:
			// Straddles an integer grid point or half-integer midpoint (TMD).
			return 0, 0, 0, false, false, 0, false
		}
		inexact = hc != arith.HalfExact
		if mode == arith.Exact && inexact {
			return 0, 0, 0, false, false, 0, false
		}
		e10 := -scale
		n := intLo
		up := mode.RoundIncrement(neg, n&1 == 1, hc)
		if up {
			n++
			if n == pHi {
				n = pLo
				e10++
			}
		}
		if e10 < math.MinInt32 || e10 > math.MaxInt32 {
			return 0, 0, 0, false, false, 0, false
		}
		if inexact {
			if up != neg {
				dir = 1
			} else {
				dir = -1
			}
		}
		return n, 0, int32(e10), neg, inexact, dir, true
	}
	return 0, 0, 0, false, false, 0, false
}

// splitBall128IntFrac splits a positive Ball128 y (with magnitude < 2^62) into
// certified lower and upper integer parts and 64-bit fractional parts:
//
//	y_lo >= intLo + fracLo * 2^-64  (actually exact floor of y_lo)
//	y_hi <= intHi + fracHi * 2^-64  (rounded up to 64 frac bits)
//
// Wait: for strict half-class certification, fracLo is floored to 64 bits
// (so true_lo >= intLo + fracLo*2^-64) and fracHi is ceilinged to 64 bits
// (so true_hi <= intHi + fracHi*2^-64, carrying into intHi if fracHi overflows).
func splitBall128IntFrac(y Ball128) (intLo, fracLo, intHi, fracHi uint64, ok bool) {
	if y.M1 == 0 || y.Rad >= wideRadThreshold128 {
		return 0, 0, 0, 0, false
	}
	// y_lo = (M - Rad) * 2^Exp, y_hi = (M + Rad) * 2^Exp.
	lo0, brw := bits.Sub64(y.M0, y.Rad, 0)
	lo1, brw := bits.Sub64(y.M1, 0, brw)
	if brw != 0 {
		return 0, 0, 0, 0, false
	}
	hi0, c := bits.Add64(y.M0, y.Rad, 0)
	hi1, hi2 := bits.Add64(y.M1, 0, c)

	// Extract integer and 64-bit fractional parts at binary point 0.
	// Bit 0 of (m2, m1, m0) has weight 2^y.Exp2.
	// We want bit k with weight 2^0 => k = -y.Exp2.
	// Since y < 2^62 and M1 >= 2^63, y.Exp2 + 128 <= 62 => -y.Exp2 >= 66.
	// Also if y >= 1, y.Exp2 + 128 >= 1 => -y.Exp2 <= 127.
	shift := -y.Exp2
	if shift < 66 {
		// y >= 2^62 (too large for p <= 18!)
		return math.MaxUint64, 0, math.MaxUint64, 0, true
	}
	if shift > 128 {
		// y < 1
		return 0, 0, 0, 1, true
	}
	s := uint(shift) // 66..128
	if s == 128 {
		intLo = 0
		fracLo = lo1
		intHi = hi2
		fracHi = hi1
		if hi0 != 0 {
			fracHi++
			if fracHi == 0 {
				intHi++
			}
		}
		return intLo, fracLo, intHi, fracHi, true
	}
	// 66 <= s <= 127:
	// intPart = M >> s, top 64 frac bits = (M << (128-s)) >> 64 = M >> (s-64) mod 2^64.
	fs := s - 64 // 2..63
	intLo = lo1 >> fs
	fracLo = lo1<<(64-fs) | lo0>>fs
	intHi = hi2<<(64-fs) | hi1>>fs
	fracHi = hi1<<(64-fs) | hi0>>fs
	// Round fracHi UP if any lower bits below bit (s-64) are nonzero!
	if hi0&((uint64(1)<<fs)-1) != 0 {
		fracHi++
		if fracHi == 0 {
			intHi++
		}
	}
	return intLo, fracLo, intHi, fracHi, true
}
