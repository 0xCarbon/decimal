// SPDX-License-Identifier: Apache-2.0

package simd

import (
	"math"
	"math/rand/v2"
	"slices"
	"testing"
)

var arithTestLengths = []int{
	0, 1, 2, 3, 4, 5, 6, 7, 8, 9, 15, 16, 17, 31, 32, 33,
	63, 64, 65, 127, 128, 129, 255, 256, 257, 511, 512, 1000, 1024, 1025, 4096,
}

func makePair(mag uint64, exp int32, neg bool) (uint64, uint64) {
	meta := uint64(uint32(exp))
	if neg && mag != 0 {
		meta |= decSignBit
	}
	return mag, meta
}

type arithKernelSet struct {
	name             string
	sumDec64         func([]uint64) (uint64, uint64, bool, bool)
	sumDec64Mixed    func([]uint64) (uint64, uint64, int32, bool, bool)
	sumDecQuads      func([]uint64) (uint64, uint64, bool, bool)
	sumDecQuadsMixed func([]uint64) (uint64, uint64, int32, bool, bool)
	addDec64         func(dst, a, b []uint64) int
	subDec64         func(dst, a, b []uint64) int
	cmpDec64         func(dst []int8, a, b []uint64) int
	sumInt64         func([]int64) (int64, bool)
	addInt64         func(dst, a, b []int64) bool
	subInt64         func(dst, a, b []int64) bool
	cmpInt64         func(dst []int8, a, b []int64)
	scaleAccumU32    func(coeffs, scales []uint32) (uint64, uint64)
	scaleU32ToU64    func(dst []uint64, coeffs, scales []uint32)
	limbAdd18        func(dst, a, b []uint64) uint64
	limbSub18        func(dst, a, b []uint64) uint64
	limbCmp18        func(a, b []uint64) int
	limbMulSmall18   func(dst, a []uint64, m uint64) uint64
	limbMulAdd9      func(acc []uint64, a []uint32, m uint32)
}

func runArithDifferentialSuite(t *testing.T, k arithKernelSet) {
	t.Helper()

	t.Run("SumDec64Pairs", func(t *testing.T) {
		rng := rand.New(rand.NewPCG(101, 202))
		for _, n := range arithTestLengths {
			pairs := make([]uint64, 2*n)
			exp := int32(-2)
			for i := range n {
				mag := rng.Uint64N(1_000_000_000_000_000) // < 2^60 fast path
				pairs[2*i], pairs[2*i+1] = makePair(mag, exp, rng.IntN(2) == 1)
			}
			checkSumDec64 := func(label string, p []uint64) {
				t.Helper()
				gLo, gHi, gNeg, gSame := k.sumDec64(p)
				wLo, wHi, wNeg, wSame := SumDec64PairsScalar(p)
				if gLo != wLo || gHi != wHi || gNeg != wNeg || gSame != wSame {
					t.Fatalf("%s %s (n=%d): got=(%d,%d,%v,%v) want=(%d,%d,%v,%v)",
						k.name, label, len(p)/2, gLo, gHi, gNeg, gSame, wLo, wHi, wNeg, wSame)
				}
			}
			checkSumDec64("random-fast", pairs)

			// Exact boundary values near 2^60 and MaxUint64.
			if n > 0 {
				edge := make([]uint64, 2*n)
				vals := []uint64{0, 1, (1 << 60) - 1, 1 << 60, math.MaxInt64, math.MaxUint64}
				for i := range n {
					mag := vals[i%len(vals)]
					edge[2*i], edge[2*i+1] = makePair(mag, -4, i%2 == 1)
				}
				checkSumDec64("boundary-cancel", edge)

				// All MaxUint64 positive (tests 128-bit magHi > 0).
				for i := range n {
					edge[2*i], edge[2*i+1] = makePair(math.MaxUint64, 7, false)
				}
				checkSumDec64("all-max-pos", edge)

				// All MaxUint64 negative (tests negative 128-bit magHi > 0).
				for i := range n {
					edge[2*i], edge[2*i+1] = makePair(math.MaxUint64, 7, true)
				}
				checkSumDec64("all-max-neg", edge)

				// Single huge element inside a fast block (forces block fallback).
				pos := n / 2
				origMag, origMeta := pairs[2*pos], pairs[2*pos+1]
				pairs[2*pos], pairs[2*pos+1] = makePair(math.MaxUint64, exp, false)
				checkSumDec64("single-huge", pairs)
				pairs[2*pos], pairs[2*pos+1] = origMag, origMeta

				// Exponent mismatch at start, middle, end.
				for _, mpos := range []int{0, n / 2, n - 1} {
					if mpos == 0 && n == 1 {
						continue
					}
					om := pairs[2*mpos+1]
					pairs[2*mpos+1] = uint64(uint32(exp + 1))
					checkSumDec64("exp-mismatch", pairs)
					pairs[2*mpos+1] = om
				}
			}
		}
		// Exhaustive mismatch positions for n=67.
		pairs := make([]uint64, 2*67)
		for i := range 67 {
			pairs[2*i], pairs[2*i+1] = makePair(uint64(i+1)*100, -3, i%3 == 0)
		}
		otherExp := int32(-4)
		for pos := 1; pos < 67; pos++ {
			om := pairs[2*pos+1]
			pairs[2*pos+1] = uint64(uint32(otherExp))
			_, _, _, gSame := k.sumDec64(pairs)
			if gSame {
				t.Fatalf("%s SumDec64Pairs missed exponent mismatch at pos=%d", k.name, pos)
			}
			pairs[2*pos+1] = om
		}
	})

	t.Run("SumDecimalQuads", func(t *testing.T) {
		rng := rand.New(rand.NewPCG(103, 204))
		for _, n := range arithTestLengths {
			quads := make([]uint64, 4*n)
			exp := int32(-5)
			for i := range n {
				mag, meta := makePair(rng.Uint64N(1<<59), exp, rng.IntN(2) == 1)
				quads[4*i] = 0
				quads[4*i+1] = mag
				quads[4*i+2] = 0
				quads[4*i+3] = meta
			}
			check := func(label string, q []uint64) {
				t.Helper()
				gLo, gHi, gNeg, gOK := k.sumDecQuads(q)
				wLo, wHi, wNeg, wOK := SumDecimalQuadsScalar(q)
				if gLo != wLo || gHi != wHi || gNeg != wNeg || gOK != wOK {
					t.Fatalf("%s SumDecimalQuads %s (n=%d): got=(%d,%d,%v,%v) want=(%d,%d,%v,%v)",
						k.name, label, len(q)/4, gLo, gHi, gNeg, gOK, wLo, wHi, wNeg, wOK)
				}
			}
			check("random-fast", quads)
			if n > 0 {
				// Large mag fallback
				pos := n / 2
				orig := quads[4*pos+1]
				quads[4*pos+1] = math.MaxUint64
				check("huge-mag", quads)
				quads[4*pos+1] = orig

				// Slow pointer non-zero
				quads[4*pos] = 0xdeadbeef
				check("slow-ptr", quads)
				quads[4*pos] = 0

				// Hi word non-zero
				quads[4*pos+2] = 1
				check("hi-nonzero", quads)
				quads[4*pos+2] = 0

				// Exponent mismatch
				if n > 1 {
					om := quads[4*(n-1)+3]
					quads[4*(n-1)+3] = uint64(uint32(exp - 1))
					check("exp-mismatch", quads)
					quads[4*(n-1)+3] = om
				}
			}
		}
	})

	t.Run("SumDec64PairsMixed", func(t *testing.T) {
		rng := rand.New(rand.NewPCG(113, 214))
		check := func(label string, p []uint64) {
			t.Helper()
			gLo, gHi, gMin, gNeg, gOK := k.sumDec64Mixed(p)
			wLo, wHi, wMin, wNeg, wOK := SumDec64PairsMixedScalar(p)
			if gLo != wLo || gHi != wHi || gMin != wMin || gNeg != wNeg || gOK != wOK {
				t.Fatalf("%s SumDec64PairsMixed %s (n=%d): got=(%d,%d,exp=%d,neg=%v,ok=%v) want=(%d,%d,exp=%d,neg=%v,ok=%v)",
					k.name, label, len(p)/2, gLo, gHi, gMin, gNeg, gOK, wLo, wHi, wMin, wNeg, wOK)
			}
		}
		for _, n := range arithTestLengths {
			pairs := make([]uint64, 2*n)
			// 1. Typical financial mixed-scale (exponents 0..-4, mag < 2^32, signed).
			for i := range n {
				exp := -int32(rng.IntN(5))
				mag := rng.Uint64N(1 << 31)
				pairs[2*i], pairs[2*i+1] = makePair(mag, exp, rng.IntN(2) == 1)
			}
			check("random-span4", pairs)

			// 2. Full span 7 (exponents -9..-2).
			for i := range n {
				exp := int32(-9 + rng.IntN(8))
				mag := rng.Uint64N(math.MaxUint32)
				pairs[2*i], pairs[2*i+1] = makePair(mag, exp, rng.IntN(2) == 1)
			}
			check("random-span7", pairs)

			if n > 0 {
				// 3. Descending minExp drops across blocks (positive and negative totals).
				for _, neg := range []bool{false, true} {
					for i := range n {
						exp := int32(0)
						switch {
						case i >= (3*n)/4:
							exp = -7
						case i >= n/2:
							exp = -4
						case i >= n/4:
							exp = -2
						}
						pairs[2*i], pairs[2*i+1] = makePair(uint64(i*97+13), exp, neg)
					}
					check("late-minexp-drop", pairs)
				}

				// 4. Exact cancellation to zero (verifies neg=false and exact minExp).
				half := n / 2
				cancel := make([]uint64, 2*(2*half))
				for i := range half {
					exp := -int32(i % 8)
					mag := uint64(i*1009 + 7)
					cancel[2*i], cancel[2*i+1] = makePair(mag, exp, false)
					cancel[2*(half+i)], cancel[2*(half+i)+1] = makePair(mag, exp, true)
				}
				check("exact-cancel", cancel)

				// 5. Large magnitudes crossing 2^32, 2^33, MaxUint64 (scalar block fallback + 128-bit total).
				vals := []uint64{0, 1, math.MaxUint32, 1 << 32, (1 << 33) - 1, 1 << 33, math.MaxInt64, math.MaxUint64}
				for i := range n {
					pairs[2*i], pairs[2*i+1] = makePair(vals[i%len(vals)], -int32(i%8), i%3 == 0)
				}
				check("large-mags-mixed", pairs)

				// 6. All MaxUint64 positive and negative with span 7 (magHi > 0).
				for _, neg := range []bool{false, true} {
					for i := range n {
						pairs[2*i], pairs[2*i+1] = makePair(math.MaxUint64, int32(i%8)-7, neg)
					}
					check("all-max-span7", pairs)
				}

				// 7. Single huge mag inside a fast block + late minExp drop in same block.
				for i := range n {
					pairs[2*i], pairs[2*i+1] = makePair(uint64(i+1)*10, -2, i%2 == 1)
				}
				pairs[2*(n/2)], pairs[2*(n/2)+1] = makePair(1<<40, -5, true)
				check("single-huge-and-drop", pairs)

				// 8. Boundary int32 exponents near MinInt32 and MaxInt32.
				for i := range n {
					pairs[2*i], pairs[2*i+1] = makePair(uint64(i+1), math.MinInt32+int32(i%8), i%2 == 0)
				}
				check("near-min-int32", pairs)
				for i := range n {
					pairs[2*i], pairs[2*i+1] = makePair(uint64(i+1), math.MaxInt32-int32(i%8), i%2 == 1)
				}
				check("near-max-int32", pairs)

				// 9. Wide-gap bailout (span == 8) and int32 wrap-around traps.
				if n > 1 {
					for i := range n {
						pairs[2*i], pairs[2*i+1] = makePair(uint64(i+1), -2, false)
					}
					for _, pos := range []int{0, n / 2, n - 1} {
						orig := pairs[2*pos+1]
						_, pairs[2*pos+1] = makePair(1, -10, false) // span 8
						check("wide-gap-low", pairs)
						_, pairs[2*pos+1] = makePair(1, 6, false) // span 8
						check("wide-gap-high", pairs)
						_, pairs[2*pos+1] = makePair(1, math.MinInt32, false)
						check("wrap-min-int32", pairs)
						_, pairs[2*pos+1] = makePair(1, math.MaxInt32, false)
						check("wrap-max-int32", pairs)
						pairs[2*pos+1] = orig
					}
					// Wrap trap: MaxInt32-1 mixed with MinInt32+1 (unsigned diff is small, signed span is huge!).
					for i := range n {
						pairs[2*i], pairs[2*i+1] = makePair(uint64(i+1), math.MaxInt32-1, false)
					}
					_, pairs[2*(n-1)+1] = makePair(1, math.MinInt32+1, false)
					check("wrap-trap-max-min", pairs)
				}
			}
		}
		// Exhaustive wide-gap detection at every position for n=67.
		pairs := make([]uint64, 2*67)
		for i := range 67 {
			pairs[2*i], pairs[2*i+1] = makePair(uint64(i+1)*10, -2-int32(i%4), i%2 == 1)
		}
		for pos := range 67 {
			orig := pairs[2*pos+1]
			_, pairs[2*pos+1] = makePair(1, -10, false)
			_, _, _, _, ok := k.sumDec64Mixed(pairs)
			if ok {
				t.Fatalf("%s SumDec64PairsMixed missed wide gap at pos=%d", k.name, pos)
			}
			pairs[2*pos+1] = orig
		}
	})

	t.Run("SumDecimalQuadsMixed", func(t *testing.T) {
		rng := rand.New(rand.NewPCG(115, 216))
		check := func(label string, q []uint64) {
			t.Helper()
			gLo, gHi, gMin, gNeg, gOK := k.sumDecQuadsMixed(q)
			wLo, wHi, wMin, wNeg, wOK := SumDecimalQuadsMixedScalar(q)
			if gLo != wLo || gHi != wHi || gMin != wMin || gNeg != wNeg || gOK != wOK {
				t.Fatalf("%s SumDecimalQuadsMixed %s (n=%d): got=(%d,%d,exp=%d,neg=%v,ok=%v) want=(%d,%d,exp=%d,neg=%v,ok=%v)",
					k.name, label, len(q)/4, gLo, gHi, gMin, gNeg, gOK, wLo, wHi, wMin, wNeg, wOK)
			}
		}
		const reducedHintBit uint64 = 1 << 61
		for _, n := range arithTestLengths {
			quads := make([]uint64, 4*n)
			for i := range n {
				exp := -int32(rng.IntN(5))
				mag, meta := makePair(rng.Uint64N(1<<31), exp, rng.IntN(2) == 1)
				if i%3 == 0 {
					meta |= reducedHintBit // ensure non-sign upper meta bits do not affect exponent/sign
				}
				quads[4*i] = 0
				quads[4*i+1] = mag
				quads[4*i+2] = 0
				quads[4*i+3] = meta
			}
			check("random-span4-hints", quads)

			// Span 7 with mixed signs.
			for i := range n {
				exp := int32(-7 + rng.IntN(8))
				mag, meta := makePair(rng.Uint64N(math.MaxUint32), exp, rng.IntN(2) == 1)
				quads[4*i+1] = mag
				quads[4*i+3] = meta
			}
			check("random-span7", quads)

			if n > 0 {
				// Late minExp drop with negative running accumulator.
				for i := range n {
					exp := int32(0)
					if i >= n-1 {
						exp = -6
					} else if i >= n/2 {
						exp = -3
					}
					mag, meta := makePair(uint64(i*53+11), exp, true)
					quads[4*i+1] = mag
					quads[4*i+3] = meta
				}
				check("late-drop-neg", quads)

				// Large magnitude fallback (> 2^32, > 2^33, MaxUint64).
				pos := n / 2
				origMag := quads[4*pos+1]
				quads[4*pos+1] = math.MaxUint64
				check("huge-mag", quads)
				quads[4*pos+1] = origMag

				// Slow pointer bailout at start, mid, end.
				for _, bpos := range []int{0, pos, n - 1} {
					quads[4*bpos] = 0xdeadbeef
					check("slow-ptr", quads)
					quads[4*bpos] = 0
				}

				// Hi word non-zero bailout at start, mid, end.
				for _, bpos := range []int{0, pos, n - 1} {
					quads[4*bpos+2] = 1
					check("hi-nonzero", quads)
					quads[4*bpos+2] = 0
				}

				// Wide-gap bailout (span == 8) & int32 wrap trap.
				if n > 1 {
					origMeta := quads[4*(n-1)+3]
					_, quads[4*(n-1)+3] = makePair(1, -10, false)
					check("wide-gap", quads)
					_, quads[4*(n-1)+3] = makePair(1, math.MinInt32, false)
					check("wrap-min-int32", quads)
					quads[4*(n-1)+3] = origMeta
				}
			}
		}
	})

	t.Run("AddSubCmpDec64Pairs", func(t *testing.T) {
		rng := rand.New(rand.NewPCG(105, 206))
		for _, n := range arithTestLengths {
			a := make([]uint64, 2*n)
			b := make([]uint64, 2*n)
			for i := range n {
				exp := int32(i%7 - 3) // pairwise same-scale, varying across elements
				a[2*i], a[2*i+1] = makePair(rng.Uint64N(1<<61), exp, rng.IntN(2) == 1)
				b[2*i], b[2*i+1] = makePair(rng.Uint64N(1<<61), exp, rng.IntN(2) == 1)
			}
			// Inject exact cancellation and equal pairs.
			if n >= 3 {
				a[0], a[1] = makePair(123456789, -2, false)
				b[0], b[1] = makePair(123456789, -2, true)
				a[2], a[3] = makePair(987654321, -2, true)
				b[2], b[3] = makePair(987654321, -2, true)
			}

			gotAdd := make([]uint64, 2*n)
			wantAdd := make([]uint64, 2*n)
			gN := k.addDec64(gotAdd, a, b)
			wN := AddDec64PairsScalar(wantAdd, a, b)
			if gN != wN || !slices.Equal(gotAdd, wantAdd) {
				t.Fatalf("%s AddDec64Pairs (n=%d): gN=%d wN=%d equal=%v", k.name, n, gN, wN, slices.Equal(gotAdd, wantAdd))
			}

			// In-place aliasing dst == a.
			inPlace := append([]uint64(nil), a...)
			if g2 := k.addDec64(inPlace, inPlace, b); g2 != wN || !slices.Equal(inPlace, wantAdd) {
				t.Fatalf("%s AddDec64Pairs in-place (n=%d) mismatch", k.name, n)
			}

			gotSub := make([]uint64, 2*n)
			wantSub := make([]uint64, 2*n)
			gN = k.subDec64(gotSub, a, b)
			wN = SubDec64PairsScalar(wantSub, a, b)
			if gN != wN || !slices.Equal(gotSub, wantSub) {
				t.Fatalf("%s SubDec64Pairs (n=%d): gN=%d wN=%d equal=%v", k.name, n, gN, wN, slices.Equal(gotSub, wantSub))
			}

			gotCmp := make([]int8, n)
			wantCmp := make([]int8, n)
			gN = k.cmpDec64(gotCmp, a, b)
			wN = CmpDec64PairsScalar(wantCmp, a, b)
			if gN != wN || !slices.Equal(gotCmp, wantCmp) {
				t.Fatalf("%s CmpDec64Pairs (n=%d): gN=%d wN=%d equal=%v", k.name, n, gN, wN, slices.Equal(gotCmp, wantCmp))
			}

			// Boundary stop: inject mag >= 2^62 or exponent mismatch at pos = n/2.
			if n > 0 {
				pos := n / 2
				origB := b[2*pos]
				b[2*pos] = 1 << 62
				clear(gotAdd)
				clear(wantAdd)
				if gN, wN := k.addDec64(gotAdd, a, b), AddDec64PairsScalar(wantAdd, a, b); gN != wN || !slices.Equal(gotAdd, wantAdd) {
					t.Fatalf("%s AddDec64Pairs mag=2^62 (n=%d): gN=%d wN=%d", k.name, n, gN, wN)
				}
				clear(gotSub)
				clear(wantSub)
				if gN, wN := k.subDec64(gotSub, a, b), SubDec64PairsScalar(wantSub, a, b); gN != wN || !slices.Equal(gotSub, wantSub) {
					t.Fatalf("%s SubDec64Pairs mag=2^62 (n=%d): gN=%d wN=%d", k.name, n, gN, wN)
				}
				b[2*pos] = 1 << 63
				clear(gotCmp)
				clear(wantCmp)
				if gN, wN := k.cmpDec64(gotCmp, a, b), CmpDec64PairsScalar(wantCmp, a, b); gN != wN || !slices.Equal(gotCmp, wantCmp) {
					t.Fatalf("%s CmpDec64Pairs mag=2^63 (n=%d): gN=%d wN=%d", k.name, n, gN, wN)
				}
				b[2*pos] = origB
			}
		}
	})

	t.Run("Int64Ops", func(t *testing.T) {
		rng := rand.New(rand.NewPCG(107, 208))
		for _, n := range arithTestLengths {
			a := make([]int64, n)
			b := make([]int64, n)
			for i := range n {
				a[i] = int64(rng.Uint64N(1<<59)) - (1 << 58)
				b[i] = int64(rng.Uint64N(1<<59)) - (1 << 58)
			}
			gs, gok := k.sumInt64(a)
			ws, wok := SumInt64Scalar(a)
			if gs != ws || gok != wok {
				t.Fatalf("%s SumInt64 (n=%d): got=(%d,%v) want=(%d,%v)", k.name, n, gs, gok, ws, wok)
			}

			gotAdd, wantAdd := make([]int64, n), make([]int64, n)
			if k.addInt64(gotAdd, a, b) != AddSliceInt64Scalar(wantAdd, a, b) || !slices.Equal(gotAdd, wantAdd) {
				t.Fatalf("%s AddSliceInt64 (n=%d) mismatch", k.name, n)
			}

			gotSub, wantSub := make([]int64, n), make([]int64, n)
			if k.subInt64(gotSub, a, b) != SubSliceInt64Scalar(wantSub, a, b) || !slices.Equal(gotSub, wantSub) {
				t.Fatalf("%s SubSliceInt64 (n=%d) mismatch", k.name, n)
			}

			gotCmp, wantCmp := make([]int8, n), make([]int8, n)
			k.cmpInt64(gotCmp, a, b)
			CmpSliceInt64Scalar(wantCmp, a, b)
			if !slices.Equal(gotCmp, wantCmp) {
				t.Fatalf("%s CmpSliceInt64 (n=%d) mismatch", k.name, n)
			}

			// Overflow cases.
			if n > 0 {
				pos := n / 2
				a[pos], b[pos] = math.MaxInt64, 1
				clear(gotAdd)
				clear(wantAdd)
				if gOK, wOK := k.addInt64(gotAdd, a, b), AddSliceInt64Scalar(wantAdd, a, b); gOK != wOK || !slices.Equal(gotAdd, wantAdd) {
					t.Fatalf("%s AddSliceInt64 pos-ovf (n=%d): gOK=%v wOK=%v", k.name, n, gOK, wOK)
				}
				a[pos], b[pos] = math.MinInt64, 1
				clear(gotSub)
				clear(wantSub)
				if gOK, wOK := k.subInt64(gotSub, a, b), SubSliceInt64Scalar(wantSub, a, b); gOK != wOK || !slices.Equal(gotSub, wantSub) {
					t.Fatalf("%s SubSliceInt64 neg-ovf (n=%d): gOK=%v wOK=%v", k.name, n, gOK, wOK)
				}
			}
		}

		// SumInt64 extreme overflow & cancellation edge cases.
		edgeSums := [][]int64{
			{math.MaxInt64, 1},
			{math.MinInt64, -1},
			{math.MinInt64, 0, 0, 0, 0, 0, 0, 0, 0},
			{math.MaxInt64, math.MaxInt64, math.MinInt64, math.MinInt64, 1, 1, 1, 1, 1},
			{1 << 60, 1 << 60, 1 << 60, 1 << 60, 1 << 60, 1 << 60, 1 << 60, 1 << 60},                         // 2^63 -> overflow
			{-(1 << 60), -(1 << 60), -(1 << 60), -(1 << 60), -(1 << 60), -(1 << 60), -(1 << 60), -(1 << 60)}, // -2^63 = MinInt64 -> ok!
		}
		for idx, xs := range edgeSums {
			gs, gok := k.sumInt64(xs)
			ws, wok := SumInt64Scalar(xs)
			if gs != ws || gok != wok {
				t.Fatalf("%s SumInt64 edge[%d]: got=(%d,%v) want=(%d,%v)", k.name, idx, gs, gok, ws, wok)
			}
		}
	})

	t.Run("ScaleUint32", func(t *testing.T) {
		rng := rand.New(rand.NewPCG(109, 210))
		pow10 := [10]uint32{1, 10, 100, 1000, 10000, 100000, 1000000, 10000000, 100000000, 1000000000}
		for _, n := range arithTestLengths {
			coeffs := make([]uint32, n)
			scales := make([]uint32, n)
			for i := range n {
				coeffs[i] = rng.Uint32()
				scales[i] = pow10[i%len(pow10)]
			}
			gHi, gLo := k.scaleAccumU32(coeffs, scales)
			wHi, wLo := ScaleAccumUint32Scalar(coeffs, scales)
			if gHi != wHi || gLo != wLo {
				t.Fatalf("%s ScaleAccumUint32 random (n=%d): got=(%d,%d) want=(%d,%d)", k.name, n, gHi, gLo, wHi, wLo)
			}

			gotDst, wantDst := make([]uint64, n), make([]uint64, n)
			k.scaleU32ToU64(gotDst, coeffs, scales)
			ScaleUint32ToUint64Scalar(wantDst, coeffs, scales)
			if !slices.Equal(gotDst, wantDst) {
				t.Fatalf("%s ScaleUint32ToUint64 (n=%d) mismatch", k.name, n)
			}

			// MaxUint32 * MaxUint32 stress (forces high 64-bit carries).
			for i := range n {
				coeffs[i] = math.MaxUint32
				scales[i] = math.MaxUint32
			}
			gHi, gLo = k.scaleAccumU32(coeffs, scales)
			wHi, wLo = ScaleAccumUint32Scalar(coeffs, scales)
			if gHi != wHi || gLo != wLo {
				t.Fatalf("%s ScaleAccumUint32 max (n=%d): got=(%d,%d) want=(%d,%d)", k.name, n, gHi, gLo, wHi, wLo)
			}
		}
	})

	t.Run("LimbBase18AndBase9", func(t *testing.T) {
		rng := rand.New(rand.NewPCG(111, 212))
		for _, n := range arithTestLengths {
			a := make([]uint64, n)
			b := make([]uint64, n)
			for i := range n {
				a[i] = rng.Uint64N(LimbBase18)
				b[i] = rng.Uint64N(LimbBase18)
			}
			// Add random
			gotAdd, wantAdd := make([]uint64, n), make([]uint64, n)
			gc := k.limbAdd18(gotAdd, a, b)
			wc := LimbAddBase18Scalar(wantAdd, a, b)
			if gc != wc || !slices.Equal(gotAdd, wantAdd) {
				t.Fatalf("%s LimbAddBase18 random (n=%d): gc=%d wc=%d", k.name, n, gc, wc)
			}
			// Add in-place aliasing dst == a
			inPlace := append([]uint64(nil), a...)
			if gc2 := k.limbAdd18(inPlace, inPlace, b); gc2 != wc || !slices.Equal(inPlace, wantAdd) {
				t.Fatalf("%s LimbAddBase18 in-place (n=%d) mismatch", k.name, n)
			}

			// Sub random
			gotSub, wantSub := make([]uint64, n), make([]uint64, n)
			gb := k.limbSub18(gotSub, a, b)
			wb := LimbSubBase18Scalar(wantSub, a, b)
			if gb != wb || !slices.Equal(gotSub, wantSub) {
				t.Fatalf("%s LimbSubBase18 random (n=%d): gb=%d wb=%d", k.name, n, gb, wb)
			}

			// Full ripple carry: [Base-1, Base-1, ...] + [1, 0, ...]
			if n > 0 {
				allMax := make([]uint64, n)
				one := make([]uint64, n)
				for i := range n {
					allMax[i] = LimbBase18 - 1
				}
				one[0] = 1
				gc = k.limbAdd18(gotAdd, allMax, one)
				wc = LimbAddBase18Scalar(wantAdd, allMax, one)
				if gc != wc || !slices.Equal(gotAdd, wantAdd) {
					t.Fatalf("%s LimbAddBase18 ripple (n=%d): gc=%d wc=%d", k.name, n, gc, wc)
				}
				// Max + Max
				gc = k.limbAdd18(gotAdd, allMax, allMax)
				wc = LimbAddBase18Scalar(wantAdd, allMax, allMax)
				if gc != wc || !slices.Equal(gotAdd, wantAdd) {
					t.Fatalf("%s LimbAddBase18 max+max (n=%d): gc=%d wc=%d", k.name, n, gc, wc)
				}
				// Full ripple borrow: [0, 0, ...] - [1, 0, ...]
				zeros := make([]uint64, n)
				gb = k.limbSub18(gotSub, zeros, one)
				wb = LimbSubBase18Scalar(wantSub, zeros, one)
				if gb != wb || !slices.Equal(gotSub, wantSub) {
					t.Fatalf("%s LimbSubBase18 ripple (n=%d): gb=%d wb=%d", k.name, n, gb, wb)
				}
			}

			// LimbCmpBase18
			if g, w := k.limbCmp18(a, b), LimbCmpBase18Scalar(a, b); g != w {
				t.Fatalf("%s LimbCmpBase18 random (n=%d): g=%d w=%d", k.name, n, g, w)
			}
			if g := k.limbCmp18(a, a); g != 0 {
				t.Fatalf("%s LimbCmpBase18 eq (n=%d): g=%d want=0", k.name, n, g)
			}
			if n > 0 {
				bCopy := append([]uint64(nil), a...)
				for _, pos := range []int{0, n / 2, n - 1} {
					orig := bCopy[pos]
					bCopy[pos] = (orig + 1) % LimbBase18
					if g, w := k.limbCmp18(a, bCopy), LimbCmpBase18Scalar(a, bCopy); g != w {
						t.Fatalf("%s LimbCmpBase18 diff pos=%d (n=%d): g=%d w=%d", k.name, pos, n, g, w)
					}
					bCopy[pos] = orig
				}
			}

			// LimbMulSmallBase18
			for _, m := range []uint64{0, 1, 10, (1 << 30) - 1, 1 << 30, 1_000_000_000, LimbBase18 - 1} {
				gotMul, wantMul := make([]uint64, n), make([]uint64, n)
				gm := k.limbMulSmall18(gotMul, a, m)
				wm := LimbMulSmallBase18Scalar(wantMul, a, m)
				if gm != wm || !slices.Equal(gotMul, wantMul) {
					t.Fatalf("%s LimbMulSmallBase18 m=%d (n=%d): gm=%d wm=%d", k.name, m, n, gm, wm)
				}
			}

			// LimbMulAddBase9
			a32 := make([]uint32, n)
			accGot := make([]uint64, n)
			accWant := make([]uint64, n)
			for i := range n {
				a32[i] = rng.Uint32N(1_000_000_000)
				v := rng.Uint64N(1_000_000_000_000)
				accGot[i] = v
				accWant[i] = v
			}
			for _, m := range []uint32{0, 1, 10, 999_999_999, math.MaxUint32} {
				k.limbMulAdd9(accGot, a32, m)
				LimbMulAddBase9Scalar(accWant, a32, m)
				if !slices.Equal(accGot, accWant) {
					t.Fatalf("%s LimbMulAddBase9 m=%d (n=%d) mismatch", k.name, m, n)
				}
			}
		}
	})
}

func TestArithDispatchMatchesScalar(t *testing.T) {
	t.Parallel()
	runArithDifferentialSuite(t, arithKernelSet{
		name:             "dispatch(" + ActiveTier() + ")",
		sumDec64:         SumDec64Pairs,
		sumDec64Mixed:    SumDec64PairsMixed,
		sumDecQuads:      SumDecimalQuads,
		sumDecQuadsMixed: SumDecimalQuadsMixed,
		addDec64:         AddDec64Pairs,
		subDec64:         SubDec64Pairs,
		cmpDec64:         CmpDec64Pairs,
		sumInt64:         SumInt64,
		addInt64:         AddSliceInt64,
		subInt64:         SubSliceInt64,
		cmpInt64:         CmpSliceInt64,
		scaleAccumU32:    ScaleAccumUint32,
		scaleU32ToU64:    ScaleUint32ToUint64,
		limbAdd18:        LimbAddBase18,
		limbSub18:        LimbSubBase18,
		limbCmp18:        LimbCmpBase18,
		limbMulSmall18:   LimbMulSmallBase18,
		limbMulAdd9:      LimbMulAddBase9,
	})
}

func TestArithZeroAllocs(t *testing.T) {
	const n = 256
	pairsA := make([]uint64, 2*n)
	pairsB := make([]uint64, 2*n)
	pairsDst := make([]uint64, 2*n)
	quads := make([]uint64, 4*n)
	cmpDst := make([]int8, n)
	xs := make([]int64, n)
	ys := make([]int64, n)
	zs := make([]int64, n)
	u32a := make([]uint32, n)
	u32b := make([]uint32, n)
	u64a := make([]uint64, n)
	u64b := make([]uint64, n)
	u64dst := make([]uint64, n)
	for i := range n {
		pairsA[2*i], pairsA[2*i+1] = makePair(uint64(i*17+1), -2, i%2 == 1)
		pairsB[2*i], pairsB[2*i+1] = makePair(uint64(i*13+2), -2, i%3 == 1)
		quads[4*i+1], quads[4*i+3] = makePair(uint64(i*17+1), -2, i%2 == 1)
		xs[i] = int64(i) - 100
		ys[i] = int64(i) * 3
		u32a[i] = uint32(i + 1)
		u32b[i] = 1000
		u64a[i] = uint64(i) * 1_000_000_000_000
		u64b[i] = uint64(i) * 2_000_000_000_000
	}
	checks := []struct {
		name string
		fn   func()
	}{
		{"SumDec64Pairs", func() { _, _, _, _ = SumDec64Pairs(pairsA) }},
		{"SumDec64PairsMixed", func() { _, _, _, _, _ = SumDec64PairsMixed(pairsA) }},
		{"SumDecimalQuads", func() { _, _, _, _ = SumDecimalQuads(quads) }},
		{"SumDecimalQuadsMixed", func() { _, _, _, _, _ = SumDecimalQuadsMixed(quads) }},
		{"AddDec64Pairs", func() { _ = AddDec64Pairs(pairsDst, pairsA, pairsB) }},
		{"SubDec64Pairs", func() { _ = SubDec64Pairs(pairsDst, pairsA, pairsB) }},
		{"CmpDec64Pairs", func() { _ = CmpDec64Pairs(cmpDst, pairsA, pairsB) }},
		{"SumInt64", func() { _, _ = SumInt64(xs) }},
		{"AddSliceInt64", func() { _ = AddSliceInt64(zs, xs, ys) }},
		{"SubSliceInt64", func() { _ = SubSliceInt64(zs, xs, ys) }},
		{"CmpSliceInt64", func() { CmpSliceInt64(cmpDst, xs, ys) }},
		{"ScaleAccumUint32", func() { _, _ = ScaleAccumUint32(u32a, u32b) }},
		{"ScaleUint32ToUint64", func() { ScaleUint32ToUint64(u64dst, u32a, u32b) }},
		{"LimbAddBase18", func() { _ = LimbAddBase18(u64dst, u64a, u64b) }},
		{"LimbSubBase18", func() { _ = LimbSubBase18(u64dst, u64a, u64b) }},
		{"LimbCmpBase18", func() { _ = LimbCmpBase18(u64a, u64b) }},
		{"LimbMulSmallBase18", func() { _ = LimbMulSmallBase18(u64dst, u64a, 123456789012) }},
		{"LimbMulAddBase9", func() { LimbMulAddBase9(u64dst, u32a, 100000) }},
	}
	for _, c := range checks {
		allocs := testing.AllocsPerRun(50, c.fn)
		if allocs != 0 {
			t.Errorf("%s allocated %.1f times/op, want 0", c.name, allocs)
		}
	}
}

func BenchmarkSumDec64Pairs1k(b *testing.B) {
	const n = 1000
	pairs := make([]uint64, 2*n)
	for i := range n {
		pairs[2*i], pairs[2*i+1] = makePair(uint64(i*9973+123456), -2, i%3 == 0)
	}
	b.Run("dispatch", func(b *testing.B) {
		var sink uint64
		for b.Loop() {
			lo, _, _, _ := SumDec64Pairs(pairs)
			sink ^= lo
		}
		_ = sink
	})
	b.Run("scalar", func(b *testing.B) {
		var sink uint64
		for b.Loop() {
			lo, _, _, _ := SumDec64PairsScalar(pairs)
			sink ^= lo
		}
		_ = sink
	})
}

func BenchmarkSumDec64PairsMixed1k(b *testing.B) {
	const n = 1000
	pairs := make([]uint64, 2*n)
	for i := range n {
		pairs[2*i], pairs[2*i+1] = makePair(uint64(i*9973+123456), -int32(i%4), i%3 == 0)
	}
	b.Run("dispatch", func(b *testing.B) {
		var sink uint64
		for b.Loop() {
			lo, _, _, _, _ := SumDec64PairsMixed(pairs)
			sink ^= lo
		}
		_ = sink
	})
	b.Run("scalar", func(b *testing.B) {
		var sink uint64
		for b.Loop() {
			lo, _, _, _, _ := SumDec64PairsMixedScalar(pairs)
			sink ^= lo
		}
		_ = sink
	})
}

func BenchmarkSumDecimalQuadsMixed1k(b *testing.B) {
	const n = 1000
	quads := make([]uint64, 4*n)
	for i := range n {
		quads[4*i+1], quads[4*i+3] = makePair(uint64(i*9973+123456), -int32(i%4), i%3 == 0)
	}
	b.Run("dispatch", func(b *testing.B) {
		var sink uint64
		for b.Loop() {
			lo, _, _, _, _ := SumDecimalQuadsMixed(quads)
			sink ^= lo
		}
		_ = sink
	})
	b.Run("scalar", func(b *testing.B) {
		var sink uint64
		for b.Loop() {
			lo, _, _, _, _ := SumDecimalQuadsMixedScalar(quads)
			sink ^= lo
		}
		_ = sink
	})
}

func BenchmarkLimbAddBase18_256(b *testing.B) {
	const n = 256
	a := make([]uint64, n)
	c := make([]uint64, n)
	dst := make([]uint64, n)
	for i := range n {
		a[i] = LimbBase18/2 + uint64(i*7919)
		c[i] = LimbBase18/2 + uint64(i*104729)
	}
	b.Run("dispatch", func(b *testing.B) {
		var sink uint64
		for b.Loop() {
			sink ^= LimbAddBase18(dst, a, c)
		}
		_ = sink
	})
	b.Run("scalar", func(b *testing.B) {
		var sink uint64
		for b.Loop() {
			sink ^= LimbAddBase18Scalar(dst, a, c)
		}
		_ = sink
	})
}

func BenchmarkScaleAccumUint32_1k(b *testing.B) {
	const n = 1000
	coeffs := make([]uint32, n)
	scales := make([]uint32, n)
	for i := range n {
		coeffs[i] = uint32(i*9973 + 1)
		scales[i] = 100000
	}
	b.Run("dispatch", func(b *testing.B) {
		var sink uint64
		for b.Loop() {
			hi, lo := ScaleAccumUint32(coeffs, scales)
			sink ^= hi ^ lo
		}
		_ = sink
	})
	b.Run("scalar", func(b *testing.B) {
		var sink uint64
		for b.Loop() {
			hi, lo := ScaleAccumUint32Scalar(coeffs, scales)
			sink ^= hi ^ lo
		}
		_ = sink
	})
}
