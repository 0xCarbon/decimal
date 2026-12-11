// SPDX-License-Identifier: Apache-2.0

package ball

import (
	"math"
	"math/bits"
)

// roundMidToInt64 returns nearest int64 to b's midpoint (requires |b| <= maxAbs).
func roundMidToInt64(b Ball, maxAbs int64) (int64, bool) {
	mid := trimWords(b.Mid)
	if len(mid) == 0 {
		return 0, true
	}
	pb := (len(mid)-1)*64 + bits.Len64(mid[len(mid)-1])
	topBit := b.Exp + int64(pb) // |mid| < 2^topBit
	if topBit > 60 {
		return 0, false
	}
	if topBit <= -1 {
		// |mid| < 0.5 -> rounds to 0
		return 0, true
	}
	var mag uint64
	if b.Exp >= 0 {
		mag = mid[0] << uint(b.Exp)
	} else {
		s := uint64(-b.Exp)
		w := int(s / 64)
		bit := uint(s % 64)
		if w < len(mid) {
			mag = mid[w] >> bit
			if bit > 0 && w+1 < len(mid) {
				mag |= mid[w+1] << (64 - bit)
			}
		}
		// Add rounding bit at position s-1.
		hbW := int((s - 1) / 64)
		hbB := uint((s - 1) % 64)
		if hbW < len(mid) && (mid[hbW]>>hbB)&1 != 0 {
			mag++
		}
	}
	if mag > uint64(maxAbs) {
		return 0, false
	}
	if b.Negative {
		return -int64(mag), true
	}
	return int64(mag), true
}

// roundMidToIntBall rounds b's midpoint to the nearest arbitrary-precision integer,
// returning it as an exact Ball and its value mod 4 in [0, 3].
func roundMidToIntBall(ws *Workspace, b Ball) (qBall Ball, mod4 int) {
	mid := trimWords(b.Mid)
	if len(mid) == 0 {
		return Ball{}, 0
	}
	if b.Exp >= 0 {
		// Already an exact integer: shift left by b.Exp bits (if b.Exp is small;
		// actually represent directly as Ball{Mid: mid, Exp: b.Exp, Negative: b.Negative}!).
		m := ws.reserveRaw(len(mid))
		copy(m, mid)
		var m4 int
		if b.Exp == 0 {
			m4 = int(m[0] & 3)
		} else if b.Exp == 1 {
			m4 = int((m[0] << 1) & 3)
		}
		if b.Negative {
			m4 = (-m4) & 3
		}
		return Ball{Mid: m, Exp: b.Exp, Negative: b.Negative}, m4
	}
	s := uint64(-b.Exp)
	w := int(s / 64)
	bit := uint(s % 64)
	if w >= len(mid) {
		// |mid| < 1; check half bit at s-1.
		hbW := int((s - 1) / 64)
		hbB := uint((s - 1) % 64)
		if hbW < len(mid) && (mid[hbW]>>hbB)&1 != 0 {
			m4 := 1
			if b.Negative {
				m4 = 3
			}
			return FromUint64(ws, 1, b.Negative), m4
		}
		return Ball{}, 0
	}
	nInt := len(mid) - w
	out := ws.reserveRaw(nInt + 1)
	if bit == 0 {
		copy(out, mid[w:])
	} else {
		inv := 64 - bit
		for i := range nInt - 1 {
			out[i] = mid[w+i]>>bit | mid[w+i+1]<<inv
		}
		out[nInt-1] = mid[len(mid)-1] >> bit
	}
	out[nInt] = 0
	// Check rounding bit at s-1.
	hbW := int((s - 1) / 64)
	hbB := uint((s - 1) % 64)
	if hbW < len(mid) && (mid[hbW]>>hbB)&1 != 0 {
		var c uint64 = 1
		for i := 0; i <= nInt && c != 0; i++ {
			out[i], c = bits.Add64(out[i], 0, c)
		}
	}
	out = trimWords(out)
	if len(out) == 0 {
		return Ball{}, 0
	}
	m4 := int(out[0] & 3)
	if b.Negative {
		m4 = (-m4) & 3
	}
	return Ball{Mid: out, Negative: b.Negative}, m4
}

// expTaylorPS evaluates exp(u) for |u| <= 2^(-uShift) (uShift >= 4) to precBits
// using Paterson-Stockmeyer rectangular splitting + certified Taylor tail.
func expTaylorPS(ws *Workspace, u Ball, uShift int, precBits int) Ball {
	if u.IsZero() {
		return One(ws)
	}
	// Determine N so that |u|^(N+1)/(N+1)! < 2^(-precBits - 8).
	// log2(k!) grows as sum(log2(k)).
	target := float64(precBits + 12)
	logSum := 0.0
	N := 1
	for k := 1; k < 100000; k++ {
		logSum += float64(uShift) + math.Log2(float64(k))
		N = k
		if logSum >= target {
			break
		}
	}
	// Block size B = ceil(sqrt(N)), number of blocks M.
	B := max(2, int(math.Ceil(math.Sqrt(float64(N+1)))))
	M := (N + B) / B // covers 0..N

	mark := ws.Mark()
	workP := precBits + 24

	// Baby steps: P[i] = u^i for i = 0..B (stack-allocated for B < 32 -> 0 allocs!).
	var pStack [32]Ball
	var P []Ball
	if B+1 <= len(pStack) {
		P = pStack[:B+1]
	} else {
		P = make([]Ball, B+1)
	}
	P[0] = One(ws)
	P[1] = Round(ws, u, workP)
	for i := 2; i <= B; i++ {
		if !ws.Charge(uint64(precToWords(workP))) {
			ws.Release(mark)
			return WideBall()
		}
		if i&1 == 0 {
			P[i] = Sqr(ws, P[i/2], workP)
		} else {
			P[i] = Mul(ws, P[i-1], P[1], workP)
		}
	}

	// Giant-step Paterson-Stockmeyer backward recurrence:
	// At end of block j, total = sum_{k=j*B}^{N} u^(k - j*B) / ((j*B+1)...k).
	var total Ball
	haveTotal := false
	for j := M - 1; j >= 0; j-- {
		if !ws.Charge(uint64(precToWords(workP))) {
			ws.Release(mark)
			return WideBall()
		}
		base := j * B
		last := min(B-1, N-base)
		var acc Ball
		if haveTotal {
			// Multiply total by P[B] / ((j+1)*B) and add P[B-1].
			scaled := DivUint64(ws, Mul(ws, total, P[B], workP), uint64(base+B), workP)
			acc = Add(ws, P[B-1], scaled, workP)
		} else {
			acc = P[last]
		}
		for i := last - 1; i >= 0; i-- {
			acc = DivUint64(ws, acc, uint64(base+i+1), workP)
			acc = Add(ws, P[i], acc, workP)
		}
		total = acc
		haveTotal = true
	}
	if total.IsWide() || ws.Aborted() {
		ws.Release(mark)
		return WideBall()
	}
	// Certified Taylor tail: sum_{k>N} |u|^k / k! <= 2 * |u|^(N+1)/(N+1)! < 2^(-int64(logSum) + 2).
	tailExp := -int64(logSum) + 2
	total.RadMant, total.RadExp = radAdd(total.RadMant, total.RadExp, 1, tailExp)
	return ws.returnBall(mark, Round(ws, total, precBits))
}

// Exp returns a certified Ball enclosing exp(x) to precBits bits inside ws.
// Uses ln2 argument reduction + adaptive halving + Paterson-Stockmeyer + Sqr.
func Exp(ws *Workspace, x Ball, precBits int) Ball {
	if x.IsWide() || ws.Aborted() {
		return WideBall()
	}
	if x.IsZero() {
		return One(ws)
	}
	if precBits < 64 {
		precBits = 64
	}
	// Check |x| range: if |x| > 2^50, exp(x) is far outside any representable exponent range.
	if x.TopBit() > 50 {
		return WideBall()
	}
	mark := ws.Mark()
	// Estimate n = round(x / ln2) using 128-bit ln2.
	invLn2 := Inv(ws, Ln2(ws, 96), 96)
	xOverLn2 := Mul(ws, x, invLn2, 96)
	n, ok := roundMidToInt64(xOverLn2, 1<<52)
	if !ok {
		ws.Release(mark)
		return WideBall()
	}

	// Choose halving depth s to balance s squarings against Paterson-Stockmeyer series.
	// Optimal s ~ sqrt(precBits / 2), capped cleanly.
	s := max(4, int(math.Sqrt(float64(precBits)*0.5)))
	if s > 40 {
		s = 40
	}
	// Extra bits for n*ln2 cancellation and s squarings (each squaring loses 1 bit).
	nBits := 0
	if n != 0 {
		un := uint64(n)
		if n < 0 {
			un = uint64(-n)
		}
		nBits = bits.Len64(un)
	}
	workP := precBits + s + nBits + 48

	// r = x - n * ln2
	r := x
	if n != 0 {
		ln2 := Ln2(ws, workP)
		un := uint64(n)
		if n < 0 {
			un = uint64(-n)
		}
		nLn2 := MulUint64(ws, ln2, un, workP)
		nLn2.Negative = n < 0
		r = Sub(ws, x, nLn2, workP)
	}
	if r.IsWide() || ws.Aborted() {
		ws.Release(mark)
		return WideBall()
	}
	// Verify |r| <= 1 (actually <= ln2/2 ≈ 0.35; if x was wide, |r| could exceed 1).
	rUpM, rUpE := ballMagUpper(r)
	if rUpM != 0 && rUpE+int64(bits.Len32(rUpM)) > 0 {
		ws.Release(mark)
		return WideBall()
	}

	// Halve u = r / 2^s => |u| <= 2^(-s).
	u := r.ScalePow2(-int64(s))
	res := expTaylorPS(ws, u, s, precBits+s+24)
	if res.IsWide() || ws.Aborted() {
		ws.Release(mark)
		return WideBall()
	}
	// Square s times using dedicated symmetric Sqr.
	for range s {
		if !ws.Charge(uint64(precToWords(precBits + s + 24))) {
			ws.Release(mark)
			return WideBall()
		}
		res = Sqr(ws, res, precBits+s+24)
	}
	res = res.ScalePow2(n)
	return ws.returnBall(mark, Round(ws, res, precBits))
}

// atanhPS evaluates atanh(z) = z * sum_{k=0}^N z^(2k)/(2k+1) for |z| <= 2^(-zShift) (zShift >= 2)
// using Paterson-Stockmeyer baby-step/giant-step splitting + certified tail.
func atanhPS(ws *Workspace, z Ball, zShift int, precBits int) Ball {
	if z.IsZero() {
		return Ball{}
	}
	// |z|^(2N+3) / ((2N+3)*(1 - z^2)) < 2^(-precBits - 8)
	// => (2N+3) * zShift >= precBits + 12
	N := (precBits+12)/(2*zShift) + 2
	B := max(2, int(math.Ceil(math.Sqrt(float64(N+1)))))
	M := (N + B) / B

	mark := ws.Mark()
	workP := precBits + 32
	v := Sqr(ws, z, workP) // v = z^2

	// Baby steps: V[i] = v^i for i = 0..B (stack-allocated for B < 32 -> 0 allocs!).
	var vStack [32]Ball
	var V []Ball
	if B+1 <= len(vStack) {
		V = vStack[:B+1]
	} else {
		V = make([]Ball, B+1)
	}
	V[0] = One(ws)
	V[1] = v
	for i := 2; i <= B; i++ {
		if !ws.Charge(uint64(precToWords(workP))) {
			ws.Release(mark)
			return WideBall()
		}
		if i&1 == 0 {
			V[i] = Sqr(ws, V[i/2], workP)
		} else {
			V[i] = Mul(ws, V[i-1], V[1], workP)
		}
	}

	// Evaluate S = sum_{j=0}^{M-1} V[B]^j * sum_{i=0}^{B-1} V[i] / (2*(j*B+i)+1)
	// via Horner over giant steps j = M-1 down to 0.
	var total Ball
	for j := M - 1; j >= 0; j-- {
		if !ws.Charge(uint64(precToWords(workP))) {
			ws.Release(mark)
			return WideBall()
		}
		base := j * B
		last := min(B-1, N-base)
		var blk Ball
		for i := 0; i <= last; i++ {
			term := DivUint64(ws, V[i], uint64(2*(base+i)+1), workP)
			if i == 0 {
				blk = term
			} else {
				blk = Add(ws, blk, term, workP)
			}
		}
		if j == M-1 {
			total = blk
		} else {
			total = Add(ws, blk, Mul(ws, total, V[B], workP), workP)
		}
	}
	res := Mul(ws, z, total, workP)
	if res.IsWide() || ws.Aborted() {
		ws.Release(mark)
		return WideBall()
	}
	// Certified tail bound: |z|^(2N+3) / ((2N+3)*(1 - z^2)) <= 2 * 2^(-(2N+3)*zShift).
	tailExp := -int64(2*N+3)*int64(zShift) + 1
	res.RadMant, res.RadExp = radAdd(res.RadMant, res.RadExp, 1, tailExp)
	return ws.returnBall(mark, Round(ws, res, precBits))
}

// Ln returns a certified Ball enclosing ln(x) for x > 0 to precBits bits inside ws.
// Uses square-root reduction + Paterson-Stockmeyer atanh for moderate precisions,
// and Brent's AGM above 1536 bits (~460 decimal digits).
func Ln(ws *Workspace, x Ball, precBits int) Ball {
	if x.IsWide() || x.Negative || ws.Aborted() {
		return WideBall()
	}
	if _, _, ok := ballMagLower(x); !ok {
		return WideBall()
	}
	if precBits < 64 {
		precBits = 64
	}
	mark := ws.Mark()
	one := One(ws)

	// Check if x is close to 1 (|x - 1| < 1/16): direct atanh((x-1)/(x+1)) avoids all cancellation!
	d := Sub(ws, x, one, precBits+64)
	if d.IsZero() {
		ws.Release(mark)
		return Ball{}
	}
	dm, de := ballMagUpper(d)
	if dm != 0 && de+int64(bits.Len32(dm)) <= -4 {
		// |x - 1| <= 1/16 => z = d / (2 + d) has |z| < 1/31 < 2^(-4).
		workP := precBits + 32
		z := Div(ws, d, Add(ws, x, one, workP), workP)
		zm, ze := ballMagUpper(z)
		zTop := ze + int64(bits.Len32(zm))
		if zTop <= -4 {
			zShift := max(4, int(-zTop))
			res := atanhPS(ws, z, zShift, workP).ScalePow2(1)
			return ws.returnBall(mark, Round(ws, res, precBits))
		}
	}

	// Normalize x = m * 2^e with m in [1, 2).
	mid := trimWords(x.Mid)
	pb := (len(mid)-1)*64 + bits.Len64(mid[len(mid)-1])
	e := x.Exp + int64(pb-1)
	m := x.ScalePow2(-e) // m in [1, 2)

	// High-precision AGM path for precBits >= 1536 (~460 decimal digits):
	if precBits >= 1536 {
		p := int64(precBits)/2 + 24
		workP := precBits + 64
		// s = m * 2^p >= 2^p; 4/s = (1/m) * 2^(2-p).
		invM := Inv(ws, m, workP)
		arg := invM.ScalePow2(2 - p)
		agm := AGM(ws, one, arg, workP)
		pi := Pi(ws, workP)
		lnS := Div(ws, pi, agm.ScalePow2(1), workP)
		// Certified Brent AGM error: 0 < pi/(2*AGM(1,4/s)) - ln(s) < 8*(ln s + 1)/s^2 < (p+4)*2^(3 - 2*p).
		errM, errE := radNorm(uint64(p)+4, 3-2*p)
		lnS.RadMant, lnS.RadExp = radAdd(lnS.RadMant, lnS.RadExp, errM, errE)
		// ln(x) = ln(s) + (e - p) * ln(2).
		k := e - p
		ln2 := Ln2(ws, workP)
		res := lnS
		if k != 0 {
			uk := uint64(k)
			if k < 0 {
				uk = uint64(-k)
			}
			kLn2 := MulUint64(ws, ln2, uk, workP)
			kLn2.Negative = k < 0
			res = Add(ws, res, kLn2, workP)
		}
		return ws.returnBall(mark, Round(ws, res, precBits))
	}

	// Moderate precision (< 1536 bits): r square-root reductions + Paterson-Stockmeyer atanh!
	// Each sqrt halves ln(m); after r sqrts, 0 <= t - 1 < 2^(-r) => z = (t-1)/(t+1) < 2^(-r-1).
	r := max(4, min(8, precBits/100+4))
	workP := precBits + r + 48
	t := Round(ws, m, workP)
	for range r {
		if !ws.Charge(uint64(precToWords(workP))) {
			ws.Release(mark)
			return WideBall()
		}
		t = Sqrt(ws, t, workP)
	}
	num := Sub(ws, t, one, workP)
	den := Add(ws, t, one, workP)
	z := Div(ws, num, den, workP)
	if z.IsWide() || ws.Aborted() {
		ws.Release(mark)
		return WideBall()
	}
	zm, ze := ballMagUpper(z)
	zShift := r + 1
	if zm != 0 {
		zTop := ze + int64(bits.Len32(zm))
		if zTop >= -2 {
			ws.Release(mark)
			return WideBall()
		}
		zShift = max(2, int(-zTop))
	}
	lnM := atanhPS(ws, z, zShift, workP).ScalePow2(int64(r + 1))

	res := lnM
	if e != 0 {
		ln2 := Ln2(ws, workP)
		ue := uint64(e)
		if e < 0 {
			ue = uint64(-e)
		}
		eLn2 := MulUint64(ws, ln2, ue, workP)
		eLn2.Negative = e < 0
		res = Add(ws, res, eLn2, workP)
	}
	return ws.returnBall(mark, Round(ws, res, precBits))
}

// Log10 returns a certified Ball enclosing log10(x) = ln(x)/ln(10) to precBits bits inside ws.
func Log10(ws *Workspace, x Ball, precBits int) Ball {
	if x.IsWide() || x.Negative || ws.Aborted() {
		return WideBall()
	}
	mark := ws.Mark()
	workP := precBits + 32
	l := Ln(ws, x, workP)
	ln10 := Ln10(ws, workP)
	res := Div(ws, l, ln10, precBits)
	return ws.returnBall(mark, res)
}

// sinCosSmallPS evaluates (sin(u), 1 - cos(u)) for |u| <= 2^(-uShift) (uShift >= 4)
// sharing baby steps V[i] = u^(2i) via Paterson-Stockmeyer.
func sinCosSmallPS(ws *Workspace, u Ball, uShift int, precBits int) (sinU, oneMinusCosU Ball) {
	if u.IsZero() {
		return Ball{}, Ball{}
	}
	// Find N so that |u|^(2N+2)/(2N+2)! < 2^(-precBits - 8).
	target := float64(precBits + 12)
	logSum := 0.0
	N := 1
	for k := 1; k < 100000; k++ {
		logSum += float64(2*uShift) + math.Log2(float64(2*k-1)) + math.Log2(float64(2*k))
		N = k
		if logSum >= target {
			break
		}
	}
	B := max(2, int(math.Ceil(math.Sqrt(float64(N+1)))))
	M := (N + B) / B

	workP := precBits + 32
	v := Sqr(ws, u, workP) // v = u^2 >= 0

	// Shared baby steps: V[i] = (-v)^i so both sin and 1-cos are alternating!
	// Even cleaner: V[i] = (-u^2)^i so signs alternate automatically!
	negV := v.Negate()
	var vStack [32]Ball
	var V []Ball
	if B+1 <= len(vStack) {
		V = vStack[:B+1]
	} else {
		V = make([]Ball, B+1)
	}
	V[0] = One(ws)
	V[1] = negV
	for i := 2; i <= B; i++ {
		if !ws.Charge(uint64(precToWords(workP))) {
			return WideBall(), WideBall()
		}
		if i&1 == 0 {
			V[i] = Sqr(ws, V[i/2], workP)
		} else {
			V[i] = Mul(ws, V[i-1], V[1], workP)
		}
	}

	// sin(u) = u * sum_{k=0}^N (-u^2)^k / (2k+1)!
	// Backward recurrence with divisor (2k)*(2k+1):
	var sTotal Ball
	haveS := false
	for j := M - 1; j >= 0; j-- {
		if !ws.Charge(uint64(precToWords(workP))) {
			return WideBall(), WideBall()
		}
		base := j * B
		last := min(B-1, N-base)
		var acc Ball
		if haveS {
			d := uint64(2*(base+B)) * uint64(2*(base+B)+1)
			scaled := DivUint64(ws, Mul(ws, sTotal, V[B], workP), d, workP)
			acc = Add(ws, V[B-1], scaled, workP)
		} else {
			acc = V[last]
		}
		for i := last - 1; i >= 0; i-- {
			k := base + i + 1
			d := uint64(2*k) * uint64(2*k+1)
			acc = DivUint64(ws, acc, d, workP)
			acc = Add(ws, V[i], acc, workP)
		}
		sTotal = acc
		haveS = true
	}
	sinU = Mul(ws, u, sTotal, workP)

	// 1 - cos(u) = (u^2 / 2) * sum_{k=0}^N (-u^2)^k * 2 / (2k+2)!
	// Backward recurrence with divisor (2k+1)*(2k+2) starting from 1 at k=0 (then * v/2)!
	var cTotal Ball
	haveC := false
	for j := M - 1; j >= 0; j-- {
		if !ws.Charge(uint64(precToWords(workP))) {
			return WideBall(), WideBall()
		}
		base := j * B
		last := min(B-1, N-base)
		var acc Ball
		if haveC {
			k := base + B
			d := uint64(2*k+1) * uint64(2*k+2)
			scaled := DivUint64(ws, Mul(ws, cTotal, V[B], workP), d, workP)
			acc = Add(ws, V[B-1], scaled, workP)
		} else {
			acc = V[last]
		}
		for i := last - 1; i >= 0; i-- {
			k := base + i + 1
			d := uint64(2*k+1) * uint64(2*k+2)
			acc = DivUint64(ws, acc, d, workP)
			acc = Add(ws, V[i], acc, workP)
		}
		cTotal = acc
		haveC = true
	}
	oneMinusCosU = Mul(ws, v.ScalePow2(-1), cTotal, workP)

	if sinU.IsWide() || oneMinusCosU.IsWide() || ws.Aborted() {
		return WideBall(), WideBall()
	}
	tailExp := -int64(logSum) + 2
	sinU.RadMant, sinU.RadExp = radAdd(sinU.RadMant, sinU.RadExp, 1, tailExp)
	oneMinusCosU.RadMant, oneMinusCosU.RadExp = radAdd(oneMinusCosU.RadMant, oneMinusCosU.RadExp, 1, tailExp)
	return Round(ws, sinU, precBits), Round(ws, oneMinusCosU, precBits)
}

// SinCos returns certified Balls enclosing (sin(x), cos(x)) to precBits bits inside ws.
// Supports arbitrary-magnitude trig arguments (e.g. 1e1000) via high-precision pi/2
// range reduction, adaptive halving, Paterson-Stockmeyer, and cancellation-free doubling.
func SinCos(ws *Workspace, x Ball, precBits int) (sinB, cosB Ball) {
	if x.IsWide() || ws.Aborted() {
		return WideBall(), WideBall()
	}
	if x.IsZero() {
		return Ball{}, One(ws)
	}
	if precBits < 64 {
		precBits = 64
	}
	mark := ws.Mark()
	one := One(ws)

	// Range reduction: x = Q * (pi/2) + r with |r| <= pi/4.
	r := x
	quad := 0
	xm, xe := ballMagUpper(x)
	xTop := xe + int64(bits.Len32(xm))
	if xm != 0 && xTop >= 0 { // |x| >= 0.5 -> reduce by pi/2
		extraBits := int(xTop) + 64
		redPrec := precBits + extraBits
		piHalf := PiHalf(ws, redPrec)
		qApprox := Div(ws, x, piHalf, max(96, extraBits+32))
		if qApprox.IsWide() || ws.Aborted() {
			ws.Release(mark)
			return WideBall(), WideBall()
		}
		var qBall Ball
		qBall, quad = roundMidToIntBall(ws, qApprox)
		if !qBall.IsZero() {
			qPiHalf := Mul(ws, qBall, piHalf, redPrec)
			r = Sub(ws, x, qPiHalf, precBits+64)
		}
	}
	if r.IsWide() || ws.Aborted() {
		ws.Release(mark)
		return WideBall(), WideBall()
	}
	rm, re := ballMagUpper(r)
	if rm != 0 && re+int64(bits.Len32(rm)) > 0 { // |r| > 1 -> reduction failed (too wide)
		ws.Release(mark)
		return WideBall(), WideBall()
	}

	// Adaptive halving u = r / 2^s.
	s := max(4, int(math.Sqrt(float64(precBits)*0.5)))
	if s > 40 {
		s = 40
	}
	// If |r| is already tiny (< 2^-s), no halving needed!
	if rm == 0 || re+int64(bits.Len32(rm)) <= -int64(s) {
		s = 0
	}
	workP := precBits + 2*s + 48
	u := r.ScalePow2(-int64(s))
	uShift := max(4, s)
	if s == 0 && rm != 0 {
		uShift = max(4, int(-(re + int64(bits.Len32(rm)))))
	}
	sVal, c1Val := sinCosSmallPS(ws, u, uShift, workP)
	if sVal.IsWide() || c1Val.IsWide() || ws.Aborted() {
		ws.Release(mark)
		return WideBall(), WideBall()
	}

	// Cancellation-free angle doubling s times:
	//   sin(2t) = 2 * sin(t) * (1 - c1(t))
	//   c1(2t)  = 1 - cos(2t) = 2 * sin(t)^2
	for range s {
		if !ws.Charge(uint64(precToWords(workP))) {
			ws.Release(mark)
			return WideBall(), WideBall()
		}
		cosT := Sub(ws, one, c1Val, workP)
		newS := Mul(ws, sVal, cosT, workP).ScalePow2(1)
		newC1 := Sqr(ws, sVal, workP).ScalePow2(1)
		sVal, c1Val = newS, newC1
	}
	cVal := Sub(ws, one, c1Val, workP)

	switch quad {
	case 1:
		sVal, cVal = cVal, sVal.Negate()
	case 2:
		sVal, cVal = sVal.Negate(), cVal.Negate()
	case 3:
		sVal, cVal = cVal.Negate(), sVal
	}

	// Return both balls safely after reclaiming scratch.
	// Stage both mids contiguously before releasing mark so dst cannot clobber
	// sMid or cMid when either still aliases memory near mark (e.g. One(ws)).
	sVal = Round(ws, sVal, precBits)
	cVal = Round(ws, cVal, precBits)
	sMid, cMid := sVal.Mid, cVal.Mid
	ns, nc := len(sMid), len(cMid)
	tmp := ws.reserveRaw(ns + nc)
	copy(tmp[:ns], sMid)
	copy(tmp[ns:], cMid)
	ws.Release(mark)
	dst := ws.reserveRaw(ns + nc)
	copy(dst, tmp)
	sVal.Mid = dst[:ns:ns]
	cVal.Mid = dst[ns : ns+nc : ns+nc]
	return sVal, cVal
}

// Sin returns a certified Ball enclosing sin(x) to precBits bits inside ws.
func Sin(ws *Workspace, x Ball, precBits int) Ball {
	s, _ := SinCos(ws, x, precBits)
	return s
}

// Cos returns a certified Ball enclosing cos(x) to precBits bits inside ws.
func Cos(ws *Workspace, x Ball, precBits int) Ball {
	_, c := SinCos(ws, x, precBits)
	return c
}

// Tan returns a certified Ball enclosing tan(x) = sin(x)/cos(x) to precBits bits inside ws.
func Tan(ws *Workspace, x Ball, precBits int) Ball {
	if x.IsWide() || ws.Aborted() {
		return WideBall()
	}
	if x.IsZero() {
		return Ball{}
	}
	mark := ws.Mark()
	s, c := SinCos(ws, x, precBits+24)
	res := Div(ws, s, c, precBits)
	return ws.returnBall(mark, res)
}

// atanPS evaluates atan(v) = v * sum_{k=0}^N (-1)^k v^(2k)/(2k+1) for |v| <= 2^(-vShift) (vShift >= 2)
// using Paterson-Stockmeyer splitting + certified alternating tail.
func atanPS(ws *Workspace, v Ball, vShift int, precBits int) Ball {
	if v.IsZero() {
		return Ball{}
	}
	N := (precBits+12)/(2*vShift) + 2
	B := max(2, int(math.Ceil(math.Sqrt(float64(N+1)))))
	M := (N + B) / B

	mark := ws.Mark()
	workP := precBits + 32
	negV2 := Sqr(ws, v, workP).Negate()

	// Baby steps: W[i] = (-v^2)^i for i = 0..B (stack-allocated for B < 32 -> 0 allocs!).
	var wStack [32]Ball
	var W []Ball
	if B+1 <= len(wStack) {
		W = wStack[:B+1]
	} else {
		W = make([]Ball, B+1)
	}
	W[0] = One(ws)
	W[1] = negV2
	for i := 2; i <= B; i++ {
		if !ws.Charge(uint64(precToWords(workP))) {
			ws.Release(mark)
			return WideBall()
		}
		if i&1 == 0 {
			W[i] = Sqr(ws, W[i/2], workP)
		} else {
			W[i] = Mul(ws, W[i-1], W[1], workP)
		}
	}

	var total Ball
	for j := M - 1; j >= 0; j-- {
		if !ws.Charge(uint64(precToWords(workP))) {
			ws.Release(mark)
			return WideBall()
		}
		base := j * B
		last := min(B-1, N-base)
		var blk Ball
		for i := 0; i <= last; i++ {
			term := DivUint64(ws, W[i], uint64(2*(base+i)+1), workP)
			if i == 0 {
				blk = term
			} else {
				blk = Add(ws, blk, term, workP)
			}
		}
		if j == M-1 {
			total = blk
		} else {
			total = Add(ws, blk, Mul(ws, total, W[B], workP), workP)
		}
	}
	res := Mul(ws, v, total, workP)
	if res.IsWide() || ws.Aborted() {
		ws.Release(mark)
		return WideBall()
	}
	// Alternating series tail <= |v|^(2N+3)/(2N+3) <= 2^(-(2N+3)*vShift).
	tailExp := -int64(2*N+3) * int64(vShift)
	res.RadMant, res.RadExp = radAdd(res.RadMant, res.RadExp, 1, tailExp)
	return ws.returnBall(mark, Round(ws, res, precBits))
}

// Atan returns a certified Ball enclosing atan(x) to precBits bits inside ws.
// Uses adaptive half-angle reduction + Paterson-Stockmeyer series.
func Atan(ws *Workspace, x Ball, precBits int) Ball {
	if x.IsWide() || ws.Aborted() {
		return WideBall()
	}
	if x.IsZero() {
		return Ball{}
	}
	if precBits < 64 {
		precBits = 64
	}
	mark := ws.Mark()
	neg := x.Negative
	a := x.Abs()
	one := One(ws)

	// Reciprocal reduction if |x| > 1: atan(a) = pi/2 - atan(1/a).
	recip := false
	am, ae := midMagLower(a)
	if am != 0 && ae+int64(bits.Len32(am)-1) >= 0 { // |mid| >= 1
		a = Inv(ws, a, precBits+48)
		recip = true
	}

	// Adaptive half-angle count h: balance Sqrt+Div against Paterson-Stockmeyer series.
	targetH := max(2, min(7, bits.Len(uint(precBits))-6))
	workP := precBits + targetH + 48
	v := Round(ws, a, workP)
	h := 0
	for h < targetH {
		vm, ve := ballMagUpper(v)
		if vm == 0 || ve+int64(bits.Len32(vm)) <= -int64(targetH+2) {
			break
		}
		if !ws.Charge(uint64(precToWords(workP))) {
			ws.Release(mark)
			return WideBall()
		}
		// v = v / (1 + sqrt(1 + v^2))
		rad := Sqrt(ws, Add(ws, one, Sqr(ws, v, workP), workP), workP)
		v = Div(ws, v, Add(ws, one, rad, workP), workP)
		h++
	}
	if v.IsWide() || ws.Aborted() {
		ws.Release(mark)
		return WideBall()
	}
	vm, ve := ballMagUpper(v)
	vShift := 2
	if vm != 0 {
		vTop := ve + int64(bits.Len32(vm))
		if vTop >= -1 {
			// Still >= 0.5 (can happen if input was near 1 with wide rad): one more step.
			rad := Sqrt(ws, Add(ws, one, Sqr(ws, v, workP), workP), workP)
			v = Div(ws, v, Add(ws, one, rad, workP), workP)
			h++
			vm, ve = ballMagUpper(v)
			vTop = ve + int64(bits.Len32(vm))
			if vTop >= -1 {
				ws.Release(mark)
				return WideBall()
			}
		}
		vShift = max(2, int(-vTop))
	}
	res := atanPS(ws, v, vShift, workP).ScalePow2(int64(h))
	if recip {
		res = Sub(ws, PiHalf(ws, workP), res, workP)
	}
	res.Negative = neg
	return ws.returnBall(mark, Round(ws, res, precBits))
}

// Asin returns a certified Ball enclosing asin(x) for |x| <= 1 to precBits bits inside ws.
func Asin(ws *Workspace, x Ball, precBits int) Ball {
	if x.IsWide() || ws.Aborted() {
		return WideBall()
	}
	if x.IsZero() {
		return Ball{}
	}
	mark := ws.Mark()
	neg := x.Negative
	a := x.Abs()
	one := One(ws)
	workP := precBits + 48

	oneMinus := Sub(ws, one, a, workP)
	if oneMinus.IsZero() {
		res := PiHalf(ws, precBits)
		res.Negative = neg
		return ws.returnBall(mark, res)
	}
	if oneMinus.Negative {
		ws.Release(mark)
		return WideBall()
	}
	onePlus := Add(ws, one, a, workP)
	rad := Sqrt(ws, Mul(ws, oneMinus, onePlus, workP), workP)
	arg := Div(ws, a, Add(ws, one, rad, workP), workP)
	res := Atan(ws, arg, workP).ScalePow2(1)
	res.Negative = neg
	return ws.returnBall(mark, Round(ws, res, precBits))
}

// Acos returns a certified Ball enclosing acos(x) for |x| <= 1 to precBits bits inside ws.
func Acos(ws *Workspace, x Ball, precBits int) Ball {
	if x.IsWide() || ws.Aborted() {
		return WideBall()
	}
	if x.IsZero() {
		return PiHalf(ws, precBits)
	}
	mark := ws.Mark()
	one := One(ws)
	workP := precBits + 48

	if x.Negative {
		posAcos := Acos(ws, x.Negate(), workP)
		res := Sub(ws, Pi(ws, workP), posAcos, precBits)
		return ws.returnBall(mark, res)
	}
	oneMinus := Sub(ws, one, x, workP)
	if oneMinus.IsZero() {
		ws.Release(mark)
		return Ball{}
	}
	if oneMinus.Negative {
		ws.Release(mark)
		return WideBall()
	}
	onePlus := Add(ws, one, x, workP)
	arg := Sqrt(ws, Div(ws, oneMinus, onePlus, workP), workP)
	res := Atan(ws, arg, workP).ScalePow2(1)
	return ws.returnBall(mark, Round(ws, res, precBits))
}

// Atan2 returns a certified Ball enclosing atan2(y, x) to precBits bits inside ws.
func Atan2(ws *Workspace, y, x Ball, precBits int) Ball {
	if y.IsWide() || x.IsWide() || ws.Aborted() {
		return WideBall()
	}
	if y.IsZero() {
		if x.IsZero() {
			return WideBall()
		}
		if x.Negative {
			return Pi(ws, precBits)
		}
		return Ball{}
	}
	if x.IsZero() {
		res := PiHalf(ws, precBits)
		res.Negative = y.Negative
		return res
	}
	mark := ws.Mark()
	workP := precBits + 48
	ay := y.Abs()
	ax := x.Abs()
	// Compare magnitudes using midpoints to divide smaller by larger.
	diff := Sub(ws, ay, ax, 64)
	swap := !diff.Negative && !diff.IsZero()
	var t Ball
	if !swap {
		t = Atan(ws, Div(ws, ay, ax, workP), workP)
	} else {
		t = Sub(ws, PiHalf(ws, workP), Atan(ws, Div(ws, ax, ay, workP), workP), workP)
	}
	if x.Negative {
		t = Sub(ws, Pi(ws, workP), t, workP)
	}
	t.Negative = y.Negative
	return ws.returnBall(mark, Round(ws, t, precBits))
}

// sinhSmallPS evaluates sinh(u) for |u| <= 2^(-uShift) (uShift >= 2) using Paterson-Stockmeyer.
func sinhSmallPS(ws *Workspace, u Ball, uShift int, precBits int) Ball {
	if u.IsZero() {
		return Ball{}
	}
	target := float64(precBits + 12)
	logSum := 0.0
	N := 1
	for k := 1; k < 100000; k++ {
		logSum += float64(2*uShift) + math.Log2(float64(2*k)) + math.Log2(float64(2*k+1))
		N = k
		if logSum >= target {
			break
		}
	}
	B := max(2, int(math.Ceil(math.Sqrt(float64(N+1)))))
	M := (N + B) / B

	mark := ws.Mark()
	workP := precBits + 32
	v := Sqr(ws, u, workP)
	var vStack [32]Ball
	var V []Ball
	if B+1 <= len(vStack) {
		V = vStack[:B+1]
	} else {
		V = make([]Ball, B+1)
	}
	V[0] = One(ws)
	V[1] = v
	for i := 2; i <= B; i++ {
		if !ws.Charge(uint64(precToWords(workP))) {
			ws.Release(mark)
			return WideBall()
		}
		if i&1 == 0 {
			V[i] = Sqr(ws, V[i/2], workP)
		} else {
			V[i] = Mul(ws, V[i-1], V[1], workP)
		}
	}
	var total Ball
	have := false
	for j := M - 1; j >= 0; j-- {
		if !ws.Charge(uint64(precToWords(workP))) {
			ws.Release(mark)
			return WideBall()
		}
		base := j * B
		last := min(B-1, N-base)
		var acc Ball
		if have {
			k := base + B
			d := uint64(2*k) * uint64(2*k+1)
			scaled := DivUint64(ws, Mul(ws, total, V[B], workP), d, workP)
			acc = Add(ws, V[B-1], scaled, workP)
		} else {
			acc = V[last]
		}
		for i := last - 1; i >= 0; i-- {
			k := base + i + 1
			d := uint64(2*k) * uint64(2*k+1)
			acc = DivUint64(ws, acc, d, workP)
			acc = Add(ws, V[i], acc, workP)
		}
		total = acc
		have = true
	}
	res := Mul(ws, u, total, workP)
	if res.IsWide() || ws.Aborted() {
		ws.Release(mark)
		return WideBall()
	}
	tailExp := -int64(logSum) + 2
	res.RadMant, res.RadExp = radAdd(res.RadMant, res.RadExp, 1, tailExp)
	return ws.returnBall(mark, Round(ws, res, precBits))
}

// Sinh returns a certified Ball enclosing sinh(x) to precBits bits inside ws.
func Sinh(ws *Workspace, x Ball, precBits int) Ball {
	if x.IsWide() || ws.Aborted() {
		return WideBall()
	}
	if x.IsZero() {
		return Ball{}
	}
	mark := ws.Mark()
	neg := x.Negative
	a := x.Abs()
	am, ae := ballMagUpper(a)
	if am != 0 && ae+int64(bits.Len32(am)) <= -2 { // |a| <= 0.25: direct series (zero cancellation)
		aShift := max(2, int(-(ae + int64(bits.Len32(am)))))
		res := sinhSmallPS(ws, a, aShift, precBits+16)
		res.Negative = neg
		return ws.returnBall(mark, Round(ws, res, precBits))
	}
	workP := precBits + 32
	e := Exp(ws, a, workP)
	res := Sub(ws, e, Inv(ws, e, workP), workP).ScalePow2(-1)
	res.Negative = neg
	return ws.returnBall(mark, Round(ws, res, precBits))
}

// Cosh returns a certified Ball enclosing cosh(x) to precBits bits inside ws.
func Cosh(ws *Workspace, x Ball, precBits int) Ball {
	if x.IsWide() || ws.Aborted() {
		return WideBall()
	}
	if x.IsZero() {
		return One(ws)
	}
	mark := ws.Mark()
	a := x.Abs()
	workP := precBits + 32
	e := Exp(ws, a, workP)
	res := Add(ws, e, Inv(ws, e, workP), workP).ScalePow2(-1)
	return ws.returnBall(mark, Round(ws, res, precBits))
}

// Tanh returns a certified Ball enclosing tanh(x) to precBits bits inside ws.
func Tanh(ws *Workspace, x Ball, precBits int) Ball {
	if x.IsWide() || ws.Aborted() {
		return WideBall()
	}
	if x.IsZero() {
		return Ball{}
	}
	mark := ws.Mark()
	neg := x.Negative
	a := x.Abs()
	am, ae := ballMagUpper(a)
	if am != 0 && ae+int64(bits.Len32(am)) <= -2 {
		// Small |a| <= 0.25: sinh(a) / sqrt(1 + sinh(a)^2) avoids cancellation!
		workP := precBits + 32
		s := Sinh(ws, a, workP)
		c := Sqrt(ws, Add(ws, One(ws), Sqr(ws, s, workP), workP), workP)
		res := Div(ws, s, c, precBits)
		res.Negative = neg
		return ws.returnBall(mark, res)
	}
	// Huge |a|: if a > (precBits + 16) * ln(2) / 2, then 0 < 1 - tanh(a) < 2*e^(-2a) < 2^(-precBits - 16).
	if alM, alE, ok := ballMagLower(a); ok {
		// Conservative lower bound: 2*a > precBits + 32 <=> a > precBits/2 + 16.
		if alE+int64(bits.Len32(alM)-1) >= int64(bits.Len(uint(precBits+64))) {
			res := One(ws)
			// Enclose [1 - 2^(-precBits-16), 1] with midpoint 1 - 2^(-precBits-17) and radius 2^(-precBits-17).
			halfErr := One(ws).ScalePow2(-int64(precBits + 17))
			res = Sub(ws, res, halfErr, precBits+32)
			res.RadMant, res.RadExp = radAdd(res.RadMant, res.RadExp, 1, -int64(precBits+17))
			res.Negative = neg
			return ws.returnBall(mark, Round(ws, res, precBits+32))
		}
	}
	// Single-pass exp(2a): tanh(a) = (exp(2a) - 1) / (exp(2a) + 1).
	workP := precBits + 32
	e2 := Exp(ws, a.ScalePow2(1), workP)
	one := One(ws)
	res := Div(ws, Sub(ws, e2, one, workP), Add(ws, e2, one, workP), precBits)
	res.Negative = neg
	return ws.returnBall(mark, res)
}

// Asinh returns a certified Ball enclosing asinh(x) to precBits bits inside ws.
func Asinh(ws *Workspace, x Ball, precBits int) Ball {
	if x.IsWide() || ws.Aborted() {
		return WideBall()
	}
	if x.IsZero() {
		return Ball{}
	}
	mark := ws.Mark()
	neg := x.Negative
	a := x.Abs()
	one := One(ws)
	workP := precBits + 48
	am, ae := ballMagUpper(a)
	if am != 0 && ae+int64(bits.Len32(am)) <= -1 {
		// |a| <= 0.5: 2 * atanh(a / (1 + sqrt(1 + a^2))) avoids cancellation!
		den := Add(ws, one, Sqrt(ws, Add(ws, one, Sqr(ws, a, workP), workP), workP), workP)
		res := Atanh(ws, Div(ws, a, den, workP), workP).ScalePow2(1)
		res.Negative = neg
		return ws.returnBall(mark, Round(ws, res, precBits))
	}
	// |a| > 0.5: ln(a + sqrt(a^2 + 1))
	arg := Add(ws, a, Sqrt(ws, Add(ws, Sqr(ws, a, workP), one, workP), workP), workP)
	res := Ln(ws, arg, workP)
	res.Negative = neg
	return ws.returnBall(mark, Round(ws, res, precBits))
}

// Acosh returns a certified Ball enclosing acosh(x) for x >= 1 to precBits bits inside ws.
func Acosh(ws *Workspace, x Ball, precBits int) Ball {
	if x.IsWide() || x.Negative || ws.Aborted() {
		return WideBall()
	}
	mark := ws.Mark()
	one := One(ws)
	workP := precBits + 48
	d := Sub(ws, x, one, workP)
	if d.IsZero() {
		ws.Release(mark)
		return Ball{}
	}
	if d.Negative {
		ws.Release(mark)
		return WideBall()
	}
	res := Asinh(ws, Sqrt(ws, d.ScalePow2(-1), workP), workP).ScalePow2(1)
	return ws.returnBall(mark, Round(ws, res, precBits))
}

// Atanh returns a certified Ball enclosing atanh(x) for |x| < 1 to precBits bits inside ws.
func Atanh(ws *Workspace, x Ball, precBits int) Ball {
	if x.IsWide() || ws.Aborted() {
		return WideBall()
	}
	if x.IsZero() {
		return Ball{}
	}
	mark := ws.Mark()
	neg := x.Negative
	a := x.Abs()
	one := One(ws)
	workP := precBits + 48

	am, ae := ballMagUpper(a)
	if am != 0 && ae+int64(bits.Len32(am)) <= -2 {
		// |a| <= 0.25: direct Paterson-Stockmeyer atanh series (zero cancellation).
		aShift := max(2, int(-(ae + int64(bits.Len32(am)))))
		res := atanhPS(ws, a, aShift, workP)
		res.Negative = neg
		return ws.returnBall(mark, Round(ws, res, precBits))
	}
	oneMinus := Sub(ws, one, a, workP)
	if oneMinus.Negative || oneMinus.IsZero() {
		ws.Release(mark)
		return WideBall()
	}
	onePlus := Add(ws, one, a, workP)
	res := Ln(ws, Div(ws, onePlus, oneMinus, workP), workP).ScalePow2(-1)
	res.Negative = neg
	return ws.returnBall(mark, Round(ws, res, precBits))
}

// Pow returns a certified Ball enclosing x^y = exp(y * ln(x)) for x > 0 to precBits bits inside ws.
func Pow(ws *Workspace, x, y Ball, precBits int) Ball {
	if x.IsWide() || y.IsWide() || ws.Aborted() {
		return WideBall()
	}
	if y.IsZero() {
		return One(ws)
	}
	if x.Negative {
		return WideBall()
	}
	if _, _, ok := ballMagLower(x); !ok {
		return WideBall()
	}
	mark := ws.Mark()
	// Estimate extra bits needed for y * ln(x) so exp(y * ln(x)) has precBits accuracy.
	extra := 64
	if yt := y.TopBit(); yt > 0 {
		extra += int(min(yt, 64))
	}
	workP := precBits + extra
	lx := Ln(ws, x, workP)
	prod := Mul(ws, y, lx, workP)
	res := Exp(ws, prod, precBits)
	return ws.returnBall(mark, res)
}

// --- Analytic tiny-argument / asymptotic range filters ---
// These allow decimal-level drivers to settle extreme exponents (such as
// Sin(1e-1000000), Cos(1e-1000000), Exp(1e-1000000), Tanh(1e1000000)) in O(1)
// without materializing millions of bits of binary precision.

// IsTinyOdd reports whether a positive argument with decimal adjusted exponent
// adj satisfies 2 * |x|^3 < 10^(adj - precision - 4), so that odd functions
// f(x) = x + O(x^3) (Sin, Tan, Atan, Asin, Sinh, Tanh, Asinh, Atanh) differ
// from x by strictly less than 10^(-4) of a p-digit ULP.
func IsTinyOdd(adj int64, precision uint32) bool {
	// 2 * (10^(adj+1))^3 < 10^(3*adj + 4) <= 10^(adj - precision - 4)
	// <=> 2*adj + 8 <= -int64(precision)
	return adj <= -(int64(precision)+10)/2
}

// IsTinyEven reports whether an argument with decimal adjusted exponent adj
// satisfies x^2 < 10^(-precision - 4), so that even functions f(x) = 1 + O(x^2)
// (Cos, Cosh) differ from 1 by strictly less than 10^(-4) of a p-digit ULP.
func IsTinyEven(adj int64, precision uint32) bool {
	// (10^(adj+1))^2 = 10^(2*adj + 2) <= 10^(-precision - 4)
	return adj <= -(int64(precision)+8)/2
}

// IsTinyExp reports whether an argument with decimal adjusted exponent adj
// satisfies |exp(x) - 1| < 2 * |x| < 10^(-precision - 4).
func IsTinyExp(adj int64, precision uint32) bool {
	return adj <= -int64(precision)-6
}

// IsHugeTanh reports whether a positive argument with decimal adjusted exponent
// adj satisfies 2 * exp(-2*x) < 10^(-precision - 4), so tanh(x) lies strictly
// in (1 - 10^(-precision - 4), 1).
func IsHugeTanh(adj int64, precision uint32) bool {
	// Need 2*x > (precision + 5) * ln(10) <=> x > 1.16 * (precision + 5).
	// Since x >= 10^adj, 10^adj > 2*(precision + 5) is strictly sufficient.
	if adj >= 12 {
		return true
	}
	if adj < 0 {
		return false
	}
	p10 := int64(1)
	for range adj {
		p10 *= 10
	}
	return p10 > 2*(int64(precision)+5)
}
