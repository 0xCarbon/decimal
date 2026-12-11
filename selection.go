// SPDX-License-Identifier: Apache-2.0

package decimal

// Neg returns d with its sign reversed. Zero remains unsigned, and the
// coefficient and exponent are preserved.
func (d Decimal) Neg() Decimal { return d.negated() }

// Abs returns the magnitude of d without changing its coefficient or exponent.
func (d Decimal) Abs() Decimal {
	d = d.withNegative(false)
	return d
}

// Sign returns -1, 0, or +1 according to the numeric sign of d.
func (d Decimal) Sign() int {
	if d.isZero() {
		return 0
	}
	if d.negative() {
		return -1
	}
	return 1
}

// IsZero reports whether d is a zero at any exponent.
func (d Decimal) IsZero() bool { return d.isZero() }

// IsPositive reports whether d is strictly greater than zero.
func (d Decimal) IsPositive() bool { return !d.isZero() && !d.negative() }

// IsNegative reports whether d is strictly less than zero.
func (d Decimal) IsNegative() bool { return !d.isZero() && d.negative() }

// IsInteger reports whether d has an exact integer value (no nonzero
// fractional digits). Zero at any exponent is an integer.
func (d Decimal) IsInteger() bool {
	if d.isZero() || d.exponent() >= 0 {
		return true
	}
	drop := uint64(-int64(d.exponent()))
	if d.slow == nil {
		if d.words.hi == 0 {
			if drop > 19 {
				return false
			}
			_, rem := divPow10Word(d.words.lo, int(drop))
			return rem == 0
		}
		if drop > 38 {
			return false
		}
		w := d.words
		if drop > 19 {
			var rem uint64
			w, rem = divPow10Wide(w, 19)
			if rem != 0 {
				return false
			}
			drop -= 19
		}
		_, rem := divPow10Wide(w, int(drop))
		return rem == 0
	}
	limbs := d.slowLimbs()
	whole := drop / decimalLimbDigits
	rem := drop % decimalLimbDigits
	if whole >= uint64(len(limbs)) {
		return false
	}
	for i := range int(whole) {
		if limbs[i] != 0 {
			return false
		}
	}
	if rem == 0 {
		return true
	}
	_, r := divPow10Word(limbs[whole], int(rem))
	return r == 0
}

// Min returns the numerically smaller operand. For equal values it returns
// the smaller-exponent positive or zero cohort, or larger-exponent negative
// cohort.
func (d Decimal) Min(other Decimal) Decimal {
	switch d.Compare(other) {
	case -1:
		return d
	case 1:
		return other
	}
	if d.negative() {
		if d.exponent() >= other.exponent() {
			return d
		}
		return other
	}
	if d.exponent() <= other.exponent() {
		return d
	}
	return other
}

// Max returns the numerically larger operand. For equal values it returns
// the larger-exponent positive or zero cohort, or smaller-exponent negative
// cohort.
func (d Decimal) Max(other Decimal) Decimal {
	switch d.Compare(other) {
	case -1:
		return other
	case 1:
		return d
	}
	if d.negative() {
		if d.exponent() <= other.exponent() {
			return d
		}
		return other
	}
	if d.exponent() >= other.exponent() {
		return d
	}
	return other
}

// Clamp restricts d to the closed numeric interval [lo, hi]. If lo > hi, the
// bounds are swapped. When d already lies within [lo, hi], d is returned
// unchanged with its cohort preserved.
func (d Decimal) Clamp(lo, hi Decimal) Decimal {
	if lo.Compare(hi) > 0 {
		lo, hi = hi, lo
	}
	if d.Compare(lo) < 0 {
		return lo
	}
	if d.Compare(hi) > 0 {
		return hi
	}
	return d
}
