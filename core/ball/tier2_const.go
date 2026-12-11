// SPDX-License-Identifier: Apache-2.0

package ball

import (
	"math/big"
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

// chudnovskyPi computes pi to precBits bits via binary-splitting Chudnovsky.
func chudnovskyPi(ws *Workspace, precBits int) Ball {
	const (
		chudA    = 13591409
		chudB    = 545140134
		chudC324 = 10939058860032000 // 640320^3 / 24
	)
	// Each term adds ~47.11 bits. Add margin so tail < 2^(-precBits - 32).
	nTerms := int64(precBits)/47 + 4

	var split func(a, b int64) (P, Q, T *big.Int, ok bool)
	split = func(a, b int64) (*big.Int, *big.Int, *big.Int, bool) {
		if !ws.Charge(uint64(b - a)) {
			return nil, nil, nil, false
		}
		if b-a == 1 {
			if a == 0 {
				return big.NewInt(1), big.NewInt(1), big.NewInt(chudA), true
			}
			// P = (6a - 5)(2a - 1)(6a - 1)
			p := big.NewInt(6*a - 5)
			p.Mul(p, big.NewInt(2*a-1))
			p.Mul(p, big.NewInt(6*a-1))
			// Q = a^3 * (640320^3 / 24)
			qa := big.NewInt(a)
			q := new(big.Int).Mul(qa, qa)
			q.Mul(q, qa)
			q.Mul(q, new(big.Int).SetUint64(chudC324))
			// T = (-1)^a * P * (13591409 + 545140134 * a)
			lin := new(big.Int).Mul(big.NewInt(chudB), qa)
			lin.Add(lin, big.NewInt(chudA))
			t := new(big.Int).Mul(p, lin)
			if a&1 != 0 {
				t.Neg(t)
			}
			return p, q, t, true
		}
		m := (a + b) / 2
		p1, q1, t1, ok := split(a, m)
		if !ok {
			return nil, nil, nil, false
		}
		p2, q2, t2, ok := split(m, b)
		if !ok {
			return nil, nil, nil, false
		}
		P := new(big.Int).Mul(p1, p2)
		Q := new(big.Int).Mul(q1, q2)
		// T = t1*q2 + p1*t2
		t1q2 := new(big.Int).Mul(t1, q2)
		p1t2 := new(big.Int).Mul(p1, t2)
		T := t1q2.Add(t1q2, p1t2)
		return P, Q, T, true
	}

	_, Q, T, ok := split(0, nTerms)
	if !ok {
		return WideBall()
	}

	mark := ws.Mark()
	workP := precBits + 32
	qBall := ballFromBigInt(ws, Q, workP)
	tBall := ballFromBigInt(ws, T, workP)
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

func ballFromBigInt(ws *Workspace, x *big.Int, precBits int) Ball {
	if x.Sign() == 0 {
		return Ball{}
	}
	neg := x.Sign() < 0
	bitsBig := x.Bits()
	// Convert big.Word slice portably (32-bit or 64-bit targets) into little-endian []uint64.
	if ^big.Word(0) == ^big.Word(uint64(0)) {
		m := ws.reserveRaw(len(bitsBig))
		for i, w := range bitsBig {
			m[i] = uint64(w)
		}
		return Round(ws, Ball{Mid: trimWords(m), Negative: neg}, precBits)
	}
	// 32-bit target: pack pairs of 32-bit big.Words into uint64.
	n64 := (len(bitsBig) + 1) / 2
	m := ws.reserveRaw(n64)
	for i := range n64 {
		lo := uint64(bitsBig[2*i])
		var hi uint64
		if 2*i+1 < len(bitsBig) {
			hi = uint64(bitsBig[2*i+1])
		}
		m[i] = hi<<32 | lo
	}
	return Round(ws, Ball{Mid: trimWords(m), Negative: neg}, precBits)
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
