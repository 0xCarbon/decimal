// SPDX-License-Identifier: Apache-2.0

package ball

import (
	"math"
	"math/bits"
)

// wideRadMant is the sentinel RadMant value marking an unusable/aborted Ball.
const wideRadMant uint32 = math.MaxUint32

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

// WideBall returns a sentinel Ball indicating an unusable enclosure or aborted evaluation.
func WideBall() Ball {
	return Ball{RadMant: wideRadMant}
}

// IsWide reports whether b is a sentinel wide/aborted ball.
func (b Ball) IsWide() bool {
	return b.RadMant == wideRadMant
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

// TopBit returns Exp + PrecisionBits() for a nonzero Mid, or math.MinInt64 if Mid is zero.
// For a nonzero midpoint, 2^(TopBit-1) <= |Mid| < 2^TopBit.
func (b Ball) TopBit() int64 {
	pb := b.PrecisionBits()
	if pb == 0 {
		return math.MinInt64
	}
	return b.Exp + int64(pb)
}

// Negate returns -b (sharing b.Mid).
func (b Ball) Negate() Ball {
	if b.PrecisionBits() != 0 {
		b.Negative = !b.Negative
	}
	return b
}

// Abs returns |b| (sharing b.Mid).
func (b Ball) Abs() Ball {
	b.Negative = false
	return b
}

// ScalePow2 returns b * 2^shift exactly (sharing b.Mid).
func (b Ball) ScalePow2(shift int64) Ball {
	if b.IsZero() || b.IsWide() {
		return b
	}
	if b.PrecisionBits() != 0 {
		b.Exp += shift
	}
	if b.RadMant != 0 {
		b.RadExp += shift
	}
	return b
}

// Workspace owns reusable uint64 scratch storage and cached high-precision
// constants for certified Ball evaluations across repeated calls. A Workspace
// is goroutine-local and must not be shared concurrently without external
// synchronization.
type Workspace struct {
	inline  [256]uint64
	scratch []uint64
	used    int

	// Cached high-precision constants beyond the 4096-bit precomputed tables.
	// Backed by independent slices so Reset() retains them across calls.
	piCache   Ball
	piPrec    int
	ln2Cache  Ball
	ln2Prec   int
	ln10Cache Ball
	ln10Prec  int

	// Optional budget / fuel hook checked at phase boundaries (zero inner-loop overhead).
	MaxSteps   uint64
	Steps      uint64
	ChargeFunc func(steps uint64) bool
	aborted    bool
}

// NewWorkspace allocates a Workspace pre-sized to initialWords uint64 words.
func NewWorkspace(initialWords int) *Workspace {
	ws := &Workspace{}
	if initialWords > len(ws.inline) {
		ws.scratch = make([]uint64, initialWords)
	}
	return ws
}

// Reset rewinds the workspace cursor and clears step counters/abort state so
// subsequent Reserve calls reuse backing storage without allocating. Cached
// high-precision constants are retained.
func (w *Workspace) Reset() {
	w.used = 0
	w.Steps = 0
	w.aborted = false
}

// ScratchLen returns the current word capacity of w's backing buffer
// (at least len(w.inline)).
func (w *Workspace) ScratchLen() int {
	if len(w.scratch) > len(w.inline) {
		return len(w.scratch)
	}
	return len(w.inline)
}

// Prealloc ensures w has at least words uint64 slots of scratch capacity
// without growing during subsequent Reserve calls up to that size.
func (w *Workspace) Prealloc(words int) {
	if words <= len(w.inline) || words <= len(w.scratch) {
		return
	}
	next := make([]uint64, words)
	if w.used > 0 {
		if w.scratch == nil {
			copy(next, w.inline[:w.used])
		} else {
			copy(next, w.scratch[:w.used])
		}
	}
	w.scratch = next
}

// Mark saves the current scratch allocation cursor for a paired Release call.
func (w *Workspace) Mark() int {
	return w.used
}

// Release rewinds the scratch cursor to mark.
func (w *Workspace) Release(mark int) {
	if mark >= 0 && mark <= w.used {
		w.used = mark
	}
}

// Charge records steps against MaxSteps and ChargeFunc at a phase boundary.
// Returns false if the budget is exhausted (latching Aborted). When neither
// MaxSteps nor ChargeFunc is set, Charge returns true in one predicted branch.
func (w *Workspace) Charge(steps uint64) bool {
	if w.aborted {
		return false
	}
	if w.MaxSteps == 0 && w.ChargeFunc == nil {
		return true
	}
	next, carry := bits.Add64(w.Steps, steps, 0)
	if carry != 0 {
		w.aborted = true
		return false
	}
	w.Steps = next
	if w.MaxSteps != 0 && w.Steps > w.MaxSteps {
		w.aborted = true
		return false
	}
	if w.ChargeFunc != nil && !w.ChargeFunc(steps) {
		w.aborted = true
		return false
	}
	return true
}

// Aborted reports whether a Charge call refused work since the last Reset or ClearAbort.
func (w *Workspace) Aborted() bool {
	return w.aborted
}

// ClearAbort clears the latched abort flag without resetting scratch or step counts.
func (w *Workspace) ClearAbort() {
	w.aborted = false
}

// Reserve returns a zeroed slice of n uint64 words from w, using the inline
// stack buffer when possible and growing heap backing capacity only when needed.
func (w *Workspace) Reserve(n int) []uint64 {
	out := w.reserveRaw(n)
	clear(out)
	return out
}

func (w *Workspace) reserveRaw(n int) []uint64 {
	if n <= 0 {
		return nil
	}
	end := w.used + n
	if w.scratch == nil {
		if end <= len(w.inline) {
			out := w.inline[w.used:end:end]
			w.used = end
			return out
		}
		grow := max(end, len(w.inline)*2)
		w.scratch = make([]uint64, grow)
		copy(w.scratch[:w.used], w.inline[:w.used])
	} else if end > len(w.scratch) {
		grow := max(end, len(w.scratch)*2)
		next := make([]uint64, grow)
		copy(next, w.scratch[:w.used])
		w.scratch = next
	}
	out := w.scratch[w.used:end:end]
	w.used = end
	return out
}

// returnBall reclaims scratch back to mark while preserving b.Mid inside w.
func (w *Workspace) returnBall(mark int, b Ball) Ball {
	if len(b.Mid) == 0 {
		w.Release(mark)
		return b
	}
	src := b.Mid
	n := len(src)
	w.Release(mark)
	dst := w.reserveRaw(n)
	copy(dst, src)
	b.Mid = dst
	return b
}

// cloneOwned copies b into an independent heap slice (for Workspace constant caches).
func cloneOwned(b Ball) Ball {
	if len(b.Mid) == 0 {
		return b
	}
	cp := make([]uint64, len(b.Mid))
	copy(cp, b.Mid)
	b.Mid = cp
	return b
}
