// SPDX-License-Identifier: Apache-2.0

package decimal

import (
	"database/sql/driver"
	"fmt"
	"math"
	"math/big"
	"math/bits"
	"reflect"
)

// decimalDecomposer is the database/sql decimal decompose convention.
type decimalDecomposer interface {
	Decompose(buf []byte) (form byte, negative bool, coefficient []byte, exponent int32)
}

// Scan implements sql.Scanner. It accepts exactly: string and []byte text
// in the one decimal grammar, keeping the written scale (1.10 stays 1.10);
// every int and uint type (not uintptr), uint64 included, at exponent 0; float64 and
// float32 as their exact binary expansion (0.1 scans as
// 0.1000000000000000055511151231257827021181583404541015625: upstream
// float loss is reflected, not repaired); and any value with a Decompose
// method, whose coefficient and exponent transfer exactly. big.Int and
// *big.Int sources are exact at exponent 0. big.Rat and *big.Rat sources
// must terminate in decimal and use the largest exponent not above 0;
// they carry no column scale (11/10 becomes 1.1). Non-terminating rationals
// return an *Error that unwraps to ErrInexact: scan into a *big.Rat
// variable or any and use FromRatWithContext or FromRatToExponent instead.
// big.Float and *big.Float are refused by kind as an unsupported source with a
// remedy, including typed nils: choose the driver's decimal text mode or
// convert explicitly. Typed-nil integer and rational pointers are conversion
// syntax errors. Accepted sources are never retained or mutated and must
// not be mutated concurrently. Driver-specific types without Decompose need
// a caller-side wrapper; see ExampleNullDecimal_driverDecimal. SQL NULL is
// refused, because Decimal has no NULL state; scan nullable columns into
// NullDecimal. Non-finite text or forms, a nil-pointer decompose source
// (refused before it is called) and every other source kind are errors
// that unwrap to ErrConversionSyntax; text whose exponent leaves the int32
// domain unwraps to ErrExponentRange. The receiver changes only on success.
func (d *Decimal) setInline(words uint128, exponent int32, negative bool) {
	d.words = words
	d.meta = packSignExponent(exponent, negative && words.lo|words.hi != 0)
	if d.slow != nil {
		d.slow = nil
	}
}

func (d *Decimal) Scan(src any) error {
	if d != nil {
		switch s := src.(type) {
		case string:
			w, exponent, negative, st := parseInline128(s, false)
			if st == inlineOK {
				d.setInline(w, exponent, negative)
				return nil
			}
			if st == inlineSyntax {
				return parseFailure(s, "Scan", ErrConversionSyntax, ConversionSyntax)
			}
			v, err := parseGeneral(s, textLimits{}, "Scan")
			if err != nil {
				return err
			}
			*d = v
			return nil
		case []byte:
			w, exponent, negative, st := parseInline128(s, false)
			if st == inlineOK {
				d.setInline(w, exponent, negative)
				return nil
			}
			if st == inlineSyntax {
				return parseFailure(s, "Scan", ErrConversionSyntax, ConversionSyntax)
			}
			v, err := parseGeneral(s, textLimits{}, "Scan")
			if err != nil {
				return err
			}
			*d = v
			return nil
		case SQLDecimal:
			*d = s.Decimal
			return nil
		case *SQLDecimal:
			if s != nil {
				*d = s.Decimal
				return nil
			}
		case int64:
			d.setInline(uint128{lo: int64Magnitude(s)}, 0, s < 0)
			return nil
		case uint64:
			d.setInline(uint128{lo: s}, 0, false)
			return nil
		case int:
			d.setInline(uint128{lo: int64Magnitude(int64(s))}, 0, s < 0)
			return nil
		case float64:
			if v, ok := scanFloat64Inline(s); ok {
				d.words = v.words
				d.meta = v.meta
				if d.slow != nil {
					d.slow = nil
				}
				return nil
			}
		}
	}
	return d.scanDefault(src)
}

//go:noinline
func (d *Decimal) scanDefault(src any) error {
	return d.scan(src, Budget{}, "Scan")
}

// Scan converts a database/sql source value to a Decimal under c's Budget.
// SQL NULL (src == nil) is refused with ErrInvalidOperation; use ScanNull for
// nullable columns.
func (c Context) Scan(src any) (Decimal, error) {
	if src == nil {
		return Decimal{}, newError("Context.Scan", ErrInvalidOperation)
	}
	return scanValue(src, c.Budget(), "Context.Scan")
}

// ScanNull converts a database/sql source value (including nil for SQL NULL)
// to a NullDecimal under c's Budget.
func (c Context) ScanNull(src any) (NullDecimal, error) {
	if src == nil {
		return NullDecimal{}, nil
	}
	v, err := scanValue(src, c.Budget(), "Context.ScanNull")
	if err != nil {
		return NullDecimal{}, err
	}
	return NullOf(v), nil
}

func (d *Decimal) scan(src any, budget Budget, op string) error {
	if d == nil || src == nil {
		// A nil receiver, or SQL NULL into a value without a NULL state:
		// both are invalid operations on the destination.
		return newError(op, ErrInvalidOperation)
	}
	v, err := scanValue(src, budget, op)
	if err != nil {
		return err
	}
	*d = v
	return nil
}

// NullDecimal carries SQL NULL beside a Decimal. Scan of NULL sets Valid to
// false and clears Decimal; Value returns nil for an invalid value and the
// canonical text otherwise. NullDecimal deliberately has no Decompose or
// Compose method: a NULL is never encoded as a finite zero. To bind a
// nullable value through the decompose convention, pass SQLDecimal{d} when
// valid and nil otherwise.
type NullDecimal struct {
	// Decimal is the value when Valid is true, and Decimal{} otherwise.
	Decimal Decimal
	// Valid is false for SQL NULL.
	Valid bool
}

// NullOf wraps d as a valid (non-NULL) NullDecimal.
func NullOf(d Decimal) NullDecimal {
	return NullDecimal{Decimal: d, Valid: true}
}

// Scan implements sql.Scanner with Decimal.Scan's source rules, plus SQL
// NULL. On error both fields are unchanged.
func (n *NullDecimal) Scan(src any) error {
	if n != nil {
		switch s := src.(type) {
		case nil:
			n.Decimal.words = uint128{}
			n.Decimal.meta = 0
			if n.Decimal.slow != nil {
				n.Decimal.slow = nil
			}
			n.Valid = false
			return nil
		case string:
			w, exponent, negative, st := parseInline128(s, false)
			if st == inlineOK {
				n.Decimal.setInline(w, exponent, negative)
				n.Valid = true
				return nil
			}
			if st == inlineSyntax {
				return parseFailure(s, "Scan", ErrConversionSyntax, ConversionSyntax)
			}
			v, err := parseGeneral(s, textLimits{}, "Scan")
			if err != nil {
				return err
			}
			*n = NullDecimal{Decimal: v, Valid: true}
			return nil
		case []byte:
			w, exponent, negative, st := parseInline128(s, false)
			if st == inlineOK {
				n.Decimal.setInline(w, exponent, negative)
				n.Valid = true
				return nil
			}
			if st == inlineSyntax {
				return parseFailure(s, "Scan", ErrConversionSyntax, ConversionSyntax)
			}
			v, err := parseGeneral(s, textLimits{}, "Scan")
			if err != nil {
				return err
			}
			*n = NullDecimal{Decimal: v, Valid: true}
			return nil
		case SQLDecimal:
			*n = NullDecimal{Decimal: s.Decimal, Valid: true}
			return nil
		case *SQLDecimal:
			if s != nil {
				*n = NullDecimal{Decimal: s.Decimal, Valid: true}
				return nil
			}
		case int64:
			n.Decimal.setInline(uint128{lo: int64Magnitude(s)}, 0, s < 0)
			n.Valid = true
			return nil
		case uint64:
			n.Decimal.setInline(uint128{lo: s}, 0, false)
			n.Valid = true
			return nil
		case int:
			n.Decimal.setInline(uint128{lo: int64Magnitude(int64(s))}, 0, s < 0)
			n.Valid = true
			return nil
		case float64:
			if v, ok := scanFloat64Inline(s); ok {
				n.Decimal.words = v.words
				n.Decimal.meta = v.meta
				if n.Decimal.slow != nil {
					n.Decimal.slow = nil
				}
				n.Valid = true
				return nil
			}
		}
	}
	return n.scanDefault(src)
}

//go:noinline
func (n *NullDecimal) scanDefault(src any) error {
	return n.scan(src, Budget{}, "Scan")
}

func (n *NullDecimal) scan(src any, budget Budget, op string) error {
	if n == nil {
		return newError(op, ErrInvalidOperation)
	}
	if src == nil {
		*n = NullDecimal{}
		return nil
	}
	v, err := scanValue(src, budget, op)
	if err != nil {
		return err
	}
	*n = NullDecimal{Decimal: v, Valid: true}
	return nil
}

// Value implements driver.Valuer: nil when invalid, otherwise the
// Decimal's canonical text.
func (n NullDecimal) Value() (driver.Value, error) {
	if !n.Valid {
		return nil, nil
	}
	text, err := n.Decimal.text(0, math.MaxInt)
	if err != nil {
		return nil, err
	}
	return text, nil
}

// AppendText implements encoding.TextAppender. It appends nothing when Valid is
// false (representing SQL NULL as empty text) and appends the Decimal's checked
// canonical text otherwise. On refusal it returns b unchanged.
func (n NullDecimal) AppendText(b []byte) ([]byte, error) {
	if !n.Valid {
		return b, nil
	}
	return n.Decimal.AppendText(b)
}

// MarshalText implements encoding.TextMarshaler. It returns nil (empty text)
// when Valid is false and the Decimal's checked canonical text otherwise.
func (n NullDecimal) MarshalText() ([]byte, error) {
	if !n.Valid {
		return nil, nil
	}
	return n.Decimal.MarshalText()
}

// UnmarshalText implements encoding.TextUnmarshaler. Empty input sets Valid to
// false and clears Decimal; non-empty input parses as Decimal with Valid true.
// On error both fields are unchanged.
func (n *NullDecimal) UnmarshalText(text []byte) error {
	if n == nil {
		return newError("UnmarshalText", ErrInvalidOperation)
	}
	if len(text) == 0 {
		*n = NullDecimal{}
		return nil
	}
	parsed, err := parseWithBudget(text, textLimits{}, "UnmarshalText")
	if err != nil {
		return err
	}
	*n = NullDecimal{Decimal: parsed, Valid: true}
	return nil
}

// scanValue classifies the source by its exact dynamic type and converts
// it under the budget.
func scanValue(src any, budget Budget, op string) (Decimal, error) {
	switch s := src.(type) {
	case string:
		return scanText(s, budget, op)
	case []byte:
		return scanText(s, budget, op)
	case int64:
		return scanInteger(s < 0, int64Magnitude(s), budget, op)
	case SQLDecimal:
		return scanSQLDecimal(s.Decimal, budget, op)
	case *SQLDecimal:
		if s == nil {
			return Decimal{}, newError(op, ErrConversionSyntax)
		}
		return scanSQLDecimal(s.Decimal, budget, op)
	case uint64:
		return scanInteger(false, s, budget, op)
	case int:
		return scanInteger(s < 0, int64Magnitude(int64(s)), budget, op)
	case float64:
		return scanFloat64(s, budget, op)
	case float32:
		return scanFloat64(float64(s), budget, op)
	case big.Float:
		return scanBigFloatRefusal(op, false)
	case *big.Float:
		return scanBigFloatRefusal(op, true)
	case big.Int:
		return scanBigInt(&s, budget, op)
	case *big.Int:
		return scanBigInt(s, budget, op)
	case big.Rat:
		return scanBigRat(&s, budget, op)
	case *big.Rat:
		return scanBigRat(s, budget, op)
	case decimalDecomposer:
		return scanDecomposer(s, budget, op)
	default:
		if negative, magnitude, ok := integerSource(src); ok {
			return scanInteger(negative, magnitude, budget, op)
		}
		return Decimal{}, unsupportedSource(op, fmt.Sprintf("%T", src))
	}
}

// scanText charges the byte and work caps before scanning with DoS-safe error
// truncation.
func scanText[T Literal](s T, budget Budget, op string) (Decimal, error) {
	n := uint64(len(s))
	if budget.MaxInputBytes != 0 && n > budget.MaxInputBytes {
		return Decimal{}, parseBudgetError(s, op, AxisInputBytes, budget.MaxInputBytes)
	}
	if budget.MaxWork != 0 && n > budget.MaxWork {
		return Decimal{}, parseBudgetError(s, op, AxisWork, budget.MaxWork)
	}
	return parseWithBudget(s, textLimits{MaxDigits: budget.MaxDigits, MaxAllocBytes: budget.MaxAllocBytes}, op)
}

// integerSource returns the sign and magnitude of a source of any Go
// integer kind; drivers deliver uint64 for unsigned BIGINT columns.
func integerSource(src any) (negative bool, magnitude uint64, ok bool) {
	var v int64
	switch s := src.(type) {
	case int64:
		v = s
	case int:
		v = int64(s)
	case int32:
		v = int64(s)
	case int16:
		v = int64(s)
	case int8:
		v = int64(s)
	case uint64:
		return false, s, true
	case uint:
		return false, uint64(s), true
	case uint32:
		return false, uint64(s), true
	case uint16:
		return false, uint64(s), true
	case uint8:
		return false, uint64(s), true
	default:
		return false, 0, false
	}
	return v < 0, int64Magnitude(v), true
}

// int64Magnitude is |v|, exact for MinInt64.
func int64Magnitude(v int64) uint64 {
	if v < 0 {
		return -uint64(v)
	}
	return uint64(v)
}

func scanInteger(negative bool, magnitude uint64, budget Budget, op string) (Decimal, error) {
	if budget.MaxDigits != 0 && uint64(wordDigits(magnitude)) > budget.MaxDigits {
		return Decimal{}, budgetError(op, AxisDigits, budget.MaxDigits)
	}
	if budget.MaxWork != 0 && 1 > budget.MaxWork {
		return Decimal{}, budgetError(op, AxisWork, budget.MaxWork)
	}
	return inlineDecimal(uint128{lo: magnitude}, 0, negative), nil
}

// scanFloat64Inline converts exact finite binary64 values whose decimal
// expansion fits in uint128 directly without limb expansion: zero, exact
// integers up to 2^128, and exact dyadic fractions ±m·2^e with -22 ≤ e < 0
// (where m·5^(-e) < 2^105 fits in uint128).
func scanFloat64Inline(f float64) (Decimal, bool) {
	if float64Nonfinite(f) {
		return Decimal{}, false
	}
	negative, m, e := binary64Parts(f)
	if m == 0 {
		return Decimal{}, true
	}
	if e >= 0 {
		if int64(bits.Len64(m))+e > 128 {
			return Decimal{}, false
		}
		if e == 0 {
			return inlineDecimal(uint128{lo: m}, 0, negative), true
		}
		if e < 64 {
			s := uint(e)
			return inlineDecimal(uint128{lo: m << s, hi: m >> (64 - s)}, 0, negative), true
		}
		return inlineDecimal(uint128{hi: m << uint(e-64)}, 0, negative), true
	}
	if e >= -22 {
		hi, lo := bits.Mul64(m, float64Fives[uint(-e)])
		return inlineDecimal(uint128{lo: lo, hi: hi}, int32(e), negative), true
	}
	return Decimal{}, false
}

// scanSQLDecimal validates a SQLDecimal directly against budget without a
// Decompose/Compose round-trip.
func scanSQLDecimal(d Decimal, budget Budget, op string) (Decimal, error) {
	if budget == (Budget{}) {
		return d, nil
	}
	if budget.MaxInputBytes != 0 && decimalMagnitudeByteLen(d) > budget.MaxInputBytes {
		return Decimal{}, budgetError(op, AxisInputBytes, budget.MaxInputBytes)
	}
	if budget.MaxDigits != 0 && d.CoefficientDigits() > budget.MaxDigits {
		return Decimal{}, budgetError(op, AxisDigits, budget.MaxDigits)
	}
	if budget.MaxWork != 0 && 1 > budget.MaxWork {
		return Decimal{}, budgetError(op, AxisWork, budget.MaxWork)
	}
	return d, nil
}

// decimalMagnitudeByteLen returns the exact minimal big-endian byte length of
// d's coefficient magnitude (matching SQLDecimal.Decompose), in O(1) for
// inline values and without heap allocation for moderate slow values.
func decimalMagnitudeByteLen(d Decimal) uint64 {
	if d.slow == nil {
		if d.words.hi == 0 {
			if d.words.lo == 0 {
				return 0
			}
			return uint64((bits.Len64(d.words.lo) + 7) >> 3)
		}
		return uint64(8 + (bits.Len64(d.words.hi)+7)>>3)
	}
	var scratch [64]byte
	return uint64(len(appendMagnitudeSlow(scratch[:0], d)))
}

// scanFloat64 converts the exact binary expansion, charging the
// expansion's P·87 work before expanding and the expansion's exact digit
// count before publication allocates.
func scanFloat64(f float64, budget Budget, op string) (Decimal, error) {
	if float64Nonfinite(f) {
		return Decimal{}, newError(op, ErrConversionSyntax)
	}
	negative, m, e := binary64Parts(f)
	if m == 0 {
		return Decimal{}, nil
	}
	if budget.MaxWork != 0 && binary64Passes(e)*binary64TariffLimbs > budget.MaxWork {
		return Decimal{}, budgetError(op, AxisWork, budget.MaxWork)
	}
	var buf [binary64Limbs]uint64
	limbs, exponent, _ := expandDyadicPoint(&buf, m, e)
	if budget.MaxDigits != 0 && limbsDigits(limbs) > budget.MaxDigits {
		return Decimal{}, budgetError(op, AxisDigits, budget.MaxDigits)
	}
	return divPublish(divOutcome{r: limbs, exponent: exponent}, negative, 0, limits{MaxAllocBytes: budget.MaxAllocBytes}, op)
}

// scanDecomposer refuses a nil-pointer source before calling it, then
// decodes the tuple with Compose's engine under the byte, digit (the raw
// envelope U) and work (Compose's W) caps. The coefficient is never
// retained.
func scanDecomposer(s decimalDecomposer, budget Budget, op string) (Decimal, error) {
	if rv := reflect.ValueOf(s); rv.Kind() == reflect.Pointer && rv.IsNil() {
		return Decimal{}, newError(op, ErrConversionSyntax)
	}
	form, negative, coefficient, exponent := s.Decompose(nil)
	if form != 0 {
		return Decimal{}, newError(op, ErrConversionSyntax)
	}
	if budget == (Budget{}) {
		if len(coefficient) == 0 {
			return zeroDecimal(exponent), nil
		}
		if len(coefficient) <= 16 {
			return inlineDecimal(bigEndian128(coefficient), exponent, negative), nil
		}
		return fromBinaryGeneral(coefficient, false, false, negative, exponent, Budget{}, op)
	}
	if budget.MaxInputBytes != 0 && uint64(len(coefficient)) > budget.MaxInputBytes {
		return Decimal{}, budgetError(op, AxisInputBytes, budget.MaxInputBytes)
	}
	var v Decimal
	limit := Budget{MaxInputDigits: budget.MaxDigits, MaxDigits: budget.MaxDigits, MaxAllocBytes: budget.MaxAllocBytes, MaxWork: budget.MaxWork}
	if err := v.compose(form, negative, coefficient, exponent, limit, op); err != nil {
		return Decimal{}, err
	}
	return v, nil
}

// Binary floating-point conversion stays an explicit caller choice.
const scanBigFloatRemedy = "big.Float is binary floating point, not a decimal: read the column as decimal text (the driver's string mode; for gosnowflake, query without WithHigherPrecision), or scan into an any and convert the big.Float explicitly, for example with r, _ := f.Rat(nil); ctx.FromRatToExponent(r, -scale)"
const scanRatRemedy = "non-terminating rational: Scan converts only exact values; scan into a *big.Rat variable (var r *big.Rat; rows.Scan(&r)) or an any, and round it with Context.FromRat or Context.FromRatToExponent"

func scanBigFloatRefusal(op string, pointer bool) (Decimal, error) {
	text := "unsupported source big.Float: " + scanBigFloatRemedy
	if pointer {
		text = "unsupported source *big.Float: " + scanBigFloatRemedy
	}
	return Decimal{}, &Error{Op: op, Code: ErrConversionSyntax, Condition: ConversionSyntax, Remedy: text}
}

// unsupportedSource refuses a Scan source kind outside the accepted union by
// its dynamic type; the value itself is never formatted.
func unsupportedSource(op, kind string) *Error {
	return &Error{Op: op, Code: ErrConversionSyntax, Condition: ConversionSyntax, Remedy: "unsupported source " + kind}
}

// scanBigIntBits validates metadata before the byte cap, distinguishing
// malformed top words from an unaddressable bit length.
func scanBigIntBits(x *big.Int) (uint64, ErrorCode) {
	if x == nil {
		return 0, ErrConversionSyntax
	}
	words := x.Bits()
	if len(words) != 0 && words[len(words)-1] == 0 {
		return 0, ErrConversionSyntax
	}
	n, ok := checkedBitLength(x)
	if !ok {
		return 0, ErrInsufficientStorage
	}
	return n, 0
}

func scanBigRatBits(r *big.Rat) (bn, bd uint64, code ErrorCode) {
	if r == nil || r.Denom().Sign() <= 0 {
		return 0, 0, ErrConversionSyntax
	}
	bn, cn := scanBigIntBits(r.Num())
	bd, cd := scanBigIntBits(r.Denom())
	// Classification of either component precedes physical admission.
	if cn == ErrConversionSyntax || cd == ErrConversionSyntax {
		return 0, 0, ErrConversionSyntax
	}
	if cn != 0 {
		return 0, 0, cn
	}
	return bn, bd, cd
}

func scanBigInt(x *big.Int, budget Budget, op string) (Decimal, error) {
	n, code := scanBigIntBits(x)
	if code != 0 {
		return Decimal{}, newError(op, code)
	}
	if !admitted(budget.MaxInputBytes, (n+7)/8, true) {
		return Decimal{}, budgetError(op, AxisInputBytes, budget.MaxInputBytes)
	}
	return fromBigInt(x, Budget{MaxInputDigits: budget.MaxDigits, MaxDigits: budget.MaxDigits, MaxAllocBytes: budget.MaxAllocBytes, MaxWork: budget.MaxWork}, op)
}

func scanBigRat(r *big.Rat, budget Budget, op string) (Decimal, error) {
	bn, bd, code := scanBigRatBits(r)
	if code != 0 {
		return Decimal{}, newError(op, code)
	}
	if !admitted(budget.MaxInputBytes, (bn+7)/8+(bd+7)/8, true) {
		return Decimal{}, budgetError(op, AxisInputBytes, budget.MaxInputBytes)
	}
	ab := limits{MaxDigits: budget.MaxDigits, MaxAllocBytes: budget.MaxAllocBytes, MaxWork: budget.MaxWork}
	v, _, err := fromRatContext(r, Context{}, ab, op) // precision 0: the exact quotient
	if e, ok := err.(*Error); ok && e.Code == 0 && e.Condition == Inexact {
		e.Remedy = scanRatRemedy
	}
	return v, err
}
