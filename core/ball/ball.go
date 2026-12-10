// SPDX-License-Identifier: Apache-2.0

package ball

import "math/bits"

// Ball represents a certified real enclosure [mid - rad, mid + rad] in base
// 2^64. Mid holds the little-endian unsigned binary significand of the
// midpoint (scaled by 2^Exp, negated when Negative is true), and RadMant *
// 2^RadExp is an upward-rounded nonnegative upper bound on the error radius.
type Ball struct {
	Mid      []uint64
	Exp      int64
	RadExp   int64
	RadMant  uint32
	Negative bool
}

// IsZero reports whether the ball is identically exact zero (Mid == 0 and
// RadMant == 0).
func (b Ball) IsZero() bool {
	if b.RadMant != 0 {
		return false
	}
	for _, w := range b.Mid {
		if w != 0 {
			return false
		}
	}
	return true
}

// IsExact reports whether the enclosure radius is zero.
func (b Ball) IsExact() bool {
	return b.RadMant == 0
}

// PrecisionBits returns the bit length of the midpoint significand.
func (b Ball) PrecisionBits() int {
	for i := len(b.Mid) - 1; i >= 0; i-- {
		if b.Mid[i] != 0 {
			return i*64 + bits.Len64(b.Mid[i])
		}
	}
	return 0
}

// Workspace owns reusable uint64 scratch storage for certified Ball
// evaluations across repeated calls. A Workspace is goroutine-local and must
// not be shared concurrently without external synchronization.
type Workspace struct {
	scratch []uint64
	used    int
}

// NewWorkspace allocates a Workspace pre-sized to initialWords uint64 words.
func NewWorkspace(initialWords int) *Workspace {
	if initialWords <= 0 {
		return &Workspace{}
	}
	return &Workspace{scratch: make([]uint64, initialWords)}
}

// Reset rewinds the workspace cursor so subsequent Reserve calls reuse its
// backing storage without allocating.
func (w *Workspace) Reset() {
	w.used = 0
}

// Reserve returns a zeroed slice of n uint64 words from w, growing backing
// capacity only when needed.
func (w *Workspace) Reserve(n int) []uint64 {
	if n <= 0 {
		return nil
	}
	end := w.used + n
	if end > len(w.scratch) {
		grow := max(end, len(w.scratch)*2)
		next := make([]uint64, grow)
		copy(next, w.scratch[:w.used])
		w.scratch = next
	}
	out := w.scratch[w.used:end:end]
	clear(out)
	w.used = end
	return out
}
