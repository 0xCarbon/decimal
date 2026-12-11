// SPDX-License-Identifier: Apache-2.0

package ball

import (
	"math/bits"

	"github.com/0xCarbon/decimal/internal/tables"
)

// Pi returns a certified Ball enclosing pi to precBits bits inside ws.
// For precBits <= 4096, reads directly from the precomputed 4160-bit table in
// internal/tables with zero runtime computation. For higher precisions, runs
// binary-splitting Chudnovsky and caches the result in ws.
func Pi(ws *Workspace, precBits int) Ball {
	if ws.Aborted() {
		return WideBall()
	}
	if precBits < 64 {
		precBits = 64
	}
	// Fast O(n) precomputed table path up to 4096 bits (65 words = 4160 bits).
	nWords := (precBits+63)/64 + 1
	if nWords <= tables.HighPrecWords {
		m := ws.reserveRaw(nWords)
		for i := range nWords {
			m[nWords-1-i] = tables.PiWord(i)
		}
		exp := int64(2) - int64(nWords)*64
		// Table is truncated: 0 < pi - m*2^exp < 2^exp.
		return Ball{Mid: m, Exp: exp, RadMant: 1, RadExp: exp}
	}
	if ws.piPrec >= precBits && !ws.piCache.IsWide() && len(ws.piCache.Mid) > 0 {
		return Round(ws, ws.piCache, precBits)
	}
	pi := chudnovskyPi(ws, precBits+64)
	if pi.IsWide() || ws.Aborted() {
		return WideBall()
	}
	ws.piCache = cloneOwned(pi)
	ws.piPrec = precBits + 64
	return Round(ws, ws.piCache, precBits)
}

// PiHalf returns a certified Ball enclosing pi/2 to precBits bits inside ws.
func PiHalf(ws *Workspace, precBits int) Ball {
	return Pi(ws, precBits).ScalePow2(-1)
}

// wsInt is a signed exact binary integer whose little-endian magnitude limbs
// live inside a Workspace scratch arena.
type wsInt struct {
	w   []uint64
	neg bool
}

// binMulUint64 multiplies trimmed unsigned slice a by k into dst (len >= len(a)+1)
// and returns the trimmed product slice.
func binMulUint64(dst, a []uint64, k uint64) []uint64 {
	if k == 0 || len(a) == 0 {
		return nil
	}
	var carry uint64
	for i, w := range a {
		hi, lo := bits.Mul64(w, k)
		var c uint64
		dst[i], c = bits.Add64(lo, carry, 0)
		carry = hi + c
	}
	if carry != 0 {
		dst[len(a)] = carry
		return dst[:len(a)+1]
	}
	return trimWords(dst[:len(a)])
}

// binMulWords computes a * b inside ws using binMul (schoolbook / Karatsuba).
func binMulWords(ws *Workspace, a, b []uint64) []uint64 {
	a = trimWords(a)
	b = trimWords(b)
	if len(a) == 0 || len(b) == 0 {
		return nil
	}
	dst := ws.reserveRaw(len(a) + len(b))
	return binMul(ws, dst, a, b)
}

// wsIntAdd returns signed a + b backed by freshly reserved limbs in ws.
func wsIntAdd(ws *Workspace, a, b wsInt) wsInt {
	aw := trimWords(a.w)
	bw := trimWords(b.w)
	if len(aw) == 0 {
		if len(bw) == 0 {
			return wsInt{}
		}
		dst := ws.reserveRaw(len(bw))
		copy(dst, bw)
		return wsInt{w: dst, neg: b.neg}
	}
	if len(bw) == 0 {
		dst := ws.reserveRaw(len(aw))
		copy(dst, aw)
		return wsInt{w: dst, neg: a.neg}
	}
	if a.neg == b.neg {
		dst := ws.reserveRaw(max(len(aw), len(bw)) + 1)
		return wsInt{w: binAddSlices(dst, aw, bw), neg: a.neg}
	}
	cmp := compareWords(aw, bw)
	switch {
	case cmp == 0:
		return wsInt{}
	case cmp > 0:
		dst := ws.reserveRaw(len(aw))
		return wsInt{w: binSubSlices(dst, aw, bw), neg: a.neg}
	default:
		dst := ws.reserveRaw(len(bw))
		return wsInt{w: binSubSlices(dst, bw, aw), neg: b.neg}
	}
}

const (
	chudA    = 13591409
	chudB    = 545140134
	chudC324 = 10939058860032000 // 640320^3 / 24
)

// chudnovskySplit evaluates the binary-splitting Chudnovsky product over [a, b)
// using only Workspace scratch memory and compacting intermediate buffers on
// return.
func chudnovskySplit(ws *Workspace, a, b int64, needP bool) (P, Q []uint64, T wsInt, ok bool) {
	if !ws.Charge(uint64(b - a)) {
		return nil, nil, wsInt{}, false
	}
	if b-a == 1 {
		if a == 0 {
			var p []uint64
			if needP {
				p = ws.reserveRaw(1)
				p[0] = 1
			}
			q := ws.reserveRaw(1)
			q[0] = 1
			t := ws.reserveRaw(1)
			t[0] = chudA
			return p, q, wsInt{w: t}, true
		}
		ua := uint64(a)
		// P = (6a - 5)(2a - 1)(6a - 1)
		var p12 [2]uint64
		p12[1], p12[0] = bits.Mul64(6*ua-5, 2*ua-1)
		var pBuf [4]uint64
		pSlice := binMulUint64(pBuf[:], trimWords(p12[:]), 6*ua-1)

		// Q = a^3 * (640320^3 / 24)
		var q2 [2]uint64
		q2[1], q2[0] = bits.Mul64(ua, ua)
		var q3 [4]uint64
		q3Slice := binMulUint64(q3[:], trimWords(q2[:]), ua)
		var qBuf [5]uint64
		qSlice := binMulUint64(qBuf[:], q3Slice, chudC324)

		// T = (-1)^a * P * (13591409 + 545140134 * a)
		lhi, llo := bits.Mul64(chudB, ua)
		llo, lc := bits.Add64(llo, chudA, 0)
		lhi += lc
		var linBuf [2]uint64
		linBuf[0], linBuf[1] = llo, lhi
		linSlice := trimWords(linBuf[:])
		var tBuf [6]uint64
		binMulSchoolbook(tBuf[:], pSlice, linSlice)
		tSlice := trimWords(tBuf[:len(pSlice)+len(linSlice)])

		pLen := 0
		if needP {
			pLen = len(pSlice)
		}
		dst := ws.reserveRaw(pLen + len(qSlice) + len(tSlice))
		if needP {
			copy(dst, pSlice)
			P = dst[:pLen:pLen]
		}
		copy(dst[pLen:], qSlice)
		Q = dst[pLen : pLen+len(qSlice) : pLen+len(qSlice)]
		copy(dst[pLen+len(qSlice):], tSlice)
		T = wsInt{w: dst[pLen+len(qSlice):], neg: a&1 != 0}
		return P, Q, T, true
	}

	mark := ws.Mark()
	m := a + (b-a)/2
	p1, q1, t1, ok := chudnovskySplit(ws, a, m, true)
	if !ok {
		ws.Release(mark)
		return nil, nil, wsInt{}, false
	}
	p2, q2, t2, ok := chudnovskySplit(ws, m, b, needP)
	if !ok {
		ws.Release(mark)
		return nil, nil, wsInt{}, false
	}
	if !ws.Charge(uint64(len(q1) + len(q2) + 1)) {
		ws.Release(mark)
		return nil, nil, wsInt{}, false
	}
	if needP {
		P = binMulWords(ws, p1, p2)
		if ws.Aborted() {
			ws.Release(mark)
			return nil, nil, wsInt{}, false
		}
	}
	Q = binMulWords(ws, q1, q2)
	if ws.Aborted() {
		ws.Release(mark)
		return nil, nil, wsInt{}, false
	}
	// T = t1*q2 + p1*t2
	t1q2 := binMulWords(ws, t1.w, q2)
	if ws.Aborted() {
		ws.Release(mark)
		return nil, nil, wsInt{}, false
	}
	p1t2 := binMulWords(ws, p1, t2.w)
	if ws.Aborted() {
		ws.Release(mark)
		return nil, nil, wsInt{}, false
	}
	T = wsIntAdd(ws, wsInt{w: t1q2, neg: t1.neg}, wsInt{w: p1t2, neg: t2.neg})

	// Reclaim child and intermediate scratch by compacting (P, Q, T) to mark.
	nP, nQ, nT := len(P), len(Q), len(T.w)
	ws.Release(mark)
	dst := ws.reserveRaw(nP + nQ + nT)
	copy(dst, P)
	copy(dst[nP:], Q)
	copy(dst[nP+nQ:], T.w)
	if nP > 0 {
		P = dst[:nP:nP]
	} else {
		P = nil
	}
	if nQ > 0 {
		Q = dst[nP : nP+nQ : nP+nQ]
	} else {
		Q = nil
	}
	if nT > 0 {
		T.w = dst[nP+nQ : nP+nQ+nT : nP+nQ+nT]
	} else {
		T = wsInt{}
	}
	return P, Q, T, true
}

// chudnovskyPi computes pi to precBits bits via workspace-backed binary-splitting
// Chudnovsky with zero off-workspace heap allocations.
func chudnovskyPi(ws *Workspace, precBits int) Ball {
	// Each term adds ~47.11 bits. Add margin so tail < 2^(-precBits - 32).
	nTerms := int64(precBits)/47 + 4

	mark := ws.Mark()
	_, Q, T, ok := chudnovskySplit(ws, 0, nTerms, false)
	if !ok || ws.Aborted() {
		ws.Release(mark)
		return WideBall()
	}

	workP := precBits + 32
	qBall := Round(ws, Ball{Mid: trimWords(Q)}, workP)
	tBall := Round(ws, Ball{Mid: trimWords(T.w), Negative: T.neg}, workP)
	rt10005 := Sqrt(ws, FromUint64(ws, 10005, false), workP)
	num := MulUint64(ws, Mul(ws, qBall, rt10005, workP), 426880, workP)
	pi := Div(ws, num, tBall, workP)
	if pi.IsWide() || ws.Aborted() {
		ws.Release(mark)
		return WideBall()
	}
	// Certified Chudnovsky truncation tail: |pi - pi_N| < 2^(-47*nTerms + 8).
	pi.RadMant, pi.RadExp = radAdd(pi.RadMant, pi.RadExp, 1, -47*nTerms+8)
	return ws.returnBall(mark, Round(ws, pi, precBits))
}

// AGM computes a certified Ball enclosing the Arithmetic-Geometric Mean
// AGM(a, b) for positive a, b at precBits precision inside ws.
// Because b_n <= AGM(a, b) <= a_n holds monotonically at every step,
// convergence is self-certified by [b_n - rad(b_n), a_n + rad(a_n)].
func AGM(ws *Workspace, a, b Ball, precBits int) Ball {
	if a.IsWide() || b.IsWide() || a.Negative || b.Negative || ws.Aborted() {
		return WideBall()
	}
	if _, _, ok := ballMagLower(a); !ok {
		return WideBall()
	}
	if _, _, ok := ballMagLower(b); !ok {
		return WideBall()
	}
	mark := ws.Mark()
	workP := precBits + 96
	curA := Round(ws, a, workP)
	curB := Round(ws, b, workP)

	for iter := 0; iter < 64; iter++ {
		if !ws.Charge(uint64(precToWords(workP))) {
			ws.Release(mark)
			return WideBall()
		}
		nextA := Add(ws, curA, curB, workP).ScalePow2(-1)
		nextB := Sqrt(ws, Mul(ws, curA, curB, workP), workP)
		if nextA.IsWide() || nextB.IsWide() || ws.Aborted() {
			ws.Release(mark)
			return WideBall()
		}
		diff := Sub(ws, nextA, nextB, 64)
		// Check midpoint convergence (independent of inherited input radius in nextA/nextB).
		mm, me := midMagUpper(diff)
		am, ae := midMagLower(nextA)
		if mm == 0 || (me+int64(bits.Len32(mm))) < (ae+int64(bits.Len32(am))-int64(precBits)-8) {
			// Certified enclosure: AGM lies between nextB_true and nextA_true, so
			// |AGM - nextA.Mid| <= |nextA - nextB|_upper (which includes nextA.Rad + nextB.Rad).
			dm, de := ballMagUpper(diff)
			res := nextA
			res.RadMant, res.RadExp = radAdd(res.RadMant, res.RadExp, dm, de)
			return ws.returnBall(mark, Round(ws, res, precBits))
		}
		curA, curB = nextA, nextB
	}
	ws.Release(mark)
	return WideBall()
}

// Ln2 returns a certified Ball enclosing ln(2) to precBits bits inside ws.
// Uses the precomputed 4160-bit table up to 4096 bits, and Brent's AGM above 4096 bits.
func Ln2(ws *Workspace, precBits int) Ball {
	if ws.Aborted() {
		return WideBall()
	}
	if precBits < 64 {
		precBits = 64
	}
	nWords := (precBits+63)/64 + 1
	if nWords <= tables.HighPrecWords {
		m := ws.reserveRaw(nWords)
		for i := range nWords {
			m[nWords-1-i] = tables.Ln2Word(i)
		}
		exp := -int64(nWords) * 64
		return Ball{Mid: m, Exp: exp, RadMant: 1, RadExp: exp}
	}
	if ws.ln2Prec >= precBits && !ws.ln2Cache.IsWide() && len(ws.ln2Cache.Mid) > 0 {
		return Round(ws, ws.ln2Cache, precBits)
	}
	ln2 := agmLn2(ws, precBits+64)
	if ln2.IsWide() || ws.Aborted() {
		return WideBall()
	}
	ws.ln2Cache = cloneOwned(ln2)
	ws.ln2Prec = precBits + 64
	return Round(ws, ws.ln2Cache, precBits)
}

// agmLn2 computes ln(2) to precBits bits using Brent's AGM formula:
//
//	ln(2^m) = pi / (2 * AGM(1, 2^(2-m))) - eps,   0 < eps < 8 * ln(2^m) / 2^(2m)
//
// Dividing by m yields ln(2) with analytic error < 8 * ln(2) / 2^(2m) < 2^(3 - 2m).
func agmLn2(ws *Workspace, precBits int) Ball {
	mark := ws.Mark()
	m := int64(precBits)/2 + 24
	workP := precBits + 64
	pi := Pi(ws, workP)
	one := One(ws)
	arg := One(ws).ScalePow2(2 - m)
	agm := AGM(ws, one, arg, workP)
	ln2m := Div(ws, pi, agm.ScalePow2(1), workP)
	res := DivUint64(ws, ln2m, uint64(m), workP)
	if res.IsWide() || ws.Aborted() {
		ws.Release(mark)
		return WideBall()
	}
	// Add certified Brent AGM analytic error bound 2^(3 - 2*m).
	res.RadMant, res.RadExp = radAdd(res.RadMant, res.RadExp, 1, 3-2*m)
	return ws.returnBall(mark, Round(ws, res, precBits))
}

// Ln10 returns a certified Ball enclosing ln(10) to precBits bits inside ws.
// Uses the precomputed 4160-bit table up to 4096 bits, and Brent's AGM above 4096 bits.
func Ln10(ws *Workspace, precBits int) Ball {
	if ws.Aborted() {
		return WideBall()
	}
	if precBits < 64 {
		precBits = 64
	}
	nWords := (precBits+63)/64 + 1
	if nWords <= tables.HighPrecWords {
		m := ws.reserveRaw(nWords)
		for i := range nWords {
			m[nWords-1-i] = tables.Ln10Word(i)
		}
		exp := int64(2) - int64(nWords)*64
		return Ball{Mid: m, Exp: exp, RadMant: 1, RadExp: exp}
	}
	if ws.ln10Prec >= precBits && !ws.ln10Cache.IsWide() && len(ws.ln10Cache.Mid) > 0 {
		return Round(ws, ws.ln10Cache, precBits)
	}
	ln10 := agmLn10(ws, precBits+64)
	if ln10.IsWide() || ws.Aborted() {
		return WideBall()
	}
	ws.ln10Cache = cloneOwned(ln10)
	ws.ln10Prec = precBits + 64
	return Round(ws, ws.ln10Cache, precBits)
}

// agmLn10 computes ln(10) = ln(5 * 2^m) - (m - 1) * ln(2) using Brent's AGM.
func agmLn10(ws *Workspace, precBits int) Ball {
	mark := ws.Mark()
	m := int64(precBits)/2 + 24
	workP := precBits + 64
	pi := Pi(ws, workP)
	ln2 := Ln2(ws, workP)
	// s = 5 * 2^m, 4 / s = (4 / 5) * 2^(-m) = (1/5) * 2^(2-m).
	inv5 := DivUint64(ws, One(ws), 5, workP)
	arg := inv5.ScalePow2(2 - m)
	agm := AGM(ws, One(ws), arg, workP)
	lnS := Div(ws, pi, agm.ScalePow2(1), workP)
	// Analytic error of ln(s) from AGM: < 8 * ln(5*2^m) / (25 * 2^(2m)) < m * 2^(-2m).
	errM, errE := radNorm(uint64(m)+4, -2*m)
	lnS.RadMant, lnS.RadExp = radAdd(lnS.RadMant, lnS.RadExp, errM, errE)
	res := Sub(ws, lnS, MulUint64(ws, ln2, uint64(m-1), workP), workP)
	return ws.returnBall(mark, Round(ws, res, precBits))
}
