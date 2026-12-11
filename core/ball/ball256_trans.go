// SPDX-License-Identifier: Apache-2.0

package ball

import (
	"math"
	"math/bits"

	"github.com/0xCarbon/decimal/internal/tables"
)

// mulQ256Short approximates floor(a * b / 2^256) using only the 10 high 64x64
// products (i+j >= 3). The exact value lies in [res, res + 4] ULPs of 2^-256.
func mulQ256Short(a, b [4]uint64) [4]uint64 {
	// Accumulate column 3 (only carry into column 4 matters) and columns 4..7.
	var col3, c4, c5, c6, c7 uint64
	// Column 3: (0,3), (1,2), (2,1), (3,0)
	h03, l03 := bits.Mul64(a[0], b[3])
	h12, l12 := bits.Mul64(a[1], b[2])
	h21, l21 := bits.Mul64(a[2], b[1])
	h30, l30 := bits.Mul64(a[3], b[0])
	var k uint64
	col3, k = bits.Add64(l03, l12, 0)
	c4 += k
	col3, k = bits.Add64(col3, l21, 0)
	c4 += k
	col3, k = bits.Add64(col3, l30, 0)
	c4 += k
	_ = col3
	var sum4 uint64
	sum4, k = bits.Add64(c4, h03, 0)
	c5 += k
	sum4, k = bits.Add64(sum4, h12, 0)
	c5 += k
	sum4, k = bits.Add64(sum4, h21, 0)
	c5 += k
	sum4, k = bits.Add64(sum4, h30, 0)
	c5 += k

	// Column 4: (1,3), (2,2), (3,1)
	h13, l13 := bits.Mul64(a[1], b[3])
	h22, l22 := bits.Mul64(a[2], b[2])
	h31, l31 := bits.Mul64(a[3], b[1])
	sum4, k = bits.Add64(sum4, l13, 0)
	c5 += k
	sum4, k = bits.Add64(sum4, l22, 0)
	c5 += k
	sum4, k = bits.Add64(sum4, l31, 0)
	c5 += k

	var sum5 uint64
	sum5, k = bits.Add64(c5, h13, 0)
	c6 += k
	sum5, k = bits.Add64(sum5, h22, 0)
	c6 += k
	sum5, k = bits.Add64(sum5, h31, 0)
	c6 += k

	// Column 5: (2,3), (3,2)
	h23, l23 := bits.Mul64(a[2], b[3])
	h32, l32 := bits.Mul64(a[3], b[2])
	sum5, k = bits.Add64(sum5, l23, 0)
	c6 += k
	sum5, k = bits.Add64(sum5, l32, 0)
	c6 += k

	var sum6 uint64
	sum6, k = bits.Add64(c6, h23, 0)
	c7 += k
	sum6, k = bits.Add64(sum6, h32, 0)
	c7 += k

	// Column 6: (3,3)
	h33, l33 := bits.Mul64(a[3], b[3])
	sum6, k = bits.Add64(sum6, l33, 0)
	c7 += k
	sum7 := c7 + h33

	return [4]uint64{sum4, sum5, sum6, sum7}
}

func addSignedQ256(a [4]uint64, aNeg bool, b [4]uint64, bNeg bool) ([4]uint64, bool, uint64) {
	if aNeg == bNeg {
		var r [4]uint64
		var c uint64
		r[0], c = bits.Add64(a[0], b[0], 0)
		r[1], c = bits.Add64(a[1], b[1], c)
		r[2], c = bits.Add64(a[2], b[2], c)
		r[3], c = bits.Add64(a[3], b[3], c)
		return r, aNeg, c
	}
	if cmp256(a, b) >= 0 {
		var r [4]uint64
		var brw uint64
		r[0], brw = bits.Sub64(a[0], b[0], 0)
		r[1], brw = bits.Sub64(a[1], b[1], brw)
		r[2], brw = bits.Sub64(a[2], b[2], brw)
		r[3], _ = bits.Sub64(a[3], b[3], brw)
		return r, aNeg && (r[0]|r[1]|r[2]|r[3] != 0), 0
	}
	var r [4]uint64
	var brw uint64
	r[0], brw = bits.Sub64(b[0], a[0], 0)
	r[1], brw = bits.Sub64(b[1], a[1], brw)
	r[2], brw = bits.Sub64(b[2], a[2], brw)
	r[3], _ = bits.Sub64(b[3], a[3], brw)
	return r, bNeg, 0
}

// ball256ToQ256 converts |b| < 1 into Q0.256 (val * 2^-256) plus certified error in ULPs of 2^-256.
func ball256ToQ256(b Ball256) (val [4]uint64, neg bool, errULP uint64, ok bool) {
	if b.Rad >= wideRadThreshold256 {
		return [4]uint64{}, false, math.MaxUint64, false
	}
	if b.M[3] == 0 {
		if b.Rad == 0 {
			return [4]uint64{}, false, 0, true
		}
		sh := b.Exp2 + 256
		if sh >= 64 {
			return [4]uint64{}, false, math.MaxUint64, false
		}
		if sh >= 0 {
			return [4]uint64{}, false, shlSat64(b.Rad, uint(sh)), true
		}
		return [4]uint64{}, false, shrCeil64(b.Rad, uint(-sh)), true
	}
	if b.Exp2 > -256 {
		return [4]uint64{}, false, math.MaxUint64, false
	}
	shift := uint(-256 - b.Exp2)
	if shift >= 256 {
		var e uint64 = 1
		if b.Rad != 0 {
			e = 2
		}
		return [4]uint64{}, b.Neg, e, true
	}
	var trunc uint64
	if shift == 0 {
		val = b.M
	} else {
		val, trunc = shr256(b.M, shift)
	}
	errULP = satAdd64(shrCeil64(b.Rad, shift), trunc)
	return val, b.Neg, errULP, true
}

func roundToInt64Mul256(x Ball256, cTop uint64, cExp int64, maxAbs int64) (int64, bool) {
	if x.M[3] == 0 {
		return 0, true
	}
	hi, _ := bits.Mul64(x.M[3], cTop)
	// x.M[3] has weight 2^(x.Exp2 + 192). hi has weight 2^(x.Exp2 + 256 + cExp).
	e := x.Exp2 + 256 + cExp
	if e >= 0 {
		return 0, false
	}
	s := uint(-e)
	if s > 64 {
		return 0, true
	}
	var mag uint64
	if s == 64 {
		mag = hi >> 63
	} else {
		mag = hi >> s
		if (hi>>(s-1))&1 != 0 {
			mag++
		}
	}
	if mag > uint64(maxAbs) {
		return 0, false
	}
	if x.Neg {
		return -int64(mag), true
	}
	return int64(mag), true
}

// subScaledConst320 computes r = x - n * C in 320-bit (5-word) precision where
// C = (c[0]*2^256 + c[1]*2^192 + c[2]*2^128 + c[3]*2^64 + c[4]) * 2^cExp (big-endian, c[0] >= 2^63,
// 0 < C_true - C < 2^cExp). Returns certified Ball256 for r.
func subScaledConst320(x Ball256, n int64, c [5]uint64, cExp int64) Ball256 {
	if n == 0 {
		return x
	}
	nNeg := n < 0
	var un uint64
	if nNeg {
		un = uint64(-n)
	} else {
		un = uint64(n)
	}
	// Exact 384-bit product P = un * C (little-endian p[0..5], scaled by 2^cExp).
	var p [6]uint64
	var carry uint64
	for i := range 5 {
		hi, lo := bits.Mul64(c[4-i], un)
		var k uint64
		p[i], k = bits.Add64(lo, carry, 0)
		carry = hi + k
	}
	p[5] = carry

	// Normalize P to 320-bit q[0..4] (LE, q[4] >= 2^63) with exponent qExp and error pRad.
	var q [5]uint64
	var qExp int64
	var pRad uint64
	if p[5] != 0 {
		lz := uint(bits.LeadingZeros64(p[5]))
		sh := 64 - lz
		if lz == 0 {
			q = [5]uint64{p[1], p[2], p[3], p[4], p[5]}
			qExp = cExp + 64
			pRad = shrCeil64(un, 64)
			if p[0] != 0 {
				pRad = satAdd64(pRad, 1)
			}
		} else {
			for i := range 5 {
				q[i] = p[i+1]<<lz | p[i]>>sh
			}
			qExp = cExp + int64(sh)
			pRad = shrCeil64(un, sh)
			if p[0]&((uint64(1)<<sh)-1) != 0 {
				pRad = satAdd64(pRad, 1)
			}
		}
	} else {
		lz := uint(bits.LeadingZeros64(p[4]))
		if lz == 0 {
			q = [5]uint64{p[0], p[1], p[2], p[3], p[4]}
			qExp = cExp
			pRad = un
		} else {
			inv := 64 - lz
			q[4] = p[4]<<lz | p[3]>>inv
			q[3] = p[3]<<lz | p[2]>>inv
			q[2] = p[2]<<lz | p[1]>>inv
			q[1] = p[1]<<lz | p[0]>>inv
			q[0] = p[0] << lz
			qExp = cExp - int64(lz)
			pRad = shlSat64(un, lz)
		}
	}

	// Represent x as 320-bit A = [0, x.M[0], x.M[1], x.M[2], x.M[3]] * 2^(x.Exp2 - 64).
	a := [5]uint64{0, x.M[0], x.M[1], x.M[2], x.M[3]}
	aExp := x.Exp2 - 64
	aNeg := x.Neg
	b := q
	bExp := qExp
	bNeg := !nNeg

	cmp5 := func(u, v [5]uint64) int {
		for i := 4; i >= 0; i-- {
			if u[i] != v[i] {
				if u[i] < v[i] {
					return -1
				}
				return 1
			}
		}
		return 0
	}

	aIsX := true
	if aExp < bExp || (aExp == bExp && cmp5(a, b) < 0) {
		a, b = b, a
		aExp, bExp = bExp, aExp
		aNeg, bNeg = bNeg, aNeg
		aIsX = false
	}

	diff := aExp - bExp
	if diff >= 320 {
		if aIsX {
			return Ball256{M: x.M, Exp2: x.Exp2, Rad: satAdd64(x.Rad, 1), Neg: x.Neg}
		}
		return normBall256([4]uint64{a[1], a[2], a[3], a[4]}, aExp+64, satAdd64(shrCeil64(pRad, 64), 2), aNeg)
	}

	// Shift 320-bit b right by diff (0 <= diff < 320).
	var sb [5]uint64
	var sticky uint64
	if diff == 0 {
		sb = b
	} else {
		ws := uint(diff / 64)
		bs := uint(diff % 64)
		var dropped uint64
		for i := uint(0); i < ws; i++ {
			dropped |= b[i]
		}
		if bs == 0 {
			for i := uint(0); i < 5-ws; i++ {
				sb[i] = b[i+ws]
			}
		} else {
			inv := 64 - bs
			dropped |= b[ws] & ((uint64(1) << bs) - 1)
			for i := uint(0); i < 4-ws; i++ {
				sb[i] = b[i+ws]>>bs | b[i+ws+1]<<inv
			}
			sb[4-ws] = b[4] >> bs
		}
		if dropped != 0 {
			sticky = 1
		}
	}

	var r [5]uint64
	rExp := aExp
	if aNeg == bNeg {
		var cy uint64
		for i := range 5 {
			r[i], cy = bits.Add64(a[i], sb[i], cy)
		}
		if cy != 0 {
			if r[0]&1 != 0 {
				sticky = 1
			}
			for i := range 4 {
				r[i] = r[i+1]<<63 | r[i]>>1
			}
			r[4] = (1 << 63) | r[4]>>1
			rExp++
		}
	} else {
		var brw uint64
		for i := range 5 {
			r[i], brw = bits.Sub64(a[i], sb[i], brw)
		}
	}

	// Normalize 320-bit r into top 256 bits m[0..3] with outExp.
	top := 4
	for top >= 0 && r[top] == 0 {
		top--
	}
	var m [4]uint64
	var outExp int64
	var trunc uint64
	if top < 0 {
		outExp = aExp
	} else if top == 4 {
		lz := uint(bits.LeadingZeros64(r[4]))
		if lz == 0 {
			m = [4]uint64{r[1], r[2], r[3], r[4]}
			outExp = rExp + 64
			if r[0] != 0 {
				trunc = 1
			}
		} else {
			sh := 64 - lz
			m[3] = r[4]<<lz | r[3]>>sh
			m[2] = r[3]<<lz | r[2]>>sh
			m[1] = r[2]<<lz | r[1]>>sh
			m[0] = r[1]<<lz | r[0]>>sh
			outExp = rExp + int64(sh)
			if r[0]&((uint64(1)<<sh)-1) != 0 {
				trunc = 1
			}
		}
	} else {
		// top <= 3: all bits fit in 256 bits with zero truncation!
		for i := 0; i <= top; i++ {
			m[i+(3-top)] = r[i]
		}
		wordShift := 3 - top
		lz := uint(bits.LeadingZeros64(m[3]))
		if lz > 0 {
			inv := 64 - lz
			m[3] = m[3]<<lz | m[2]>>inv
			m[2] = m[2]<<lz | m[1]>>inv
			m[1] = m[1]<<lz | m[0]>>inv
			m[0] <<= lz
		}
		outExp = rExp - int64(wordShift*64) - int64(lz)
	}

	toOutULP := func(val uint64, vExp int64) uint64 {
		if val == 0 {
			return 0
		}
		if vExp >= outExp {
			sh := vExp - outExp
			if sh >= 64 {
				return math.MaxUint64
			}
			return shlSat64(val, uint(sh))
		}
		sh := outExp - vExp
		if sh >= 64 {
			return 1
		}
		return shrCeil64(val, uint(sh))
	}

	rad := trunc
	rad = satAdd64(rad, toOutULP(x.Rad, x.Exp2))
	rad = satAdd64(rad, toOutULP(pRad, qExp))
	rad = satAdd64(rad, toOutULP(sticky, aExp))
	if rad >= wideRadThreshold256 && m[3] != 0 {
		floorExp := aExp
		if x.Rad != 0 && x.Exp2 > floorExp {
			floorExp = x.Exp2
		}
		if pRad != 0 && qExp > floorExp {
			floorExp = qExp
		}
		midBits := outExp + 256 - floorExp
		if midBits < 60 {
			var midErr uint64 = 1
			if midBits > 0 {
				midErr = uint64(1) << uint(midBits)
			}
			outExp = floorExp
			rFloor := midErr
			rFloor = satAdd64(rFloor, toOutULP(x.Rad, x.Exp2))
			rFloor = satAdd64(rFloor, toOutULP(pRad, qExp))
			rFloor = satAdd64(rFloor, toOutULP(sticky, aExp))
			if rFloor < wideRadThreshold256 {
				return Ball256{Exp2: floorExp, Rad: rFloor}
			}
		}
	}
	if m[3] == 0 {
		if rad == 0 {
			return Ball256{}
		}
		return Ball256{Exp2: outExp, Rad: rad}
	}
	return Ball256{M: m, Exp2: outExp, Rad: rad, Neg: aNeg}
}

func invFactBall256(k int) Ball256 {
	return normBall256(tables.InvFact256(k), -256, 1, false)
}

func invIntBall256(k int) Ball256 {
	return normBall256(tables.InvInt256(k), -256, 1, false)
}

// Exp returns a certified Ball256 enclosing exp(x).
func (x Ball256) Exp() Ball256 {
	if x.IsZero() {
		return Ball256One()
	}
	if x.Rad >= wideRadThreshold256 {
		return WideBall256()
	}
	if x.M[3] != 0 && x.Exp2+256 < -256 {
		return Ball256{M: [4]uint64{0, 0, 0, 1 << 63}, Exp2: -255, Rad: 2}
	}
	invLn2 := tables.InvLn2_256()
	// 64 / ln2 top word has exp -57.
	n, ok := roundToInt64Mul256(x, invLn2[3], -57, 1<<52)
	if !ok {
		return WideBall256()
	}
	c := [5]uint64{tables.Ln2Word(0), tables.Ln2Word(1), tables.Ln2Word(2), tables.Ln2Word(3), tables.Ln2Word(4)}
	// ln2 = c * 2^-320 => ln2/64 = c * 2^-326.
	r := subScaledConst320(x, n, c, -326)
	if r.Rad >= wideRadThreshold256 {
		return WideBall256()
	}
	rQ, rNeg, rErr, ok := ball256ToQ256(r)
	if !ok || rQ[3] >= (uint64(1)<<57) {
		return WideBall256()
	}

	// Branchless progressive Horner for P(r)-1 = r + r^2/2! + ... + r^24/24! in Q0.256:
	r128 := [2]uint64{rQ[2], rQ[3]}
	c24 := tables.InvFact256(24)
	acc128 := [2]uint64{c24[2], c24[3]}
	if !rNeg {
		for k := 23; k >= 18; k-- {
			p := mulQ128(acc128, r128)
			ck := tables.InvFact256(k)
			lo, cy := bits.Add64(ck[2], p[0], 0)
			acc128 = [2]uint64{lo, ck[3] + p[1] + cy}
		}
		acc := [4]uint64{0, 0, acc128[0], acc128[1]}
		for k := 17; k >= 2; k-- {
			p := mulQ256Short(acc, rQ)
			ck := tables.InvFact256(k)
			var cy uint64
			acc[0], cy = bits.Add64(ck[0], p[0], 0)
			acc[1], cy = bits.Add64(ck[1], p[1], cy)
			acc[2], cy = bits.Add64(ck[2], p[2], cy)
			acc[3] = ck[3] + p[3] + cy
		}
		t2 := mulQ256Short(mulQ256Short(acc, rQ), rQ)
		var delta [4]uint64
		var cy uint64
		delta[0], cy = bits.Add64(rQ[0], t2[0], 0)
		delta[1], cy = bits.Add64(rQ[1], t2[1], cy)
		delta[2], cy = bits.Add64(rQ[2], t2[2], cy)
		delta[3] = rQ[3] + t2[3] + cy
		eM := [4]uint64{
			delta[1]<<63 | delta[0]>>1,
			delta[2]<<63 | delta[1]>>1,
			delta[3]<<63 | delta[2]>>1,
			(1 << 63) | (delta[3] >> 1),
		}
		erBall := Ball256{M: eM, Exp2: -255, Rad: satAdd64(shlSat64(rErr, 1), 40)}
		k := int(n & 63)
		m := n >> 6
		if k != 0 {
			erBall = erBall.Mul(Ball256{M: tables.Exp2_256(k), Exp2: -255, Rad: 1})
		}
		erBall.Exp2 += m
		return erBall
	}
	for k := 23; k >= 18; k-- {
		p := mulQ128(acc128, r128)
		ck := tables.InvFact256(k)
		lo, brw := bits.Sub64(ck[2], p[0], 0)
		acc128 = [2]uint64{lo, ck[3] - p[1] - brw}
	}
	acc := [4]uint64{0, 0, acc128[0], acc128[1]}
	for k := 17; k >= 2; k-- {
		p := mulQ256Short(acc, rQ)
		ck := tables.InvFact256(k)
		var brw uint64
		acc[0], brw = bits.Sub64(ck[0], p[0], 0)
		acc[1], brw = bits.Sub64(ck[1], p[1], brw)
		acc[2], brw = bits.Sub64(ck[2], p[2], brw)
		acc[3] = ck[3] - p[3] - brw
	}
	t2 := mulQ256Short(mulQ256Short(acc, rQ), rQ)
	var delta [4]uint64
	var brw uint64
	delta[0], brw = bits.Sub64(rQ[0], t2[0], 0)
	delta[1], brw = bits.Sub64(rQ[1], t2[1], brw)
	delta[2], brw = bits.Sub64(rQ[2], t2[2], brw)
	delta[3] = rQ[3] - t2[3] - brw
	dHalf := [4]uint64{
		delta[1]<<63 | delta[0]>>1,
		delta[2]<<63 | delta[1]>>1,
		delta[3]<<63 | delta[2]>>1,
		delta[3] >> 1,
	}
	var eM [4]uint64
	var eExp int64 = -255
	eM[0], brw = bits.Sub64(0, dHalf[0], 0)
	eM[1], brw = bits.Sub64(0, dHalf[1], brw)
	eM[2], brw = bits.Sub64(0, dHalf[2], brw)
	eM[3], _ = bits.Sub64(1<<63, dHalf[3], brw)
	if eM[3]>>63 == 0 {
		eM[3] = eM[3]<<1 | eM[2]>>63
		eM[2] = eM[2]<<1 | eM[1]>>63
		eM[1] = eM[1]<<1 | eM[0]>>63
		eM[0] <<= 1
		eExp = -256
	}
	erBall := Ball256{M: eM, Exp2: eExp, Rad: satAdd64(shlSat64(rErr, 1), 40)}

	k := int(n & 63)
	m := n >> 6
	if k != 0 {
		tBall := Ball256{M: tables.Exp2_256(k), Exp2: -255, Rad: 1}
		erBall = erBall.Mul(tBall)
	}
	erBall.Exp2 += m
	return erBall
}

// Ln returns a certified Ball256 enclosing ln(x) for x > 0.
func (x Ball256) Ln() Ball256 {
	if x.Rad >= wideRadThreshold256 || x.Neg || x.M[3] == 0 {
		return WideBall256()
	}
	if x.M[3] == 1<<63 && x.M[2]|x.M[1]|x.M[0] == 0 && x.Exp2 == -255 && x.Rad == 0 {
		return Ball256{}
	}
	e := x.Exp2 + 255
	fracHi := x.M[3] & ((1 << 63) - 1)
	k := int((fracHi + (1 << 55)) >> 56) // 0..128

	var d [4]uint64
	var dNeg bool
	var dExp int64 = -255
	if k == 128 {
		e++
		k = 0
		var brw uint64
		d[0], brw = bits.Sub64(0, x.M[0], 0)
		d[1], brw = bits.Sub64(0, x.M[1], brw)
		d[2], brw = bits.Sub64(0, x.M[2], brw)
		d[3], _ = bits.Sub64(0, x.M[3], brw)
		dNeg = true
		dExp = -256
	} else {
		c3 := (uint64(1) << 63) | (uint64(k) << 56)
		if x.M[3] >= c3 {
			d = [4]uint64{x.M[0], x.M[1], x.M[2], x.M[3] - c3}
		} else {
			var brw uint64
			d[0], brw = bits.Sub64(0, x.M[0], 0)
			d[1], brw = bits.Sub64(0, x.M[1], brw)
			d[2], brw = bits.Sub64(0, x.M[2], brw)
			d[3], _ = bits.Sub64(c3, x.M[3], brw)
			dNeg = true
		}
	}

	var ln1pU Ball256
	if e == 0 && k == 0 {
		dBall := normBall256(d, dExp, x.Rad, dNeg)
		if dBall.Rad >= wideRadThreshold256 {
			return WideBall256()
		}
		if dBall.M[3] != 0 && dBall.Exp2+256 < -20 {
			acc := invIntBall256(14)
			for j := 13; j >= 2; j-- {
				acc = invIntBall256(j).Sub(acc.Mul(dBall))
			}
			ln1pU = dBall.Mul(Ball256One().Sub(dBall.Mul(acc)))
			ln1pU.Rad = satAdd64(ln1pU.Rad, 4)
		} else {
			ln1pU = ln1pReducedQ256(dBall)
		}
	} else {
		var dQ [4]uint64
		var dErr uint64
		if dExp == -256 {
			dQ = d
			dErr = x.Rad
		} else {
			dQ = [4]uint64{
				d[0] << 1,
				d[1]<<1 | d[0]>>63,
				d[2]<<1 | d[1]>>63,
				d[3]<<1 | d[2]>>63,
			}
			dErr = shlSat64(x.Rad, 1)
		}
		uQ := dQ
		uErr := dErr
		if k != 0 {
			uQ = mulQ256Short(dQ, tables.Inv1p256(k))
			uErr = satAdd64(dErr, 6)
		}
		ln1pU = ln1pReducedQ256Raw(uQ, dNeg, uErr)
	}
	if ln1pU.Rad >= wideRadThreshold256 {
		return WideBall256()
	}

	res := ln1pU
	if k != 0 {
		res = res.Add(normBall256(tables.Ln1p256(k), -256, 1, false))
	}
	if e != 0 {
		eNeg := e < 0
		var ue uint64
		if eNeg {
			ue = uint64(-e)
		} else {
			ue = uint64(e)
		}
		eLn2 := Ln2_256().MulUint64(ue)
		eLn2.Neg = eNeg
		res = res.Add(eLn2)
	}
	return res
}

func ln1pReducedQ256(u Ball256) Ball256 {
	if u.IsZero() {
		return Ball256{}
	}
	uQ, uNeg, uErr, ok := ball256ToQ256(u)
	if !ok {
		return WideBall256()
	}
	return ln1pReducedQ256Raw(uQ, uNeg, uErr)
}

func ln1pReducedQ256Raw(uQ [4]uint64, uNeg bool, uErr uint64) Ball256 {
	if uQ[3] >= (uint64(1) << 57) {
		return WideBall256()
	}
	if uQ[0]|uQ[1]|uQ[2]|uQ[3] == 0 {
		if uErr == 0 {
			return Ball256{}
		}
		return Ball256{Exp2: -256, Rad: satAdd64(shlSat64(uErr, 1), 4)}
	}
	// Branchless progressive Horner for ln(1+u) = u - u^2*(1/2 - u*(1/3 - ... - u/32)):
	uTop := uQ[3]
	u128 := [2]uint64{uQ[2], uQ[3]}
	acc64 := tables.InvInt256(32)[3]
	if !uNeg {
		for j := 31; j >= 25; j-- {
			prod, _ := bits.Mul64(acc64, uTop)
			acc64 = tables.InvInt256(j)[3] - prod
		}
		acc128 := [2]uint64{0, acc64}
		for j := 24; j >= 17; j-- {
			p := mulQ128(acc128, u128)
			cj := tables.InvInt256(j)
			lo, brw := bits.Sub64(cj[2], p[0], 0)
			acc128 = [2]uint64{lo, cj[3] - p[1] - brw}
		}
		acc := [4]uint64{0, 0, acc128[0], acc128[1]}
		for j := 16; j >= 2; j-- {
			p := mulQ256Short(acc, uQ)
			cj := tables.InvInt256(j)
			var brw uint64
			acc[0], brw = bits.Sub64(cj[0], p[0], 0)
			acc[1], brw = bits.Sub64(cj[1], p[1], brw)
			acc[2], brw = bits.Sub64(cj[2], p[2], brw)
			acc[3] = cj[3] - p[3] - brw
		}
		u2 := mulQ256Short(uQ, uQ)
		t2 := mulQ256Short(u2, acc)
		var resQ [4]uint64
		var brw uint64
		resQ[0], brw = bits.Sub64(uQ[0], t2[0], 0)
		resQ[1], brw = bits.Sub64(uQ[1], t2[1], brw)
		resQ[2], brw = bits.Sub64(uQ[2], t2[2], brw)
		resQ[3] = uQ[3] - t2[3] - brw
		return normBall256(resQ, -256, satAdd64(shlSat64(uErr, 1), 40), false)
	}
	for j := 31; j >= 25; j-- {
		prod, _ := bits.Mul64(acc64, uTop)
		acc64 = tables.InvInt256(j)[3] + prod
	}
	acc128 := [2]uint64{0, acc64}
	for j := 24; j >= 17; j-- {
		p := mulQ128(acc128, u128)
		cj := tables.InvInt256(j)
		lo, cy := bits.Add64(cj[2], p[0], 0)
		acc128 = [2]uint64{lo, cj[3] + p[1] + cy}
	}
	acc := [4]uint64{0, 0, acc128[0], acc128[1]}
	for j := 16; j >= 2; j-- {
		p := mulQ256Short(acc, uQ)
		cj := tables.InvInt256(j)
		var cy uint64
		acc[0], cy = bits.Add64(cj[0], p[0], 0)
		acc[1], cy = bits.Add64(cj[1], p[1], cy)
		acc[2], cy = bits.Add64(cj[2], p[2], cy)
		acc[3] = cj[3] + p[3] + cy
	}
	u2 := mulQ256Short(uQ, uQ)
	t2 := mulQ256Short(u2, acc)
	var resQ [4]uint64
	var cy uint64
	resQ[0], cy = bits.Add64(uQ[0], t2[0], 0)
	resQ[1], cy = bits.Add64(uQ[1], t2[1], cy)
	resQ[2], cy = bits.Add64(uQ[2], t2[2], cy)
	resQ[3] = uQ[3] + t2[3] + cy
	return normBall256(resQ, -256, satAdd64(shlSat64(uErr, 1), 40), true)
}

// Log10 returns a certified Ball256 enclosing log10(x) for x > 0.
func (x Ball256) Log10() Ball256 {
	return x.Ln().Mul(InvLn10_256())
}

// SinCos returns certified Ball256 enclosures of (sin(x), cos(x)).
func (x Ball256) SinCos() (sinB, cosB Ball256) {
	return x.sinCosSelect(true, true)
}

func (x Ball256) sinCosSelect(wantSin, wantCos bool) (sinB, cosB Ball256) {
	if x.IsZero() {
		return Ball256{}, Ball256One()
	}
	if x.Rad >= wideRadThreshold256 {
		return WideBall256(), WideBall256()
	}
	// Small argument path: |x| < 2^-20 => x^2 < 2^-40, so 6-term Ball256 Taylor
	// preserves full 256-bit relative precision (tail < 2^-310 << 2^-256).
	if x.M[3] != 0 && x.Exp2+256 < -20 {
		x2 := x.Sqr()
		one := Ball256One()
		sAcc := invFactBall256(13)
		for _, k := range [5]int{11, 9, 7, 5, 3} {
			sAcc = invFactBall256(k).Sub(x2.Mul(sAcc))
		}
		s := x.Mul(one.Sub(x2.Mul(sAcc)))
		s.Rad = satAdd64(s.Rad, 8)
		cAcc := invFactBall256(12)
		for _, k := range [5]int{10, 8, 6, 4, 2} {
			cAcc = invFactBall256(k).Sub(x2.Mul(cAcc))
		}
		c := one.Sub(x2.Mul(cAcc))
		c.Rad = satAdd64(c.Rad, 8)
		return s, c
	}

	invPi := tables.InvPi256()
	q, ok := roundToInt64Mul256(x, invPi[3], -58, 1<<52)
	if !ok {
		return WideBall256(), WideBall256()
	}
	cPi := [5]uint64{tables.PiWord(0), tables.PiWord(1), tables.PiWord(2), tables.PiWord(3), tables.PiWord(4)}
	// pi = cPi * 2^(2 - 320) = cPi * 2^-318 => pi/128 = cPi * 2^-325.
	r := subScaledConst320(x, q, cPi, -325)
	if r.Rad >= wideRadThreshold256 {
		return WideBall256(), WideBall256()
	}
	rQ, rNeg, rErr, ok := ball256ToQ256(r)
	if !ok || rQ[3] >= (uint64(1)<<58) {
		return WideBall256(), WideBall256()
	}

	r2 := mulQ256Short(rQ, rQ)
	r2_128 := [2]uint64{r2[2], r2[3]}

	// sin(r) = r - r * r^2 * (1/3! - r^2/5! + ... + r^24/27!)
	// 128-bit for 27!, 25!, 23!, 21! (128 + 21*6.34 = 261 > 256).
	c27 := tables.InvFact256(27)
	sAcc128 := [2]uint64{c27[2], c27[3]}
	for _, k := range [3]int{25, 23, 21} {
		p := mulQ128(sAcc128, r2_128)
		ck := tables.InvFact256(k)
		lo, brw := bits.Sub64(ck[2], p[0], 0)
		hi, _ := bits.Sub64(ck[3], p[1], brw)
		sAcc128 = [2]uint64{lo, hi}
	}
	sAcc := [4]uint64{0, 0, sAcc128[0], sAcc128[1]}
	for _, k := range [9]int{19, 17, 15, 13, 11, 9, 7, 5, 3} {
		p := mulQ256Short(sAcc, r2)
		ck := tables.InvFact256(k)
		var brw uint64
		sAcc[0], brw = bits.Sub64(ck[0], p[0], 0)
		sAcc[1], brw = bits.Sub64(ck[1], p[1], brw)
		sAcc[2], brw = bits.Sub64(ck[2], p[2], brw)
		sAcc[3] = ck[3] - p[3] - brw
	}
	sCorr := mulQ256Short(rQ, mulQ256Short(r2, sAcc))
	var sinR [4]uint64
	var brw uint64
	sinR[0], brw = bits.Sub64(rQ[0], sCorr[0], 0)
	sinR[1], brw = bits.Sub64(rQ[1], sCorr[1], brw)
	sinR[2], brw = bits.Sub64(rQ[2], sCorr[2], brw)
	sinR[3] = rQ[3] - sCorr[3] - brw

	// cos(r) = 1 - r^2 * (1/2! - r^2/4! + ... + r^24/26!)
	c26 := tables.InvFact256(26)
	cAcc128 := [2]uint64{c26[2], c26[3]}
	for _, k := range [2]int{24, 22} {
		p := mulQ128(cAcc128, r2_128)
		ck := tables.InvFact256(k)
		lo, brw := bits.Sub64(ck[2], p[0], 0)
		hi, _ := bits.Sub64(ck[3], p[1], brw)
		cAcc128 = [2]uint64{lo, hi}
	}
	cAcc := [4]uint64{0, 0, cAcc128[0], cAcc128[1]}
	for _, k := range [10]int{20, 18, 16, 14, 12, 10, 8, 6, 4, 2} {
		p := mulQ256Short(cAcc, r2)
		ck := tables.InvFact256(k)
		var brw uint64
		cAcc[0], brw = bits.Sub64(ck[0], p[0], 0)
		cAcc[1], brw = bits.Sub64(ck[1], p[1], brw)
		cAcc[2], brw = bits.Sub64(ck[2], p[2], brw)
		cAcc[3] = ck[3] - p[3] - brw
	}
	omc := mulQ256Short(r2, cAcc)
	omcHalf := [4]uint64{
		omc[1]<<63 | omc[0]>>1,
		omc[2]<<63 | omc[1]>>1,
		omc[3]<<63 | omc[2]>>1,
		omc[3] >> 1,
	}
	var cosR [4]uint64
	brw = 0
	cosR[0], brw = bits.Sub64(0, omcHalf[0], brw)
	cosR[1], brw = bits.Sub64(0, omcHalf[1], brw)
	cosR[2], brw = bits.Sub64(0, omcHalf[2], brw)
	cosR[3], _ = bits.Sub64(1<<63, omcHalf[3], brw)

	k := int(q & 63)
	quad := int((q >> 6) & 3)
	// Determine which of (s_raw, c_raw) are needed after quadrant rotation.
	needRawS := (wantSin && quad&1 == 0) || (wantCos && quad&1 == 1)
	needRawC := (wantCos && quad&1 == 0) || (wantSin && quad&1 == 1)

	if k == 0 {
		if needRawS {
			sinB = normBall256(sinR, -256, satAdd64(rErr, 32), rNeg)
		}
		if needRawC {
			cosB = normBall256(cosR, -255, satAdd64(shrCeil64(rErr, 1), 32), false)
		}
	} else {
		s0 := tables.SinPi128_256(k)
		c0 := tables.CosPi128_256(k)
		errQ255 := satAdd64(shrCeil64(rErr, 1), 48)
		if needRawS {
			// s0 * cosR >> 255 (Q1.255)
			p1f := mul256x256(s0, cosR)
			p1 := [4]uint64{
				p1f[4]<<1 | p1f[3]>>63,
				p1f[5]<<1 | p1f[4]>>63,
				p1f[6]<<1 | p1f[5]>>63,
				p1f[7]<<1 | p1f[6]>>63,
			}
			p2 := mulQ256Short(c0, sinR)
			sVal, sNeg, _ := addSignedQ256(p1, false, p2, rNeg)
			sinB = normBall256(sVal, -255, errQ255, sNeg)
		}
		if needRawC {
			q1f := mul256x256(c0, cosR)
			q1 := [4]uint64{
				q1f[4]<<1 | q1f[3]>>63,
				q1f[5]<<1 | q1f[4]>>63,
				q1f[6]<<1 | q1f[5]>>63,
				q1f[7]<<1 | q1f[6]>>63,
			}
			q2 := mulQ256Short(s0, sinR)
			cVal, cNeg, _ := addSignedQ256(q1, false, q2, !rNeg)
			cosB = normBall256(cVal, -255, errQ255, cNeg)
		}
	}

	switch quad {
	case 1:
		return cosB, sinB.Negate()
	case 2:
		return sinB.Negate(), cosB.Negate()
	case 3:
		return cosB.Negate(), sinB
	default:
		return sinB, cosB
	}
}

// Sin returns a certified Ball256 enclosing sin(x).
func (x Ball256) Sin() Ball256 {
	s, _ := x.sinCosSelect(true, false)
	return s
}

// Cos returns a certified Ball256 enclosing cos(x).
func (x Ball256) Cos() Ball256 {
	_, c := x.sinCosSelect(false, true)
	return c
}

// Tan returns a certified Ball256 enclosing tan(x).
func (x Ball256) Tan() Ball256 {
	s, c := x.SinCos()
	return s.Div(c)
}

// Atan returns a certified Ball256 enclosing atan(x).
func (x Ball256) Atan() Ball256 {
	if x.IsZero() {
		return Ball256{}
	}
	if x.Rad >= wideRadThreshold256 {
		return WideBall256()
	}
	neg := x.Neg
	a := x.Abs()

	// Tiny argument shortcut: |a| < 2^-86 => |a^5/5| < 2^-430 << 2^-256.
	if a.M[3] != 0 && a.Exp2+256 < -86 {
		a2 := a.Sqr()
		res := a.Mul(Ball256One().Sub(a2.Mul(invIntBall256(3))))
		res.Rad = satAdd64(res.Rad, 4)
		res.Neg = neg
		return res
	}

	// Single-division range reduction:
	// If a > 1: atan(a) = pi/2 - atan(c) - atan((1 - c*a)/(a + c)) with c = k/128 ≈ 1/a!
	one := Ball256One()
	var k int
	var u Ball256
	recip := a.Exp2 > -255 || (a.Exp2 == -255 && (a.M[3] > 1<<63 || a.M[2]|a.M[1]|a.M[0] != 0))
	if recip {
		if a.Exp2+256 >= 9 {
			k = 0
			u = one.Div(a)
		} else {
			aFloat := math.Ldexp(float64(a.M[3]), int(a.Exp2+192))
			k = int(math.Round(128.0 / aFloat))
			if k < 0 {
				k = 0
			} else if k > 128 {
				k = 128
			}
			if k == 0 {
				u = one.Div(a)
			} else {
				ca := a.MulUint64(uint64(k)).ScalePow2(-7)
				num := one.Sub(ca)
				cBall := Ball256FromUint64(uint64(k), false).ScalePow2(-7)
				den := a.Add(cBall)
				u = num.Div(den)
			}
		}
	} else {
		if a.Exp2 == -255 && a.M[3] >= 1<<63 {
			k = 128
		} else {
			aQ, _, _, ok := ball256ToQ256(a)
			if !ok {
				k = 128
			} else {
				k = int(((aQ[3] >> 56) + 1) >> 1)
			}
		}
		if k == 0 {
			u = a
		} else {
			cBall := Ball256FromUint64(uint64(k), false).ScalePow2(-7)
			num := a.Sub(cBall)
			den := one.Add(a.MulUint64(uint64(k)).ScalePow2(-7))
			u = num.Div(den)
		}
	}
	if u.Rad >= wideRadThreshold256 {
		return WideBall256()
	}

	var res Ball256
	var atanU Ball256
	if u.IsZero() {
		atanU = Ball256{}
	} else if u.M[3] != 0 && u.Exp2+256 < -86 {
		u2 := u.Sqr()
		atanU = u.Mul(one.Sub(u2.Mul(invIntBall256(3))))
		atanU.Rad = satAdd64(atanU.Rad, 4)
	} else if k == 0 && u.M[3] != 0 && u.Exp2+256 < -20 {
		u2 := u.Sqr()
		acc := invIntBall256(15)
		for _, j := range [6]int{13, 11, 9, 7, 5, 3} {
			acc = invIntBall256(j).Sub(u2.Mul(acc))
		}
		atanU = u.Mul(one.Sub(u2.Mul(acc)))
		atanU.Rad = satAdd64(atanU.Rad, 4)
	} else {
		uQ, uNeg, uErr, ok := ball256ToQ256(u)
		if !ok || uQ[3] >= (uint64(1)<<57) {
			return WideBall256()
		}
		u2 := mulQ256Short(uQ, uQ)
		u2Top := u2[3]
		acc64 := tables.InvInt256(31)[3]
		for _, j := range [3]int{29, 27, 25} {
			p64, _ := bits.Mul64(acc64, u2Top)
			acc64 = tables.InvInt256(j)[3] - p64
		}
		u2_128 := [2]uint64{u2[2], u2[3]}
		acc128 := [2]uint64{0, acc64}
		for _, j := range [4]int{23, 21, 19, 17} {
			p := mulQ128(acc128, u2_128)
			cj := tables.InvInt256(j)
			lo, brw := bits.Sub64(cj[2], p[0], 0)
			acc128 = [2]uint64{lo, cj[3] - p[1] - brw}
		}
		acc := [4]uint64{0, 0, acc128[0], acc128[1]}
		for _, j := range [7]int{15, 13, 11, 9, 7, 5, 3} {
			p := mulQ256Short(acc, u2)
			cj := tables.InvInt256(j)
			var brw uint64
			acc[0], brw = bits.Sub64(cj[0], p[0], 0)
			acc[1], brw = bits.Sub64(cj[1], p[1], brw)
			acc[2], brw = bits.Sub64(cj[2], p[2], brw)
			acc[3] = cj[3] - p[3] - brw
		}
		corr := mulQ256Short(uQ, mulQ256Short(u2, acc))
		var r [4]uint64
		var brw uint64
		r[0], brw = bits.Sub64(uQ[0], corr[0], 0)
		r[1], brw = bits.Sub64(uQ[1], corr[1], brw)
		r[2], brw = bits.Sub64(uQ[2], corr[2], brw)
		r[3] = uQ[3] - corr[3] - brw
		atanU = normBall256(r, -256, satAdd64(uErr, 40), uNeg)
	}

	if k == 0 {
		res = atanU
	} else {
		res = normBall256(tables.Atan256(k), -256, 1, false).Add(atanU)
	}
	if recip {
		res = PiHalf256().Sub(res)
	}
	res.Neg = neg
	return res
}

// Asin returns a certified Ball256 enclosing asin(x) for |x| <= 1.
func (x Ball256) Asin() Ball256 {
	if x.IsZero() {
		return Ball256{}
	}
	if x.Rad >= wideRadThreshold256 {
		return WideBall256()
	}
	neg := x.Neg
	a := x.Abs()
	one := Ball256One()
	if a.M[3] == 1<<63 && a.M[2]|a.M[1]|a.M[0] == 0 && a.Exp2 == -255 && a.Rad == 0 {
		res := PiHalf256()
		res.Neg = neg
		return res
	}
	oneMinus := one.Sub(a)
	if oneMinus.Neg || oneMinus.M[3] == 0 {
		return WideBall256()
	}
	onePlus := one.Add(a)
	rad := oneMinus.Mul(onePlus).Sqrt()
	den := one.Add(rad)
	res := a.Div(den).Atan().ScalePow2(1)
	res.Neg = neg
	return res
}

// Acos returns a certified Ball256 enclosing acos(x) for |x| <= 1.
func (x Ball256) Acos() Ball256 {
	if x.Rad >= wideRadThreshold256 {
		return WideBall256()
	}
	if x.IsZero() {
		return PiHalf256()
	}
	one := Ball256One()
	if !x.Neg && x.M[3] == 1<<63 && x.M[2]|x.M[1]|x.M[0] == 0 && x.Exp2 == -255 && x.Rad == 0 {
		return Ball256{}
	}
	if x.Neg && x.M[3] == 1<<63 && x.M[2]|x.M[1]|x.M[0] == 0 && x.Exp2 == -255 && x.Rad == 0 {
		return Pi256()
	}
	if x.Neg {
		return Pi256().Sub(x.Negate().Acos())
	}
	oneMinus := one.Sub(x)
	if oneMinus.Neg || oneMinus.M[3] == 0 {
		return WideBall256()
	}
	onePlus := one.Add(x)
	return oneMinus.Div(onePlus).Sqrt().Atan().ScalePow2(1)
}

// Atan2_256 returns a certified Ball256 enclosing atan2(y, x).
func Atan2_256(y, x Ball256) Ball256 {
	if y.Rad >= wideRadThreshold256 || x.Rad >= wideRadThreshold256 {
		return WideBall256()
	}
	if y.IsZero() {
		if x.IsZero() {
			return WideBall256()
		}
		if x.Neg {
			return Pi256()
		}
		return Ball256{}
	}
	if x.IsZero() {
		res := PiHalf256()
		res.Neg = y.Neg
		return res
	}
	ay := y.Abs()
	ax := x.Abs()
	swap := ay.Exp2 > ax.Exp2 || (ay.Exp2 == ax.Exp2 && cmp256(ay.M, ax.M) > 0)
	var t Ball256
	if !swap {
		t = ay.Div(ax).Atan()
	} else {
		t = PiHalf256().Sub(ax.Div(ay).Atan())
	}
	if x.Neg {
		t = Pi256().Sub(t)
	}
	t.Neg = y.Neg
	return t
}

// Sinh returns a certified Ball256 enclosing sinh(x).
func (x Ball256) Sinh() Ball256 {
	if x.IsZero() {
		return Ball256{}
	}
	if x.Rad >= wideRadThreshold256 {
		return WideBall256()
	}
	neg := x.Neg
	a := x.Abs()
	// For |a| <= 1/64 = 2^-6: a^2 <= 2^-12, a^29/29! < 2^-277 << 2^-256!
	if a.M[3] != 0 && a.Exp2+256 <= -6 {
		a2 := a.Sqr()
		one := Ball256One()
		acc := one
		for j := 26; j >= 2; j -= 2 {
			acc = one.Add(a2.Mul(acc).Mul(invIntBall256(j)).Mul(invIntBall256(j + 1)))
		}
		res := a.Mul(acc)
		res.Rad = satAdd64(res.Rad, 16)
		res.Neg = neg
		return res
	}
	e := a.Exp()
	if e.Rad >= wideRadThreshold256 {
		return WideBall256()
	}
	res := e.Sub(e.Inv()).ScalePow2(-1)
	res.Neg = neg
	return res
}

// Cosh returns a certified Ball256 enclosing cosh(x).
func (x Ball256) Cosh() Ball256 {
	if x.IsZero() {
		return Ball256One()
	}
	if x.Rad >= wideRadThreshold256 {
		return WideBall256()
	}
	a := x.Abs()
	if a.M[3] != 0 && a.Exp2+256 <= -6 {
		a2 := a.Sqr()
		one := Ball256One()
		acc := one
		for j := 26; j >= 4; j -= 2 {
			acc = one.Add(a2.Mul(acc).Mul(invIntBall256(j - 1)).Mul(invIntBall256(j)))
		}
		res := one.Add(a2.Mul(acc).ScalePow2(-1))
		res.Rad = satAdd64(res.Rad, 16)
		return res
	}
	e := a.Exp()
	if e.Rad >= wideRadThreshold256 {
		return WideBall256()
	}
	return e.Add(e.Inv()).ScalePow2(-1)
}

// Tanh returns a certified Ball256 enclosing tanh(x).
func (x Ball256) Tanh() Ball256 {
	if x.IsZero() {
		return Ball256{}
	}
	if x.Rad >= wideRadThreshold256 {
		return WideBall256()
	}
	neg := x.Neg
	a := x.Abs()
	if a.M[3] != 0 && a.Exp2+256 <= -6 {
		res := a.Sinh().Div(a.Cosh())
		res.Neg = neg
		return res
	}
	// If a >= 128, 2*e^(-2a) < 2^-368 << 2^-255.
	if a.M[3] != 0 && a.Exp2+256 > 7 {
		return Ball256{M: [4]uint64{^uint64(0), ^uint64(0), ^uint64(0), ^uint64(0)}, Exp2: -256, Rad: 1, Neg: neg}
	}
	e2 := a.ScalePow2(1).Exp()
	one := Ball256One()
	res := e2.Sub(one).Div(e2.Add(one))
	res.Neg = neg
	return res
}

// Asinh returns a certified Ball256 enclosing asinh(x).
func (x Ball256) Asinh() Ball256 {
	if x.IsZero() {
		return Ball256{}
	}
	if x.Rad >= wideRadThreshold256 {
		return WideBall256()
	}
	neg := x.Neg
	a := x.Abs()
	one := Ball256One()
	if a.M[3] != 0 && a.Exp2+256 <= -1 {
		den := one.Add(one.Add(a.Sqr()).Sqrt())
		res := a.Div(den).Atanh().ScalePow2(1)
		res.Neg = neg
		return res
	}
	res := a.Add(a.Sqr().Add(one).Sqrt()).Ln()
	res.Neg = neg
	return res
}

// Acosh returns a certified Ball256 enclosing acosh(x) for x >= 1.
func (x Ball256) Acosh() Ball256 {
	if x.Rad >= wideRadThreshold256 || x.Neg {
		return WideBall256()
	}
	one := Ball256One()
	if x.M[3] == 1<<63 && x.M[2]|x.M[1]|x.M[0] == 0 && x.Exp2 == -255 && x.Rad == 0 {
		return Ball256{}
	}
	d := x.Sub(one)
	if d.Neg || d.M[3] == 0 {
		return WideBall256()
	}
	return d.ScalePow2(-1).Sqrt().Asinh().ScalePow2(1)
}

// Atanh returns a certified Ball256 enclosing atanh(x) for |x| < 1.
func (x Ball256) Atanh() Ball256 {
	if x.IsZero() {
		return Ball256{}
	}
	if x.Rad >= wideRadThreshold256 {
		return WideBall256()
	}
	neg := x.Neg
	a := x.Abs()
	one := Ball256One()
	if a.Exp2 >= -255 {
		return WideBall256()
	}
	// For |a| <= 1/256 = 2^-8: a^2 <= 2^-16, a^33/33 <= 2^-269 << 2^-256!
	if a.M[3] != 0 && a.Exp2+256 <= -8 {
		a2 := a.Sqr()
		acc := invIntBall256(33)
		for j := 31; j >= 3; j -= 2 {
			acc = invIntBall256(j).Add(a2.Mul(acc))
		}
		res := a.Mul(one.Add(a2.Mul(acc)))
		res.Rad = satAdd64(res.Rad, 16)
		res.Neg = neg
		return res
	}
	num := one.Add(a)
	den := one.Sub(a)
	if den.Neg || den.M[3] == 0 {
		return WideBall256()
	}
	res := num.Div(den).Ln().ScalePow2(-1)
	res.Neg = neg
	return res
}

// Pow256 returns a certified Ball256 enclosing x^y = exp(y * ln(x)) for x > 0.
func Pow256(x, y Ball256) Ball256 {
	if x.Rad >= wideRadThreshold256 || y.Rad >= wideRadThreshold256 {
		return WideBall256()
	}
	if y.IsZero() {
		return Ball256One()
	}
	if x.Neg || x.M[3] == 0 {
		return WideBall256()
	}
	if x.M[3] == 1<<63 && x.M[2]|x.M[1]|x.M[0] == 0 && x.Exp2 == -255 && x.Rad == 0 {
		return Ball256One()
	}
	return y.Mul(x.Ln()).Exp()
}
