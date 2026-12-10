// SPDX-License-Identifier: Apache-2.0

package tariff

import (
	"math"
	"math/bits"
	"runtime"
)

const (
	// SmallAllocMax is the upper bound of Go's small size-class allocator (32 KiB).
	SmallAllocMax uint64 = 32 << 10
	// PageSize is Go's 8 KiB heap page size used for large-object rounding.
	PageSize uint64 = 1 << 13
	// SmallAlignBytes is the rounding granularity for small-object size classes.
	SmallAlignBytes uint64 = 16
	// BigIntObjectBytes conservatively bounds a math/big.Int header allocation.
	BigIntObjectBytes uint64 = 64
)

// Tally accumulates checked uint64 sums and products; any overflow latches
// Overflow so the caller can report "no finite positive budget".
type Tally struct {
	Overflow bool
}

// Add sums values, latching t.Overflow on any uint64 wrap.
func (t *Tally) Add(values ...uint64) uint64 {
	var sum uint64
	for _, v := range values {
		var carry uint64
		sum, carry = bits.Add64(sum, v, 0)
		if carry != 0 {
			t.Overflow = true
		}
	}
	return sum
}

// Add2 returns a + b, latching t.Overflow on uint64 wrap.
func (t *Tally) Add2(a, b uint64) uint64 {
	sum, carry := bits.Add64(a, b, 0)
	if carry != 0 {
		t.Overflow = true
	}
	return sum
}

// Mul returns x * y, latching t.Overflow on uint64 wrap.
func (t *Tally) Mul(x, y uint64) uint64 {
	hi, lo := bits.Mul64(x, y)
	if hi != 0 {
		t.Overflow = true
	}
	return lo
}

// CheckedAdd returns a + b and whether the sum did not overflow uint64.
func CheckedAdd(a, b uint64) (uint64, bool) {
	sum, carry := bits.Add64(a, b, 0)
	return sum, carry == 0
}

// CheckedMul returns a * b and whether the product fit in uint64.
func CheckedMul(a, b uint64) (uint64, bool) {
	hi, lo := bits.Mul64(a, b)
	return lo, hi == 0
}

// AllocBound bounds the bytes the Go allocator charges TotalAlloc for one
// n-byte object: n + n/4 + 16 rounded up to 16 below 32 KiB, and 8 KiB pages
// above. Any overflow latches t.Overflow.
func AllocBound(t *Tally, n uint64) uint64 {
	switch {
	case n == 0:
		return 0
	case n <= SmallAllocMax:
		return (n + n/4 + SmallAlignBytes + (SmallAlignBytes - 1)) &^ (SmallAlignBytes - 1)
	default:
		return t.Add2(n, PageSize-1) &^ (PageSize - 1)
	}
}

// RoundPage rounds size up to the next 8 KiB page multiple.
func RoundPage(size uint64) (uint64, bool) {
	withRem, ok := CheckedAdd(size, PageSize-1)
	return withRem &^ (PageSize - 1), ok
}

// Admitted reports whether need is within limit (limit == 0 means unlimited).
func Admitted(limit, need uint64) bool {
	return limit == 0 || need <= limit
}

// Target describes a Go target's physical addressability ceilings: word width,
// Go int maximum, and runtime object/address limits.
type Target struct {
	WordBits        uint64
	MaxInt          uint64
	MaxAddressBytes uint64
	MaxObjectBytes  uint64
}

// RuntimeLimits returns the Go runtime's object and addressability ceilings
// for (goos, goarch, wordBits). On 32-bit targets, combined plans are further
// bounded by MaxInt. Unknown word sizes fail closed.
func RuntimeLimits(goos, goarch string, wordBits uint64) (maxObject, maxAddress uint64, ok bool) {
	var heapBits uint
	switch wordBits {
	case 32:
		heapBits = 32
		if goarch == "mips" || goarch == "mipsle" {
			heapBits = 31
		}
	case 64:
		heapBits = 48
		if goarch == "wasm" {
			heapBits = 32
		} else if goos == "ios" && goarch == "arm64" {
			heapBits = 40
		}
	default:
		return 0, 0, false
	}
	addressSpace := uint64(1) << heapBits
	maxObject = addressSpace
	maxAddress = addressSpace - 1
	if wordBits == 32 {
		maxObject--
		maxAddress = 1<<31 - 1
	}
	return maxObject, maxAddress, true
}

// PortableLimits returns portable addressability ceilings derived solely from
// wordBits (32 or 64) without GOOS/GOARCH-specific heapAddrBits constants.
func PortableLimits(wordBits uint64) (maxObject, maxAddress uint64, ok bool) {
	switch wordBits {
	case 32:
		const limit = uint64(1<<31 - 1)
		return limit, limit, true
	case 64:
		const limit = uint64(1<<48 - 1)
		return limit, limit, true
	default:
		return 0, 0, false
	}
}

// TargetFor constructs the physical addressability Target for (goos, goarch, wordBits).
// An unknown word size yields a zero Target that fails closed.
func TargetFor(goos, goarch string, wordBits uint64) Target {
	maxObject, maxAddress, ok := RuntimeLimits(goos, goarch, wordBits)
	if !ok {
		return Target{}
	}
	return Target{
		WordBits:        wordBits,
		MaxInt:          1<<(wordBits-1) - 1,
		MaxAddressBytes: maxAddress,
		MaxObjectBytes:  maxObject,
	}
}

var runtimeTarget = TargetFor(runtime.GOOS, runtime.GOARCH, uint64(bits.UintSize))

// RuntimeTarget returns the physical Target of the running Go build.
func RuntimeTarget() Target { return runtimeTarget }

// DisplayLimit returns the largest text byte length the runtime can address
// without panicking in a slice or string allocation.
func DisplayLimit() uint64 {
	return min(runtimeTarget.MaxObjectBytes, uint64(math.MaxInt))
}

// SafeBitLength computes the exact bit length of a normalized multi-word
// integer from its word count and most-significant word without wrapping on
// 32-bit targets.
func SafeBitLength(wordCount, top, wordBits uint64) (uint64, bool) {
	topBits := uint64(bits.Len64(top))
	if wordCount == 0 || topBits == 0 || (wordBits != 32 && wordBits != 64) || topBits > wordBits {
		return 0, false
	}
	hi, lo := bits.Mul64(wordCount-1, wordBits)
	if hi != 0 {
		return 0, false
	}
	n, carry := bits.Add64(lo, topBits, 0)
	return n, carry == 0
}
