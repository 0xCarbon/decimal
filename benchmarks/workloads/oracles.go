// SPDX-License-Identifier: Apache-2.0

package workloads

import (
	"fmt"
	"math"
	"math/big"
	"strconv"
	"strings"
	"testing"

	decimal "github.com/0xCarbon/decimal"
)

// MatchedAccuracyError compares a family's computed outputs against the
// expected outputs for the same committed-seed inputs. Any mismatch voids
// the family's timing for the run.
func MatchedAccuracyError(family string, got, want []string) error {
	if len(got) != len(want) {
		return fmt.Errorf("family %s: matched-accuracy arity mismatch: got %d outputs, want %d (family timing is void for this run)",
			family, len(got), len(want))
	}
	for i := range got {
		if got[i] != want[i] {
			return fmt.Errorf("family %s: matched-accuracy mismatch at %d: got %q, want %q (family timing is void for this run)",
				family, i, got[i], want[i])
		}
	}
	return nil
}

// RequireMatchedAccuracy fails tb before any timing is reported when the
// matched-accuracy precondition does not hold.
func RequireMatchedAccuracy(tb testing.TB, family string, got, want []string) {
	tb.Helper()
	if err := MatchedAccuracyError(family, got, want); err != nil {
		tb.Fatal(err)
	}
}

// EachIndex runs f for i in [0, n) and wraps the first error with its index.
func EachIndex(n int, f func(i int) error) error {
	for i := range n {
		if err := f(i); err != nil {
			return fmt.Errorf("entry %d: %w", i, err)
		}
	}
	return nil
}

// RatText is the oracle view of any library's decimal text.
func RatText(s string) (*big.Rat, error) {
	r, ok := new(big.Rat).SetString(strings.Trim(s, `"`))
	if !ok {
		return nil, fmt.Errorf("not a number: %q", s)
	}
	return r, nil
}

// SameValue checks that decimal text got has exact rational value want.
func SameValue(got string, want *big.Rat) error {
	r, err := RatText(got)
	if err != nil {
		return err
	}
	if r.Cmp(want) != 0 {
		return fmt.Errorf("got %s, oracle %s", got, want.RatString())
	}
	return nil
}

// MustRat parses decimal text as a *big.Rat or panics.
func MustRat(s string) *big.Rat {
	r, err := RatText(s)
	if err != nil {
		panic(err)
	}
	return r
}

// BigTen is 10 as a *big.Int (read-only helper; callers must not mutate it).
var BigTen = big.NewInt(10)

// Pow10 returns 10^n as a fresh *big.Int.
func Pow10(n int) *big.Int { return new(big.Int).Exp(BigTen, big.NewInt(int64(n)), nil) }

// DigitCount returns the number of decimal digits of |x| (1 for zero).
func DigitCount(x *big.Int) int {
	if x.Sign() == 0 {
		return 1
	}
	return len(new(big.Int).Abs(x).String())
}

// DecimalParts splits decimal text (optional sign, digits with an optional
// point, optional E exponent) into sign, coefficient and exponent, without
// calling the decimal library.
func DecimalParts(s string) (negative bool, coefficient *big.Int, exponent int64, err error) {
	if s != "" && (s[0] == '-' || s[0] == '+') {
		negative = s[0] == '-'
		s = s[1:]
	}
	if at := strings.IndexAny(s, "Ee"); at >= 0 {
		exponent, err = strconv.ParseInt(s[at+1:], 10, 64)
		if err != nil {
			return false, nil, 0, err
		}
		s = s[:at]
	}
	integer, fraction, _ := strings.Cut(s, ".")
	exponent -= int64(len(fraction))
	coefficient, ok := new(big.Int).SetString(integer+fraction, 10)
	if !ok || integer+fraction == "" {
		return false, nil, 0, fmt.Errorf("not decimal text: %q", s)
	}
	return negative, coefficient, exponent, nil
}

// CohortOf applies DecimalParts to d.String().
func CohortOf(d decimal.Decimal) (bool, *big.Int, int64, error) { return DecimalParts(d.String()) }

// SameCohort compares a result's sign, coefficient and exponent with the oracle's.
func SameCohort(got decimal.Decimal, negative bool, coefficient *big.Int, exponent int64) error {
	gn, gc, ge, err := CohortOf(got)
	if err != nil {
		return err
	}
	if gn != negative && gc.Sign() != 0 || gc.Cmp(coefficient) != 0 || ge != exponent {
		sign := ""
		if negative {
			sign = "-"
		}
		return fmt.Errorf("got %s, oracle %s%sE%d", got, sign, coefficient, exponent)
	}
	return nil
}

// RoundDigits rounds the magnitude c to at most p digits, ties to even or
// away from zero, and returns the kept digits, the number of digits cut and
// whether a nonzero digit was discarded.
func RoundDigits(c *big.Int, p int, tiesAway bool) (*big.Int, int, bool) {
	cut := DigitCount(c) - p
	if cut <= 0 {
		return new(big.Int).Set(c), 0, false
	}
	unit := Pow10(cut)
	q, r := new(big.Int).QuoRem(c, unit, new(big.Int))
	half := new(big.Int).Lsh(r, 1).Cmp(unit)
	if half > 0 || half == 0 && (tiesAway || q.Bit(0) == 1) {
		q.Add(q, big.NewInt(1))
	}
	if DigitCount(q) > p {
		q.Quo(q, BigTen)
		cut++
	}
	return q, cut, r.Sign() != 0
}

// RoundRatTiesToEven renders a nonnegative rational rounded half-to-even at
// the given number of decimal places, independently of the library.
func RoundRatTiesToEven(q *big.Rat, places int64) string {
	scale := new(big.Int).Exp(BigTen, big.NewInt(places), nil)
	v := new(big.Rat).Mul(q, new(big.Rat).SetInt(scale))
	floor, rem := new(big.Int).QuoRem(v.Num(), v.Denom(), new(big.Int))
	twice := new(big.Int).Mul(rem, big.NewInt(2))
	if c := twice.Cmp(v.Denom()); c > 0 || c == 0 && floor.Bit(0) == 1 {
		floor.Add(floor, big.NewInt(1))
	}
	return new(big.Rat).SetFrac(floor, scale).FloatString(int(places))
}

// RoundRatToPrecision rounds any rational r to p significant decimal digits
// (TiesToEven) and returns (negative, coefficient, exponent, inexact).
func RoundRatToPrecision(r *big.Rat, p int) (negative bool, coeff *big.Int, exp int64, inexact bool) {
	if r.Sign() == 0 {
		return false, new(big.Int), 0, false
	}
	v := new(big.Rat).Set(r)
	if v.Sign() < 0 {
		negative = true
		v.Abs(v)
	}
	// Estimate base-10 order of magnitude e10 such that 10^e10 <= v < 10^(e10+1).
	numDigits := DigitCount(v.Num())
	denDigits := DigitCount(v.Denom())
	e10 := int64(numDigits - denDigits)
	scalePow := func(k int64) *big.Rat {
		if k >= 0 {
			return new(big.Rat).SetInt(Pow10(int(k)))
		}
		return new(big.Rat).SetFrac(big.NewInt(1), Pow10(int(-k)))
	}
	for v.Cmp(scalePow(e10+1)) >= 0 {
		e10++
	}
	for v.Cmp(scalePow(e10)) < 0 {
		e10--
	}
	// Scale v so the p-th significant digit sits at the units place:
	// scaled = v * 10^(p - 1 - e10).
	exp = e10 - int64(p-1)
	scaled := new(big.Rat).Mul(v, scalePow(-exp))
	q, rem := new(big.Int).QuoRem(scaled.Num(), scaled.Denom(), new(big.Int))
	inexact = rem.Sign() != 0
	cmp := new(big.Int).Lsh(rem, 1).Cmp(scaled.Denom())
	if cmp > 0 || (cmp == 0 && q.Bit(0) == 1) {
		q.Add(q, big.NewInt(1))
	}
	if DigitCount(q) > p {
		q.Quo(q, BigTen)
		exp++
	}
	return negative, q, exp, inexact
}

// ContextAddOracle rounds the exact sum x*10^ex + y*10^ey to p digits with
// TiesToEven using only math/big integers.
func ContextAddOracle(x, y *big.Int, ex, ey int64, p int) (string, int64, decimal.Conditions) {
	e := min(ex, ey)
	exact := new(big.Int).Add(
		new(big.Int).Mul(x, new(big.Int).Exp(BigTen, big.NewInt(ex-e), nil)),
		new(big.Int).Mul(y, new(big.Int).Exp(BigTen, big.NewInt(ey-e), nil)))
	negative := exact.Sign() < 0
	exact.Abs(exact)
	text := exact.String()
	if len(text) <= p {
		return text, e, 0
	}
	cut := len(text) - p
	unit := new(big.Int).Exp(BigTen, big.NewInt(int64(cut)), nil)
	quotient, remainder := new(big.Int).QuoRem(exact, unit, new(big.Int))
	half := new(big.Int).Mul(remainder, big.NewInt(2)).Cmp(unit)
	conditions := decimal.Rounded
	up := half > 0 || half == 0 && quotient.Bit(0) == 1
	if remainder.Sign() != 0 {
		conditions |= decimal.Inexact
		if up != negative {
			conditions |= decimal.Increased
		} else {
			conditions |= decimal.Decreased
		}
	}
	if up {
		quotient.Add(quotient, big.NewInt(1))
	}
	e += int64(cut)
	if digits := quotient.String(); len(digits) > p {
		quotient.Quo(quotient, BigTen)
		e++
	}
	return quotient.String(), e, conditions
}

// ------------------------------------------------------------------ F1–F5 Oracles

// F1ExpectedCanonical derives canonical text for the F1 corpus independently of Decimal.
func F1ExpectedCanonical(variant, input string) string {
	if variant != "expform" {
		return input
	}
	shift := int(input[len(input)-1] - '0')
	if shift > 4 {
		return input
	}
	digits := input[:1] + input[2:6]
	point := 1 + shift
	if point == len(digits) {
		return digits
	}
	return digits[:point] + "." + digits[point:]
}

// F3Rat parses text into *big.Rat or fails tb.
func F3Rat(tb testing.TB, text string) *big.Rat {
	tb.Helper()
	value, ok := new(big.Rat).SetString(text)
	if !ok {
		tb.Fatalf("invalid independent decimal input %q", text)
	}
	return value
}

// F3Scale returns the written fractional digit count of text.
func F3Scale(text string) int {
	if dot := strings.IndexByte(text, '.'); dot >= 0 {
		return len(text) - dot - 1
	}
	return 0
}

// F3RoundCents independently divides a signed rational into cent quanta (half away from zero).
func F3RoundCents(value *big.Rat, discarded bool) (*big.Rat, decimal.Conditions) {
	scaled := new(big.Rat).Mul(value, big.NewRat(100, 1))
	numerator := new(big.Int).Abs(scaled.Num())
	quotient, remainder := new(big.Int), new(big.Int)
	quotient.QuoRem(numerator, scaled.Denom(), remainder)
	if new(big.Int).Lsh(remainder, 1).Cmp(scaled.Denom()) >= 0 {
		quotient.Add(quotient, big.NewInt(1))
	}
	if value.Sign() < 0 {
		quotient.Neg(quotient)
	}
	rounded := new(big.Rat).SetFrac(quotient, big.NewInt(100))
	conditions := decimal.Conditions(0)
	if discarded {
		conditions = decimal.Rounded
		if remainder.Sign() != 0 {
			conditions |= decimal.Inexact
			if rounded.Cmp(value) > 0 {
				conditions |= decimal.Increased
			} else {
				conditions |= decimal.Decreased
			}
		}
	}
	return rounded, conditions
}

// F3Oracle computes per-line rounded amounts and subtotal/fee/net from math/big alone.
func F3Oracle(prices, qtys []string) (lines []*big.Rat, subtotal, fee, net *big.Rat) {
	subtotal = new(big.Rat)
	for i := range prices {
		rounded, _ := F3RoundCents(new(big.Rat).Mul(MustRat(prices[i]), MustRat(qtys[i])), true)
		lines = append(lines, rounded)
		subtotal.Add(subtotal, rounded)
	}
	fee, _ = F3RoundCents(new(big.Rat).Mul(subtotal, MustRat("0.0029")), true)
	return lines, subtotal, fee, new(big.Rat).Sub(subtotal, fee)
}

// F4RoundPositiveRatToInt rounds a nonnegative rational to an integer with ties to even.
func F4RoundPositiveRatToInt(value *big.Rat) *big.Int {
	quotient, remainder := new(big.Int), new(big.Int)
	quotient.QuoRem(value.Num(), value.Denom(), remainder)
	comparison := new(big.Int).Lsh(remainder, 1).Cmp(value.Denom())
	if comparison > 0 || (comparison == 0 && quotient.Bit(0) == 1) {
		quotient.Add(quotient, big.NewInt(1))
	}
	return quotient
}

// F4ExpectedFixed2dp formats input to 2 decimal places (TiesToEven) independently of Decimal.
func F4ExpectedFixed2dp(input string) string {
	return ExpectedFixed(input, 2)
}

// ExpectedFixed formats input to places decimal places (TiesToEven) independently of Decimal.
func ExpectedFixed(input string, places int) string {
	value, ok := new(big.Rat).SetString(input)
	if !ok {
		panic("invalid fixed input: " + input)
	}
	negative := value.Sign() < 0
	value.Abs(value)
	value.Mul(value, new(big.Rat).SetInt(Pow10(places)))
	scaled := F4RoundPositiveRatToInt(value)
	digits := scaled.String()
	if places == 0 {
		if negative && scaled.Sign() != 0 {
			return "-" + digits
		}
		return digits
	}
	if len(digits) < places+1 {
		digits = strings.Repeat("0", places+1-len(digits)) + digits
	}
	body := digits[:len(digits)-places] + "." + digits[len(digits)-places:]
	if negative && scaled.Sign() != 0 {
		return "-" + body
	}
	return body
}

// F4ExpectedScientific3 formats input in 3-significant-digit scientific notation (TiesToEven).
func F4ExpectedScientific3(input string) string {
	return ExpectedScientific(input, 3)
}

// ExpectedScientific formats input with sigDigits significant digits in scientific notation (TiesToEven).
func ExpectedScientific(input string, sigDigits int) string {
	value, ok := new(big.Rat).SetString(input)
	if !ok {
		panic("invalid scientific input: " + input)
	}
	if value.Sign() == 0 {
		if sigDigits == 1 {
			return "0E+0"
		}
		return "0." + strings.Repeat("0", sigDigits-1) + "E+0"
	}
	neg, coeff, exp, _ := RoundRatToPrecision(value, sigDigits)
	body := coeff.String()
	adjExp := exp + int64(len(body)-1)
	sign := ""
	if neg {
		sign = "-"
	}
	if len(body) == 1 {
		return fmt.Sprintf("%s%sE%+d", sign, body, adjExp)
	}
	return fmt.Sprintf("%s%s.%sE%+d", sign, body[:1], body[1:], adjExp)
}

// F5ExpectedKey computes the canonical reduced key for an F5 corpus input.
func F5ExpectedKey(input string) string {
	digits := input[:4] + input[5:]
	exponent := -2
	for strings.HasSuffix(digits, "0") {
		digits = digits[:len(digits)-1]
		exponent++
	}
	if exponent > 0 {
		adjusted := strconv.Itoa(len(digits) - 1 + exponent)
		if len(digits) == 1 {
			return digits + "E+" + adjusted
		}
		return digits[:1] + "." + digits[1:] + "E+" + adjusted
	}
	if exponent == 0 {
		return digits
	}
	point := len(digits) + exponent
	return digits[:point] + "." + digits[point:]
}

// ------------------------------------------------------------------ F9 Independent math/big.Float Oracle

// f9OraclePrecBits gives ~421 decimal digits of precision, providing >120 guard digits
// beyond the highest F9 benchmark precision (p=300).
const f9OraclePrecBits = 1400

func bfNew(v float64) *big.Float {
	return new(big.Float).SetPrec(f9OraclePrecBits).SetFloat64(v)
}

func bfInt(v int64) *big.Float {
	return new(big.Float).SetPrec(f9OraclePrecBits).SetInt64(v)
}

func bfPow2(k int) *big.Float {
	return new(big.Float).SetPrec(f9OraclePrecBits).SetInt(new(big.Int).Lsh(big.NewInt(1), uint(k)))
}

func bfParse(s string) *big.Float {
	r := MustRat(s)
	return new(big.Float).SetPrec(f9OraclePrecBits).SetRat(r)
}

func bfClone(x *big.Float) *big.Float {
	return new(big.Float).SetPrec(f9OraclePrecBits).Set(x)
}

func bfTiny(x *big.Float) bool {
	if x.Sign() == 0 {
		return true
	}
	return x.MantExp(nil) < -int(f9OraclePrecBits)+16
}

// bfExp computes exp(x) at f9OraclePrecBits using halving + Taylor series + repeated squaring.
func bfExp(x *big.Float) *big.Float {
	if x.Sign() == 0 {
		return bfInt(1)
	}
	t := bfClone(x)
	k := 0
	for t.MantExp(nil) > -10 {
		t.Mul(t, bfNew(0.5))
		k++
	}
	sum := bfInt(1)
	term := bfInt(1)
	for n := int64(1); n < 4000; n++ {
		term.Mul(term, t)
		term.Quo(term, bfInt(n))
		sum.Add(sum, term)
		if bfTiny(term) {
			break
		}
	}
	for range k {
		sum.Mul(sum, sum)
	}
	return sum
}

// bfLnRaw computes ln(x) for x > 0 without referencing cached ln(2).
func bfLnRaw(x *big.Float) *big.Float {
	m := bfClone(x)
	k := 0
	// Repeatedly take square roots until |m - 1| < 2^-10.
	one := bfInt(1)
	diff := new(big.Float).SetPrec(f9OraclePrecBits)
	for {
		diff.Sub(m, one)
		if diff.Sign() == 0 || diff.MantExp(nil) <= -10 {
			break
		}
		m.Sqrt(m)
		k++
	}
	// u = (m - 1) / (m + 1); ln(m) = 2 * sum_{j>=0} u^(2j+1)/(2j+1).
	num := new(big.Float).SetPrec(f9OraclePrecBits).Sub(m, one)
	den := new(big.Float).SetPrec(f9OraclePrecBits).Add(m, one)
	u := new(big.Float).SetPrec(f9OraclePrecBits).Quo(num, den)
	u2 := new(big.Float).SetPrec(f9OraclePrecBits).Mul(u, u)
	pow := bfClone(u)
	sum := bfClone(u)
	term := new(big.Float).SetPrec(f9OraclePrecBits)
	for n := int64(3); n < 8000; n += 2 {
		pow.Mul(pow, u2)
		term.Quo(pow, bfInt(n))
		sum.Add(sum, term)
		if bfTiny(term) {
			break
		}
	}
	sum.Mul(sum, bfInt(2))
	if k > 0 {
		sum.Mul(sum, bfPow2(k))
	}
	return sum
}

func bfLn(x *big.Float) *big.Float {
	m := new(big.Float).SetPrec(f9OraclePrecBits)
	e := x.MantExp(m)
	// m in [0.5, 1); adjust if needed to keep m near 1.
	res := bfLnRaw(m)
	if e != 0 {
		ln2 := bfLnRaw(bfInt(2))
		res.Add(res, new(big.Float).SetPrec(f9OraclePrecBits).Mul(bfInt(int64(e)), ln2))
	}
	return res
}

func bfSinCos(x *big.Float) (sinX, cosX *big.Float) {
	t := bfClone(x)
	k := 0
	for t.Sign() != 0 && t.MantExp(nil) > -10 {
		t.Mul(t, bfNew(0.5))
		k++
	}
	t2 := new(big.Float).SetPrec(f9OraclePrecBits).Mul(t, t)
	// sin(t) = t - t^3/3! + t^5/5! - ...
	sinX = bfClone(t)
	term := bfClone(t)
	for n := int64(1); n < 4000; n++ {
		term.Mul(term, t2)
		term.Neg(term)
		term.Quo(term, bfInt(2*n*(2*n+1)))
		sinX.Add(sinX, term)
		if bfTiny(term) {
			break
		}
	}
	// cos(t) = 1 - t^2/2! + t^4/4! - ...
	cosX = bfInt(1)
	term = bfInt(1)
	for n := int64(1); n < 4000; n++ {
		term.Mul(term, t2)
		term.Neg(term)
		term.Quo(term, bfInt((2*n-1)*(2*n)))
		cosX.Add(cosX, term)
		if bfTiny(term) {
			break
		}
	}
	two := bfInt(2)
	one := bfInt(1)
	for range k {
		newSin := new(big.Float).SetPrec(f9OraclePrecBits).Mul(two, sinX)
		newSin.Mul(newSin, cosX)
		newCos := new(big.Float).SetPrec(f9OraclePrecBits).Mul(cosX, cosX)
		newCos.Mul(newCos, two)
		newCos.Sub(newCos, one)
		sinX, cosX = newSin, newCos
	}
	return sinX, cosX
}

func bfAtan(x *big.Float) *big.Float {
	if x.Sign() == 0 {
		return bfInt(0)
	}
	t := bfClone(x)
	one := bfInt(1)
	k := 0
	for t.MantExp(nil) > -10 {
		// t = t / (1 + sqrt(1 + t^2))
		t2 := new(big.Float).SetPrec(f9OraclePrecBits).Mul(t, t)
		t2.Add(t2, one)
		t2.Sqrt(t2)
		t2.Add(t2, one)
		t.Quo(t, t2)
		k++
	}
	t2 := new(big.Float).SetPrec(f9OraclePrecBits).Mul(t, t)
	pow := bfClone(t)
	sum := bfClone(t)
	term := new(big.Float).SetPrec(f9OraclePrecBits)
	for n := int64(3); n < 8000; n += 2 {
		pow.Mul(pow, t2)
		pow.Neg(pow)
		term.Quo(pow, bfInt(n))
		sum.Add(sum, term)
		if bfTiny(term) {
			break
		}
	}
	if k > 0 {
		sum.Mul(sum, bfPow2(k))
	}
	return sum
}

func bfPi() *big.Float {
	pi := bfAtan(bfInt(1))
	pi.Mul(pi, bfInt(4))
	return pi
}

// F9OracleValue evaluates any F9 op independently in 1400-bit math/big.Float.
// For unary ops b is ignored; for "pow" b is the decimal representation of the int32 exponent.
func F9OracleValue(op, a, b string) *big.Float {
	x := bfParse(a)
	one := bfInt(1)
	switch op {
	case "exp":
		return bfExp(x)
	case "ln":
		return bfLn(x)
	case "log10":
		return new(big.Float).SetPrec(f9OraclePrecBits).Quo(bfLn(x), bfLn(bfInt(10)))
	case "pow":
		n, err := strconv.ParseInt(b, 10, 64)
		if err != nil {
			panic(err)
		}
		res := bfInt(1)
		base := bfClone(x)
		neg := n < 0
		if neg {
			n = -n
		}
		for n > 0 {
			if n&1 == 1 {
				res.Mul(res, base)
			}
			base.Mul(base, base)
			n >>= 1
		}
		if neg {
			res.Quo(one, res)
		}
		return res
	case "powdec":
		y := bfParse(b)
		return bfExp(new(big.Float).SetPrec(f9OraclePrecBits).Mul(y, bfLn(x)))
	case "sin":
		s, _ := bfSinCos(x)
		return s
	case "cos":
		_, c := bfSinCos(x)
		return c
	case "tan":
		s, c := bfSinCos(x)
		return new(big.Float).SetPrec(f9OraclePrecBits).Quo(s, c)
	case "asin":
		// atan(x / sqrt(1 - x^2))
		d := new(big.Float).SetPrec(f9OraclePrecBits).Mul(x, x)
		d.Sub(one, d)
		d.Sqrt(d)
		return bfAtan(new(big.Float).SetPrec(f9OraclePrecBits).Quo(x, d))
	case "acos":
		piHalf := bfPi()
		piHalf.Mul(piHalf, bfNew(0.5))
		return new(big.Float).SetPrec(f9OraclePrecBits).Sub(piHalf, F9OracleValue("asin", a, ""))
	case "atan":
		return bfAtan(x)
	case "atan2":
		y := x
		xv := bfParse(b)
		ratio := new(big.Float).SetPrec(f9OraclePrecBits).Quo(y, xv)
		at := bfAtan(ratio)
		if xv.Sign() > 0 {
			return at
		}
		pi := bfPi()
		if y.Sign() >= 0 {
			return at.Add(at, pi)
		}
		return at.Sub(at, pi)
	case "sinh":
		ep := bfExp(x)
		em := new(big.Float).SetPrec(f9OraclePrecBits).Quo(one, ep)
		return new(big.Float).SetPrec(f9OraclePrecBits).Mul(bfNew(0.5), new(big.Float).SetPrec(f9OraclePrecBits).Sub(ep, em))
	case "cosh":
		ep := bfExp(x)
		em := new(big.Float).SetPrec(f9OraclePrecBits).Quo(one, ep)
		return new(big.Float).SetPrec(f9OraclePrecBits).Mul(bfNew(0.5), new(big.Float).SetPrec(f9OraclePrecBits).Add(ep, em))
	case "tanh":
		e2 := bfExp(new(big.Float).SetPrec(f9OraclePrecBits).Mul(bfInt(2), x))
		num := new(big.Float).SetPrec(f9OraclePrecBits).Sub(e2, one)
		den := new(big.Float).SetPrec(f9OraclePrecBits).Add(e2, one)
		return new(big.Float).SetPrec(f9OraclePrecBits).Quo(num, den)
	case "asinh":
		neg := x.Sign() < 0
		ax := bfClone(x)
		if neg {
			ax.Neg(ax)
		}
		s := new(big.Float).SetPrec(f9OraclePrecBits).Mul(ax, ax)
		s.Add(s, one)
		s.Sqrt(s)
		s.Add(s, ax)
		res := bfLn(s)
		if neg {
			res.Neg(res)
		}
		return res
	case "acosh":
		s := new(big.Float).SetPrec(f9OraclePrecBits).Mul(x, x)
		s.Sub(s, one)
		s.Sqrt(s)
		s.Add(s, x)
		return bfLn(s)
	case "atanh":
		num := new(big.Float).SetPrec(f9OraclePrecBits).Add(one, x)
		den := new(big.Float).SetPrec(f9OraclePrecBits).Sub(one, x)
		res := bfLn(new(big.Float).SetPrec(f9OraclePrecBits).Quo(num, den))
		return res.Mul(res, bfNew(0.5))
	case "sqrt":
		return new(big.Float).SetPrec(f9OraclePrecBits).Sqrt(x)
	default:
		panic("unknown F9 op: " + op)
	}
}

// CheckF9Exact checks that got equals the correctly rounded p-digit (TiesToEven)
// value of oracle (exact 0.5-ULP match).
func CheckF9Exact(got string, oracle *big.Float, prec int) error {
	r, _ := oracle.Rat(nil)
	wantNeg, wantCoeff, wantExp, _ := RoundRatToPrecision(r, prec)
	gotNeg, gotCoeff, gotExp, err := DecimalParts(got)
	if err != nil {
		return err
	}
	if gotNeg != wantNeg && gotCoeff.Sign() != 0 {
		return fmt.Errorf("sign mismatch: got %s, want neg=%t", got, wantNeg)
	}
	if gotCoeff.Cmp(wantCoeff) != 0 || gotExp != wantExp {
		sign := ""
		if wantNeg {
			sign = "-"
		}
		return fmt.Errorf("got %s, oracle %s%sE%d", got, sign, wantCoeff, wantExp)
	}
	return nil
}

// CheckF9WithinULP checks that got is within maxULP ULPs of oracle at precision prec.
// Returns the observed error in ULPs and any mismatch error.
func CheckF9WithinULP(got string, oracle *big.Float, prec int, maxULP float64) (float64, error) {
	gotRat, err := RatText(got)
	if err != nil {
		return 0, err
	}
	gotF := new(big.Float).SetPrec(f9OraclePrecBits).SetRat(gotRat)
	diff := new(big.Float).SetPrec(f9OraclePrecBits).Sub(gotF, oracle)
	diff.Abs(diff)
	// Determine 1 ULP at precision prec from oracle's decimal order of magnitude.
	r, _ := oracle.Rat(nil)
	_, _, exp, _ := RoundRatToPrecision(r, prec)
	var ulp *big.Float
	if exp >= 0 {
		ulp = new(big.Float).SetPrec(f9OraclePrecBits).SetInt(Pow10(int(exp)))
	} else {
		ulp = new(big.Float).SetPrec(f9OraclePrecBits).Quo(bfInt(1), new(big.Float).SetPrec(f9OraclePrecBits).SetInt(Pow10(int(-exp))))
	}
	ratio := new(big.Float).SetPrec(f9OraclePrecBits).Quo(diff, ulp)
	ulps, _ := ratio.Float64()
	if math.IsNaN(ulps) || ulps > maxULP {
		return ulps, fmt.Errorf("got %s differs from oracle by %.2f ulps (max %.2f)", got, ulps, maxULP)
	}
	return ulps, nil
}
