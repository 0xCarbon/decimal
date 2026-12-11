// SPDX-License-Identifier: Apache-2.0

package arith

import (
	"math"
	"strconv"
)

// RoundingMode selects a decimal rounding rule for instructed operations.
// The zero value is TiesToEven. Exact refuses any value-changing round.
type RoundingMode uint8

const (
	// TiesToEven rounds to the nearest value and a tie to the even digit
	// (banker's rounding): 2.35 -> 2.4, 2.45 -> 2.4, -2.35 -> -2.4.
	TiesToEven RoundingMode = iota
	// TiesAwayFromZero rounds to the nearest value and a tie away from zero
	// (commercial rounding): 2.45 -> 2.5, -2.35 -> -2.4, -2.45 -> -2.5.
	TiesAwayFromZero
	// TiesTowardZero rounds to the nearest value and a tie toward zero:
	// 2.35 -> 2.3, 2.36 -> 2.4, -2.35 -> -2.3.
	TiesTowardZero
	// TowardZero truncates toward zero: 2.36 -> 2.3, -2.35 -> -2.3.
	TowardZero
	// AwayFromZero rounds any discarded nonzero tail away from zero:
	// 2.34 -> 2.4, -2.34 -> -2.4.
	AwayFromZero
	// TowardPositiveInfinity rounds toward +infinity (ceiling):
	// 2.34 -> 2.4, -2.35 -> -2.3.
	TowardPositiveInfinity
	// TowardNegativeInfinity rounds toward -infinity (floor):
	// 2.36 -> 2.3, -2.34 -> -2.4.
	TowardNegativeInfinity
	// Exact refuses any value-changing round.
	Exact
)

var roundingModeNames = [...]string{
	"TiesToEven",
	"TiesAwayFromZero",
	"TiesTowardZero",
	"TowardZero",
	"AwayFromZero",
	"TowardPositiveInfinity",
	"TowardNegativeInfinity",
	"Exact",
}

// String returns the mode's identifier, or RoundingMode(n) for an unknown mode.
func (m RoundingMode) String() string {
	if int(m) < len(roundingModeNames) {
		return roundingModeNames[m]
	}
	return "RoundingMode(" + strconv.Itoa(int(m)) + ")"
}

// Valid reports whether m is one of the eight defined rounding modes.
func (m RoundingMode) Valid() bool {
	return m <= Exact
}

// MayRoundUp reports whether m can increment the magnitude of a value with the
// given sign when a nonzero tail is discarded.
func (m RoundingMode) MayRoundUp(negative bool) bool {
	switch m {
	case TowardZero, Exact:
		return false
	case TowardPositiveInfinity:
		return !negative
	case TowardNegativeInfinity:
		return negative
	}
	return true
}

// HalfClass classifies the discarded fractional tail relative to half a unit
// in the last kept place (0.5 ulp).
type HalfClass uint8

const (
	// HalfExact means the discarded tail is identically zero.
	HalfExact HalfClass = iota
	// HalfBelow means 0 < tail < 0.5 ulp.
	HalfBelow
	// HalfEqual means tail == 0.5 ulp (exact tie).
	HalfEqual
	// HalfAbove means tail > 0.5 ulp.
	HalfAbove
)

// IsInexact reports whether h represents a nonzero discarded tail.
func (h HalfClass) IsInexact() bool {
	return h != HalfExact
}

// GuardSticky converts h to an equivalent (guard, sticky) decimal pair.
func (h HalfClass) GuardSticky() (guard uint32, sticky bool) {
	switch h {
	case HalfBelow:
		return 1, false
	case HalfEqual:
		return 5, false
	case HalfAbove:
		return 5, true
	default:
		return 0, false
	}
}

// HalfClassFromGuardSticky classifies a decimal guard digit (0..9) and sticky
// flag (whether any nonzero digit follows the guard digit).
func HalfClassFromGuardSticky(guard uint32, sticky bool) HalfClass {
	if guard == 0 && !sticky {
		return HalfExact
	}
	if guard < 5 {
		return HalfBelow
	}
	if guard == 5 && !sticky {
		return HalfEqual
	}
	return HalfAbove
}

// HalfClassFromRemainder classifies a remainder rem against half = divisor/2
// (for an even divisor) with an extra sticky flag for lower discarded digits.
func HalfClassFromRemainder(rem, half uint64, sticky bool) HalfClass {
	if rem == 0 && !sticky {
		return HalfExact
	}
	if rem < half {
		return HalfBelow
	}
	if rem == half && !sticky {
		return HalfEqual
	}
	return HalfAbove
}

// RoundIncrement reports whether rounding under mode m increments the retained
// magnitude for a value with sign neg, least-significant digit parity odd, and
// discarded-tail class half. It returns false for HalfExact, Exact, TowardZero,
// and unknown modes.
func (m RoundingMode) RoundIncrement(neg, odd bool, half HalfClass) bool {
	if half == HalfExact {
		return false
	}
	switch m {
	case TiesToEven:
		return half == HalfAbove || (half == HalfEqual && odd)
	case TiesAwayFromZero:
		return half >= HalfEqual
	case TiesTowardZero:
		return half == HalfAbove
	case AwayFromZero:
		return true
	case TowardPositiveInfinity:
		return !neg
	case TowardNegativeInfinity:
		return neg
	default:
		return false
	}
}

// RoundUpGuardSticky reports whether rounding under mode increments the
// retained magnitude given the operand sign, decimal guard digit (0..9),
// sticky flag, and retained low-digit parity.
func RoundUpGuardSticky(mode RoundingMode, negative bool, guard uint32, sticky, odd bool) bool {
	if guard == 0 && !sticky {
		return false
	}
	switch mode {
	case TiesToEven:
		return guard > 5 || guard == 5 && (sticky || odd)
	case TiesAwayFromZero:
		return guard >= 5
	case TiesTowardZero:
		return guard > 5 || guard == 5 && sticky
	case AwayFromZero:
		return true
	case TowardPositiveInfinity:
		return !negative
	case TowardNegativeInfinity:
		return negative
	default:
		return false
	}
}

// ContextSpec is the pure numerical specification of an arithmetic context:
// working precision, rounding mode, and optional adjusted-exponent guards.
// Passing ContextSpec allows lower-level packages (such as core/cost) to
// inspect context parameters without importing the root decimal package.
type ContextSpec struct {
	Precision uint32
	Rounding  RoundingMode
	Emin      int32
	Emax      int32
	Guarded   bool
}

// Etiny returns the smallest subnormal stored exponent Emin - (Precision - 1)
// for a guarded context. Callers should only interpret it when Guarded is true
// and Precision > 0.
func (s ContextSpec) Etiny() int64 {
	return int64(s.Emin) - (int64(s.Precision) - 1)
}

// Valid reports whether s is a valid context specification: a defined rounding
// mode, and when Guarded is true, Precision > 0, Emin <= Emax, and Etiny
// within the int32 stored-exponent domain.
func (s ContextSpec) Valid() bool {
	if !s.Rounding.Valid() {
		return false
	}
	if !s.Guarded {
		return true
	}
	if s.Precision == 0 || s.Emin > s.Emax {
		return false
	}
	etiny := s.Etiny()
	return etiny >= math.MinInt32 && etiny <= math.MaxInt32
}
