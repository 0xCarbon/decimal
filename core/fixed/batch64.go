// SPDX-License-Identifier: Apache-2.0

package fixed

import (
	"github.com/0xCarbon/decimal/internal/simd"
	"github.com/0xCarbon/decimal/internal/unsafeutil"
)

// AddSliceDec64 computes elementwise dst[i] = a[i].Add(b[i]) for i in 0..len(a)-1
// with zero heap allocations, accelerating pairwise same-scale runs via SIMD.
// Returns ErrInvalidOperation if len(a) != len(b) or len(dst) < len(a), or
// ErrOverflow if any exact sum exceeds uint64.
// dst may alias a or b at the same starting element, but must not partially overlap.
func AddSliceDec64(dst, a, b []Dec64) error {
	n := len(a)
	if n != len(b) || len(dst) < n {
		return ErrInvalidOperation
	}
	if n == 0 {
		return nil
	}
	i := 0
	if !unsafeutil.PureGo && n >= 4 {
		dstPairs := unsafeutil.Slice(&dst[0].mag, 2*n)
		aPairs := unsafeutil.Slice(&a[0].mag, 2*n)
		bPairs := unsafeutil.Slice(&b[0].mag, 2*n)
		i = simd.AddDec64Pairs(dstPairs, aPairs, bPairs)
	}
	for ; i < n; i++ {
		r, err := a[i].Add(b[i])
		if err != nil {
			return err
		}
		dst[i] = r
	}
	return nil
}

// SubSliceDec64 computes elementwise dst[i] = a[i].Sub(b[i]) for i in 0..len(a)-1
// with zero heap allocations, accelerating pairwise same-scale runs via SIMD.
// Returns ErrInvalidOperation if len(a) != len(b) or len(dst) < len(a), or
// ErrOverflow if any exact difference exceeds uint64.
// dst may alias a or b at the same starting element, but must not partially overlap.
func SubSliceDec64(dst, a, b []Dec64) error {
	n := len(a)
	if n != len(b) || len(dst) < n {
		return ErrInvalidOperation
	}
	if n == 0 {
		return nil
	}
	i := 0
	if !unsafeutil.PureGo && n >= 4 {
		dstPairs := unsafeutil.Slice(&dst[0].mag, 2*n)
		aPairs := unsafeutil.Slice(&a[0].mag, 2*n)
		bPairs := unsafeutil.Slice(&b[0].mag, 2*n)
		i = simd.SubDec64Pairs(dstPairs, aPairs, bPairs)
	}
	for ; i < n; i++ {
		r, err := a[i].Sub(b[i])
		if err != nil {
			return err
		}
		dst[i] = r
	}
	return nil
}

// CmpSliceDec64 computes elementwise dst[i] = int8(a[i].Compare(b[i])) (-1, 0, or +1)
// for i in 0..len(a)-1 with zero heap allocations, accelerating pairwise same-scale
// runs via SIMD. Returns ErrInvalidOperation if len(a) != len(b) or len(dst) < len(a).
func CmpSliceDec64(dst []int8, a, b []Dec64) error {
	n := len(a)
	if n != len(b) || len(dst) < n {
		return ErrInvalidOperation
	}
	if n == 0 {
		return nil
	}
	i := 0
	if !unsafeutil.PureGo && n >= 4 {
		aPairs := unsafeutil.Slice(&a[0].mag, 2*n)
		bPairs := unsafeutil.Slice(&b[0].mag, 2*n)
		i = simd.CmpDec64Pairs(dst[:n], aPairs, bPairs)
	}
	for ; i < n; i++ {
		dst[i] = int8(a[i].Compare(b[i]))
	}
	return nil
}
