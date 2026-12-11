// SPDX-License-Identifier: Apache-2.0

package ball

import (
	"math"
	"math/bits"

	"github.com/0xCarbon/decimal/core/arith"
	"github.com/0xCarbon/decimal/internal/tables"
)

// mulQ128 approximates floor(a * b / 2^128) using the 3 high 64x64 products.
// Inlines cleanly into Horner loops; exact value lies in [res, res + 2] ULPs of 2^-128.
func mulQ128(a, b [2]uint64) [2]uint64 {
	h11, l11 := bits.Mul64(a[1], b[1])
	h10, _ := bits.Mul64(a[1], b[0])
	h01, _ := bits.Mul64(a[0], b[1])
	lo, c1 := bits.Add64(l11, h10, 0)
	lo, c2 := bits.Add64(lo, h01, 0)
	return [2]uint64{lo, h11 + c1 + c2}
}

// addSignedQ128 computes (a, aNeg) + (b, bNeg) in Q0.128, returning magnitude, sign, and carry out.
func addSignedQ128(a [2]uint64, aNeg bool, b [2]uint64, bNeg bool) ([2]uint64, bool, uint64) {
	if aNeg == bNeg {
		lo, c := bits.Add64(a[0], b[0], 0)
		hi, c := bits.Add64(a[1], b[1], c)
		return [2]uint64{lo, hi}, aNeg, c
	}
	if a[1] > b[1] || (a[1] == b[1] && a[0] >= b[0]) {
		lo, brw := bits.Sub64(a[0], b[0], 0)
		hi, _ := bits.Sub64(a[1], b[1], brw)
		return [2]uint64{lo, hi}, aNeg && (lo|hi != 0), 0
	}
	lo, brw := bits.Sub64(b[0], a[0], 0)
	hi, _ := bits.Sub64(b[1], a[1], brw)
	return [2]uint64{lo, hi}, bNeg, 0
}

// ball128ToQ128 converts |b| < 1 into Q0.128 (val * 2^-128) plus certified error
// bound in units of 2^-128 (rounded up). Returns ok=false if |b| >= 1 or wide.
func ball128ToQ128(b Ball128) (val [2]uint64, neg bool, errULP uint64, ok bool) {
	if b.Rad >= wideRadThreshold128 {
		return [2]uint64{}, false, math.MaxUint64, false
	}
	if b.M1 == 0 {
		if b.Rad == 0 {
			return [2]uint64{}, false, 0, true
		}
		// 0 ± b.Rad * 2^b.Exp2 in units of 2^-128 => b.Rad * 2^(b.Exp2 + 128).
		sh := b.Exp2 + 128
		if sh >= 64 {
			return [2]uint64{}, false, math.MaxUint64, false
		}
		if sh >= 0 {
			return [2]uint64{}, false, shlSat64(b.Rad, uint(sh)), true
		}
		return [2]uint64{}, false, shrCeil64(b.Rad, uint(-sh)), true
	}
	// b.Mid = M * 2^b.Exp2 with 2^127 <= M < 2^128.
	// In Q0.128, M * 2^b.Exp2 = (M >> (-128 - b.Exp2)) * 2^-128.
	// Since |b| < 1, b.Exp2 + 128 <= 0 => shift = -128 - b.Exp2 >= 0.
	if b.Exp2 > -128 {
		return [2]uint64{}, false, math.MaxUint64, false
	}
	shift := uint(-128 - b.Exp2)
	if shift >= 128 {
		// |mid| < 2^-128
		var e uint64 = 1
		if b.Rad != 0 {
			e = 2
		}
		return [2]uint64{}, b.Neg, e, true
	}
	var trunc uint64
	if shift == 0 {
		val = [2]uint64{b.M0, b.M1}
	} else if shift < 64 {
		val[1] = b.M1 >> shift
		val[0] = b.M1<<(64-shift) | b.M0>>shift
		if b.M0&((uint64(1)<<shift)-1) != 0 {
			trunc = 1
		}
	} else if shift == 64 {
		val[0] = b.M1
		if b.M0 != 0 {
			trunc = 1
		}
	} else {
		s := shift - 64
		val[0] = b.M1 >> s
		if b.M0 != 0 || b.M1&((uint64(1)<<s)-1) != 0 {
			trunc = 1
		}
	}
	errULP = satAdd64(shrCeil64(b.Rad, shift), trunc)
	return val, b.Neg, errULP, true
}

// roundToInt64Mul estimates round(x * c) as int64 where c = cTop * 2^cExp (cTop >= 2^63).
// Returns (n, ok) with ok=false if |n| >= maxAbs.
func roundToInt64Mul(x Ball128, cTop uint64, cExp int64, maxAbs int64) (int64, bool) {
	if x.M1 == 0 {
		return 0, true
	}
	// |x| * c ≈ (x.M1 * cTop) * 2^(x.Exp2 + 64 + cExp)
	hi, _ := bits.Mul64(x.M1, cTop)
	// Product is in [2^126, 2^128), weight of bit 0 of lo is 2^(x.Exp2 + 64 + cExp).
	// Weight of bit 0 of hi is 2^(x.Exp2 + 128 + cExp).
	e := x.Exp2 + 128 + cExp
	if e >= 0 {
		// Too large (|x*c| >= 2^62).
		return 0, false
	}
	// Shift right by s = -e >= 1 bits from hi:lo (with bit 0 of hi at position 64).
	// Actually integer value = (hi * 2^64 + lo) * 2^(e - 64) = hi * 2^e + lo * 2^(e-64).
	s := uint(-e) // >= 1
	var mag uint64
	if s > 64 {
		return 0, true
	}
	if s == 64 {
		// round(hi / 2^64) = hi >> 63
		mag = hi >> 63
	} else {
		// (hi >> s) + rounding bit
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

// subScaledConst192 computes r = x - n * C in 192-bit precision where
// C = (c0*2^128 + c1*2^64 + c2) * 2^cExp (big-endian words c0,c1,c2, c0 >= 2^63,
// 0 < C_true - C < 2^cExp). Returns certified Ball128 for r.
func subScaledConst192(x Ball128, n int64, c0, c1, c2 uint64, cExp int64) Ball128 {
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
	// Compute exact 256-bit product P = un * (c0:c1:c2), scaled by 2^cExp.
	// Error of n*C_true - n*C is strictly in (0, un * 2^cExp).
	h2, p0 := bits.Mul64(c2, un)
	h1, p1 := bits.Mul64(c1, un)
	h0, p2 := bits.Mul64(c0, un)
	var cy uint64
	p1, cy = bits.Add64(p1, h2, 0)
	p2, cy = bits.Add64(p2, h1, cy)
	p3 := h0 + cy

	// Normalize P (p3:p2:p1:p0) to a 192-bit value (q2:q1:q0) * 2^qExp with q2 >= 2^63.
	// Actually keep all 4 words aligned to x's exponent for exact subtraction!
	// Represent x as 192-bit (x.M1, x.M0, 0) * 2^(x.Exp2 - 64).
	// Represent P as 256-bit (p3, p2, p1, p0) * 2^cExp, with sign nNeg.
	// Notice we are computing x - (n*C), i.e. x + (-n*C), so sign of second term is !nNeg.
	// Convert P into a 192-bit Ball: find top bit of P.
	var q2, q1, q0 uint64
	var qExp int64
	var pRad uint64 // error of P in units of 2^qExp (includes un * 2^cExp + trunc)
	if p3 != 0 {
		lz := uint(bits.LeadingZeros64(p3))
		sh := 64 - lz // shift right from p3:p2:p1:p0 to 192 bits: drop sh bits
		if lz == 0 {
			q2, q1, q0 = p3, p2, p1
			qExp = cExp + 64
			pRad = shrCeil64(un, 64)
			if p0 != 0 {
				pRad = satAdd64(pRad, 1)
			}
		} else {
			q2 = p3<<lz | p2>>sh
			q1 = p2<<lz | p1>>sh
			q0 = p1<<lz | p0>>sh
			qExp = cExp + int64(sh)
			pRad = shrCeil64(un, sh)
			if p0&((uint64(1)<<sh)-1) != 0 {
				pRad = satAdd64(pRad, 1)
			}
		}
	} else {
		// p3 == 0, p2 != 0 (since c0 >= 2^63 and un >= 1).
		lz := uint(bits.LeadingZeros64(p2))
		if lz == 0 {
			q2, q1, q0 = p2, p1, p0
			qExp = cExp
			pRad = un
		} else {
			q2 = p2<<lz | p1>>(64-lz)
			q1 = p1<<lz | p0>>(64-lz)
			q0 = p0 << lz
			qExp = cExp - int64(lz)
			pRad = shlSat64(un, lz)
		}
	}

	// Now subtract 192-bit A = (x.M1, x.M0, 0) * 2^(x.Exp2 - 64) and B = (q2, q1, q0) * 2^qExp.
	// Note x has rad = x.Rad * 2^x.Exp2 = (x.Rad << 64) * 2^(x.Exp2 - 64).
	a2, a1, a0 := x.M1, x.M0, uint64(0)
	aExp := x.Exp2 - 64
	aNeg := x.Neg
	b2, b1, b0 := q2, q1, q0
	bExp := qExp
	bNeg := !nNeg // subtracting n*C

	// Order by magnitude so A >= B.
	aIsX := true
	if aExp < bExp || (aExp == bExp && (a2 < b2 || (a2 == b2 && (a1 < b1 || (a1 == b1 && a0 < b0))))) {
		a2, a1, a0, b2, b1, b0 = b2, b1, b0, a2, a1, a0
		aExp, bExp = bExp, aExp
		aNeg, bNeg = bNeg, aNeg
		aIsX = false
	}

	diff := aExp - bExp
	if diff >= 192 {
		// B is negligible (< 1 ULP of 192-bit A).
		if aIsX {
			return Ball128{M0: x.M0, M1: x.M1, Exp2: x.Exp2, Rad: satAdd64(x.Rad, 1), Neg: x.Neg}
		}
		return normBall128(a1, a2, aExp+64, satAdd64(shrCeil64(pRad, 64), 2), aNeg)
	}

	// Shift B right by diff bits (0 <= diff < 192).
	var sb2, sb1, sb0, sticky uint64
	switch {
	case diff == 0:
		sb2, sb1, sb0 = b2, b1, b0
	case diff < 64:
		s := uint(diff)
		sb2 = b2 >> s
		sb1 = b2<<(64-s) | b1>>s
		sb0 = b1<<(64-s) | b0>>s
		if b0&((uint64(1)<<s)-1) != 0 {
			sticky = 1
		}
	case diff == 64:
		sb1, sb0 = b2, b1
		if b0 != 0 {
			sticky = 1
		}
	case diff < 128:
		s := uint(diff - 64)
		sb1 = b2 >> s
		sb0 = b2<<(64-s) | b1>>s
		if b0 != 0 || b1&((uint64(1)<<s)-1) != 0 {
			sticky = 1
		}
	case diff == 128:
		sb0 = b2
		if b0|b1 != 0 {
			sticky = 1
		}
	default: // 129..191
		s := uint(diff - 128)
		sb0 = b2 >> s
		if b0|b1 != 0 || b2&((uint64(1)<<s)-1) != 0 {
			sticky = 1
		}
	}

	// Compute 192-bit result (r2, r1, r0) at exponent aExp.
	var r2, r1, r0 uint64
	var rExp int64 = aExp
	if aNeg == bNeg {
		var c uint64
		r0, c = bits.Add64(a0, sb0, 0)
		r1, c = bits.Add64(a1, sb1, c)
		r2, c = bits.Add64(a2, sb2, c)
		if c != 0 {
			if r0&1 != 0 {
				sticky = 1
			}
			r0 = r1<<63 | r0>>1
			r1 = r2<<63 | r1>>1
			r2 = (1 << 63) | r2>>1
			rExp++
		}
	} else {
		var brw uint64
		r0, brw = bits.Sub64(a0, sb0, 0)
		r1, brw = bits.Sub64(a1, sb1, brw)
		r2, _ = bits.Sub64(a2, sb2, brw)
	}

	// Normalize 192-bit (r2, r1, r0) into Ball128 (top 128 bits) and convert ALL errors
	// (x.Rad * 2^x.Exp2, pRad * 2^qExp, sticky * 2^aExp, plus truncation) into units of outExp!
	var m1, m0 uint64
	var outExp int64
	var trunc uint64
	switch {
	case r2 != 0:
		lz := uint(bits.LeadingZeros64(r2))
		if lz == 0 {
			m1, m0 = r2, r1
			outExp = rExp + 64
			if r0 != 0 {
				trunc = 1
			}
		} else {
			s := 64 - lz
			m1 = r2<<lz | r1>>s
			m0 = r1<<lz | r0>>s
			outExp = rExp + int64(s)
			if r0&((uint64(1)<<s)-1) != 0 {
				trunc = 1
			}
		}
	case r1 != 0:
		lz := uint(bits.LeadingZeros64(r1))
		if lz == 0 {
			m1, m0 = r1, r0
			outExp = rExp
		} else {
			m1 = r1<<lz | r0>>(64-lz)
			m0 = r0 << lz
			outExp = rExp - int64(lz)
		}
	case r0 != 0:
		lz := uint(bits.LeadingZeros64(r0))
		m1 = r0 << lz
		m0 = 0
		outExp = rExp - 64 - int64(lz)
	default:
		// Exact cancellation of midpoints! Put zero-midpoint ball at aExp + 64.
		outExp = aExp
	}

	// Helper to convert (val * 2^vExp) into units of 2^outExp (rounded up).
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
	if rad >= wideRadThreshold128 && m1 != 0 {
		// Cancellation reached the input error floor (e.g. x ≈ n*ln2/64 in Pow(2, 0.5)):
		// fold |r_mid| into a tight zero-midpoint ball at floorExp = max(x.Exp2, qExp)
		// instead of overflowing Rad by left-shifting tiny noise!
		floorExp := aExp
		if x.Rad != 0 && x.Exp2 > floorExp {
			floorExp = x.Exp2
		}
		if pRad != 0 && qExp > floorExp {
			floorExp = qExp
		}
		// |r_mid| < 2^(outExp + 128); in units of 2^floorExp that is 2^(outExp + 128 - floorExp).
		midBits := outExp + 128 - floorExp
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
			if rFloor < wideRadThreshold128 {
				return Ball128{Exp2: floorExp, Rad: rFloor}
			}
		}
	}
	if m1 == 0 && m0 == 0 {
		if rad == 0 {
			return Ball128{}
		}
		return Ball128{Exp2: outExp, Rad: rad}
	}
	return Ball128{M0: m0, M1: m1, Exp2: outExp, Rad: rad, Neg: aNeg}
}

// Exp returns a certified Ball128 enclosing exp(x).
// Uses Tang's 64-entry 2^(k/64) table + 192-bit range reduction + fixed-point Horner.
func (x Ball128) Exp() Ball128 {
	if x.IsZero() {
		return Ball128One()
	}
	if x.Rad >= wideRadThreshold128 {
		return WideBall128()
	}
	// Check if |x| is tiny (< 2^-127): exp(x) ≈ 1 + x.
	if x.M1 != 0 && x.Exp2+128 < -128 {
		// |x| < 2^-128 => |exp(x) - 1| < 2 * 2^-128 = 1 ULP of Q1.127!
		// Wait: if x is nonzero and tiny, 1 ± 2 ULP encloses exp(x), which straddles 1
		// (properly escalating to Tier-2 / analytic tiny filter if needed).
		return Ball128{M1: 1 << 63, Exp2: -127, Rad: 2}
	}

	// Range reduction: n = round(x * 64 / ln2), |n| <= 2^38 (covers |x| up to ~3e9).
	invLn2 := tables.InvLn2_256()
	// 64 / ln2 has top word invLn2[3] with exp = -255 + 192 + 6 = -57.
	n, ok := roundToInt64Mul(x, invLn2[3], -57, 1<<38)
	if !ok {
		return WideBall128()
	}

	// Compute r = x - n * (ln2 / 64) in 192-bit precision.
	// ln2 = (Ln2Word(0):Ln2Word(1):Ln2Word(2)) * 2^-192, so ln2/64 has exp = -198.
	r := subScaledConst192(x, n, tables.Ln2Word(0), tables.Ln2Word(1), tables.Ln2Word(2), -198)
	if r.Rad >= wideRadThreshold128 {
		return WideBall128()
	}
	// Convert r to Q0.128. Must satisfy |r| < 2^-7 (true |r| <= ln2/128 < 0.00542 < 2^-7.5).
	rQ, rNeg, rErr, ok := ball128ToQ128(r)
	if !ok || rQ[1] >= (uint64(1)<<57) {
		return WideBall128()
	}

	// Evaluate P(r) - 1 = r + r^2/2! + ... + r^12/12! in Q0.128 via branchless Horner.
	// Since |r| < 2^-7, c = 1/k! >> |r * acc| at every step, so acc is always positive!
	rTop := rQ[1]
	acc64 := tables.InvFact256(12)[3]
	if !rNeg {
		for k := 11; k >= 9; k-- {
			prod, _ := bits.Mul64(acc64, rTop)
			acc64 = tables.InvFact256(k)[3] + prod
		}
		acc := [2]uint64{0, acc64}
		for k := 8; k >= 2; k-- {
			p := mulQ128(acc, rQ)
			c4 := tables.InvFact256(k)
			lo, cy := bits.Add64(c4[2], p[0], 0)
			hi := c4[3] + p[1] + cy
			acc = [2]uint64{lo, hi}
		}
		t2 := mulQ128(mulQ128(acc, rQ), rQ)
		lo, cy := bits.Add64(rQ[0], t2[0], 0)
		hi := rQ[1] + t2[1] + cy
		delta := [2]uint64{lo, hi}
		eM0 := delta[1]<<63 | delta[0]>>1
		eM1 := (1 << 63) | (delta[1] >> 1)
		erBall := Ball128{M0: eM0, M1: eM1, Exp2: -127, Rad: satAdd64(shlSat64(rErr, 1), 16)}
		k := int(n & 63)
		m := n >> 6
		if k != 0 {
			t := tables.Exp2_128(k)
			erBall = erBall.Mul(Ball128{M0: t[0], M1: t[1], Exp2: -127, Rad: 1})
		}
		erBall.Exp2 += m
		return erBall
	}
	for k := 11; k >= 9; k-- {
		prod, _ := bits.Mul64(acc64, rTop)
		acc64 = tables.InvFact256(k)[3] - prod
	}
	acc := [2]uint64{0, acc64}
	for k := 8; k >= 2; k-- {
		p := mulQ128(acc, rQ)
		c4 := tables.InvFact256(k)
		lo, brw := bits.Sub64(c4[2], p[0], 0)
		hi := c4[3] - p[1] - brw
		acc = [2]uint64{lo, hi}
	}
	// r < 0: r + r^2 * acc = -( |r| - r^2 * acc )
	t2 := mulQ128(mulQ128(acc, rQ), rQ)
	lo, brw := bits.Sub64(rQ[0], t2[0], 0)
	hi := rQ[1] - t2[1] - brw
	dHalf0 := hi<<63 | lo>>1
	dHalf1 := hi >> 1
	eM0, brw := bits.Sub64(0, dHalf0, 0)
	eM1, _ := bits.Sub64(1<<63, dHalf1, brw)
	var eExp int64 = -127
	if eM1>>63 == 0 {
		eM1 = eM1<<1 | eM0>>63
		eM0 <<= 1
		eExp = -128
	}
	erBall := Ball128{M0: eM0, M1: eM1, Exp2: eExp, Rad: satAdd64(shlSat64(rErr, 1), 16)}

	// Multiply by 2^(k/64) and scale by 2^m where n = 64*m + k, 0 <= k < 64.
	k := int(n & 63)
	m := n >> 6
	if k != 0 {
		t := tables.Exp2_128(k)
		tBall := Ball128{M0: t[0], M1: t[1], Exp2: -127, Rad: 1}
		erBall = erBall.Mul(tBall)
	}
	erBall.Exp2 += m
	return erBall
}

// Ln returns a certified Ball128 enclosing ln(x) for x > 0.
// Uses 129-entry ln(1+k/128) & 1/(1+k/128) tables + fixed-point Horner.
func (x Ball128) Ln() Ball128 {
	if x.Rad >= wideRadThreshold128 || x.Neg || x.M1 == 0 {
		return WideBall128()
	}
	// Exact 1 check: M1 == 1<<63, M0 == 0, Exp == -127, Rad == 0.
	if x.M1 == 1<<63 && x.M0 == 0 && x.Exp2 == -127 && x.Rad == 0 {
		return Ball128{}
	}
	// Normalize x = m * 2^e with m in [1, 2) represented in Q1.127 (x.M1:x.M0 * 2^-127).
	// So e = x.Exp2 + 127.
	e := x.Exp2 + 127
	// Choose k = round((m - 1) * 128) in [0, 128].
	// m - 1 in Q0.127 is (x.M1 & ^(1<<63), x.M0).
	// Top 7 bits of fractional part are bits 62..56 of x.M1; rounding bit is bit 55.
	fracHi := x.M1 & ((1 << 63) - 1)
	k := int((fracHi + (1 << 55)) >> 56) // 0..128

	// Compute d = m - (1 + k/128), shifting k == 128 to (e+1, k=0) so x ≈ 1 from below has zero cancellation.
	var d0, d1 uint64
	var dNeg bool
	var dExp int64 = -127
	if k == 128 {
		e++
		k = 0
		var brw uint64
		d0, brw = bits.Sub64(0, x.M0, 0)
		d1, _ = bits.Sub64(0, x.M1, brw)
		dNeg = true
		dExp = -128
	} else {
		c1 := (uint64(1) << 63) | (uint64(k) << 56)
		if x.M1 >= c1 {
			d0 = x.M0
			d1 = x.M1 - c1
		} else {
			var brw uint64
			d0, brw = bits.Sub64(0, x.M0, 0)
			d1, _ = bits.Sub64(c1, x.M1, brw)
			dNeg = true
		}
	}

	var ln1pU Ball128
	if e == 0 && k == 0 {
		// x ≈ 1: normalize d as floating Ball128 to preserve full relative precision.
		dBall := normBall128(d0, d1, dExp, x.Rad, dNeg)
		if dBall.Rad >= wideRadThreshold128 {
			return WideBall128()
		}
		if dBall.M1 != 0 && dBall.Exp2+128 < -16 {
			ln1pU = ln1pSmallBall128(dBall)
		} else {
			ln1pU = ln1pReducedQ128(dBall)
		}
	} else {
		// |ln(x)| >= 2^-7: stay directly in fixed-point Q0.128 (zero normalization shift,
		// so tiny d like Ln(0.5) never overflows uint64 Rad!).
		var dQ [2]uint64
		var dErr uint64
		if dExp == -128 {
			dQ = [2]uint64{d0, d1}
			dErr = x.Rad
		} else {
			// d in Q1.127 with |d| <= 1/256 -> shift left by 1 into exact Q0.128.
			dQ = [2]uint64{d0 << 1, d1<<1 | d0>>63}
			dErr = shlSat64(x.Rad, 1)
		}
		uQ := dQ
		uErr := dErr
		if k != 0 {
			uQ = mulQ128(dQ, tables.Inv1p128(k))
			uErr = satAdd64(dErr, 2)
		}
		ln1pU = ln1pReducedQ128Raw(uQ, dNeg, uErr)
	}
	if ln1pU.Rad >= wideRadThreshold128 {
		return WideBall128()
	}

	// Sum: ln(x) = e*ln2 + ln(1+k/128) + ln(1+u).
	res := ln1pU
	if k != 0 {
		t := tables.Ln1p128(k)
		res = res.Add(normBall128(t[0], t[1], -128, 1, false))
	}
	if e != 0 {
		// e * ln2 using 128-bit ln2.
		eNeg := e < 0
		var ue uint64
		if eNeg {
			ue = uint64(-e)
		} else {
			ue = uint64(e)
		}
		eLn2 := Ln2_128().MulUint64(ue)
		eLn2.Neg = eNeg
		res = res.Add(eLn2)
	}
	return res
}

// ln1pSmallBall128 evaluates ln(1+u) for |u| < 2^-16 preserving full relative precision.
func ln1pSmallBall128(u Ball128) Ball128 {
	// Evaluate 1 - u/2 + u^2/3 - ... + u^8/9 via Horner in Ball128, then multiply by u.
	// Since |u| < 2^-16, |u|^9/10 < 2^-147 << 2^-128!
	acc := invIntBall128(9)
	for j := 8; j >= 2; j-- {
		prod := acc.Mul(u)
		prod = prod.Negate()
		acc = invIntBall128(j).Add(prod)
	}
	// acc = 1/2 - u/3 + ...
	res := u.Mul(Ball128One().Sub(u.Mul(acc)))
	res.Rad = satAdd64(res.Rad, 2) // tail < 2^-147
	return res
}

func invIntBall128(k int) Ball128 {
	c := tables.InvInt256(k)
	return normBall128(c[2], c[3], -128, 1, false)
}

// ln1pReducedQ128 evaluates ln(1+u) for |u| <= 2^-8 in Q0.128 via progressive Horner.
func ln1pReducedQ128(u Ball128) Ball128 {
	if u.IsZero() {
		return Ball128{}
	}
	uQ, uNeg, uErr, ok := ball128ToQ128(u)
	if !ok {
		return WideBall128()
	}
	return ln1pReducedQ128Raw(uQ, uNeg, uErr)
}

func ln1pReducedQ128Raw(uQ [2]uint64, uNeg bool, uErr uint64) Ball128 {
	if uQ[1] >= (uint64(1) << 57) {
		return WideBall128()
	}
	if uQ[0]|uQ[1] == 0 {
		if uErr == 0 {
			return Ball128{}
		}
		return Ball128{Exp2: -128, Rad: satAdd64(shlSat64(uErr, 1), 2)}
	}
	// ln(1+u) = u - u^2*(1/2 - u*(1/3 - ... - u/16)) via branchless Horner (acc > 0 always!).
	uTop := uQ[1]
	acc64 := tables.InvInt256(16)[3]
	var acc [2]uint64
	if !uNeg {
		for j := 15; j >= 10; j-- {
			prod, _ := bits.Mul64(acc64, uTop)
			acc64 = tables.InvInt256(j)[3] - prod
		}
		acc = [2]uint64{0, acc64}
		for j := 9; j >= 2; j-- {
			p := mulQ128(acc, uQ)
			c4 := tables.InvInt256(j)
			lo, brw := bits.Sub64(c4[2], p[0], 0)
			hi := c4[3] - p[1] - brw
			acc = [2]uint64{lo, hi}
		}
		u2 := mulQ128(uQ, uQ)
		t2 := mulQ128(u2, acc)
		lo, brw := bits.Sub64(uQ[0], t2[0], 0)
		hi := uQ[1] - t2[1] - brw
		return normBall128(lo, hi, -128, satAdd64(shlSat64(uErr, 1), 16), false)
	}
	for j := 15; j >= 10; j-- {
		prod, _ := bits.Mul64(acc64, uTop)
		acc64 = tables.InvInt256(j)[3] + prod
	}
	acc = [2]uint64{0, acc64}
	for j := 9; j >= 2; j-- {
		p := mulQ128(acc, uQ)
		c4 := tables.InvInt256(j)
		lo, cy := bits.Add64(c4[2], p[0], 0)
		hi := c4[3] + p[1] + cy
		acc = [2]uint64{lo, hi}
	}
	u2 := mulQ128(uQ, uQ)
	t2 := mulQ128(u2, acc)
	lo, cy := bits.Add64(uQ[0], t2[0], 0)
	hi := uQ[1] + t2[1] + cy
	return normBall128(lo, hi, -128, satAdd64(shlSat64(uErr, 1), 16), true)
}

// Log10 returns a certified Ball128 enclosing log10(x) for x > 0.
func (x Ball128) Log10() Ball128 {
	return x.Ln().Mul(InvLn10_128())
}

// SinCos returns certified Ball128 enclosures of (sin(x), cos(x)).
// Uses 65-entry sin/cos(k*pi/128) tables + 192-bit pi range reduction + fixed-point Horner.
func (x Ball128) SinCos() (sinB, cosB Ball128) {
	if x.IsZero() {
		return Ball128{}, Ball128One()
	}
	if x.Rad >= wideRadThreshold128 {
		return WideBall128(), WideBall128()
	}
	// Small argument path: |x| < 2^-16 => x^2 < 2^-32, so 4-term Ball128 Taylor
	// preserves full 128-bit relative precision (tail < 2^-155 << 2^-128).
	if x.M1 != 0 && x.Exp2+128 < -16 {
		x2 := x.Sqr()
		one := Ball128One()
		// sin(x) = x * (1 - x^2*(1/3! - x^2*(1/5! - x^2*(1/7! - x^2/9!))))
		sAcc := invFactBall128(9)
		for _, k := range [3]int{7, 5, 3} {
			sAcc = invFactBall128(k).Sub(x2.Mul(sAcc))
		}
		s := x.Mul(one.Sub(x2.Mul(sAcc)))
		s.Rad = satAdd64(s.Rad, 4)
		// cos(x) = 1 - x^2*(1/2! - x^2*(1/4! - x^2*(1/6! - x^2/8!)))
		cAcc := invFactBall128(8)
		for _, k := range [3]int{6, 4, 2} {
			cAcc = invFactBall128(k).Sub(x2.Mul(cAcc))
		}
		c := one.Sub(x2.Mul(cAcc))
		c.Rad = satAdd64(c.Rad, 4)
		return s, c
	}

	// Range reduction: q = round(x * 128 / pi), |q| <= 2^32.
	// 128 / pi has top word InvPi256()[3] with exp = -257 + 192 + 7 = -58.
	invPi := tables.InvPi256()
	q, ok := roundToInt64Mul(x, invPi[3], -58, 1<<32)
	if !ok {
		return WideBall128(), WideBall128()
	}

	// r = x - q * (pi / 128) in 192-bit precision.
	// pi = (PiWord(0):PiWord(1):PiWord(2)) * 2^(2 - 192) = 2^-190, so pi/128 has exp = -197.
	r := subScaledConst192(x, q, tables.PiWord(0), tables.PiWord(1), tables.PiWord(2), -197)
	if r.Rad >= wideRadThreshold128 {
		return WideBall128(), WideBall128()
	}
	rQ, rNeg, rErr, ok := ball128ToQ128(r)
	// |r| <= pi/256 ≈ 0.012272 < 2^-6.34; check rQ[1] < 2^58 (1/64 = 0.015625).
	if !ok || rQ[1] >= (uint64(1)<<58) {
		return WideBall128(), WideBall128()
	}

	// Compute r^2 in Q0.128 (r2 <= 2^-12.68).
	r2 := mulQ128(rQ, rQ)
	r2Top := r2[1]

	// Evaluate sin(r) = r * (1 - r^2/3! + r^4/5! - ... + r^12/13! - r^14/15!)
	// Tail: |r|^17/17! < 2^-107 / 3.55e14 < 2^-155 << 2^-128!
	// Even |r|^15/15! < 2^-135 << 2^-128!
	// 64-bit for 15!, 13!, 11! (contribution <= 2^-64 * r^10 < 2^-127.4):
	// Actually do 64-bit for 15!, 13! (error * r^12 < 2^-140), 128-bit for 11!, 9!, 7!, 5!, 3!.
	sAcc64 := tables.InvFact256(15)[3]
	prod64, _ := bits.Mul64(sAcc64, r2Top)
	sAcc64 = tables.InvFact256(13)[3] - prod64
	sAcc := [2]uint64{0, sAcc64}
	for _, k := range [5]int{11, 9, 7, 5, 3} {
		p := mulQ128(sAcc, r2)
		c4 := tables.InvFact256(k)
		c := [2]uint64{c4[2], c4[3]}
		// Alternating: c - p (always positive since c >> p).
		lo, brw := bits.Sub64(c[0], p[0], 0)
		hi, _ := bits.Sub64(c[1], p[1], brw)
		sAcc = [2]uint64{lo, hi}
	}
	// sin(r) = r - r * (r^2 * sAcc) in Q0.128.
	sCorr := mulQ128(rQ, mulQ128(r2, sAcc))
	sr0, brw := bits.Sub64(rQ[0], sCorr[0], 0)
	sr1, _ := bits.Sub64(rQ[1], sCorr[1], brw)
	sinR := [2]uint64{sr0, sr1} // magnitude in Q0.128, sign = rNeg

	// Evaluate cos(r) = 1 - r^2 * (1/2! - r^2/4! + ... - r^12/14!)
	// Tail: |r|^16/16! < 2^-145 << 2^-128!
	cAcc64 := tables.InvFact256(14)[3]
	prod64, _ = bits.Mul64(cAcc64, r2Top)
	cAcc64 = tables.InvFact256(12)[3] - prod64
	cAcc := [2]uint64{0, cAcc64}
	for _, k := range [5]int{10, 8, 6, 4, 2} {
		p := mulQ128(cAcc, r2)
		c4 := tables.InvFact256(k)
		c := [2]uint64{c4[2], c4[3]}
		lo, brw := bits.Sub64(c[0], p[0], 0)
		hi, _ := bits.Sub64(c[1], p[1], brw)
		cAcc = [2]uint64{lo, hi}
	}
	// 1 - cos(r) = r^2 * cAcc in Q0.128.
	oneMinusCosR := mulQ128(r2, cAcc)
	// cos(r) in Q1.127 = (1<<127) - (oneMinusCosR >> 1).
	omcHalf0 := oneMinusCosR[1]<<63 | oneMinusCosR[0]>>1
	omcHalf1 := oneMinusCosR[1] >> 1
	cr0, brw := bits.Sub64(0, omcHalf0, 0)
	cr1, _ := bits.Sub64(1<<63, omcHalf1, brw)
	cosR := [2]uint64{cr0, cr1} // Q1.127, always positive

	// Decompose q into quadrant (0..3) and table index k (0..63):
	// q = 64 * quad + k with 0 <= k < 64.
	k := int(q & 63)
	quad := int((q >> 6) & 3)

	// Combine using angle addition in Q1.127:
	//   s = s0 * cos(r) + c0 * sin(r)
	//   c = c0 * cos(r) - s0 * sin(r)
	// Note s0, c0, cosR are Q1.127 (weight 2^-127), sinR is Q0.128 (weight 2^-128).
	// s0 * cosR >> 127 gives Q1.127; c0 * sinR >> 128 gives Q1.127!
	var sVal, cVal [2]uint64
	var sNeg, cNeg bool
	if k == 0 {
		// s0 = 0, c0 = 1: s = sin(r) (convert Q0.128 -> Q1.127 by >>1), c = cos(r).
		// Wait: keeping sin(r) directly at full Q0.128 precision avoids losing 1 bit when k == 0!
		sinB = normBall128(sinR[0], sinR[1], -128, satAdd64(rErr, 8), rNeg)
		cosB = normBall128(cosR[0], cosR[1], -127, satAdd64(shrCeil64(rErr, 1), 8), false)
	} else {
		s0 := tables.SinPi128_128(k)
		c0 := tables.CosPi128_128(k)
		// p1 = s0 * cosR >> 127 (Q1.127)
		p1f := arith.Mul128(arith.Uint128{Lo: s0[0], Hi: s0[1]}, arith.Uint128{Lo: cosR[0], Hi: cosR[1]})
		p1 := [2]uint64{p1f[2]<<1 | p1f[1]>>63, p1f[3]<<1 | p1f[2]>>63}
		// p2 = c0 * sinR >> 128 (Q1.127), sign = rNeg
		p2 := mulQ128(c0, sinR)
		sVal, sNeg, _ = addSignedQ128(p1, false, p2, rNeg)

		// q1 = c0 * cosR >> 127 (Q1.127)
		q1f := arith.Mul128(arith.Uint128{Lo: c0[0], Hi: c0[1]}, arith.Uint128{Lo: cosR[0], Hi: cosR[1]})
		q1 := [2]uint64{q1f[2]<<1 | q1f[1]>>63, q1f[3]<<1 | q1f[2]>>63}
		// q2 = s0 * sinR >> 128 (Q1.127), subtracted => sign = !rNeg
		q2 := mulQ128(s0, sinR)
		cVal, cNeg, _ = addSignedQ128(q1, false, q2, !rNeg)

		// Error in Q1.127: derivative <= 1 => rErr/2 (rounded up) + 12 ULP for tables/muls/poly.
		errQ127 := satAdd64(shrCeil64(rErr, 1), 12)
		sinB = normBall128(sVal[0], sVal[1], -127, errQ127, sNeg)
		cosB = normBall128(cVal[0], cVal[1], -127, errQ127, cNeg)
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

// Sin returns a certified Ball128 enclosing sin(x).
func (x Ball128) Sin() Ball128 {
	s, _ := x.SinCos()
	return s
}

// Cos returns a certified Ball128 enclosing cos(x).
func (x Ball128) Cos() Ball128 {
	_, c := x.SinCos()
	return c
}

// Tan returns a certified Ball128 enclosing tan(x).
func (x Ball128) Tan() Ball128 {
	s, c := x.SinCos()
	return s.Div(c)
}

// Atan returns a certified Ball128 enclosing atan(x).
// Uses 129-entry atan(k/128) table + u = (t - k/128)/(1 + t*k/128) + fixed-point Horner.
func (x Ball128) Atan() Ball128 {
	if x.IsZero() {
		return Ball128{}
	}
	if x.Rad >= wideRadThreshold128 {
		return WideBall128()
	}
	neg := x.Neg
	a := x.Abs()

	// Tiny argument shortcut: |a| < 2^-44 => atan(a) = a * (1 - a^2/3 + a^4/5 - ...).
	if a.M1 != 0 && a.Exp2+128 < -44 {
		a2 := a.Sqr()
		res := a.Mul(Ball128One().Sub(a2.Mul(invIntBall128(3))))
		res.Rad = satAdd64(res.Rad, 2)
		res.Neg = neg
		return res
	}

	// Range reduction:
	// - If a > 1: atan(a) = pi/2 - atan(c) - atan((1 - c*a)/(a + c)) with c = k/128 ≈ 1/a!
	//   Eliminates the extra 128-bit reciprocal division completely!
	// - If 0 < a <= 1: atan(a) = atan(c) + atan((a - c)/(1 + c*a)) with c = k/128 ≈ a.
	one := Ball128One()
	var k int
	var u Ball128
	recip := a.Exp2 > -127 || (a.Exp2 == -127 && (a.M1 > 1<<63 || a.M0 > 0))
	if recip {
		// Estimate k = round(128 / a) in [0, 128] using a single 64-bit hardware division!
		// a = M1 * 2^(a.Exp2 + 64) with M1 >= 2^63.
		// 128 / a ≈ 2^(7 - a.Exp2 - 64) / M1.
		// If a >= 256 (a.Exp2 + 128 >= 9), 128/a <= 0.5 => k = 0, u = 1/a!
		if a.Exp2+128 >= 9 {
			k = 0
			u = one.Div(a)
		} else {
			// a in (1, 256): a.Exp2 + 128 in [1, 8].
			// Compute round(128 / a) via float64 (only selects table index k; identity is exact for any k!).
			aFloat := math.Ldexp(float64(a.M1), int(a.Exp2+64))
			k = int(math.Round(128.0 / aFloat))
			if k < 0 {
				k = 0
			} else if k > 128 {
				k = 128
			}
			if k == 0 {
				u = one.Div(a)
			} else {
				// u = (1 - (k/128)*a) / (a + k/128)
				ca := a.MulUint64(uint64(k)).ScalePow2(-7)
				num := one.Sub(ca)
				cBall := Ball128FromUint64(uint64(k), false).ScalePow2(-7)
				den := a.Add(cBall)
				u = num.Div(den)
			}
		}
	} else {
		if a.Exp2 == -127 && a.M1 >= 1<<63 {
			k = 128
		} else {
			aQ, _, _, ok := ball128ToQ128(a)
			if !ok {
				k = 128
			} else {
				k = int(((aQ[1] >> 56) + 1) >> 1)
			}
		}
		if k == 0 {
			u = a
		} else {
			cBall := Ball128FromUint64(uint64(k), false).ScalePow2(-7)
			num := a.Sub(cBall)
			den := one.Add(a.MulUint64(uint64(k)).ScalePow2(-7))
			u = num.Div(den)
		}
	}
	if u.Rad >= wideRadThreshold128 {
		return WideBall128()
	}

	var res Ball128
	var atanU Ball128
	if u.IsZero() {
		atanU = Ball128{}
	} else if u.M1 != 0 && u.Exp2+128 < -44 {
		u2 := u.Sqr()
		atanU = u.Mul(one.Sub(u2.Mul(invIntBall128(3))))
		atanU.Rad = satAdd64(atanU.Rad, 2)
	} else if k == 0 && u.M1 != 0 && u.Exp2+128 < -16 {
		u2 := u.Sqr()
		acc := invIntBall128(11)
		for _, j := range [4]int{9, 7, 5, 3} {
			acc = invIntBall128(j).Sub(u2.Mul(acc))
		}
		atanU = u.Mul(one.Sub(u2.Mul(acc)))
		atanU.Rad = satAdd64(atanU.Rad, 2)
	} else {
		uQ, uNeg, uErr, ok := ball128ToQ128(u)
		if !ok || uQ[1] >= (uint64(1)<<57) {
			return WideBall128()
		}
		u2 := mulQ128(uQ, uQ)
		u2Top := u2[1]
		acc64 := tables.InvInt256(15)[3]
		p64, _ := bits.Mul64(acc64, u2Top)
		acc64 = tables.InvInt256(13)[3] - p64
		p64, _ = bits.Mul64(acc64, u2Top)
		acc64 = tables.InvInt256(11)[3] - p64
		acc := [2]uint64{0, acc64}
		for _, j := range [4]int{9, 7, 5, 3} {
			p := mulQ128(acc, u2)
			c4 := tables.InvInt256(j)
			lo, brw := bits.Sub64(c4[2], p[0], 0)
			hi := c4[3] - p[1] - brw
			acc = [2]uint64{lo, hi}
		}
		corr := mulQ128(uQ, mulQ128(u2, acc))
		r0, brw := bits.Sub64(uQ[0], corr[0], 0)
		r1 := uQ[1] - corr[1] - brw
		atanU = normBall128(r0, r1, -128, satAdd64(uErr, 16), uNeg)
	}

	if k == 0 {
		res = atanU
	} else {
		t := tables.Atan128(k)
		res = normBall128(t[0], t[1], -128, 1, false).Add(atanU)
	}
	if recip {
		res = PiHalf128().Sub(res)
	}
	res.Neg = neg
	return res
}

// Asin returns a certified Ball128 enclosing asin(x) for |x| <= 1.
func (x Ball128) Asin() Ball128 {
	if x.IsZero() {
		return Ball128{}
	}
	if x.Rad >= wideRadThreshold128 {
		return WideBall128()
	}
	neg := x.Neg
	a := x.Abs()
	one := Ball128One()
	// Exact |x| == 1 -> ±pi/2.
	if a.M1 == 1<<63 && a.M0 == 0 && a.Exp2 == -127 && a.Rad == 0 {
		res := PiHalf128()
		res.Neg = neg
		return res
	}
	// asin(a) = 2 * atan(a / (1 + sqrt((1 - a)*(1 + a))))
	oneMinus := one.Sub(a)
	if oneMinus.Neg || oneMinus.M1 == 0 {
		return WideBall128()
	}
	onePlus := one.Add(a)
	rad := oneMinus.Mul(onePlus).Sqrt()
	den := one.Add(rad)
	res := a.Div(den).Atan().ScalePow2(1)
	res.Neg = neg
	return res
}

// Acos returns a certified Ball128 enclosing acos(x) for |x| <= 1.
func (x Ball128) Acos() Ball128 {
	if x.Rad >= wideRadThreshold128 {
		return WideBall128()
	}
	if x.IsZero() {
		return PiHalf128()
	}
	one := Ball128One()
	if !x.Neg && x.M1 == 1<<63 && x.M0 == 0 && x.Exp2 == -127 && x.Rad == 0 {
		return Ball128{}
	}
	if x.Neg && x.M1 == 1<<63 && x.M0 == 0 && x.Exp2 == -127 && x.Rad == 0 {
		return Pi128()
	}
	if x.Neg {
		return Pi128().Sub(x.Negate().Acos())
	}
	// x > 0: acos(x) = 2 * atan(sqrt((1 - x)/(1 + x)))
	oneMinus := one.Sub(x)
	if oneMinus.Neg || oneMinus.M1 == 0 {
		return WideBall128()
	}
	onePlus := one.Add(x)
	return oneMinus.Div(onePlus).Sqrt().Atan().ScalePow2(1)
}

// Atan2 returns a certified Ball128 enclosing atan2(y, x).
func Atan2_128(y, x Ball128) Ball128 {
	if y.Rad >= wideRadThreshold128 || x.Rad >= wideRadThreshold128 {
		return WideBall128()
	}
	if y.IsZero() {
		if x.IsZero() {
			return WideBall128()
		}
		if x.Neg {
			return Pi128()
		}
		return Ball128{}
	}
	if x.IsZero() {
		res := PiHalf128()
		res.Neg = y.Neg
		return res
	}
	ay := y.Abs()
	ax := x.Abs()
	// Compare |y| vs |x| to divide smaller by larger.
	swap := ay.Exp2 > ax.Exp2 || (ay.Exp2 == ax.Exp2 && (ay.M1 > ax.M1 || (ay.M1 == ax.M1 && ay.M0 > ax.M0)))
	var t Ball128
	if !swap {
		t = ay.Div(ax).Atan()
	} else {
		t = PiHalf128().Sub(ax.Div(ay).Atan())
	}
	if x.Neg {
		t = Pi128().Sub(t)
	}
	t.Neg = y.Neg
	return t
}

// Sinh returns a certified Ball128 enclosing sinh(x).
func (x Ball128) Sinh() Ball128 {
	if x.IsZero() {
		return Ball128{}
	}
	if x.Rad >= wideRadThreshold128 {
		return WideBall128()
	}
	neg := x.Neg
	a := x.Abs()
	// For |a| <= 1/16 = 2^-4, use direct odd Taylor series (zero cancellation near 0!).
	if a.M1 != 0 && a.Exp2+128 <= -4 {
		// a^2 <= 2^-8; a^19/19! <= 2^-76 / 1.2e17 < 2^-132 << 2^-128!
		a2 := a.Sqr()
		one := Ball128One()
		acc := one
		for j := 18; j >= 2; j -= 2 {
			acc = one.Add(a2.Mul(acc).Mul(invIntBall128(j)).Mul(invIntBall128(j + 1)))
		}
		res := a.Mul(acc)
		res.Rad = satAdd64(res.Rad, 4)
		res.Neg = neg
		return res
	}
	// |a| > 1/16: (exp(a) - 1/exp(a)) / 2.
	e := a.Exp()
	if e.Rad >= wideRadThreshold128 {
		return WideBall128()
	}
	res := e.Sub(e.Inv()).ScalePow2(-1)
	res.Neg = neg
	return res
}

// Cosh returns a certified Ball128 enclosing cosh(x).
func (x Ball128) Cosh() Ball128 {
	if x.IsZero() {
		return Ball128One()
	}
	if x.Rad >= wideRadThreshold128 {
		return WideBall128()
	}
	a := x.Abs()
	if a.M1 != 0 && a.Exp2+128 <= -4 {
		a2 := a.Sqr()
		one := Ball128One()
		acc := one
		for j := 18; j >= 4; j -= 2 {
			acc = one.Add(a2.Mul(acc).Mul(invIntBall128(j - 1)).Mul(invIntBall128(j)))
		}
		res := one.Add(a2.Mul(acc).ScalePow2(-1))
		res.Rad = satAdd64(res.Rad, 4)
		return res
	}
	e := a.Exp()
	if e.Rad >= wideRadThreshold128 {
		return WideBall128()
	}
	return e.Add(e.Inv()).ScalePow2(-1)
}

func invFactBall128(k int) Ball128 {
	c := tables.InvFact256(k)
	return normBall128(c[2], c[3], -128, 1, false)
}

// Tanh returns a certified Ball128 enclosing tanh(x).
func (x Ball128) Tanh() Ball128 {
	if x.IsZero() {
		return Ball128{}
	}
	if x.Rad >= wideRadThreshold128 {
		return WideBall128()
	}
	neg := x.Neg
	a := x.Abs()
	if a.M1 != 0 && a.Exp2+128 <= -4 {
		res := a.Sinh().Div(a.Cosh())
		res.Neg = neg
		return res
	}
	// If a >= 64, 2*e^(-2a) < 2^-183 << 2^-127: tanh(a) in (1 - 2^-127, 1).
	if a.M1 != 0 && a.Exp2+128 > 6 {
		// Return certified enclosure [1 - 2 ULP, 1] (will escalate if p-digits need exact direction at 1).
		return Ball128{M1: ^uint64(0), M0: ^uint64(0), Exp2: -128, Rad: 1, Neg: neg}
	}
	// Single-pass exp(2a): tanh(a) = (exp(2a) - 1) / (exp(2a) + 1).
	e2 := a.ScalePow2(1).Exp()
	one := Ball128One()
	res := e2.Sub(one).Div(e2.Add(one))
	res.Neg = neg
	return res
}

// Asinh returns a certified Ball128 enclosing asinh(x).
func (x Ball128) Asinh() Ball128 {
	if x.IsZero() {
		return Ball128{}
	}
	if x.Rad >= wideRadThreshold128 {
		return WideBall128()
	}
	neg := x.Neg
	a := x.Abs()
	one := Ball128One()
	// For |a| <= 0.5: 2 * atanh(a / (1 + sqrt(1 + a^2))) avoids cancellation!
	if a.M1 != 0 && a.Exp2+128 <= -1 {
		den := one.Add(one.Add(a.Sqr()).Sqrt())
		res := a.Div(den).Atanh().ScalePow2(1)
		res.Neg = neg
		return res
	}
	// |a| > 0.5: ln(a + sqrt(a^2 + 1))
	res := a.Add(a.Sqr().Add(one).Sqrt()).Ln()
	res.Neg = neg
	return res
}

// Acosh returns a certified Ball128 enclosing acosh(x) for x >= 1.
func (x Ball128) Acosh() Ball128 {
	if x.Rad >= wideRadThreshold128 || x.Neg {
		return WideBall128()
	}
	one := Ball128One()
	if x.M1 == 1<<63 && x.M0 == 0 && x.Exp2 == -127 && x.Rad == 0 {
		return Ball128{}
	}
	// acosh(x) = 2 * asinh(sqrt((x - 1) / 2))
	d := x.Sub(one)
	if d.Neg || d.M1 == 0 {
		return WideBall128()
	}
	return d.ScalePow2(-1).Sqrt().Asinh().ScalePow2(1)
}

// Atanh returns a certified Ball128 enclosing atanh(x) for |x| < 1.
func (x Ball128) Atanh() Ball128 {
	if x.IsZero() {
		return Ball128{}
	}
	if x.Rad >= wideRadThreshold128 {
		return WideBall128()
	}
	neg := x.Neg
	a := x.Abs()
	one := Ball128One()
	// Check |a| < 1.
	if a.Exp2 >= -127 {
		return WideBall128()
	}
	// For |a| <= 1/16: direct series a * (1 + a^2/3 + a^4/5 + ... + a^30/31)
	// Actually for |a| <= 1/16, a^2 <= 2^-8, so a^33/33 <= 2^-132/33 < 2^-137!
	// Even better: for |a| <= 1/32 (a^2 <= 2^-10), a^25/25 < 2^-130 (12 terms).
	// For |a| <= 1/256 (a^2 <= 2^-16), 7 terms!
	if a.M1 != 0 && a.Exp2+128 <= -5 {
		a2 := a.Sqr()
		acc := invIntBall128(27)
		for j := 25; j >= 3; j -= 2 {
			acc = invIntBall128(j).Add(a2.Mul(acc))
		}
		res := a.Mul(one.Add(a2.Mul(acc)))
		res.Rad = satAdd64(res.Rad, 4)
		res.Neg = neg
		return res
	}
	// General |a| < 1: 1/2 * ln((1 + a)/(1 - a))
	num := one.Add(a)
	den := one.Sub(a)
	if den.Neg || den.M1 == 0 {
		return WideBall128()
	}
	res := num.Div(den).Ln().ScalePow2(-1)
	res.Neg = neg
	return res
}

// Pow returns a certified Ball128 enclosing x^y = exp(y * ln(x)) for x > 0.
func Pow128(x, y Ball128) Ball128 {
	if x.Rad >= wideRadThreshold128 || y.Rad >= wideRadThreshold128 {
		return WideBall128()
	}
	if y.IsZero() {
		return Ball128One()
	}
	if x.Neg || x.M1 == 0 {
		return WideBall128()
	}
	if x.M1 == 1<<63 && x.M0 == 0 && x.Exp2 == -127 && x.Rad == 0 {
		return Ball128One()
	}
	return y.Mul(x.Ln()).Exp()
}
