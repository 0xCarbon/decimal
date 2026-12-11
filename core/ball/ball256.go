// SPDX-License-Identifier: Apache-2.0

package ball

import (
	"math"
	"math/bits"

	"github.com/0xCarbon/decimal/core/arith"
	"github.com/0xCarbon/decimal/internal/tables"
)

// wideRadThreshold256 is the radius above which a Ball256 has fewer than 196
// bits of certified accuracy and should escalate to Tier-2.
const wideRadThreshold256 = uint64(1) << 60

// Ball256 represents a stack-allocated certified real enclosure [mid - rad, mid + rad]
// in 256-bit binary floating-point:
//
//	mid = (-1)^Neg * (M[3]*2^192 + M[2]*2^128 + M[1]*2^64 + M[0]) * 2^Exp
//	rad = Rad * 2^Exp
//
// Invariants:
//   - When M != 0, M[3] >= 1<<63 (top bit set).
//   - When M == 0 and Rad == 0, the ball is identically exact zero (Exp == 0, Neg == false).
//   - Rad == math.MaxUint64 marks an unusable/wide enclosure that must escalate to Tier-2.
type Ball256 struct {
	M    [4]uint64
	Exp2 int64
	Rad  uint64
	Neg  bool
}

// WideBall256 returns an unusable Ball256 that signals Tier-2 escalation.
func WideBall256() Ball256 {
	return Ball256{Rad: math.MaxUint64}
}

// Ball256One returns exact 1 as a Ball256.
func Ball256One() Ball256 {
	return Ball256{M: [4]uint64{0, 0, 0, 1 << 63}, Exp2: -255}
}

// Ball256FromUint64 returns exact (-1)^neg * v as a Ball256.
func Ball256FromUint64(v uint64, neg bool) Ball256 {
	if v == 0 {
		return Ball256{}
	}
	lz := bits.LeadingZeros64(v)
	return Ball256{
		M:    [4]uint64{0, 0, 0, v << uint(lz)},
		Exp2: -192 - int64(lz),
		Neg:  neg,
	}
}

// Ball256FromInt64 returns exact v as a Ball256.
func Ball256FromInt64(v int64) Ball256 {
	if v == 0 {
		return Ball256{}
	}
	if v < 0 {
		return Ball256FromUint64(uint64(-v), true)
	}
	return Ball256FromUint64(uint64(v), false)
}

// IsZero reports whether b is identically exact zero.
func (b Ball256) IsZero() bool {
	return b.M[0]|b.M[1]|b.M[2]|b.M[3] == 0 && b.Rad == 0
}

// IsExact reports whether b has zero error radius.
func (b Ball256) IsExact() bool {
	return b.Rad == 0
}

// IsWide reports whether b's certified radius is too wide for Tier-1 decisions.
func (b Ball256) IsWide() bool {
	return b.Rad >= wideRadThreshold256
}

// Negate returns -b.
func (b Ball256) Negate() Ball256 {
	if b.M[0]|b.M[1]|b.M[2]|b.M[3] != 0 {
		b.Neg = !b.Neg
	}
	return b
}

// Abs returns |b|.
func (b Ball256) Abs() Ball256 {
	b.Neg = false
	return b
}

// ScalePow2 returns b * 2^shift exactly.
func (b Ball256) ScalePow2(shift int64) Ball256 {
	if b.IsZero() || b.Rad == math.MaxUint64 {
		return b
	}
	b.Exp2 += shift
	return b
}

// Pi256 returns a certified Ball256 enclosing pi.
func Pi256() Ball256 {
	return Ball256{M: tables.Pi256(), Exp2: -254, Rad: 1}
}

// PiHalf256 returns a certified Ball256 enclosing pi/2.
func PiHalf256() Ball256 {
	return Ball256{M: tables.Pi256(), Exp2: -255, Rad: 1}
}

// Ln2_256 returns a certified Ball256 enclosing ln(2).
func Ln2_256() Ball256 {
	return Ball256{M: tables.Ln2_256(), Exp2: -256, Rad: 1}
}

// Ln10_256 returns a certified Ball256 enclosing ln(10).
func Ln10_256() Ball256 {
	return Ball256{M: tables.Ln10_256(), Exp2: -254, Rad: 1}
}

// InvLn10_256 returns a certified Ball256 enclosing 1/ln(10).
func InvLn10_256() Ball256 {
	return Ball256{M: tables.InvLn10_256(), Exp2: -257, Rad: 1}
}

// cmp256 returns -1, 0, or +1 comparing little-endian 256-bit integers a and b.
func cmp256(a, b [4]uint64) int {
	for i := 3; i >= 0; i-- {
		if a[i] != b[i] {
			if a[i] < b[i] {
				return -1
			}
			return 1
		}
	}
	return 0
}

// normBall256 normalizes an unnormalized 256-bit significand m with exponent exp and radius rad.
func normBall256(m [4]uint64, exp int64, rad uint64, neg bool) Ball256 {
	top := 3
	for top >= 0 && m[top] == 0 {
		top--
	}
	if top < 0 {
		if rad == 0 {
			return Ball256{}
		}
		return Ball256{Exp2: exp, Rad: rad}
	}
	wordShift := 3 - top
	bitShift := uint(bits.LeadingZeros64(m[top]))
	totalShift := uint(wordShift)*64 + bitShift
	// If shifting rad left would overflow and magnitude fits in uint64 (top == 0),
	// preserve a tight zero-midpoint enclosure 0 ± (m[0] + rad) * 2^exp.
	if top == 0 && rad != 0 && shlSat64(rad, totalShift) >= wideRadThreshold256 {
		if sum, ov := bits.Add64(m[0], rad, 0); ov == 0 && sum < wideRadThreshold256 {
			return Ball256{Exp2: exp, Rad: sum}
		}
	}
	if wordShift > 0 {
		for i := 3; i >= wordShift; i-- {
			m[i] = m[i-wordShift]
		}
		for i := range wordShift {
			m[i] = 0
		}
	}
	if bitShift > 0 {
		inv := 64 - bitShift
		m[3] = m[3]<<bitShift | m[2]>>inv
		m[2] = m[2]<<bitShift | m[1]>>inv
		m[1] = m[1]<<bitShift | m[0]>>inv
		m[0] <<= bitShift
	}
	return Ball256{
		M:    m,
		Exp2: exp - int64(totalShift),
		Rad:  shlSat64(rad, totalShift),
		Neg:  neg,
	}
}

// shr256 shifts a right by s (0 < s < 256), returning shifted value and whether any dropped bit was 1.
func shr256(a [4]uint64, s uint) (out [4]uint64, sticky uint64) {
	ws := s / 64
	bs := s % 64
	var dropped uint64
	for i := uint(0); i < ws; i++ {
		dropped |= a[i]
	}
	if bs == 0 {
		for i := uint(0); i < 4-ws; i++ {
			out[i] = a[i+ws]
		}
	} else {
		inv := 64 - bs
		dropped |= a[ws] & ((uint64(1) << bs) - 1)
		for i := uint(0); i < 3-ws; i++ {
			out[i] = a[i+ws]>>bs | a[i+ws+1]<<inv
		}
		out[3-ws] = a[3] >> bs
	}
	if dropped != 0 {
		sticky = 1
	}
	return out, sticky
}

// mul256x256 computes the exact 512-bit product a * b with an unrolled inner loop
// keeping b[0..3] in registers with zero bounds checks.
func mul256x256(a, b [4]uint64) (p [8]uint64) {
	b0, b1, b2, b3 := b[0], b[1], b[2], b[3]
	if a0 := a[0]; a0 != 0 {
		h0, l0 := bits.Mul64(a0, b0)
		h1, l1 := bits.Mul64(a0, b1)
		h2, l2 := bits.Mul64(a0, b2)
		h3, l3 := bits.Mul64(a0, b3)
		p[0] = l0
		var c uint64
		p[1], c = bits.Add64(l1, h0, 0)
		p[2], c = bits.Add64(l2, h1, c)
		p[3], c = bits.Add64(l3, h2, c)
		p[4] = h3 + c
	}
	if a1 := a[1]; a1 != 0 {
		var c1, c2, carry uint64
		h0, l0 := bits.Mul64(a1, b0)
		p[1], c1 = bits.Add64(p[1], l0, 0)
		carry = h0 + c1
		h1, l1 := bits.Mul64(a1, b1)
		l1, c1 = bits.Add64(l1, p[2], 0)
		l1, c2 = bits.Add64(l1, carry, 0)
		p[2] = l1
		carry = h1 + c1 + c2
		h2, l2 := bits.Mul64(a1, b2)
		l2, c1 = bits.Add64(l2, p[3], 0)
		l2, c2 = bits.Add64(l2, carry, 0)
		p[3] = l2
		carry = h2 + c1 + c2
		h3, l3 := bits.Mul64(a1, b3)
		l3, c1 = bits.Add64(l3, p[4], 0)
		l3, c2 = bits.Add64(l3, carry, 0)
		p[4] = l3
		p[5] = h3 + c1 + c2
	}
	if a2 := a[2]; a2 != 0 {
		var c1, c2, carry uint64
		h0, l0 := bits.Mul64(a2, b0)
		p[2], c1 = bits.Add64(p[2], l0, 0)
		carry = h0 + c1
		h1, l1 := bits.Mul64(a2, b1)
		l1, c1 = bits.Add64(l1, p[3], 0)
		l1, c2 = bits.Add64(l1, carry, 0)
		p[3] = l1
		carry = h1 + c1 + c2
		h2, l2 := bits.Mul64(a2, b2)
		l2, c1 = bits.Add64(l2, p[4], 0)
		l2, c2 = bits.Add64(l2, carry, 0)
		p[4] = l2
		carry = h2 + c1 + c2
		h3, l3 := bits.Mul64(a2, b3)
		l3, c1 = bits.Add64(l3, p[5], 0)
		l3, c2 = bits.Add64(l3, carry, 0)
		p[5] = l3
		p[6] = h3 + c1 + c2
	}
	if a3 := a[3]; a3 != 0 {
		var c1, c2, carry uint64
		h0, l0 := bits.Mul64(a3, b0)
		p[3], c1 = bits.Add64(p[3], l0, 0)
		carry = h0 + c1
		h1, l1 := bits.Mul64(a3, b1)
		l1, c1 = bits.Add64(l1, p[4], 0)
		l1, c2 = bits.Add64(l1, carry, 0)
		p[4] = l1
		carry = h1 + c1 + c2
		h2, l2 := bits.Mul64(a3, b2)
		l2, c1 = bits.Add64(l2, p[5], 0)
		l2, c2 = bits.Add64(l2, carry, 0)
		p[5] = l2
		carry = h2 + c1 + c2
		h3, l3 := bits.Mul64(a3, b3)
		l3, c1 = bits.Add64(l3, p[6], 0)
		l3, c2 = bits.Add64(l3, carry, 0)
		p[6] = l3
		p[7] = h3 + c1 + c2
	}
	return p
}

// sqr256 computes the exact 512-bit square a * a using 10 64x64 multiplies.
func sqr256(a [4]uint64) (p [8]uint64) {
	// Off-diagonal terms (doubled).
	for i := range 3 {
		ai := a[i]
		if ai == 0 {
			continue
		}
		var carry uint64
		for j := i + 1; j < 4; j++ {
			hi, lo := bits.Mul64(ai, a[j])
			var c1, c2 uint64
			lo, c1 = bits.Add64(lo, p[i+j], 0)
			lo, c2 = bits.Add64(lo, carry, 0)
			p[i+j] = lo
			carry = hi + c1 + c2
		}
		p[i+4] = carry
	}
	// Shift off-diagonal sum left by 1 bit.
	var c uint64
	for i := 1; i < 7; i++ {
		next := p[i] >> 63
		p[i] = p[i]<<1 | c
		c = next
	}
	p[7] = c
	// Add diagonal terms a[i]^2.
	var carry uint64
	for i := range 4 {
		hi, lo := bits.Mul64(a[i], a[i])
		var c1, c2 uint64
		p[2*i], c1 = bits.Add64(p[2*i], lo, 0)
		p[2*i], c2 = bits.Add64(p[2*i], carry, 0)
		var c3 uint64
		p[2*i+1], c3 = bits.Add64(p[2*i+1], hi, c1+c2)
		carry = c3
	}
	return p
}

// Add returns a certified Ball256 enclosing a + b.
func (a Ball256) Add(b Ball256) Ball256 {
	if a.Rad == math.MaxUint64 || b.Rad == math.MaxUint64 {
		return WideBall256()
	}
	if a.IsZero() {
		return b
	}
	if b.IsZero() {
		return a
	}
	if a.M[3] == 0 && b.M[3] == 0 {
		if a.Exp2 >= b.Exp2 {
			diff := a.Exp2 - b.Exp2
			if diff >= 64 {
				return Ball256{Exp2: a.Exp2, Rad: satAdd64(a.Rad, 1)}
			}
			return Ball256{Exp2: a.Exp2, Rad: satAdd64(a.Rad, shrCeil64(b.Rad, uint(diff)))}
		}
		diff := b.Exp2 - a.Exp2
		if diff >= 64 {
			return Ball256{Exp2: b.Exp2, Rad: satAdd64(b.Rad, 1)}
		}
		return Ball256{Exp2: b.Exp2, Rad: satAdd64(b.Rad, shrCeil64(a.Rad, uint(diff)))}
	}
	if a.M[3] == 0 {
		a, b = b, a
	}
	if b.M[3] == 0 {
		if a.Exp2 >= b.Exp2 {
			diff := a.Exp2 - b.Exp2
			if diff >= 64 {
				return Ball256{M: a.M, Exp2: a.Exp2, Rad: satAdd64(a.Rad, 1), Neg: a.Neg}
			}
			return Ball256{M: a.M, Exp2: a.Exp2, Rad: satAdd64(a.Rad, shrCeil64(b.Rad, uint(diff))), Neg: a.Neg}
		}
		diff := b.Exp2 - a.Exp2
		if diff >= 64 {
			return WideBall256()
		}
		return Ball256{M: a.M, Exp2: a.Exp2, Rad: satAdd64(a.Rad, shlSat64(b.Rad, uint(diff))), Neg: a.Neg}
	}

	if a.Exp2 < b.Exp2 || (a.Exp2 == b.Exp2 && cmp256(a.M, b.M) < 0) {
		a, b = b, a
	}
	diff := a.Exp2 - b.Exp2
	if diff >= 256 {
		var bRadS uint64
		if b.Rad != 0 {
			bRadS = 1
		}
		return Ball256{M: a.M, Exp2: a.Exp2, Rad: satAdd64(a.Rad, 1+bRadS), Neg: a.Neg}
	}

	bRadS := shrCeil64(b.Rad, uint(diff))
	var bm [4]uint64
	var sticky, guard uint64
	if diff == 0 {
		bm = b.M
	} else if diff == 1 {
		bm[3] = b.M[3] >> 1
		bm[2] = b.M[3]<<63 | b.M[2]>>1
		bm[1] = b.M[2]<<63 | b.M[1]>>1
		bm[0] = b.M[1]<<63 | b.M[0]>>1
		guard = b.M[0] & 1
	} else {
		bm, sticky = shr256(b.M, uint(diff))
	}

	if a.Neg == b.Neg {
		var r [4]uint64
		var c uint64
		r[0], c = bits.Add64(a.M[0], bm[0], 0)
		r[1], c = bits.Add64(a.M[1], bm[1], c)
		r[2], c = bits.Add64(a.M[2], bm[2], c)
		r[3], c = bits.Add64(a.M[3], bm[3], c)
		rad := satAdd64(a.Rad, satAdd64(bRadS, sticky+guard))
		if c != 0 {
			lowBit := r[0] & 1
			r[0] = r[1]<<63 | r[0]>>1
			r[1] = r[2]<<63 | r[1]>>1
			r[2] = r[3]<<63 | r[2]>>1
			r[3] = (1 << 63) | r[3]>>1
			rad = shrCeil64(satAdd64(rad, lowBit), 1)
			return Ball256{M: r, Exp2: a.Exp2 + 1, Rad: rad, Neg: a.Neg}
		}
		return Ball256{M: r, Exp2: a.Exp2, Rad: rad, Neg: a.Neg}
	}

	// Exact Sterbenz subtraction when diff == 1 and guard == 1.
	if diff == 1 && guard == 1 {
		var a2 [5]uint64
		a2[0] = a.M[0] << 1
		a2[1] = a.M[1]<<1 | a.M[0]>>63
		a2[2] = a.M[2]<<1 | a.M[1]>>63
		a2[3] = a.M[3]<<1 | a.M[2]>>63
		a2[4] = a.M[3] >> 63
		var d [4]uint64
		var brw uint64
		d[0], brw = bits.Sub64(a2[0], b.M[0], 0)
		d[1], brw = bits.Sub64(a2[1], b.M[1], brw)
		d[2], brw = bits.Sub64(a2[2], b.M[2], brw)
		d[3], brw = bits.Sub64(a2[3], b.M[3], brw)
		d4 := a2[4] - brw
		rad := satAdd64(shlSat64(a.Rad, 1), b.Rad)
		if d4 != 0 {
			lowBit := d[0] & 1
			d[0] = d[1]<<63 | d[0]>>1
			d[1] = d[2]<<63 | d[1]>>1
			d[2] = d[3]<<63 | d[2]>>1
			d[3] = d4<<63 | d[3]>>1
			return Ball256{M: d, Exp2: a.Exp2, Rad: shrCeil64(satAdd64(rad, lowBit), 1), Neg: a.Neg}
		}
		return normBall256(d, a.Exp2-1, rad, a.Neg)
	}

	var d [4]uint64
	var brw uint64
	d[0], brw = bits.Sub64(a.M[0], bm[0], 0)
	d[1], brw = bits.Sub64(a.M[1], bm[1], brw)
	d[2], brw = bits.Sub64(a.M[2], bm[2], brw)
	d[3], _ = bits.Sub64(a.M[3], bm[3], brw)
	rad := satAdd64(a.Rad, satAdd64(bRadS, sticky))
	return normBall256(d, a.Exp2, rad, a.Neg)
}

// Sub returns a certified Ball256 enclosing a - b.
func (a Ball256) Sub(b Ball256) Ball256 {
	return a.Add(b.Negate())
}

// Mul returns a certified Ball256 enclosing a * b.
func (a Ball256) Mul(b Ball256) Ball256 {
	if a.Rad == math.MaxUint64 || b.Rad == math.MaxUint64 {
		return WideBall256()
	}
	if a.M[3] == 0 || b.M[3] == 0 {
		if a.IsZero() || b.IsZero() {
			return Ball256{}
		}
		if a.M[3] == 0 && b.M[3] == 0 {
			hi, lo := bits.Mul64(a.Rad, b.Rad)
			if hi == 0 {
				return Ball256{Exp2: a.Exp2 + b.Exp2, Rad: lo}
			}
			lz := uint(bits.LeadingZeros64(hi))
			shift := 64 - lz
			return Ball256{Exp2: a.Exp2 + b.Exp2 + int64(shift), Rad: satAdd64(hi<<lz, shrCeil64(lo, shift))}
		}
		if b.M[3] == 0 {
			a, b = b, a
		}
		return Ball256{Exp2: a.Exp2 + b.Exp2 + 256, Rad: shlSat64(a.Rad, 1)}
	}
	p := mul256x256(a.M, b.M)
	neg := a.Neg != b.Neg
	if p[7]>>63 != 0 {
		var trunc uint64
		if p[0]|p[1]|p[2]|p[3] != 0 {
			trunc = 1
		}
		var rad uint64
		if a.Rad|b.Rad == 0 {
			rad = trunc
		} else {
			rad = satAdd64(satAdd64(a.Rad, b.Rad), trunc+1)
		}
		return Ball256{M: [4]uint64{p[4], p[5], p[6], p[7]}, Exp2: a.Exp2 + b.Exp2 + 256, Rad: rad, Neg: neg}
	}
	m := [4]uint64{
		p[4]<<1 | p[3]>>63,
		p[5]<<1 | p[4]>>63,
		p[6]<<1 | p[5]>>63,
		p[7]<<1 | p[6]>>63,
	}
	var trunc uint64
	if p[0]|p[1]|p[2]|(p[3]&((1<<63)-1)) != 0 {
		trunc = 1
	}
	var rad uint64
	if a.Rad|b.Rad == 0 {
		rad = trunc
	} else {
		rad = satAdd64(shlSat64(satAdd64(a.Rad, b.Rad), 1), trunc+1)
	}
	return Ball256{M: m, Exp2: a.Exp2 + b.Exp2 + 255, Rad: rad, Neg: neg}
}

// Sqr returns a certified Ball256 enclosing a * a.
func (a Ball256) Sqr() Ball256 {
	if a.Rad == math.MaxUint64 {
		return WideBall256()
	}
	if a.M[3] == 0 {
		return a.Mul(a)
	}
	p := sqr256(a.M)
	if p[7]>>63 != 0 {
		var trunc uint64
		if p[0]|p[1]|p[2]|p[3] != 0 {
			trunc = 1
		}
		var rad uint64
		if a.Rad == 0 {
			rad = trunc
		} else {
			rad = satAdd64(shlSat64(a.Rad, 1), trunc+1)
		}
		return Ball256{M: [4]uint64{p[4], p[5], p[6], p[7]}, Exp2: 2*a.Exp2 + 256, Rad: rad}
	}
	m := [4]uint64{
		p[4]<<1 | p[3]>>63,
		p[5]<<1 | p[4]>>63,
		p[6]<<1 | p[5]>>63,
		p[7]<<1 | p[6]>>63,
	}
	var trunc uint64
	if p[0]|p[1]|p[2]|(p[3]&((1<<63)-1)) != 0 {
		trunc = 1
	}
	var rad uint64
	if a.Rad == 0 {
		rad = trunc
	} else {
		rad = satAdd64(shlSat64(a.Rad, 2), trunc+1)
	}
	return Ball256{M: m, Exp2: 2*a.Exp2 + 255, Rad: rad}
}

// MulUint64 returns a certified Ball256 enclosing a * k.
func (a Ball256) MulUint64(k uint64) Ball256 {
	if k == 0 {
		if a.Rad == math.MaxUint64 {
			return WideBall256()
		}
		return Ball256{}
	}
	if k == 1 {
		return a
	}
	if a.Rad == math.MaxUint64 {
		return WideBall256()
	}
	if a.M[3] == 0 {
		if a.Rad == 0 {
			return Ball256{}
		}
		hi, lo := bits.Mul64(a.Rad, k)
		if hi == 0 {
			return Ball256{Exp2: a.Exp2, Rad: lo}
		}
		lz := uint(bits.LeadingZeros64(hi))
		shift := 64 - lz
		return Ball256{Exp2: a.Exp2 + int64(shift), Rad: satAdd64(hi<<lz, shrCeil64(lo, shift))}
	}
	var p [5]uint64
	var carry uint64
	for i := range 4 {
		hi, lo := bits.Mul64(a.M[i], k)
		var c uint64
		p[i], c = bits.Add64(lo, carry, 0)
		carry = hi + c
	}
	p[4] = carry
	shift := uint(bits.Len64(p[4]))
	var m [4]uint64
	var rem uint64
	if shift == 64 {
		m = [4]uint64{p[1], p[2], p[3], p[4]}
		rem = p[0]
	} else {
		inv := 64 - shift
		m[3] = p[4]<<inv | p[3]>>shift
		m[2] = p[3]<<inv | p[2]>>shift
		m[1] = p[2]<<inv | p[1]>>shift
		m[0] = p[1]<<inv | p[0]>>shift
		rem = p[0] & ((uint64(1) << shift) - 1)
	}
	var trunc uint64
	if rem != 0 {
		trunc = 1
	}
	hi, lo := bits.Mul64(a.Rad, k)
	var prop uint64
	if shift == 64 {
		prop = hi
		if lo != 0 {
			prop = satAdd64(prop, 1)
		}
	} else if hi >= (uint64(1) << shift) {
		prop = math.MaxUint64
	} else {
		prop = hi<<(64-shift) | lo>>shift
		if lo&((uint64(1)<<shift)-1) != 0 {
			prop = satAdd64(prop, 1)
		}
	}
	return Ball256{M: m, Exp2: a.Exp2 + int64(shift), Rad: satAdd64(prop, trunc), Neg: a.Neg}
}

// Inv returns a certified Ball256 enclosing 1 / b using 128-bit exact reciprocal
// plus one certified 256-bit Newton-Raphson refinement step.
func (b Ball256) Inv() Ball256 {
	if b.M[3] == 0 || b.Rad >= wideRadThreshold256 {
		return WideBall256()
	}
	// Work on normalized positive bNorm = b.M * 2^-255 in [1, 2).
	// Initial 128-bit reciprocal from top 128 bits of b.
	bTop := Ball128{M0: b.M[2], M1: b.M[3], Exp2: -127, Rad: 0}
	y128 := Ball128One().Div(bTop) // exact to 1 ULP of 128-bit
	// Lift y128 to Ball256 (exact midpoint, Rad = 0 for Newton residual check).
	y0 := Ball256{M: [4]uint64{0, 0, y128.M0, y128.M1}, Exp2: y128.Exp2 - 128}
	bMid := Ball256{M: b.M, Exp2: -255}
	one := Ball256One()

	// Newton step: p = mid(bMid * y0) (truncation <= 1 ULP of 2^-255), r = 1 - p (exact, no Rad overflow
	// on 127-bit cancellation!), y = y0 + y0 * r. The 1-ULP truncation of p shifts y by <= 1 ULP,
	// strictly covered by newtonErr below alongside r^2 <= 2^-250.
	p := y0.Mul(bMid) // y0 has 2 zero low words -> skips half the 64x64 multiplies!
	p.Rad = 0
	r := one.Sub(p)
	y := y0.Add(y0.Mul(r))

	// Certify residual bound: check |r| <= 2^-124 (so r^2 <= 2^-248 <= 256 ULP of 2^-256).
	var newtonErr uint64 = 32
	if r.M[3] != 0 {
		rTopBit := r.Exp2 + 256 // |r| < 2^rTopBit
		if rTopBit > -124 {
			// Rare edge case: do one more Newton step for full 256-bit accuracy.
			p2 := bMid.Mul(y)
			p2.Rad = 0
			r2 := one.Sub(p2)
			y = y.Add(y.Mul(r2))
			newtonErr = 64
		} else if rTopBit > -126 {
			newtonErr = 256
		}
	}
	// Restore exponent: 1 / (b.M * 2^b.Exp2) = (1 / (b.M * 2^-255)) * 2^(-255 - b.Exp2).
	y.Exp2 += -255 - b.Exp2
	y.Neg = b.Neg
	// Propagated error of 1/b from b.Rad: |1/(m ± r) - 1/m| <= 3 * b.Rad ULPs.
	y.Rad = satAdd64(satAdd64(y.Rad, satMulSmall64(b.Rad, 3)), newtonErr)
	return y
}

// Div returns a certified Ball256 enclosing a / b.
func (a Ball256) Div(b Ball256) Ball256 {
	if a.Rad == math.MaxUint64 || b.M[3] == 0 || b.Rad >= wideRadThreshold256 {
		return WideBall256()
	}
	if a.IsZero() {
		return Ball256{}
	}
	return a.Mul(b.Inv())
}

// Sqrt returns a certified Ball256 enclosing sqrt(a) for a >= 0 using
// self-certified 128-bit Sqrt plus one certified 256-bit Heron step.
func (a Ball256) Sqrt() Ball256 {
	if a.Rad == math.MaxUint64 {
		return WideBall256()
	}
	if a.IsZero() {
		return Ball256{}
	}
	if a.Neg || a.M[3] == 0 || a.Rad >= wideRadThreshold256 {
		return WideBall256()
	}
	// Normalize exponent to even/odd near 0 so Ball128.Sqrt handles top 128 bits cleanly.
	aExp := a.Exp2
	// Reduce exponent by an even integer 2*k so aNorm = a.M * 2^(aExp - 2k) has Exp in {-256, -255}.
	k := (aExp + 256) >> 1 // floor((aExp + 256) / 2)
	normExp := aExp - 2*k  // -256 or -255
	aNorm := Ball256{M: a.M, Exp2: normExp}

	// 128-bit seed from top 128 bits of aNorm (exact to 1 ULP of 128-bit).
	a128 := Ball128{M0: a.M[2], M1: a.M[3], Exp2: normExp + 128}
	s128 := a128.Sqrt()
	if s128.Rad >= wideRadThreshold128 {
		return WideBall256()
	}
	s0 := Ball256{M: [4]uint64{0, 0, s128.M0, s128.M1}, Exp2: s128.Exp2 - 128}

	// One Heron step: s = (s0 + aNorm / s0) / 2.
	// Relative error of s0 is <= 2^-126 => Heron relative error <= 1/2 * 2^-252 <= 16 ULP of 256-bit!
	s := s0.Add(aNorm.Div(s0)).ScalePow2(-1)
	s.Exp2 += k
	// Propagated error of sqrt(a) <= a.Rad + 32 (Heron truncation + rounding).
	s.Rad = satAdd64(satAdd64(s.Rad, a.Rad), 32)
	return s
}

// Pow10Ball256 returns a certified Ball256 enclosing 10^k for any int32 k.
func Pow10Ball256(k int32) Ball256 {
	if k >= tables.Pow10BinFineMin && k <= tables.Pow10BinFineMax {
		e := tables.Pow10BinFine(int(k))
		var rad uint64
		if !e.Exact {
			rad = 1
		}
		return Ball256{M: e.M, Exp2: e.Exp, Rad: rad}
	}
	if k >= tables.Pow10BinCoarseMin*tables.Pow10BinCoarseStep && k <= tables.Pow10BinCoarseMax*tables.Pow10BinCoarseStep {
		j := k / tables.Pow10BinCoarseStep
		rem := k - j*tables.Pow10BinCoarseStep
		ec := tables.Pow10BinCoarse(int(j))
		ef := tables.Pow10BinFine(int(rem))
		var radC, radF uint64
		if !ec.Exact {
			radC = 1
		}
		if !ef.Exact {
			radF = 1
		}
		bc := Ball256{M: ec.M, Exp2: ec.Exp, Rad: radC}
		bf := Ball256{M: ef.M, Exp2: ef.Exp, Rad: radF}
		return bc.Mul(bf)
	}
	var absK uint64
	neg := k < 0
	if neg {
		absK = uint64(-int64(k))
	} else {
		absK = uint64(k)
	}
	res := Ball256One()
	for i := 0; absK != 0 && i < tables.Pow10BinPow2Count; i++ {
		if absK&1 != 0 {
			var e tables.Pow10BinEntry
			if neg {
				e = tables.Pow10BinNegPow2(i)
			} else {
				e = tables.Pow10BinPosPow2(i)
			}
			var rad uint64
			if !e.Exact {
				rad = 1
			}
			res = res.Mul(Ball256{M: e.M, Exp2: e.Exp, Rad: rad})
		}
		absK >>= 1
	}
	if absK != 0 {
		e := tables.Pow10BinNegPow2(30)
		b30 := Ball256{M: e.M, Exp2: e.Exp, Rad: 1}
		res = res.Mul(b30).Mul(b30)
	}
	return res
}

// FromDecimalInline256 converts an inline decimal (-1)^neg * (hi*2^64 + lo) * 10^exp10
// into a certified Ball256 with zero heap allocations.
func FromDecimalInline256(lo, hi uint64, exp10 int32, neg bool) Ball256 {
	if lo|hi == 0 {
		return Ball256{}
	}
	b := normBall256([4]uint64{lo, hi, 0, 0}, 0, 0, neg)
	if exp10 == 0 {
		return b
	}
	return b.Mul(Pow10Ball256(exp10))
}

// RoundToDecimalInline rounds b to p significant decimal digits (1 <= p <= 38)
// under mode. When decided is true, the returned (lo, hi, exp10, neg, inexact, dir)
// is mathematically certified to be the exact GDA single-rounded result, with
// dir = +1 (Increased), -1 (Decreased), or 0 (exact).
// When decided is false (TMD boundary, zero straddle, exponent out of int32 range,
// or insufficient precision), the caller must escalate to Tier-2.
func (b Ball256) RoundToDecimalInline(p uint32, mode arith.RoundingMode) (lo, hi uint64, exp10 int32, neg bool, inexact bool, dir int8, decided bool) {
	if p == 0 || p > 38 || !mode.Valid() {
		return 0, 0, 0, false, false, 0, false
	}
	if b.IsZero() {
		return 0, 0, 0, false, false, 0, true
	}
	if b.M[3] == 0 || b.Rad >= wideRadThreshold256 {
		return 0, 0, 0, false, false, 0, false
	}
	neg = b.Neg
	pos := b
	pos.Neg = false

	bitPos := pos.Exp2 + 255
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
	y := pos.Mul(Pow10Ball256(int32(scale)))
	if y.M[3] == 0 || y.Rad >= wideRadThreshold256 {
		return 0, 0, 0, false, false, 0, false
	}

	pLo := arith.Pow10Uint128(int(p - 1))
	pHi := arith.Pow10Uint128(int(p))

	for range 2 {
		intLo, fracLo, intHi, fracHi, ok := splitBall256IntFrac(y)
		if !ok {
			return 0, 0, 0, false, false, 0, false
		}
		if intLo.Cmp(pHi) >= 0 {
			adj++
			scale--
			if scale < math.MinInt32 {
				return 0, 0, 0, false, false, 0, false
			}
			y = pos.Mul(Pow10Ball256(int32(scale)))
			continue
		}
		if intHi.Cmp(pLo) < 0 {
			adj--
			scale++
			if scale > math.MaxInt32 {
				return 0, 0, 0, false, false, 0, false
			}
			y = pos.Mul(Pow10Ball256(int32(scale)))
			continue
		}
		if intLo.Cmp(pLo) < 0 || intHi.Cmp(pHi) >= 0 {
			return 0, 0, 0, false, false, 0, false
		}

		half := arith.Uint128{Hi: 1 << 63}
		var hc arith.HalfClass
		sameInt := intLo == intHi
		switch {
		case y.Rad == 0 && sameInt && fracLo.IsZero() && fracHi.IsZero():
			hc = arith.HalfExact
		case sameInt && !fracLo.IsZero() && fracHi.Cmp(half) < 0:
			hc = arith.HalfBelow
		case sameInt && fracLo.Cmp(half) > 0:
			hc = arith.HalfAbove
		default:
			return 0, 0, 0, false, false, 0, false
		}
		inexact = hc != arith.HalfExact
		if mode == arith.Exact && inexact {
			return 0, 0, 0, false, false, 0, false
		}
		e10 := -scale
		n := intLo
		up := mode.RoundIncrement(neg, n.Lo&1 == 1, hc)
		if up {
			n, _ = n.Add64(1)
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
		return n.Lo, n.Hi, int32(e10), neg, inexact, dir, true
	}
	return 0, 0, 0, false, false, 0, false
}

// splitBall256IntFrac splits a positive Ball256 y (magnitude < 2^127) into
// certified lower and upper 128-bit integer parts and 128-bit fractional parts.
func splitBall256IntFrac(y Ball256) (intLo, fracLo, intHi, fracHi arith.Uint128, ok bool) {
	if y.M[3] == 0 || y.Rad >= wideRadThreshold256 {
		return arith.Uint128{}, arith.Uint128{}, arith.Uint128{}, arith.Uint128{}, false
	}
	var lo [4]uint64
	var brw uint64
	lo[0], brw = bits.Sub64(y.M[0], y.Rad, 0)
	lo[1], brw = bits.Sub64(y.M[1], 0, brw)
	lo[2], brw = bits.Sub64(y.M[2], 0, brw)
	lo[3], brw = bits.Sub64(y.M[3], 0, brw)
	if brw != 0 {
		return arith.Uint128{}, arith.Uint128{}, arith.Uint128{}, arith.Uint128{}, false
	}
	var hi [5]uint64
	var c uint64
	hi[0], c = bits.Add64(y.M[0], y.Rad, 0)
	hi[1], c = bits.Add64(y.M[1], 0, c)
	hi[2], c = bits.Add64(y.M[2], 0, c)
	hi[3], hi[4] = bits.Add64(y.M[3], 0, c)

	// Binary point is at bit shift = -y.Exp2.
	// For 1 <= y < 2^127: 129 <= shift <= 256.
	shift := -y.Exp2
	if shift < 129 {
		maxU := arith.Uint128{Lo: ^uint64(0), Hi: ^uint64(0)}
		return maxU, arith.Uint128{}, maxU, arith.Uint128{}, true
	}
	if shift > 256 {
		return arith.Uint128{}, arith.Uint128{}, arith.Uint128{}, arith.Uint128{Lo: 1}, true
	}
	// Extract integer part = M >> shift (at most 127 bits) and
	// top 128 fractional bits = (M >> (shift - 128)) mod 2^128.
	// fs = shift - 128 in [1, 128].
	fs := uint(shift - 128) // 1..128
	extractFloor := func(v [4]uint64) (iPart, fPart arith.Uint128) {
		if fs == 128 {
			return arith.Uint128{}, arith.Uint128{Lo: v[2], Hi: v[3]}
		}
		if fs == 64 {
			return arith.Uint128{Lo: v[3]}, arith.Uint128{Lo: v[1], Hi: v[2]}
		}
		if fs < 64 {
			inv := 64 - fs
			fPart.Lo = v[1]<<inv | v[0]>>fs
			fPart.Hi = v[2]<<inv | v[1]>>fs
			iPart.Lo = v[3]<<inv | v[2]>>fs
			iPart.Hi = v[3] >> fs
			return iPart, fPart
		}
		// 65..127
		bs := fs - 64
		inv := 64 - bs
		fPart.Lo = v[2]<<inv | v[1]>>bs
		fPart.Hi = v[3]<<inv | v[2]>>bs
		iPart.Lo = v[3] >> bs
		return iPart, fPart
	}
	extractCeil := func(v [5]uint64) (iPart, fPart arith.Uint128) {
		var dropped uint64
		if fs == 128 {
			iPart = arith.Uint128{Lo: v[4]}
			fPart = arith.Uint128{Lo: v[2], Hi: v[3]}
			dropped = v[0] | v[1]
		} else if fs == 64 {
			iPart = arith.Uint128{Lo: v[3], Hi: v[4]}
			fPart = arith.Uint128{Lo: v[1], Hi: v[2]}
			dropped = v[0]
		} else if fs < 64 {
			inv := 64 - fs
			fPart.Lo = v[1]<<inv | v[0]>>fs
			fPart.Hi = v[2]<<inv | v[1]>>fs
			iPart.Lo = v[3]<<inv | v[2]>>fs
			iPart.Hi = v[4]<<inv | v[3]>>fs
			dropped = v[0] & ((uint64(1) << fs) - 1)
		} else {
			bs := fs - 64
			inv := 64 - bs
			fPart.Lo = v[2]<<inv | v[1]>>bs
			fPart.Hi = v[3]<<inv | v[2]>>bs
			iPart.Lo = v[4]<<inv | v[3]>>bs
			iPart.Hi = v[4] >> bs
			dropped = v[0] | (v[1] & ((uint64(1) << bs) - 1))
		}
		if dropped != 0 {
			var cr uint64
			fPart, cr = fPart.Add64(1)
			if cr != 0 {
				iPart, _ = iPart.Add64(1)
			}
		}
		return iPart, fPart
	}
	intLo, fracLo = extractFloor(lo)
	intHi, fracHi = extractCeil(hi)
	return intLo, fracLo, intHi, fracHi, true
}
