// SPDX-License-Identifier: Apache-2.0

package testutil

import (
	"math/big"
	"strings"
)

// Rounding mode ordinals matching core/arith.RoundingMode and decimal.RoundingMode
// without importing either package.
const (
	ModeTiesToEven uint8 = iota
	ModeTiesAwayFromZero
	ModeTiesTowardZero
	ModeTowardZero
	ModeAwayFromZero
	ModeTowardPositiveInfinity
	ModeTowardNegativeInfinity
	ModeExact
)

// Pow10Big returns the exact big.Int value 10^n for n >= 0 (or 1 for n <= 0).
func Pow10Big(n int64) *big.Int {
	if n <= 0 {
		return big.NewInt(1)
	}
	return new(big.Int).Exp(big.NewInt(10), big.NewInt(n), nil)
}

// RatFromDecimalParts constructs the exact rational coeff * 10^exp.
func RatFromDecimalParts(coeff *big.Int, exp int32) *big.Rat {
	if coeff == nil || coeff.Sign() == 0 {
		return new(big.Rat)
	}
	if exp >= 0 {
		num := new(big.Int).Mul(coeff, Pow10Big(int64(exp)))
		return new(big.Rat).SetInt(num)
	}
	return new(big.Rat).SetFrac(new(big.Int).Set(coeff), Pow10Big(-int64(exp)))
}

// RatFromDecimalString parses a decimal string (including scientific notation)
// into an exact *big.Rat.
func RatFromDecimalString(s string) (*big.Rat, bool) {
	return new(big.Rat).SetString(s)
}

// TerminatesInBase10 reports whether r has a terminating decimal expansion
// (reduced denominator is of the form 2^a * 5^b).
func TerminatesInBase10(r *big.Rat) bool {
	if r == nil {
		return false
	}
	d := new(big.Int).Set(r.Denom())
	d.Rsh(d, d.TrailingZeroBits())
	five := big.NewInt(5)
	var rem big.Int
	for d.Cmp(big.NewInt(1)) > 0 {
		q, _ := new(big.Int).QuoRem(d, five, &rem)
		if rem.Sign() != 0 {
			return false
		}
		d = q
	}
	return true
}

// DecimalDigitsBig returns the number of decimal digits of |v| (1 for zero).
func DecimalDigitsBig(v *big.Int) int {
	if v == nil || v.Sign() == 0 {
		return 1
	}
	return len(new(big.Int).Abs(v).String())
}

// TwosComplementBytes encodes signed integer v in width big-endian two's
// complement bytes, returning false if v does not fit in width*8 signed bits.
func TwosComplementBytes(v *big.Int, width int) ([]byte, bool) {
	if v == nil || width <= 0 {
		return nil, false
	}
	bitsWidth := uint(width * 8)
	half := new(big.Int).Lsh(big.NewInt(1), bitsWidth-1)
	minVal := new(big.Int).Neg(half)
	maxVal := new(big.Int).Sub(half, big.NewInt(1))
	if v.Cmp(minVal) < 0 || v.Cmp(maxVal) > 0 {
		return nil, false
	}
	u := new(big.Int).Set(v)
	if u.Sign() < 0 {
		u.Add(u, new(big.Int).Lsh(big.NewInt(1), bitsWidth))
	}
	out := make([]byte, width)
	u.FillBytes(out)
	return out, true
}

// RoundRatToInt rounds r to an integer under the specified mode ordinal.
// It returns (rounded, true) when r is already exact or rounded cleanly,
// and (nil, false) when mode == ModeExact and r is not an integer (or mode is invalid).
func RoundRatToInt(r *big.Rat, mode uint8) (rounded *big.Int, exact, ok bool) {
	if r == nil || mode > ModeExact {
		return nil, false, false
	}
	if r.IsInt() {
		return new(big.Int).Set(r.Num()), true, true
	}
	if mode == ModeExact {
		return nil, false, false
	}
	neg := r.Sign() < 0
	absNum := new(big.Int).Abs(r.Num())
	den := r.Denom()
	q, rem := new(big.Int).QuoRem(absNum, den, new(big.Int))
	// Compare 2*rem with den to classify < half, == half, > half.
	twiceRem := new(big.Int).Lsh(rem, 1)
	halfCmp := twiceRem.Cmp(den)

	roundUp := false
	switch mode {
	case ModeTiesToEven:
		roundUp = halfCmp > 0 || (halfCmp == 0 && q.Bit(0) == 1)
	case ModeTiesAwayFromZero:
		roundUp = halfCmp >= 0
	case ModeTiesTowardZero:
		roundUp = halfCmp > 0
	case ModeTowardZero:
		roundUp = false
	case ModeAwayFromZero:
		roundUp = true
	case ModeTowardPositiveInfinity:
		roundUp = !neg
	case ModeTowardNegativeInfinity:
		roundUp = neg
	}
	if roundUp {
		q.Add(q, big.NewInt(1))
	}
	if neg && q.Sign() != 0 {
		q.Neg(q)
	}
	return q, false, true
}

// FormatFixedBig formats q * 10^-fractional as a fixed-point decimal string.
func FormatFixedBig(q *big.Int, fractional int) string {
	if q == nil {
		q = big.NewInt(0)
	}
	neg := q.Sign() < 0
	digits := new(big.Int).Abs(q).String()
	var b strings.Builder
	if neg && q.Sign() != 0 {
		b.WriteByte('-')
	}
	if fractional <= 0 {
		b.WriteString(digits)
		if fractional < 0 {
			b.WriteString(strings.Repeat("0", -fractional))
		}
		return b.String()
	}
	if len(digits) <= fractional {
		b.WriteString("0.")
		b.WriteString(strings.Repeat("0", fractional-len(digits)))
		b.WriteString(digits)
		return b.String()
	}
	split := len(digits) - fractional
	b.WriteString(digits[:split])
	b.WriteByte('.')
	b.WriteString(digits[split:])
	return b.String()
}
