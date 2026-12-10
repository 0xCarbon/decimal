// SPDX-License-Identifier: Apache-2.0

package limbs

import (
	"encoding/binary"
	"math/bits"

	"github.com/0xCarbon/decimal/core/arith"
)

const (
	fromWordsDCThreshold  = 32
	toWordsDCThreshold    = 32
	binKaratsubaThreshold = 20
	radixStackWords       = 64
)

// Words64ToLimbsLen returns an upper bound on the number of base-10^18 limbs
// required to represent nWords little-endian 64-bit binary words.
func Words64ToLimbsLen(nWords int) int {
	if nWords <= 0 {
		return 0
	}
	// 64 / log2(10^18) = 1.070328873... < 1.0704.
	return nWords + nWords/10000*704 + ((nWords%10000)*704+9999)/10000
}

// LimbsToWords64Len returns an upper bound on the number of 64-bit binary words
// required to represent nLimbs base-10^18 limbs: ceil(60*nLimbs/64) = ceil(15*nLimbs/16).
func LimbsToWords64Len(nLimbs int) int {
	if nLimbs <= 0 {
		return 0
	}
	return nLimbs/16*15 + (nLimbs%16*15+15)/16
}

// FromWords64ArenaLimbs returns the heap arena size in uint64 elements allocated
// by FromWords64 for nWords 64-bit words (0 when the Horner path runs).
func FromWords64ArenaLimbs(nWords int) int {
	if nWords <= fromWordsDCThreshold {
		return 0
	}
	leaf := fromWordsDCThreshold
	levels := 1
	for leaf<<levels < nWords {
		levels++
	}
	preLevels := min(levels, precompRadixLevels)
	powTotal := pow2Pow64Off[preLevels]
	extraLen := 0
	if levels > preLevels {
		prevLen := pow2Pow64Off[preLevels] - pow2Pow64Off[preLevels-1]
		for k := preLevels; k < levels; k++ {
			prevLen *= 2
			extraLen += prevLen
		}
	}
	maxDim := max(Words64ToLimbsLen(nWords-(leaf<<(levels-1))), Words64ToLimbsLen(leaf<<(levels-1)))
	mulNeed := max(4*maxDim+mulSquareScratch(maxDim), MulScratch(maxDim, maxDim+1))
	outLen := Words64ToLimbsLen(nWords)
	recNeed := 3*outLen + levels*4
	total := powTotal + extraLen + mulNeed + recNeed
	if total <= 512 {
		return 0
	}
	return total
}

// ToWords64ArenaLimbs returns the heap arena size in uint64 elements allocated
// by ToWords64 for nLimbs base-10^18 limbs (0 when the Horner or stack path runs).
func ToWords64ArenaLimbs(nLimbs int) int {
	if nLimbs <= toWordsDCThreshold {
		return 0
	}
	leaf := toWordsDCThreshold
	const baseIdx = 0
	levels := 1
	for leaf<<levels < nLimbs {
		levels++
	}
	preAvail := precompRadixLevels - baseIdx
	preLevels := min(levels, preAvail)
	srcStart := powBase18Off[baseIdx]
	srcEnd := powBase18Off[baseIdx+preLevels]
	powTotal := srcEnd - srcStart
	extraLen := 0
	if levels > preLevels {
		prevLen := powBase18Off[baseIdx+preLevels] - powBase18Off[baseIdx+preLevels-1]
		for k := preLevels; k < levels; k++ {
			prevLen *= 2
			extraLen += prevLen
		}
	}
	maxDim := max(LimbsToWords64Len(nLimbs-(leaf<<(levels-1))), LimbsToWords64Len(leaf<<(levels-1)))
	mulNeed := max(4*maxDim+binKaratsubaScratch(maxDim), binMulScratch(maxDim, maxDim+1))
	outLen := LimbsToWords64Len(nLimbs)
	recNeed := 3*outLen + levels*4
	total := powTotal + extraLen + mulNeed + recNeed
	if total <= 512 {
		return 0
	}
	return total
}

// FromWords64 converts an unsigned little-endian base-2^64 magnitude words into
// little-endian base-10^18 limbs in dst (len >= Words64ToLimbsLen(len(words)))
// and returns the trimmed slice. Uses O(n^2) Horner for small inputs and
// divide-and-conquer binary splitting above fromWordsDCThreshold words.
func FromWords64(dst, words []uint64) []uint64 {
	words = Trim(words)
	n := len(words)
	if n == 0 {
		return dst[:0]
	}
	if n <= fromWordsDCThreshold {
		return fromWords64Horner(dst, words)
	}
	return fromWords64DC(dst, words)
}

func fromWords64Horner(dst, words []uint64) []uint64 {
	used := 0
	for i := len(words) - 1; i >= 0; i-- {
		carry := words[i]
		ds := dst[:used]
		for j, p := range ds {
			q, rem := DivBase128(p, carry)
			ds[j] = rem
			carry = q
		}
		for carry != 0 {
			if carry < Base {
				dst[used] = carry
				used++
				break
			}
			q, r := arith.DivPow10Word(carry, DigitsPerLimb)
			dst[used] = r
			carry = q
			used++
		}
	}
	return Trim(dst[:used])
}

func fromWords64DC(dst, words []uint64) []uint64 {
	n := len(words)
	leaf := fromWordsDCThreshold

	levels := 1
	for leaf<<levels < n {
		levels++
	}
	var powStart [32]int
	var powEnd [32]int

	// Compute total power storage needed (precomputed up to precompRadixLevels,
	// extended by squaring above 512 words).
	preLevels := min(levels, precompRadixLevels)
	powTotal := pow2Pow64Off[preLevels]
	extraLen := 0
	if levels > preLevels {
		prevLen := pow2Pow64Off[preLevels] - pow2Pow64Off[preLevels-1]
		for k := preLevels; k < levels; k++ {
			prevLen *= 2
			extraLen += prevLen
		}
	}

	maxDim := max(Words64ToLimbsLen(n-(leaf<<(levels-1))), Words64ToLimbsLen(leaf<<(levels-1)))
	mulNeed := max(4*maxDim+mulSquareScratch(maxDim), MulScratch(maxDim, maxDim+1))
	outLen := Words64ToLimbsLen(n)
	recNeed := 3*outLen + levels*4

	// Single flat arena holding power ladder + multiply scratch + recursion workspace.
	total := powTotal + extraLen + mulNeed + recNeed
	var stack [512]uint64
	var arena []uint64
	if total <= len(stack) {
		arena = stack[:total]
	} else {
		arena = make([]uint64, total)
	}
	for i := range powTotal {
		arena[i] = pow2Pow64Data[i]
	}
	for k := range preLevels {
		powStart[k] = pow2Pow64Off[k]
		powEnd[k] = pow2Pow64Off[k+1]
	}
	powData := arena[:powTotal+extraLen]
	mulWork := arena[powTotal+extraLen : powTotal+extraLen+mulNeed]
	recBuf := arena[powTotal+extraLen+mulNeed:]

	pos := powTotal
	for k := preLevels; k < levels; k++ {
		prev := powData[powStart[k-1]:powEnd[k-1]]
		sz := 2 * len(prev)
		next := powData[pos : pos+sz]
		Sqr(next, prev, mulWork)
		trimmed := Trim(next)
		powStart[k] = pos
		powEnd[k] = pos + len(trimmed)
		pos += sz
	}

	nOut := fromWords64Rec(dst, words, powData, powStart[:levels], powEnd[:levels], leaf, recBuf, mulWork)
	return dst[:nOut]
}

func fromWords64Rec(dst, words, powData []uint64, powStart, powEnd []int, leaf int, recBuf, mulWork []uint64) int {
	words = Trim(words)
	n := len(words)
	if n == 0 {
		return 0
	}
	if n <= leaf {
		return len(fromWords64Horner(dst, words))
	}
	// Largest k with split = leaf << k < n.
	k := 0
	for k+1 < len(powStart) && leaf<<(k+1) < n {
		k++
	}
	split := leaf << k
	loLimbs := Words64ToLimbsLen(split)
	hiMaxLimbs := Words64ToLimbsLen(n - split)
	pow := powData[powStart[k]:powEnd[k]]
	prodMax := hiMaxLimbs + len(pow)

	// Convert low half directly into dst[:loLimbs].
	loLen := fromWords64Rec(dst[:loLimbs], words[:split], powData, powStart, powEnd, leaf, recBuf, mulWork)
	lo := dst[:loLen]

	// Convert high half into recBuf[:hiMaxLimbs].
	hiBuf := recBuf[:hiMaxLimbs]
	hiLen := fromWords64Rec(hiBuf, words[split:], powData, powStart, powEnd, leaf, recBuf[hiMaxLimbs:], mulWork)
	if hiLen == 0 {
		return loLen
	}
	hi := hiBuf[:hiLen]

	// Multiply hi * pow into prodBuf (after hiBuf in recBuf).
	prodBuf := recBuf[hiMaxLimbs : hiMaxLimbs+prodMax]
	clear(prodBuf)
	MulWithScratch(prodBuf, hi, pow, mulWork)
	prod := Trim(prodBuf)

	if len(prod) >= len(lo) {
		c := addInPlaceShort(prod, lo)
		copy(dst, prod)
		if c != 0 {
			dst[len(prod)] = c
			return len(prod) + 1
		}
		return len(Trim(dst[:len(prod)]))
	}
	c := addInPlaceShort(lo, prod)
	if c != 0 {
		dst[len(lo)] = c
		return len(lo) + 1
	}
	return len(Trim(dst[:len(lo)]))
}

// ToWords64 converts little-endian base-10^18 limbs s into little-endian
// base-2^64 binary words in dst (len >= LimbsToWords64Len(len(s))) and returns
// the trimmed slice. Uses O(n^2) Horner for small inputs and divide-and-conquer
// binary splitting in base 2^64 above toWordsDCThreshold limbs.
func ToWords64(dst, s []uint64) []uint64 {
	s = Trim(s)
	n := len(s)
	if n == 0 {
		return dst[:0]
	}
	if n <= toWordsDCThreshold {
		return toWords64Horner(dst, s)
	}
	return toWords64DC(dst, s)
}

func toWords64Horner(dst, s []uint64) []uint64 {
	used := 0
	for i := len(s) - 1; i >= 0; i-- {
		carry := s[i]
		ws := dst[:used]
		for j, w := range ws {
			hi, lo := bits.Mul64(w, Base)
			var c uint64
			ws[j], c = bits.Add64(lo, carry, 0)
			carry = hi + c
		}
		if carry != 0 {
			dst[used] = carry
			used++
		}
	}
	return Trim(dst[:used])
}

func toWords64DC(dst, s []uint64) []uint64 {
	n := len(s)
	leaf := toWordsDCThreshold
	const baseIdx = 0

	levels := 1
	for leaf<<levels < n {
		levels++
	}
	var powStart [32]int
	var powEnd [32]int

	preAvail := precompRadixLevels - baseIdx
	preLevels := min(levels, preAvail)
	srcStart := powBase18Off[baseIdx]
	srcEnd := powBase18Off[baseIdx+preLevels]
	powTotal := srcEnd - srcStart
	extraLen := 0
	if levels > preLevels {
		prevLen := powBase18Off[baseIdx+preLevels] - powBase18Off[baseIdx+preLevels-1]
		for k := preLevels; k < levels; k++ {
			prevLen *= 2
			extraLen += prevLen
		}
	}

	maxDim := max(LimbsToWords64Len(n-(leaf<<(levels-1))), LimbsToWords64Len(leaf<<(levels-1)))
	mulNeed := max(4*maxDim+binKaratsubaScratch(maxDim), binMulScratch(maxDim, maxDim+1))
	outLen := LimbsToWords64Len(n)
	recNeed := 3*outLen + levels*4

	// Single flat arena holding power ladder + multiply scratch + recursion workspace.
	total := powTotal + extraLen + mulNeed + recNeed
	var stack [512]uint64
	var arena []uint64
	if total <= len(stack) {
		arena = stack[:total]
	} else {
		arena = make([]uint64, total)
	}
	for i := range powTotal {
		arena[i] = powBase18Data[srcStart+i]
	}
	for k := range preLevels {
		powStart[k] = powBase18Off[baseIdx+k] - srcStart
		powEnd[k] = powBase18Off[baseIdx+k+1] - srcStart
	}
	powData := arena[:powTotal+extraLen]
	mulWork := arena[powTotal+extraLen : powTotal+extraLen+mulNeed]
	recBuf := arena[powTotal+extraLen+mulNeed:]

	pos := powTotal
	for k := preLevels; k < levels; k++ {
		prev := powData[powStart[k-1]:powEnd[k-1]]
		sz := 2 * len(prev)
		next := powData[pos : pos+sz]
		binSqr(next, prev, mulWork)
		trimmed := Trim(next)
		powStart[k] = pos
		powEnd[k] = pos + len(trimmed)
		pos += sz
	}

	nOut := toWords64Rec(dst, s, powData, powStart[:levels], powEnd[:levels], leaf, recBuf, mulWork)
	return dst[:nOut]
}

func toWords64Rec(dst, s, powData []uint64, powStart, powEnd []int, leaf int, recBuf, mulWork []uint64) int {
	s = Trim(s)
	n := len(s)
	if n == 0 {
		return 0
	}
	if n <= leaf {
		return len(toWords64Horner(dst, s))
	}
	k := 0
	for k+1 < len(powStart) && leaf<<(k+1) < n {
		k++
	}
	split := leaf << k
	loWords := LimbsToWords64Len(split)
	hiMaxWords := LimbsToWords64Len(n - split)
	pow := powData[powStart[k]:powEnd[k]]
	prodMax := hiMaxWords + len(pow)

	loLen := toWords64Rec(dst[:loWords], s[:split], powData, powStart, powEnd, leaf, recBuf, mulWork)
	lo := dst[:loLen]

	hiBuf := recBuf[:hiMaxWords]
	hiLen := toWords64Rec(hiBuf, s[split:], powData, powStart, powEnd, leaf, recBuf[hiMaxWords:], mulWork)
	if hiLen == 0 {
		return loLen
	}
	hi := hiBuf[:hiLen]

	prodBuf := recBuf[hiMaxWords : hiMaxWords+prodMax]
	binMul(prodBuf[:len(hi)+len(pow)], hi, pow, mulWork)
	prod := Trim(prodBuf[:len(hi)+len(pow)])

	if len(prod) >= len(lo) {
		c := binAddInPlaceShort(prod, lo)
		copy(dst, prod)
		if c != 0 {
			dst[len(prod)] = c
			return len(prod) + 1
		}
		return len(Trim(dst[:len(prod)]))
	}
	// Rare: len(lo) > len(prod).
	c := binAddInPlaceShort(lo, prod)
	if c != 0 {
		dst[len(lo)] = c
		return len(lo) + 1
	}
	return len(Trim(dst[:len(lo)]))
}

// FromBigEndianBytes converts an unsigned big-endian byte magnitude src into
// little-endian base-10^18 limbs in dst (which must be large enough to hold
// the result) and returns the trimmed slice.
func FromBigEndianBytes(dst []uint64, src []byte) []uint64 {
	for len(src) > 0 && src[0] == 0 {
		src = src[1:]
	}
	if len(src) == 0 {
		return dst[:0]
	}
	nWords := (len(src) + 7) / 8
	var stack [radixStackWords]uint64
	var words []uint64
	if nWords <= len(stack) {
		words = stack[:nWords]
	} else {
		words = make([]uint64, nWords)
	}
	rem := len(src) % 8
	wi := nWords - 1
	pos := 0
	if rem > 0 {
		var lead uint64
		for range rem {
			lead = lead<<8 | uint64(src[pos])
			pos++
		}
		words[wi] = lead
		wi--
	}
	for ; pos < len(src); pos += 8 {
		words[wi] = binary.BigEndian.Uint64(src[pos : pos+8])
		wi--
	}
	return FromWords64(dst, words)
}

// AppendBigEndianBytes appends the minimal big-endian binary magnitude of
// little-endian base-10^18 limbs s to dst (nothing appended for zero).
func AppendBigEndianBytes(dst []byte, s []uint64) []byte {
	s = Trim(s)
	if len(s) == 0 {
		return dst
	}
	nWords := LimbsToWords64Len(len(s))
	var stack [radixStackWords]uint64
	var buf []uint64
	if nWords <= len(stack) {
		buf = stack[:nWords]
	} else {
		buf = make([]uint64, nWords)
	}
	words := ToWords64(buf, s)
	if len(words) == 0 {
		return dst
	}
	top := words[len(words)-1]
	var topBytes [8]byte
	binary.BigEndian.PutUint64(topBytes[:], top)
	start := 0
	for start < 7 && topBytes[start] == 0 {
		start++
	}
	dst = append(dst, topBytes[start:]...)
	for i := len(words) - 2; i >= 0; i-- {
		dst = binary.BigEndian.AppendUint64(dst, words[i])
	}
	return dst
}

// AppendLittleEndianBytes appends the minimal little-endian binary magnitude
// of little-endian base-10^18 limbs s to dst.
func AppendLittleEndianBytes(dst []byte, s []uint64) []byte {
	s = Trim(s)
	if len(s) == 0 {
		return dst
	}
	nWords := LimbsToWords64Len(len(s))
	var stack [radixStackWords]uint64
	var buf []uint64
	if nWords <= len(stack) {
		buf = stack[:nWords]
	} else {
		buf = make([]uint64, nWords)
	}
	words := ToWords64(buf, s)
	if len(words) == 0 {
		return dst
	}
	start := len(dst)
	for _, w := range words {
		dst = binary.LittleEndian.AppendUint64(dst, w)
	}
	for len(dst) > start && dst[len(dst)-1] == 0 {
		dst = dst[:len(dst)-1]
	}
	return dst
}

// --- Compact base-2^64 multiplication & squaring for ToWords64 ---

func binMulScratch(na, nb int) int {
	if na > nb {
		na, nb = nb, na
	}
	if na < binKaratsubaThreshold {
		return 0
	}
	if na == nb {
		return binKaratsubaScratch(na)
	}
	rem := nb % na
	return 2*na + max(binKaratsubaScratch(na), binMulScratch(rem, na))
}

func binKaratsubaScratch(n int) int {
	if n < binKaratsubaThreshold {
		return 0
	}
	hiLen := (n + 1) / 2
	return 4*hiLen + 1 + binKaratsubaScratch(hiLen)
}

func binSqrScratch(n int) int {
	if n < binKaratsubaThreshold {
		return 0
	}
	hiLen := (n + 1) / 2
	return 3*hiLen + 1 + binSqrScratch(hiLen)
}

func binMul(dst, a, b, work []uint64) {
	if len(a) > len(b) {
		a, b = b, a
	}
	na, nb := len(a), len(b)
	dst = dst[:na+nb]
	if na == 0 {
		clear(dst)
		return
	}
	if na < binKaratsubaThreshold {
		binMulSchoolbook(dst, a, b)
		return
	}
	if na == nb {
		binKaratsuba(dst, a, b, work)
		return
	}
	clear(dst)
	tmp := work[:2*na]
	sub := work[2*na:]
	off := 0
	for ; off+na <= nb; off += na {
		binKaratsuba(tmp, a, b[off:off+na], sub)
		binAddAtOffset(dst, off, tmp)
	}
	if rem := nb - off; rem > 0 {
		if rem >= binKaratsubaThreshold {
			need := binMulScratch(rem, na)
			tailWork := sub
			if len(tailWork) < need {
				tailWork = make([]uint64, need)
			}
			binMul(tmp[:na+rem], b[off:], a, tailWork)
		} else {
			binMulSchoolbook(tmp[:na+rem], b[off:], a)
		}
		binAddAtOffset(dst, off, tmp[:na+rem])
	}
}

func binMulSchoolbook(dst, a, b []uint64) {
	na, nb := len(a), len(b)
	dst = dst[:na+nb]
	clear(dst[:nb])
	for i, ai := range a {
		var carry uint64
		row := dst[i : i+nb]
		for j, bj := range b {
			hi, lo := bits.Mul64(ai, bj)
			var c1, c2 uint64
			lo, c1 = bits.Add64(lo, row[j], 0)
			lo, c2 = bits.Add64(lo, carry, 0)
			row[j] = lo
			carry = hi + c1 + c2
		}
		dst[i+nb] = carry
	}
}

func binSqr(dst, a, work []uint64) {
	n := len(a)
	dst = dst[:2*n]
	if n == 0 {
		return
	}
	if n < binKaratsubaThreshold {
		binSqrSchoolbook(dst, a)
		return
	}
	m := n / 2
	hiLen := n - m
	a0, a1 := a[:m], a[m:]
	z0 := dst[:2*m]
	z2 := dst[2*m : 2*n]
	binSqr(z0, a0, work)
	binSqr(z2, a1, work)

	sa := work[:hiLen]
	p := work[hiLen : 3*hiLen+1]
	sub := work[3*hiLen+1:]

	ca := binAddSplit(sa, a0, a1)
	binSqr(p[:2*hiLen], sa, sub)
	p[2*hiLen] = 0
	if ca != 0 {
		// (sa + 2^(64*hiLen))^2 = sa^2 + 2*sa*2^(64*hiLen) + 2^(128*hiLen)
		c := binAddInPlace(p[hiLen:2*hiLen], sa)
		c += binAddInPlace(p[hiLen:2*hiLen], sa)
		p[2*hiLen] += c + 1
	}
	binSubInPlacePropagate(p, z0)
	p[2*hiLen] -= binSubInPlace(p[:2*hiLen], z2)
	binAddAtOffset(dst, m, p)
}

func binSqrSchoolbook(dst, a []uint64) {
	n := len(a)
	dst = dst[:2*n]
	clear(dst)
	// Off-diagonal products a[i]*a[j] for i < j.
	for i := range n - 1 {
		ai := a[i]
		var carry uint64
		row := dst[2*i+1 : i+n]
		bs := a[i+1 : n]
		row = row[:len(bs)]
		for j, bj := range bs {
			hi, lo := bits.Mul64(ai, bj)
			var c1, c2 uint64
			lo, c1 = bits.Add64(lo, row[j], 0)
			lo, c2 = bits.Add64(lo, carry, 0)
			row[j] = lo
			carry = hi + c1 + c2
		}
		dst[i+n] = carry
	}
	// Double off-diagonal sum.
	var c uint64
	for i, v := range dst {
		dst[i] = v<<1 | c
		c = v >> 63
	}
	// Add diagonal squares a[i]^2.
	var carry uint64
	for i, ai := range a {
		hi, lo := bits.Mul64(ai, ai)
		var c1, c2 uint64
		lo, c1 = bits.Add64(lo, carry, 0)
		hi += c1 // hi <= 2^64-2 before +c1, so hi <= 2^64-1 (no overflow)
		dst[2*i], c2 = bits.Add64(dst[2*i], lo, 0)
		dst[2*i+1], carry = bits.Add64(dst[2*i+1], hi, c2)
	}
}

func binKaratsuba(dst, a, b, work []uint64) {
	n := len(a)
	if n < binKaratsubaThreshold {
		binMulSchoolbook(dst[:2*n], a, b)
		return
	}
	m := n / 2
	hiLen := n - m
	a0, a1 := a[:m], a[m:]
	b0, b1 := b[:m], b[m:]
	dst = dst[:2*n]
	z0 := dst[:2*m]
	z2 := dst[2*m : 2*n]
	binKaratsuba(z0, a0, b0, work)
	binKaratsuba(z2, a1, b1, work)

	sa := work[:hiLen]
	sb := work[hiLen : 2*hiLen]
	p := work[2*hiLen : 4*hiLen+1]
	sub := work[4*hiLen+1:]

	ca := binAddSplit(sa, a0, a1)
	cb := binAddSplit(sb, b0, b1)
	binKaratsuba(p[:2*hiLen], sa, sb, sub)
	p[2*hiLen] = 0
	if ca != 0 {
		p[2*hiLen] += binAddInPlace(p[hiLen:2*hiLen], sb)
	}
	if cb != 0 {
		p[2*hiLen] += binAddInPlace(p[hiLen:2*hiLen], sa)
	}
	if ca != 0 && cb != 0 {
		p[2*hiLen]++
	}
	binSubInPlacePropagate(p, z0)
	p[2*hiLen] -= binSubInPlace(p[:2*hiLen], z2)
	binAddAtOffset(dst, m, p)
}

func binAddSplit(dst, a0, a1 []uint64) uint64 {
	m := len(a0)
	hiLen := len(a1)
	dst = dst[:hiLen]
	a1 = a1[:hiLen]
	var c uint64
	for i, v0 := range a0 {
		dst[i], c = bits.Add64(v0, a1[i], c)
	}
	if hiLen > m {
		dst[m], c = bits.Add64(a1[m], 0, c)
	}
	return c
}

func binAddInPlace(dst, src []uint64) uint64 {
	n := len(src)
	dst = dst[:n]
	var c uint64
	for i, sv := range src {
		dst[i], c = bits.Add64(dst[i], sv, c)
	}
	return c
}

func binAddInPlaceShort(dst, src []uint64) uint64 {
	d := dst[:len(src)]
	var c uint64
	for i, sv := range src {
		d[i], c = bits.Add64(d[i], sv, c)
	}
	for i := len(src); c != 0 && i < len(dst); i++ {
		dst[i], c = bits.Add64(dst[i], 0, c)
	}
	return c
}

func binAddAtOffset(dst []uint64, off int, src []uint64) {
	if len(src) == 0 {
		return
	}
	d := dst[off : off+len(src)]
	var c uint64
	for i, sv := range src {
		d[i], c = bits.Add64(d[i], sv, c)
	}
	for i := off + len(src); c != 0 && i < len(dst); i++ {
		dst[i], c = bits.Add64(dst[i], 0, c)
	}
}

func binSubInPlace(dst, src []uint64) uint64 {
	n := len(src)
	dst = dst[:n]
	var b uint64
	for i, sv := range src {
		dst[i], b = bits.Sub64(dst[i], sv, b)
	}
	return b
}

func binSubInPlacePropagate(dst, src []uint64) {
	b := binSubInPlace(dst[:len(src)], src)
	for i := len(src); b != 0 && i < len(dst); i++ {
		dst[i], b = bits.Sub64(dst[i], 0, b)
	}
}
