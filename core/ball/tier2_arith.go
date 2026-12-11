// SPDX-License-Identifier: Apache-2.0

package ball

import (
	"math"
	"math/bits"

	"github.com/0xCarbon/decimal/core/arith"
	"github.com/0xCarbon/decimal/core/limbs"
)

const (
	// radBits is the mantissa bit width of Ball.RadMant (30 bits -> fits in uint32 with headroom).
	radBits       = 30
	radLimit      = uint64(1) << radBits
	binKaraThresh = 24
)

func precToWords(precBits int) int {
	if precBits < 64 {
		precBits = 64
	}
	return (precBits+63)/64 + 1
}

func trimWords(s []uint64) []uint64 {
	for len(s) > 0 && s[len(s)-1] == 0 {
		s = s[:len(s)-1]
	}
	return s
}

// radNorm normalizes m * 2^e into an upward-rounded (RadMant < 2^30, RadExp).
func radNorm(m uint64, e int64) (uint32, int64) {
	if m == 0 {
		return 0, 0
	}
	l := bits.Len64(m)
	if l > radBits {
		s := uint(l - radBits)
		mask := (uint64(1) << s) - 1
		rem := m & mask
		m >>= s
		e += int64(s)
		if rem != 0 {
			m++
			if m >= radLimit {
				// m == 1<<30 -> exact power of 2
				m >>= 1
				e++
			}
		}
	}
	return uint32(m), e
}

// radAdd returns an upward-rounded bound on m1*2^e1 + m2*2^e2.
func radAdd(m1 uint32, e1 int64, m2 uint32, e2 int64) (uint32, int64) {
	if m1 == wideRadMant || m2 == wideRadMant {
		return wideRadMant, 0
	}
	if m1 == 0 {
		return m2, e2
	}
	if m2 == 0 {
		return m1, e1
	}
	// Compare top bit positions (e + bits.Len32(m)) to avoid losing precision.
	t1 := e1 + int64(bits.Len32(m1))
	t2 := e2 + int64(bits.Len32(m2))
	if t1 < t2 {
		m1, e1, m2, e2 = m2, e2, m1, e1
		t1, t2 = t2, t1
	}
	// Now term 1 has >= top bit than term 2.
	if t1-t2 > 31 {
		// Term 2 is strictly below 1 ULP of (m1 << pad).
		// Normalize m1 to 30 bits, add 1.
		s1 := uint(radBits - bits.Len32(m1))
		v1 := (uint64(m1) << s1) + 1
		return radNorm(v1, e1-int64(s1))
	}
	// Align both to min(e1, e2) or shift into 64 bits.
	if e1 >= e2 {
		diff := uint(e1 - e2)
		if diff <= 33 {
			return radNorm((uint64(m1)<<diff)+uint64(m2), e2)
		}
		// Should be caught by t1-t2 > 31, fallback safely:
		return radNorm(uint64(m1)+1, e1)
	}
	diff := uint(e2 - e1)
	if diff <= 33 {
		return radNorm(uint64(m1)+(uint64(m2)<<diff), e1)
	}
	return radNorm(uint64(m2)+1, e2)
}

// radMul returns an upward-rounded bound on (m1*2^e1) * (m2*2^e2).
func radMul(m1 uint32, e1 int64, m2 uint32, e2 int64) (uint32, int64) {
	if m1 == wideRadMant || m2 == wideRadMant {
		return wideRadMant, 0
	}
	if m1 == 0 || m2 == 0 {
		return 0, 0
	}
	return radNorm(uint64(m1)*uint64(m2), e1+e2)
}

// radDivUpper returns an upward-rounded bound on (m1*2^e1) / (m2*2^e2) for m2 > 0.
func radDivUpper(m1 uint32, e1 int64, m2 uint32, e2 int64) (uint32, int64) {
	if m1 == wideRadMant || m2 == 0 || m2 == wideRadMant {
		return wideRadMant, 0
	}
	if m1 == 0 {
		return 0, 0
	}
	// Shift m1 left by 32 bits so quotient has >= 30 bits.
	num := uint64(m1) << 32
	den := uint64(m2)
	q := num / den
	if num%den != 0 {
		q++
	}
	return radNorm(q, e1-e2-32)
}

// midMagUpper returns an upward-rounded (m, e) >= |b.Mid| * 2^b.Exp.
func midMagUpper(b Ball) (uint32, int64) {
	mid := trimWords(b.Mid)
	if len(mid) == 0 {
		return 0, 0
	}
	n := len(mid)
	top := mid[n-1]
	l := bits.Len64(top)
	var v uint64
	var e int64
	var sticky bool
	for i := range n - 1 {
		if mid[i] != 0 {
			sticky = true
			break
		}
	}
	if l >= radBits {
		sh := uint(l - radBits)
		v = top >> sh
		if top&((uint64(1)<<sh)-1) != 0 {
			sticky = true
		}
		e = b.Exp + int64(n-1)*64 + int64(sh)
	} else {
		// Combine top word with bits from mid[n-2] if available.
		need := uint(radBits - l)
		if n >= 2 {
			v = top<<need | mid[n-2]>>(64-need)
			if mid[n-2]&((uint64(1)<<(64-need))-1) != 0 {
				sticky = true
			}
			// Re-check sticky for words 0..n-3
			sticky = mid[n-2]&((uint64(1)<<(64-need))-1) != 0
			for i := range n - 2 {
				if mid[i] != 0 {
					sticky = true
					break
				}
			}
			e = b.Exp + int64(n-1)*64 - int64(need)
		} else {
			v = top
			e = b.Exp
			sticky = false
		}
	}
	if sticky {
		v++
	}
	return radNorm(v, e)
}

// midMagLower returns a downward-rounded (m, e) <= |b.Mid| * 2^b.Exp (m > 0 if nonzero).
func midMagLower(b Ball) (uint32, int64) {
	mid := trimWords(b.Mid)
	if len(mid) == 0 {
		return 0, 0
	}
	n := len(mid)
	top := mid[n-1]
	l := bits.Len64(top)
	if l >= radBits {
		sh := uint(l - radBits)
		return uint32(top >> sh), b.Exp + int64(n-1)*64 + int64(sh)
	}
	if n >= 2 {
		need := uint(radBits - l)
		v := top<<need | mid[n-2]>>(64-need)
		return uint32(v), b.Exp + int64(n-1)*64 - int64(need)
	}
	return uint32(top), b.Exp
}

// ballMagUpper returns an upward-rounded upper bound on |b| = |Mid| + Rad.
func ballMagUpper(b Ball) (uint32, int64) {
	if b.IsWide() {
		return wideRadMant, 0
	}
	m, e := midMagUpper(b)
	return radAdd(m, e, b.RadMant, b.RadExp)
}

// ballMagLower returns a positive lower bound (m, e, true) on |Mid| - Rad,
// or (0, 0, false) if the ball may contain zero.
func ballMagLower(b Ball) (uint32, int64, bool) {
	if b.IsWide() {
		return 0, 0, false
	}
	mm, me := midMagLower(b)
	if mm == 0 {
		return 0, 0, false
	}
	if b.RadMant == 0 {
		return mm, me, true
	}
	// Align mm*2^me and b.RadMant*2^b.RadExp.
	tm := me + int64(bits.Len32(mm))
	tr := b.RadExp + int64(bits.Len32(b.RadMant))
	if tr > tm {
		return 0, 0, false
	}
	if tm-tr > 31 {
		// Rad < 1 ULP of normalized mm.
		s := uint(radBits - bits.Len32(mm))
		v := (uint64(mm) << s)
		if v <= 1 {
			return 0, 0, false
		}
		return uint32(v - 1), me - int64(s), true
	}
	// Both within 31 bits of each other: align to min(me, b.RadExp) in uint64.
	var vm, vr uint64
	var baseE int64
	if me >= b.RadExp {
		diff := uint(me - b.RadExp)
		if diff > 33 {
			// Rad is way smaller than 1 ULP of mm.
			if mm <= 1 {
				return 0, 0, false
			}
			return mm - 1, me, true
		}
		vm = uint64(mm) << diff
		vr = uint64(b.RadMant)
		baseE = b.RadExp
	} else {
		diff := uint(b.RadExp - me)
		if diff > 33 {
			return 0, 0, false
		}
		vm = uint64(mm)
		vr = uint64(b.RadMant) << diff
		baseE = me
	}
	if vm <= vr {
		return 0, 0, false
	}
	diffVal := vm - vr
	// Round DOWN into 30 bits.
	l := bits.Len64(diffVal)
	if l > radBits {
		sh := uint(l - radBits)
		return uint32(diffVal >> sh), baseE + int64(sh), true
	}
	return uint32(diffVal), baseE, true
}

// FromUint64 creates an exact Ball equal to (-1)^neg * v inside ws.
func FromUint64(ws *Workspace, v uint64, neg bool) Ball {
	if v == 0 {
		return Ball{}
	}
	m := ws.reserveRaw(1)
	m[0] = v
	return Ball{Mid: m, Negative: neg}
}

// FromInt64 creates an exact Ball equal to v inside ws.
func FromInt64(ws *Workspace, v int64) Ball {
	if v == 0 {
		return Ball{}
	}
	if v < 0 {
		return FromUint64(ws, uint64(-v), true)
	}
	return FromUint64(ws, uint64(v), false)
}

// One returns exact 1 as a Ball inside ws.
func One(ws *Workspace) Ball {
	return FromUint64(ws, 1, false)
}

// FromBall128 lifts a Ball128 to a certified Tier-2 Ball inside ws.
func FromBall128(ws *Workspace, b Ball128) Ball {
	if b.Rad == math.MaxUint64 {
		return WideBall()
	}
	if b.IsZero() {
		return Ball{}
	}
	rm, re := radNorm(b.Rad, b.Exp2)
	if b.M1 == 0 && b.M0 == 0 {
		return Ball{RadMant: rm, RadExp: re}
	}
	m := ws.reserveRaw(2)
	m[0], m[1] = b.M0, b.M1
	return Ball{Mid: trimWords(m), Exp: b.Exp2, RadMant: rm, RadExp: re, Negative: b.Neg}
}

// FromBall256 lifts a Ball256 to a certified Tier-2 Ball inside ws.
func FromBall256(ws *Workspace, b Ball256) Ball {
	if b.Rad == math.MaxUint64 {
		return WideBall()
	}
	if b.IsZero() {
		return Ball{}
	}
	rm, re := radNorm(b.Rad, b.Exp2)
	if b.M[0]|b.M[1]|b.M[2]|b.M[3] == 0 {
		return Ball{RadMant: rm, RadExp: re}
	}
	m := ws.reserveRaw(4)
	m[0], m[1], m[2], m[3] = b.M[0], b.M[1], b.M[2], b.M[3]
	return Ball{Mid: trimWords(m), Exp: b.Exp2, RadMant: rm, RadExp: re, Negative: b.Neg}
}

// Round rounds b to precBits bits (word-aligned), adding any truncation error into Rad.
func Round(ws *Workspace, b Ball, precBits int) Ball {
	if b.IsWide() || b.IsZero() {
		return b
	}
	mid := trimWords(b.Mid)
	if len(mid) == 0 {
		return Ball{RadMant: b.RadMant, RadExp: b.RadExp}
	}
	keep := precToWords(precBits)
	if len(mid) <= keep {
		b.Mid = mid
		return b
	}
	drop := len(mid) - keep
	var sticky bool
	for i := range drop {
		if mid[i] != 0 {
			sticky = true
			break
		}
	}
	rm, re := b.RadMant, b.RadExp
	if sticky {
		rm, re = radAdd(rm, re, 1, b.Exp+int64(drop)*64)
	}
	out := ws.reserveRaw(keep)
	copy(out, mid[drop:])
	return Ball{
		Mid:      out,
		Exp:      b.Exp + int64(drop)*64,
		RadMant:  rm,
		RadExp:   re,
		Negative: b.Negative,
	}
}

// --- Low-level base-2^64 slice arithmetic ---

func binAddSlices(dst, a, b []uint64) []uint64 {
	if len(a) < len(b) {
		a, b = b, a
	}
	var c uint64
	for i := range b {
		dst[i], c = bits.Add64(a[i], b[i], c)
	}
	for i := len(b); i < len(a); i++ {
		dst[i], c = bits.Add64(a[i], 0, c)
	}
	if c != 0 {
		dst[len(a)] = c
		return dst[:len(a)+1]
	}
	return trimWords(dst[:len(a)])
}

// binSubSlices computes dst = a - b assuming a >= b.
func binSubSlices(dst, a, b []uint64) []uint64 {
	var brw uint64
	for i := range b {
		dst[i], brw = bits.Sub64(a[i], b[i], brw)
	}
	for i := len(b); i < len(a); i++ {
		dst[i], brw = bits.Sub64(a[i], 0, brw)
	}
	return trimWords(dst[:len(a)])
}

func binAddInPlace(dst, src []uint64) {
	var c uint64
	for i := range src {
		dst[i], c = bits.Add64(dst[i], src[i], c)
	}
	for i := len(src); c != 0 && i < len(dst); i++ {
		dst[i], c = bits.Add64(dst[i], 0, c)
	}
}

func binSubInPlace(dst, src []uint64) {
	var brw uint64
	for i := range src {
		dst[i], brw = bits.Sub64(dst[i], src[i], brw)
	}
	for i := len(src); brw != 0 && i < len(dst); i++ {
		dst[i], brw = bits.Sub64(dst[i], 0, brw)
	}
}

func binMulSchoolbook(dst, a, b []uint64) {
	clear(dst[:len(a)+len(b)])
	for i, ai := range a {
		if ai == 0 {
			continue
		}
		var carry uint64
		for j, bj := range b {
			hi, lo := bits.Mul64(ai, bj)
			var c1, c2 uint64
			lo, c1 = bits.Add64(lo, dst[i+j], 0)
			lo, c2 = bits.Add64(lo, carry, 0)
			dst[i+j] = lo
			carry = hi + c1 + c2
		}
		dst[i+len(b)] = carry
	}
}

func binSqrSchoolbook(dst, a []uint64) {
	n := len(a)
	clear(dst[:2*n])
	// Off-diagonal terms.
	for i := range n - 1 {
		ai := a[i]
		if ai == 0 {
			continue
		}
		var carry uint64
		for j := i + 1; j < n; j++ {
			hi, lo := bits.Mul64(ai, a[j])
			var c1, c2 uint64
			lo, c1 = bits.Add64(lo, dst[i+j], 0)
			lo, c2 = bits.Add64(lo, carry, 0)
			dst[i+j] = lo
			carry = hi + c1 + c2
		}
		dst[i+n] = carry
	}
	// Double off-diagonal terms.
	var c uint64
	for i := 1; i < 2*n-1; i++ {
		next := dst[i] >> 63
		dst[i] = dst[i]<<1 | c
		c = next
	}
	dst[2*n-1] = c
	// Add diagonal terms a[i]^2.
	var carry uint64
	for i := range n {
		hi, lo := bits.Mul64(a[i], a[i])
		var c1, c2, c3 uint64
		dst[2*i], c1 = bits.Add64(dst[2*i], lo, 0)
		dst[2*i], c2 = bits.Add64(dst[2*i], carry, 0)
		dst[2*i+1], c3 = bits.Add64(dst[2*i+1], hi, c1+c2)
		carry = c3
	}
}

// binMul computes dst[:len(a)+len(b)] = a * b using schoolbook or Karatsuba.
func binMul(ws *Workspace, dst, a, b []uint64) []uint64 {
	a = trimWords(a)
	b = trimWords(b)
	na, nb := len(a), len(b)
	if na == 0 || nb == 0 {
		return dst[:0]
	}
	if na < nb {
		a, b = b, a
		na, nb = nb, na
	}
	if nb < binKaraThresh {
		binMulSchoolbook(dst, a, b)
		return trimWords(dst[:na+nb])
	}
	if !ws.Charge(uint64(na)) {
		return nil
	}
	// Unbalanced: strip-multiply in chunks of nb words.
	if na > 2*nb {
		clear(dst[:na+nb])
		mark := ws.Mark()
		tmp := ws.reserveRaw(2 * nb)
		for off := 0; off < na; off += nb {
			end := min(off+nb, na)
			prod := binMul(ws, tmp, a[off:end], b)
			binAddInPlace(dst[off:], prod)
		}
		ws.Release(mark)
		return trimWords(dst[:na+nb])
	}
	// Balanced Karatsuba: split at m = (na + 1) / 2.
	m := (na + 1) / 2
	if m >= nb {
		binMulSchoolbook(dst, a, b)
		return trimWords(dst[:na+nb])
	}
	a0, a1 := trimWords(a[:m]), trimWords(a[m:])
	b0, b1 := trimWords(b[:m]), trimWords(b[m:])

	clear(dst[:na+nb])
	z0 := binMul(ws, dst[:2*m], a0, b0)
	z2 := binMul(ws, dst[2*m:na+nb], a1, b1)

	mark := ws.Mark()
	sA := ws.reserveRaw(m + 1)
	sB := ws.reserveRaw(m + 1)
	sA = binAddSlices(sA, a0, a1)
	sB = binAddSlices(sB, b0, b1)
	z1Buf := ws.reserveRaw(len(sA) + len(sB) + 1)
	z1 := binMul(ws, z1Buf, sA, sB)
	if len(z1) > 0 {
		binSubInPlace(z1, z0)
		binSubInPlace(z1, z2)
		z1 = trimWords(z1)
		binAddInPlace(dst[m:], z1)
	}
	ws.Release(mark)
	return trimWords(dst[:na+nb])
}

// binSqr computes dst[:2*len(a)] = a * a using symmetric schoolbook or Karatsuba.
func binSqr(ws *Workspace, dst, a []uint64) []uint64 {
	a = trimWords(a)
	n := len(a)
	if n == 0 {
		return dst[:0]
	}
	if n < binKaraThresh {
		binSqrSchoolbook(dst, a)
		return trimWords(dst[:2*n])
	}
	if !ws.Charge(uint64(n)) {
		return nil
	}
	m := (n + 1) / 2
	a0, a1 := trimWords(a[:m]), trimWords(a[m:])
	clear(dst[:2*n])
	z0 := binSqr(ws, dst[:2*m], a0)
	z2 := binSqr(ws, dst[2*m:2*n], a1)

	mark := ws.Mark()
	sA := ws.reserveRaw(m + 1)
	sA = binAddSlices(sA, a0, a1)
	z1Buf := ws.reserveRaw(2*len(sA) + 1)
	z1 := binSqr(ws, z1Buf, sA)
	if len(z1) > 0 {
		binSubInPlace(z1, z0)
		binSubInPlace(z1, z2)
		z1 = trimWords(z1)
		binAddInPlace(dst[m:], z1)
	}
	ws.Release(mark)
	return trimWords(dst[:2*n])
}

// --- Core Tier-2 Ball Arithmetic ---

// Add returns a certified Ball enclosing a + b at precBits precision inside ws.
func Add(ws *Workspace, a, b Ball, precBits int) Ball {
	if a.IsWide() || b.IsWide() || ws.Aborted() {
		return WideBall()
	}
	if a.IsZero() {
		return Round(ws, b, precBits)
	}
	if b.IsZero() {
		return Round(ws, a, precBits)
	}
	aMid := trimWords(a.Mid)
	bMid := trimWords(b.Mid)
	if len(aMid) == 0 && len(bMid) == 0 {
		rm, re := radAdd(a.RadMant, a.RadExp, b.RadMant, b.RadExp)
		return Ball{RadMant: rm, RadExp: re}
	}
	if len(aMid) == 0 {
		rm, re := radAdd(a.RadMant, a.RadExp, b.RadMant, b.RadExp)
		return Round(ws, Ball{Mid: bMid, Exp: b.Exp, RadMant: rm, RadExp: re, Negative: b.Negative}, precBits)
	}
	if len(bMid) == 0 {
		rm, re := radAdd(a.RadMant, a.RadExp, b.RadMant, b.RadExp)
		return Round(ws, Ball{Mid: aMid, Exp: a.Exp, RadMant: rm, RadExp: re, Negative: a.Negative}, precBits)
	}

	// Order so a has >= TopBit than b.
	aTop := a.Exp + int64((len(aMid)-1)*64+bits.Len64(aMid[len(aMid)-1]))
	bTop := b.Exp + int64((len(bMid)-1)*64+bits.Len64(bMid[len(bMid)-1]))
	if aTop < bTop {
		a, b = b, a
		aMid, bMid = bMid, aMid
		aTop, bTop = bTop, aTop
	}

	// Far-gap shortcut: if b is completely below a's precision window, fold |b| + b.Rad into a.Rad.
	windowBits := int64(precToWords(precBits)*64 + 64)
	if aTop-bTop > windowBits {
		bm, be := ballMagUpper(b)
		rm, re := radAdd(a.RadMant, a.RadExp, bm, be)
		return Round(ws, Ball{Mid: aMid, Exp: a.Exp, RadMant: rm, RadExp: re, Negative: a.Negative}, precBits)
	}

	// Choose common base bit exponent:
	// - When adding same-sign operands or when magnitudes differ by >= 4x (aTop - bTop >= 2),
	//   at most 1 bit of cancellation can occur, so we can safely truncate below aTop - windowBits.
	// - When subtracting nearly equal magnitudes (aTop - bTop <= 1), keep all overlapping bits
	//   down to min(a.Exp, b.Exp) so exact cancellation (e.g. Payne-Hanek trig reduction, AGM diff)
	//   never throws away low significant bits before subtracting!
	minExp := min(a.Exp, b.Exp)
	baseExp := minExp
	if a.Negative == b.Negative || aTop-bTop >= 2 {
		baseExp = max(minExp, aTop-windowBits)
		// Round baseExp down to match a.Exp mod 64 so a needs zero bit shift.
		rem := (a.Exp - baseExp) & 63
		baseExp -= (64 - rem) & 63
		if baseExp < minExp {
			baseExp = minExp
		}
	}

	totalBits := aTop - baseExp + 2
	nWords := int((totalBits + 63) / 64)
	if nWords < 2 {
		nWords = 2
	}

	mark := ws.Mark()
	rm, re := radAdd(a.RadMant, a.RadExp, b.RadMant, b.RadExp)

	// Place shifted slice x into buf[:nWords] relative to baseExp, folding any dropped bits into (rm, re).
	place := func(buf, src []uint64, srcExp int64) {
		clear(buf)
		bitOff := srcExp - baseExp
		if bitOff >= 0 {
			wsOff := int(bitOff / 64)
			bs := uint(bitOff % 64)
			if bs == 0 {
				copy(buf[wsOff:], src)
			} else {
				inv := 64 - bs
				var prev uint64
				for i, w := range src {
					if wsOff+i < len(buf) {
						buf[wsOff+i] = w<<bs | prev
					}
					prev = w >> inv
				}
				if prev != 0 && wsOff+len(src) < len(buf) {
					buf[wsOff+len(src)] = prev
				}
			}
		} else {
			dropBits := uint64(-bitOff)
			dropWords := int(dropBits / 64)
			bs := uint(dropBits % 64)
			var dropped bool
			for i := 0; i < min(dropWords, len(src)); i++ {
				if src[i] != 0 {
					dropped = true
					break
				}
			}
			if dropWords < len(src) {
				if bs == 0 {
					copy(buf, src[dropWords:])
				} else {
					inv := 64 - bs
					if src[dropWords]&((uint64(1)<<bs)-1) != 0 {
						dropped = true
					}
					j := 0
					for i := dropWords; i < len(src)-1 && j < len(buf); i, j = i+1, j+1 {
						buf[j] = src[i]>>bs | src[i+1]<<inv
					}
					if j < len(buf) {
						buf[j] = src[len(src)-1] >> bs
					}
				}
			}
			if dropped {
				rm, re = radAdd(rm, re, 1, baseExp)
			}
		}
	}

	bufA := ws.reserveRaw(nWords)
	bufB := ws.reserveRaw(nWords)
	place(bufA, aMid, a.Exp)
	place(bufB, bMid, b.Exp)

	outBuf := ws.reserveRaw(nWords + 1)
	var out []uint64
	neg := a.Negative
	if a.Negative == b.Negative {
		out = binAddSlices(outBuf, trimWords(bufA), trimWords(bufB))
	} else {
		ta, tb := trimWords(bufA), trimWords(bufB)
		cmp := compareWords(ta, tb)
		switch {
		case cmp > 0:
			out = binSubSlices(outBuf, ta, tb)
		case cmp < 0:
			out = binSubSlices(outBuf, tb, ta)
			neg = b.Negative
		default:
			out = nil
			neg = false
		}
	}
	res := Round(ws, Ball{Mid: out, Exp: baseExp, RadMant: rm, RadExp: re, Negative: neg}, precBits)
	return ws.returnBall(mark, res)
}

func compareWords(a, b []uint64) int {
	a = trimWords(a)
	b = trimWords(b)
	if len(a) != len(b) {
		if len(a) < len(b) {
			return -1
		}
		return 1
	}
	for i := len(a) - 1; i >= 0; i-- {
		if a[i] != b[i] {
			if a[i] < b[i] {
				return -1
			}
			return 1
		}
	}
	return 0
}

// Sub returns a certified Ball enclosing a - b at precBits precision inside ws.
func Sub(ws *Workspace, a, b Ball, precBits int) Ball {
	return Add(ws, a, b.Negate(), precBits)
}

// Mul returns a certified Ball enclosing a * b at precBits precision inside ws.
func Mul(ws *Workspace, a, b Ball, precBits int) Ball {
	if a.IsWide() || b.IsWide() || ws.Aborted() {
		return WideBall()
	}
	if a.IsZero() || b.IsZero() {
		return Ball{}
	}
	aMid := trimWords(a.Mid)
	bMid := trimWords(b.Mid)

	// Propagated radius: |a_mid|*r_b + |b_mid|*r_a + r_a*r_b.
	var rm uint32
	var re int64
	if b.RadMant != 0 && len(aMid) > 0 {
		am, ae := midMagUpper(a)
		t1m, t1e := radMul(am, ae, b.RadMant, b.RadExp)
		rm, re = radAdd(rm, re, t1m, t1e)
	}
	if a.RadMant != 0 && len(bMid) > 0 {
		bm, be := midMagUpper(b)
		t2m, t2e := radMul(bm, be, a.RadMant, a.RadExp)
		rm, re = radAdd(rm, re, t2m, t2e)
	}
	if a.RadMant != 0 && b.RadMant != 0 {
		t3m, t3e := radMul(a.RadMant, a.RadExp, b.RadMant, b.RadExp)
		rm, re = radAdd(rm, re, t3m, t3e)
	}
	if len(aMid) == 0 || len(bMid) == 0 {
		return Ball{RadMant: rm, RadExp: re}
	}

	mark := ws.Mark()
	prodBuf := ws.reserveRaw(len(aMid) + len(bMid))
	prod := binMul(ws, prodBuf, aMid, bMid)
	if ws.Aborted() {
		ws.Release(mark)
		return WideBall()
	}
	res := Round(ws, Ball{
		Mid:      prod,
		Exp:      a.Exp + b.Exp,
		RadMant:  rm,
		RadExp:   re,
		Negative: a.Negative != b.Negative,
	}, precBits)
	return ws.returnBall(mark, res)
}

// Sqr returns a certified Ball enclosing a * a at precBits precision inside ws.
func Sqr(ws *Workspace, a Ball, precBits int) Ball {
	if a.IsWide() || ws.Aborted() {
		return WideBall()
	}
	if a.IsZero() {
		return Ball{}
	}
	aMid := trimWords(a.Mid)
	var rm uint32
	var re int64
	if a.RadMant != 0 {
		if len(aMid) > 0 {
			am, ae := midMagUpper(a)
			t1m, t1e := radMul(am, ae, a.RadMant, a.RadExp+1) // 2 * |a_mid| * r_a
			rm, re = radAdd(rm, re, t1m, t1e)
		}
		t2m, t2e := radMul(a.RadMant, a.RadExp, a.RadMant, a.RadExp)
		rm, re = radAdd(rm, re, t2m, t2e)
	}
	if len(aMid) == 0 {
		return Ball{RadMant: rm, RadExp: re}
	}
	mark := ws.Mark()
	prodBuf := ws.reserveRaw(2 * len(aMid))
	prod := binSqr(ws, prodBuf, aMid)
	if ws.Aborted() {
		ws.Release(mark)
		return WideBall()
	}
	res := Round(ws, Ball{
		Mid:     prod,
		Exp:     2 * a.Exp,
		RadMant: rm,
		RadExp:  re,
	}, precBits)
	return ws.returnBall(mark, res)
}

// MulUint64 returns a certified Ball enclosing a * k at precBits precision inside ws.
func MulUint64(ws *Workspace, a Ball, k uint64, precBits int) Ball {
	if a.IsWide() || ws.Aborted() {
		return WideBall()
	}
	if k == 0 || a.IsZero() {
		return Ball{}
	}
	if k == 1 {
		return Round(ws, a, precBits)
	}
	km, ke := radNorm(k, 0)
	rm, re := radMul(a.RadMant, a.RadExp, km, ke)
	aMid := trimWords(a.Mid)
	if len(aMid) == 0 {
		return Ball{RadMant: rm, RadExp: re}
	}
	mark := ws.Mark()
	out := ws.reserveRaw(len(aMid) + 1)
	var carry uint64
	for i, w := range aMid {
		hi, lo := bits.Mul64(w, k)
		var c uint64
		out[i], c = bits.Add64(lo, carry, 0)
		carry = hi + c
	}
	out[len(aMid)] = carry
	res := Round(ws, Ball{
		Mid:      trimWords(out),
		Exp:      a.Exp,
		RadMant:  rm,
		RadExp:   re,
		Negative: a.Negative,
	}, precBits)
	return ws.returnBall(mark, res)
}

// DivUint64 returns a certified Ball enclosing a / d (d > 0) at precBits precision inside ws.
func DivUint64(ws *Workspace, a Ball, d uint64, precBits int) Ball {
	if a.IsWide() || d == 0 || ws.Aborted() {
		return WideBall()
	}
	if a.IsZero() {
		return Ball{}
	}
	if d == 1 {
		return Round(ws, a, precBits)
	}
	// Divide radius by d (rounding up).
	var rm uint32
	var re int64
	if a.RadMant != 0 {
		dm, de := radNorm(d, 0)
		// Round denominator down for upper bound on a.Rad / d:
		// If d < 2^30, dm == d and de == 0 (exact!).
		// If d >= 2^30, floor(d >> sh) <= d.
		if l := bits.Len64(d); l > radBits {
			sh := uint(l - radBits)
			dm, de = uint32(d>>sh), int64(sh)
		}
		rm, re = radDivUpper(a.RadMant, a.RadExp, dm, de)
	}
	aMid := trimWords(a.Mid)
	if len(aMid) == 0 {
		return Ball{RadMant: rm, RadExp: re}
	}
	keep := precToWords(precBits)
	ext := max(0, keep-len(aMid)+1)
	total := len(aMid) + ext
	mark := ws.Mark()
	q := ws.reserveRaw(total)
	var rem uint64
	for i := total - 1; i >= 0; i-- {
		var w uint64
		if i >= ext {
			w = aMid[i-ext]
		}
		q[i], rem = bits.Div64(rem, w, d)
	}
	exp := a.Exp - int64(ext)*64
	if rem != 0 {
		rm, re = radAdd(rm, re, 1, exp)
	}
	res := Round(ws, Ball{
		Mid:      trimWords(q),
		Exp:      exp,
		RadMant:  rm,
		RadExp:   re,
		Negative: a.Negative,
	}, precBits)
	return ws.returnBall(mark, res)
}

// extractTop128 extracts a normalized Ball128 from the top 128 bits of nonzero a.Mid
// (scaled into [1, 2) with Exp2 = -127, exact midpoint for seeding Newton iterations).
func extractTop128(mid []uint64) Ball128 {
	n := len(mid)
	top := mid[n-1]
	lz := uint(bits.LeadingZeros64(top))
	var m1, m0 uint64
	if lz == 0 {
		m1 = top
		if n >= 2 {
			m0 = mid[n-2]
		}
	} else {
		inv := 64 - lz
		m1 = top << lz
		if n >= 2 {
			m1 |= mid[n-2] >> inv
			m0 = mid[n-2] << lz
			if n >= 3 {
				m0 |= mid[n-3] >> inv
			}
		}
	}
	return Ball128{M0: m0, M1: m1, Exp2: -127}
}

// Inv returns a certified Ball enclosing 1 / b at precBits precision using
// precision-doubling Newton iteration with certified residual error bound.
func Inv(ws *Workspace, b Ball, precBits int) Ball {
	if b.IsWide() || ws.Aborted() {
		return WideBall()
	}
	loM, loE, ok := ballMagLower(b)
	if !ok {
		return WideBall()
	}
	bMid := trimWords(b.Mid)
	if len(bMid) == 0 {
		return WideBall()
	}
	if !ws.Charge(uint64(precToWords(precBits))) {
		return WideBall()
	}

	mark := ws.Mark()
	// Normalize bMid into [1, 2): bNorm = bMid * 2^(-topBit + 1).
	pb := (len(bMid)-1)*64 + bits.Len64(bMid[len(bMid)-1])
	// bNorm has value in [1, 2), and b_mid_true = bNorm * 2^(b.Exp + pb - 1).
	scaleExp := b.Exp + int64(pb-1)
	bNorm := Ball{Mid: bMid, Exp: -int64(pb - 1)}

	// Seed y from exact 128-bit reciprocal of top 128 bits of bNorm (accurate to ~126 bits).
	y128 := extractTop128(bMid).Inv()
	y := FromBall128(ws, y128)
	y.RadMant, y.RadExp = 0, 0 // midpoint seed; we certify mathematically below

	targetPrec := precBits + 32
	one := One(ws)
	curPrec := 120
	var lastResM uint32
	var lastResE int64
	didStep := false

	for curPrec < targetPrec {
		if !ws.Charge(uint64(precToWords(curPrec))) {
			ws.Release(mark)
			return WideBall()
		}
		nextPrec := min(curPrec*2, targetPrec)
		workP := nextPrec + 32
		// Truncate bNorm to workP bits for faster intermediate Newton steps.
		bStep := bNorm
		if pb > workP+64 {
			bStep = Round(ws, bNorm, workP+32)
			bStep.RadMant, bStep.RadExp = 0, 0
		}
		// r = 1 - bStep * y
		by := Mul(ws, bStep, y, workP)
		r := Sub(ws, one, by, workP)
		if nextPrec >= targetPrec {
			// On final step, use full bNorm for certified residual!
			byFull := Mul(ws, bNorm, y, workP)
			r = Sub(ws, one, byFull, workP)
			lastResM, lastResE = ballMagUpper(r)
			didStep = true
		}
		// y = y + y * r
		corr := Mul(ws, y, r, workP)
		y = Add(ws, y, corr, workP)
		if nextPrec < targetPrec {
			// Strip accumulated intermediate rad (final step certifies exact residual).
			y.RadMant, y.RadExp = 0, 0
		}
		curPrec = nextPrec
	}

	// If precBits <= 96 (no Newton loop needed), still compute 1 certified residual!
	if !didStep {
		workP := targetPrec + 32
		byFull := Mul(ws, bNorm, y, workP)
		r := Sub(ws, one, byFull, workP)
		lastResM, lastResE = ballMagUpper(r)
		corr := Mul(ws, y, r, workP)
		y = Add(ws, y, corr, workP)
	}

	// Algebraic Newton error bound:
	//   |y_exact - 1/bNorm| <= r_upper^2 / bNorm <= r_upper^2 (since bNorm >= 1).
	// Total error of y as 1/bNorm is y.Rad + r_upper^2!
	r2m, r2e := radMul(lastResM, lastResE, lastResM, lastResE)
	y.RadMant, y.RadExp = radAdd(y.RadMant, y.RadExp, r2m, r2e)

	// Unscale by 2^(-scaleExp) and restore sign.
	y = y.ScalePow2(-scaleExp)
	y.Negative = b.Negative

	// Propagate input radius b.Rad:
	//   |1/(|b_mid| ± r_b) - 1/|b_mid|| <= r_b / (lo * |b_mid|) <= r_b / lo^2.
	if b.RadMant != 0 {
		lo2m, lo2e := radMul(loM, loE, loM, loE)
		// Note radMul rounds UP; for a lower bound on lo^2, compute directly rounding DOWN!
		sq := uint64(loM) * uint64(loM)
		l := bits.Len64(sq)
		var l2m uint32
		var l2e int64
		if l > radBits {
			sh := uint(l - radBits)
			l2m, l2e = uint32(sq>>sh), 2*loE+int64(sh)
		} else {
			l2m, l2e = uint32(sq), 2*loE
		}
		_, _ = lo2m, lo2e
		propM, propE := radDivUpper(b.RadMant, b.RadExp, l2m, l2e)
		y.RadMant, y.RadExp = radAdd(y.RadMant, y.RadExp, propM, propE)
	}

	res := Round(ws, y, precBits)
	return ws.returnBall(mark, res)
}

// Div returns a certified Ball enclosing a / b at precBits precision inside ws.
func Div(ws *Workspace, a, b Ball, precBits int) Ball {
	if a.IsWide() || b.IsWide() || ws.Aborted() {
		return WideBall()
	}
	if a.IsZero() {
		if _, _, ok := ballMagLower(b); !ok {
			return WideBall()
		}
		return Ball{}
	}
	mark := ws.Mark()
	invB := Inv(ws, b, precBits+16)
	res := Mul(ws, a, invB, precBits)
	return ws.returnBall(mark, res)
}

// Sqrt returns a certified Ball enclosing sqrt(a) for a >= 0 at precBits precision
// using precision-doubling Newton inverse-sqrt with certified residual error bound.
func Sqrt(ws *Workspace, a Ball, precBits int) Ball {
	if a.IsWide() || ws.Aborted() {
		return WideBall()
	}
	if a.IsZero() {
		return Ball{}
	}
	if a.Negative {
		return WideBall()
	}
	loM, loE, ok := ballMagLower(a)
	if !ok {
		return WideBall()
	}
	aMid := trimWords(a.Mid)
	if len(aMid) == 0 {
		return WideBall()
	}
	if !ws.Charge(uint64(precToWords(precBits))) {
		return WideBall()
	}

	mark := ws.Mark()
	// Normalize aMid into [1, 4) by factoring out an even power of 2:
	// aMid * 2^a.Exp = aNorm * 2^(2*k) where aNorm in [1, 4).
	pb := (len(aMid)-1)*64 + bits.Len64(aMid[len(aMid)-1])
	topBit := a.Exp + int64(pb-1) // 2^topBit <= aMid*2^a.Exp < 2^(topBit+1)
	k := topBit >> 1              // floor(topBit / 2), so topBit - 2*k in {0, 1}
	aNorm := Ball{Mid: aMid, Exp: a.Exp - 2*k}

	// Seed y = 1 / sqrt(aNorm) from 128-bit Sqrt + Inv (accurate to ~125 bits).
	a128 := extractTop128(aMid)
	a128.Exp2 = -127 + (topBit - 2*k)
	y128 := a128.Sqrt().Inv()
	y := FromBall128(ws, y128)
	y.RadMant, y.RadExp = 0, 0

	targetPrec := precBits + 32
	one := One(ws)
	curPrec := 120
	var lastResM uint32
	var lastResE int64
	didStep := false

	for curPrec < targetPrec {
		if !ws.Charge(uint64(precToWords(curPrec))) {
			ws.Release(mark)
			return WideBall()
		}
		nextPrec := min(curPrec*2, targetPrec)
		workP := nextPrec + 32
		aStep := aNorm
		if pb > workP+64 {
			aStep = Round(ws, aNorm, workP+32)
			aStep.RadMant, aStep.RadExp = 0, 0
		}
		y2 := Sqr(ws, y, workP)
		r := Sub(ws, one, Mul(ws, aStep, y2, workP), workP)
		if nextPrec >= targetPrec {
			r = Sub(ws, one, Mul(ws, aNorm, y2, workP), workP)
			lastResM, lastResE = ballMagUpper(r)
			didStep = true
		}
		// y = y + (y * r) / 2
		corr := Mul(ws, y, r, workP).ScalePow2(-1)
		y = Add(ws, y, corr, workP)
		if nextPrec < targetPrec {
			y.RadMant, y.RadExp = 0, 0
		}
		curPrec = nextPrec
	}
	if !didStep {
		workP := targetPrec + 32
		y2 := Sqr(ws, y, workP)
		r := Sub(ws, one, Mul(ws, aNorm, y2, workP), workP)
		lastResM, lastResE = ballMagUpper(r)
		corr := Mul(ws, y, r, workP).ScalePow2(-1)
		y = Add(ws, y, corr, workP)
	}

	// Certified inverse-sqrt Newton error:
	//   |1 - aNorm * y_exact^2| <= r^2 (for |r| < 1/4) => |y_exact - 1/sqrt(aNorm)| <= r^2.
	//   And sqrt(aNorm) = aNorm * y => |aNorm * y_exact - sqrt(aNorm)| <= aNorm * r^2 <= 4 * r^2!
	r2m, r2e := radMul(lastResM, lastResE, lastResM, lastResE)
	s := Mul(ws, aNorm, y, precBits+16)
	s.RadMant, s.RadExp = radAdd(s.RadMant, s.RadExp, r2m, r2e+2)
	s = s.ScalePow2(k)

	// Propagate input radius a.Rad:
	//   |sqrt(a_mid ± r) - sqrt(a_mid)| <= r / (sqrt(lo) + sqrt(a_mid)) <= r / (2 * sqrt(lo)).
	if a.RadMant != 0 {
		// Lower bound on sqrt(loM * 2^loE):
		// floor(sqrt(loM * 2^(even))) using float64 sqrt rounded down safely!
		sh := loE & 1
		scaled := uint64(loM) << uint(sh) // in [1, 2^31)
		rootF := math.Sqrt(float64(scaled))
		rootLo := uint32(rootF)
		if rootLo > 1 {
			rootLo-- // guaranteed <= sqrt(scaled)
		} else {
			rootLo = 1
		}
		rootExp := (loE - sh) / 2
		// 2 * sqrt(lo) >= rootLo * 2^(rootExp + 1).
		propM, propE := radDivUpper(a.RadMant, a.RadExp, rootLo, rootExp+1)
		s.RadMant, s.RadExp = radAdd(s.RadMant, s.RadExp, propM, propE)
	}

	res := Round(ws, s, precBits)
	return ws.returnBall(mark, res)
}

// Pow10 returns a certified Ball enclosing 10^k at precBits precision inside ws.
func Pow10(ws *Workspace, k int64, precBits int) Ball {
	if k == 0 {
		return One(ws)
	}
	if ws.Aborted() {
		return WideBall()
	}
	// Fast O(1) path using 256-bit precomputed table when precBits <= 230 and k fits in int32!
	if precBits <= 230 && k >= math.MinInt32 && k <= math.MaxInt32 {
		b256 := Pow10Ball256(int32(k))
		return Round(ws, FromBall256(ws, b256), precBits)
	}
	mark := ws.Mark()
	neg := k < 0
	var absK uint64
	if neg {
		absK = uint64(-k)
	} else {
		absK = uint64(k)
	}
	// Work with 10^absK = 5^absK * 2^absK!
	// Binary powering of 5 at precBits + 32 + log2(absK) bits.
	workP := precBits + 48 + bits.Len64(absK)
	base := FromUint64(ws, 5, false)
	res := One(ws)
	for absK != 0 {
		if !ws.Charge(uint64(precToWords(workP))) {
			ws.Release(mark)
			return WideBall()
		}
		if absK&1 != 0 {
			res = Mul(ws, res, base, workP)
		}
		absK >>= 1
		if absK != 0 {
			base = Sqr(ws, base, workP)
		}
	}
	if neg {
		res = Inv(ws, res, precBits+16)
		res = res.ScalePow2(k) // divide by 2^|k| = scale by k
	} else {
		res = res.ScalePow2(k) // multiply by 2^k
	}
	res = Round(ws, res, precBits)
	return ws.returnBall(mark, res)
}

// DecimalToBall converts an arbitrary-precision decimal value
// (-1)^neg * coeff18 * 10^exp10 (with little-endian base-10^18 limbs coeff18)
// into a certified Ball at precBits precision inside ws.
func DecimalToBall(ws *Workspace, coeff18 []uint64, exp10 int64, neg bool, precBits int) Ball {
	coeff18 = limbs.Trim(coeff18)
	if len(coeff18) == 0 {
		return Ball{}
	}
	if ws.Aborted() {
		return WideBall()
	}
	mark := ws.Mark()
	// Keep only the top limbs needed for precBits + 64 bits; bound any dropped limbs in Rad.
	// Each base-10^18 limb holds ~59.79 bits.
	maxLimbs := (precBits+128)/59 + 2
	var b Ball
	effectiveExp10 := exp10
	if len(coeff18) > maxLimbs {
		drop := len(coeff18) - maxLimbs
		var sticky bool
		for i := range drop {
			if coeff18[i] != 0 {
				sticky = true
				break
			}
		}
		topLimbs := coeff18[drop:]
		wLen := limbs.LimbsToWords64Len(len(topLimbs))
		wBuf := ws.reserveRaw(wLen)
		words := limbs.ToWords64(wBuf, topLimbs)
		b = Ball{Mid: words, Negative: neg}
		if sticky {
			// Dropped value is in (0, 1) in units of topLimbs[0] = 1 * 2^0.
			b.RadMant, b.RadExp = 1, 0
		}
		effectiveExp10 += int64(drop) * limbs.DigitsPerLimb
	} else {
		wLen := limbs.LimbsToWords64Len(len(coeff18))
		wBuf := ws.reserveRaw(wLen)
		words := limbs.ToWords64(wBuf, coeff18)
		b = Ball{Mid: words, Negative: neg}
	}
	if effectiveExp10 != 0 {
		p10 := Pow10(ws, effectiveExp10, precBits+32)
		b = Mul(ws, b, p10, precBits+16)
	}
	b = Round(ws, b, precBits)
	return ws.returnBall(mark, b)
}

// BallRoundDecimal certifies the GDA rounding prefix of b for precision digits
// (and optional guarded Etiny) into base-10^18 limbs suitable for roundContext.
//
// When decided is true:
//   - limbs18 is floor(|v| / 10^exp10) in little-endian base-10^18 limbs (with
//     capacity len(limbs18)+1 and zeroed carry slot limbs18[:len+1]),
//   - exp10 is tPrime = adj - precision + 1 (raised to etiny when guarded),
//   - half is the certified HalfClass of the discarded fraction,
//   - neg is the proved sign of v.
//
// When decided is false (zero straddle, power-of-10 straddle, or TMD boundary),
// the caller should double working precision and re-evaluate.
func BallRoundDecimal(ws *Workspace, b Ball, precision uint32, etiny int64, guarded bool) (limbs18 []uint64, exp10 int64, half arith.HalfClass, neg bool, decided bool) {
	if precision == 0 || b.IsWide() || ws.Aborted() {
		return nil, 0, 0, false, false
	}
	if b.IsZero() {
		out := ws.reserveRaw(1)
		out[0] = 0
		return out[:0], 0, arith.HalfExact, false, true
	}
	// Must prove strict sign (ball excludes 0).
	loM, loE, ok := ballMagLower(b)
	if !ok {
		return nil, 0, 0, false, false
	}
	neg = b.Negative
	pos := b.Abs()

	// Estimate adj = floor(log10(|mid|)) using loM, loE and 64-bit log10(2).
	// floor(log10(2) * 2^64) = 0x4d104d427de7fbcc gives adj within +-1 for all |bitPos| <= 2^62.
	const log10Of2Q64 uint64 = 0x4d104d427de7fbcc
	bitPos := loE + int64(bits.Len32(loM)-1)
	var adj int64
	if bitPos >= 0 {
		hi, _ := bits.Mul64(uint64(bitPos), log10Of2Q64)
		adj = int64(hi)
	} else {
		hi, lo := bits.Mul64(uint64(-bitPos), log10Of2Q64)
		adj = -int64(hi)
		if lo != 0 {
			adj--
		}
	}

	// Quick guarded tiny check: if upper bound < 0.25 * 10^etiny, it is strictly below half a quantum!
	if guarded && adj < etiny-2 {
		upM, upE := ballMagUpper(pos)
		upBit := upE + int64(bits.Len32(upM))
		// Check 2^upBit < 0.5 * 10^etiny <=> upBit < etiny * log2(10) - 1.
		// Using log2(10) = 3.321928094887362..., conservative lower bound 3.32192809...
		// For etiny >= 0: etiny * 3.321928; for etiny < 0: etiny * 3.321929.
		// Simply compare (upBit + 4) * 78913 < etiny * 262144 (exact conservative bound).
		// Wait: better to just let the scaling below check yHi < 0.5 when tPrime == etiny,
		// UNLESS etiny - adj is huge (> 100), in which case 10^(etiny - adj) is guaranteed huge!
		if etiny-adj > 16 {
			// Verify strictly: |b| < 2^upBit and 10^(etiny-2) > 2^(floor((etiny-2)*3.32192)).
			// Since adj = floor(log10(lo)) and upBit - bitPos <= 2 (narrow ball), adj < etiny - 16
			// guarantees |b| < 10^(etiny - 10) << 0.5 * 10^etiny!
			if upBit-bitPos < 16 {
				out := ws.reserveRaw(1)
				out[0] = 0
				return out[:0], etiny, arith.HalfBelow, neg, true
			}
		}
	}

	p := int64(precision)
	tPrime := adj - p + 1
	if guarded && tPrime < etiny {
		tPrime = etiny
	}

	// Required working precision for scaling by 10^(-tPrime) and separating endpoints:
	// p decimal digits ≈ 3.33*p bits + 64 guard bits.
	scalePrec := max(b.PrecisionBits()+32, int(p*4)+96)
	mark := ws.Mark()

	for range 2 {
		var y Ball
		if tPrime == 0 {
			y = pos
		} else {
			p10 := Pow10(ws, -tPrime, scalePrec)
			y = Mul(ws, pos, p10, scalePrec)
		}
		if y.IsWide() || ws.Aborted() {
			ws.Release(mark)
			return nil, 0, 0, false, false
		}

		// Split certified lower and upper bounds of y into integer words + half-comparison!
		intLo, hcLo, intHi, hcHi, okSplit := splitBallIntHalf(ws, y)
		if !okSplit {
			ws.Release(mark)
			return nil, 0, 0, false, false
		}

		// Check if adj estimate was off by ±1 (only when not clamped at etiny).
		// Convert intLo and intHi digit counts? Faster: if intLo == intHi, convert ONCE!
		sameInt := compareWords(intLo, intHi) == 0
		if !sameInt {
			// Could be straddling a grid point or power of 10, OR our adj estimate was off
			// and y >= 10^p (still won't help if y straddles an integer, wait: if y >= 10^p,
			// scaling down by 10 makes it 10× narrower relative to integer grid!).
			// Check if intLo >= 10^p by converting intLo to decimal limbs!
			n18 := limbs.Words64ToLimbsLen(len(intLo)) + 1
			dLo := limbs.FromWords64(ws.reserveRaw(n18), intLo)
			if limbs.Digits(dLo) > uint64(precision) && (!guarded || tPrime >= etiny) {
				adj++
				tPrime = adj - p + 1
				if guarded && tPrime < etiny {
					tPrime = etiny
				}
				continue
			}
			ws.Release(mark)
			return nil, 0, 0, false, false
		}

		// intLo == intHi! Convert to base-10^18 limbs once.
		n18 := limbs.Words64ToLimbsLen(len(intLo)) + 1
		dBuf := ws.reserveRaw(n18)
		d := limbs.FromWords64(dBuf, intLo)
		digs := limbs.Digits(d)

		if digs > uint64(precision) {
			adj++
			tPrime = adj - p + 1
			if guarded && tPrime < etiny {
				tPrime = etiny
			}
			continue
		}
		if digs < uint64(precision) && (!guarded || tPrime > etiny) {
			adj--
			tPrime = adj - p + 1
			if guarded && tPrime < etiny {
				tPrime = etiny
			}
			continue
		}

		// Classify fractional part from [hcLo, hcHi]:
		// Note: hcLo is lower bound's HalfClass, hcHi is upper bound's HalfClass.
		var hc arith.HalfClass
		switch {
		case y.RadMant == 0 && hcLo == arith.HalfExact && hcHi == arith.HalfExact:
			hc = arith.HalfExact
		case hcLo == arith.HalfBelow && hcHi == arith.HalfBelow:
			hc = arith.HalfBelow
		case hcLo == arith.HalfAbove && hcHi == arith.HalfAbove:
			hc = arith.HalfAbove
		default:
			ws.Release(mark)
			return nil, 0, 0, false, false
		}

		// Copy result base-10^18 limbs (with spare zero carry limb) into caller-safe ws slice.
		resLen := len(d)
		ws.Release(mark)
		out := ws.reserveRaw(resLen + 1)
		copy(out, d)
		out[resLen] = 0
		return out[:resLen], tPrime, hc, neg, true
	}

	ws.Release(mark)
	return nil, 0, 0, false, false
}

// splitBallIntHalf computes exact floor(y_lo), half-class of frac(y_lo),
// exact floor(y_hi), and half-class of frac(y_hi) for a positive Ball y.
func splitBallIntHalf(ws *Workspace, y Ball) (intLo []uint64, hcLo arith.HalfClass, intHi []uint64, hcHi arith.HalfClass, ok bool) {
	if y.IsWide() || y.Negative {
		return nil, 0, nil, 0, false
	}
	mid := trimWords(y.Mid)
	if len(mid) == 0 {
		if y.RadMant == 0 {
			return nil, arith.HalfExact, nil, arith.HalfExact, true
		}
		return nil, 0, nil, 0, false
	}
	// If Rad == 0, split midpoint directly.
	if y.RadMant == 0 {
		iPart, hc := splitUnsignedWords(ws, mid, y.Exp)
		return iPart, hc, iPart, hc, true
	}
	// Form exact y_lo = mid*2^Exp - RadMant*2^RadExp and y_hi = mid*2^Exp + RadMant*2^RadExp
	// at common exponent baseE = min(y.Exp, y.RadExp).
	// If y.RadExp << y.Exp - 128 (radius far below binary point and mid's LSB), cap baseE cleanly!
	baseE := min(y.Exp, y.RadExp)
	// Cap huge negative shift if mid is an integer and rad is way below -1 (e.g. rad = 2^-10000):
	// We only need exact bits down to min(y.Exp, -2) to classify 0 vs 0.5 vs 1!
	minNeeded := min(y.Exp, -2)
	radSticky := false
	radShiftExp := y.RadExp
	if baseE < minNeeded-64 {
		// Radius is strictly < 2^(minNeeded - 34) < 1 ULP of minNeeded!
		baseE = minNeeded
		radSticky = true
	}

	// Build shifted mid and rad at baseE.
	topBit := max(y.Exp+int64(len(mid)*64), y.RadExp+32) + 64
	if topBit < baseE+64 {
		topBit = baseE + 64
	}
	nW := int((topBit-baseE+63)/64) + 1
	mBuf := ws.Reserve(nW)
	// Place mid shifted left by (y.Exp - baseE) >= 0.
	mOff := uint64(y.Exp - baseE)
	mW := int(mOff / 64)
	mB := uint(mOff % 64)
	if mB == 0 {
		copy(mBuf[mW:], mid)
	} else {
		inv := 64 - mB
		var prev uint64
		for i, w := range mid {
			mBuf[mW+i] = w<<mB | prev
			prev = w >> inv
		}
		if prev != 0 {
			mBuf[mW+len(mid)] = prev
		}
	}

	rBuf := ws.Reserve(nW)
	if radSticky {
		// Upper bound on tiny radius is 1 ULP at baseE!
		rBuf[0] = 1
	} else {
		rOff := uint64(radShiftExp - baseE)
		rW := int(rOff / 64)
		rB := uint(rOff % 64)
		rBuf[rW] = uint64(y.RadMant) << rB
		if rB > 0 && uint64(y.RadMant)>>(64-rB) != 0 {
			rBuf[rW+1] = uint64(y.RadMant) >> (64 - rB)
		}
	}

	// Check mBuf > rBuf (strictly positive lower bound).
	tm := trimWords(mBuf)
	tr := trimWords(rBuf)
	if compareWords(tm, tr) <= 0 {
		return nil, 0, nil, 0, false
	}

	loBuf := ws.reserveRaw(nW)
	hiBuf := ws.reserveRaw(nW + 1)
	loWords := binSubSlices(loBuf, tm, tr)
	hiWords := binAddSlices(hiBuf, tm, tr)

	intLo, hcLo = splitUnsignedWords(ws, loWords, baseE)
	intHi, hcHi = splitUnsignedWords(ws, hiWords, baseE)
	return intLo, hcLo, intHi, hcHi, true
}

// splitUnsignedWords splits unsigned words * 2^exp into integer part (words) and HalfClass of fraction.
func splitUnsignedWords(ws *Workspace, words []uint64, exp int64) ([]uint64, arith.HalfClass) {
	words = trimWords(words)
	if len(words) == 0 {
		return nil, arith.HalfExact
	}
	if exp >= 0 {
		// Pure integer: shift left by exp bits.
		wOff := int(exp / 64)
		bOff := uint(exp % 64)
		out := ws.Reserve(len(words) + wOff + 1)
		if bOff == 0 {
			copy(out[wOff:], words)
		} else {
			inv := 64 - bOff
			var prev uint64
			for i, w := range words {
				out[wOff+i] = w<<bOff | prev
				prev = w >> inv
			}
			if prev != 0 {
				out[wOff+len(words)] = prev
			}
		}
		return trimWords(out), arith.HalfExact
	}
	// exp < 0: binary point is at bit s = -exp > 0.
	s := uint64(-exp)
	sW := int(s / 64)
	sB := uint(s % 64)

	// Extract integer part: words >> s.
	var intPart []uint64
	if sW < len(words) {
		nInt := len(words) - sW
		out := ws.reserveRaw(nInt)
		if sB == 0 {
			copy(out, words[sW:])
		} else {
			inv := 64 - sB
			for i := range nInt - 1 {
				out[i] = words[sW+i]>>sB | words[sW+i+1]<<inv
			}
			out[nInt-1] = words[len(words)-1] >> sB
		}
		intPart = trimWords(out)
	}

	// Classify fractional part:
	// Half bit is at bit position (s - 1).
	halfBitPos := s - 1
	hbW := int(halfBitPos / 64)
	hbB := uint(halfBitPos % 64)

	var halfBit uint64
	if hbW < len(words) {
		halfBit = (words[hbW] >> hbB) & 1
	}
	// Sticky = any bit strictly below halfBitPos is nonzero.
	sticky := false
	for i := 0; i < min(hbW, len(words)); i++ {
		if words[i] != 0 {
			sticky = true
			break
		}
	}
	if !sticky && hbW < len(words) && hbB > 0 {
		if words[hbW]&((uint64(1)<<hbB)-1) != 0 {
			sticky = true
		}
	}

	switch {
	case halfBit == 0 && !sticky:
		return intPart, arith.HalfExact
	case halfBit == 0 && sticky:
		return intPart, arith.HalfBelow
	case halfBit == 1 && !sticky:
		return intPart, arith.HalfEqual
	default:
		return intPart, arith.HalfAbove
	}
}
