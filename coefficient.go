// SPDX-License-Identifier: Apache-2.0

package decimal

import (
	"encoding/binary"
	"math"
	"math/bits"
	"slices"

	"github.com/0xCarbon/decimal/core/limbs"
	"github.com/0xCarbon/decimal/internal/tariff"
)

// Exact coefficient interchange: every form exchanges the constructed cohort,
// the coefficient integer and the exponent, never normalizes it and reports
// "does not fit" instead of truncating.

// NewInt128 constructs coefficient·10^exponent from a signed 128-bit
// two's-complement coefficient split into its high and low 64-bit words,
// the layout of a 128-bit integer column. It never allocates.
func NewInt128(hi int64, lo uint64, exponent int32) Decimal {
	high := uint64(hi)
	negative := hi < 0
	if negative {
		var borrow uint64
		lo, borrow = bits.Sub64(0, lo, 0)
		high, _ = bits.Sub64(0, high, borrow)
	}
	if high == 0 && lo == 0 {
		return zeroDecimal(exponent)
	}
	return inlineDecimal(uint128{lo, high}, exponent, negative)
}

// CoefficientInt128 returns d's coefficient as signed 128-bit
// two's-complement words. ok is false, with zero words, exactly when the
// coefficient lies outside [−2^127, 2^127−1]. The exponent is reported
// separately by d.Exponent(). It never allocates.
func CoefficientInt128(d Decimal) (hi int64, lo uint64, ok bool) {
	if d.slow != nil {
		// Published slow coefficients are at least 2^128 (the canonical
		// band); the limbs decide rather than the band.
		inline, fits := publishInline(d.slowLimbs(), d.exponent(), d.negative())
		if !fits {
			return 0, 0, false
		}
		d = inline
	}
	low, high := d.words.lo, d.words.hi
	const top = uint64(1) << 63
	if d.negative() {
		if high > top || high == top && low != 0 {
			return 0, 0, false
		}
		var borrow uint64
		low, borrow = bits.Sub64(0, low, 0)
		high, _ = bits.Sub64(0, high, borrow)
		return int64(high), low, true
	}
	if high >= top {
		return 0, 0, false
	}
	return int64(high), low, true
}

// SQLDecimal binds a Decimal through the database/sql decimal decompose
// convention, for drivers that recognize it (for example drivers that type
// parameters by value). The default parameter converter hands a type with
// Decompose to the driver instead of calling Value, so drivers without
// decompose support reject SQLDecimal; pass the Decimal itself to those
// drivers, which receive canonical text through Value. A NamedValueChecker
// sees SQLDecimal before the default converter. Bind SQL NULL as nil, never
// as a nil *SQLDecimal: database/sql calls Decompose on any decompose
// value it is given.
type SQLDecimal struct{ Decimal Decimal }

// Decompose returns form 0 (finite), the sign, the minimal big-endian
// coefficient magnitude (empty for zero) and the exponent. The magnitude
// is written into buf[:0] when its capacity suffices.
func (v SQLDecimal) Decompose(buf []byte) (form byte, negative bool, coefficient []byte, exponent int32) {
	d := v.Decimal
	if d.slow == nil && d.words.hi == 0 {
		lo := d.words.lo
		if lo == 0 {
			return 0, false, buf[:0], d.exponent()
		}
		n := (bits.Len64(lo) + 7) >> 3
		if cap(buf) >= n {
			out := buf[:n]
			putBigEndianShort(out, lo)
			return 0, d.negative(), out, d.exponent()
		}
		var out []byte
		switch n {
		case 1:
			var a [1]byte
			a[0] = byte(lo)
			out = a[:]
		case 2:
			var a [2]byte
			binary.BigEndian.PutUint16(a[:], uint16(lo))
			out = a[:]
		case 3:
			var a [3]byte
			a[0] = byte(lo >> 16)
			a[1] = byte(lo >> 8)
			a[2] = byte(lo)
			out = a[:]
		case 4:
			var a [4]byte
			binary.BigEndian.PutUint32(a[:], uint32(lo))
			out = a[:]
		case 5:
			var a [5]byte
			a[0] = byte(lo >> 32)
			binary.BigEndian.PutUint32(a[1:], uint32(lo))
			out = a[:]
		case 6:
			var a [6]byte
			binary.BigEndian.PutUint16(a[:2], uint16(lo>>32))
			binary.BigEndian.PutUint32(a[2:], uint32(lo))
			out = a[:]
		case 7:
			var a [7]byte
			a[0] = byte(lo >> 48)
			binary.BigEndian.PutUint16(a[1:3], uint16(lo>>32))
			binary.BigEndian.PutUint32(a[3:], uint32(lo))
			out = a[:]
		default: // 8
			var a [8]byte
			binary.BigEndian.PutUint64(a[:], lo)
			out = a[:]
		}
		return 0, d.negative(), out, d.exponent()
	}
	return decomposeWide(buf, d)
}

//go:noinline
func decomposeWide(buf []byte, d Decimal) (form byte, negative bool, coefficient []byte, exponent int32) {
	if d.slow == nil {
		hi, lo := d.words.hi, d.words.lo
		n := 8 + (bits.Len64(hi)+7)>>3
		var out []byte
		if cap(buf) >= n {
			out = buf[:n]
		} else {
			out = make([]byte, n)
		}
		putBigEndianShort(out[:n-8], hi)
		binary.BigEndian.PutUint64(out[n-8:], lo)
		return 0, d.negative(), out, d.exponent()
	}
	coefficient = appendMagnitudeSlow(buf[:0], d)
	return 0, d.negative() && len(coefficient) > 0, coefficient, d.exponent()
}

// Compose sets the receiver from the database/sql decompose convention:
// form 0 with a big-endian magnitude and the exponent. The non-finite forms
// 1 and 2 and unknown forms return ErrConversionSyntax, as non-finite text
// does. The receiver changes only on success and never aliases coefficient.
func (d *Decimal) Compose(form byte, negative bool, coefficient []byte, exponent int32) error {
	// At most 16 bytes fit the inline coefficient and every target's address
	// window, so there is nothing to plan. A nil receiver or another form
	// takes the general path for its error.
	if d != nil && form == 0 {
		n := len(coefficient)
		if n <= 8 {
			var lo uint64
			switch n {
			case 0:
			case 4:
				lo = uint64(binary.BigEndian.Uint32(coefficient))
			case 3:
				lo = uint64(coefficient[0])<<16 | uint64(binary.BigEndian.Uint16(coefficient[1:]))
			case 2:
				lo = uint64(binary.BigEndian.Uint16(coefficient))
			case 1:
				lo = uint64(coefficient[0])
			case 8:
				lo = binary.BigEndian.Uint64(coefficient)
			case 5, 6, 7:
				lo = uint64(binary.BigEndian.Uint32(coefficient))<<((uint(n-4)&3)*8) | uint64(binary.BigEndian.Uint32(coefficient[n-4:]))
			}
			d.words = uint128{lo: lo}
			d.meta = packSignExponent(exponent, negative && lo != 0)
			if d.slow != nil {
				d.slow = nil
			}
			return nil
		}
		if n <= 16 {
			lo := binary.BigEndian.Uint64(coefficient[n-8:])
			hi := binary.BigEndian.Uint64(coefficient) >> ((uint(16-n) & 7) * 8)
			d.words = uint128{lo: lo, hi: hi}
			d.meta = packSignExponent(exponent, negative && lo|hi != 0)
			if d.slow != nil {
				d.slow = nil
			}
			return nil
		}
	}
	return d.composeDefault(form, negative, coefficient, exponent)
}

//go:noinline
func (d *Decimal) composeDefault(form byte, negative bool, coefficient []byte, exponent int32) error {
	return d.compose(form, negative, coefficient, exponent, Budget{}, "Compose")
}

// Compose constructs a Decimal from the database/sql decompose convention
// under c's Budget (MaxInputDigits, MaxDigits, MaxAllocBytes, MaxWork).
func (c Context) Compose(form byte, negative bool, coefficient []byte, exponent int32) (Decimal, error) {
	var d Decimal
	if err := d.compose(form, negative, coefficient, exponent, c.Budget(), "Context.Compose"); err != nil {
		return Decimal{}, err
	}
	return d, nil
}

func (d *Decimal) compose(form byte, negative bool, coefficient []byte, exponent int32, budget Budget, op string) error {
	if d == nil {
		return newError(op, ErrInvalidOperation)
	}
	if form != 0 {
		return newError(op, ErrConversionSyntax)
	}
	if len(coefficient) == 0 {
		*d = zeroDecimal(exponent)
		return nil
	}
	result, err := fromBinary(coefficient, false, false, negative, exponent, budget, op)
	if err != nil {
		return err
	}
	*d = result
	return nil
}

// NewTwosComplement constructs coefficient·10^exponent from a
// two's-complement coefficient of any width with sign extension, in the
// given byte order (binary.BigEndian, binary.LittleEndian, or
// binary.NativeEndian).
func NewTwosComplement(b []byte, order binary.ByteOrder, exponent int32) (Decimal, error) {
	return newTwosComplement(b, order, exponent, Budget{}, "NewTwosComplement")
}

// NewTwosComplement constructs coefficient·10^exponent from a two's-complement
// byte slice under c's Budget (MaxInputDigits, MaxDigits, MaxAllocBytes,
// MaxWork).
func (c Context) NewTwosComplement(b []byte, order binary.ByteOrder, exponent int32) (Decimal, error) {
	return newTwosComplement(b, order, exponent, c.Budget(), "Context.NewTwosComplement")
}

func newTwosComplement(b []byte, order binary.ByteOrder, exponent int32, budget Budget, op string) (Decimal, error) {
	little, ok := byteOrderLittle(order)
	if !ok {
		return Decimal{}, newError(op, ErrInvalidOperation)
	}
	if len(b) == 0 {
		return Decimal{}, newError(op, ErrConversionSyntax)
	}
	return fromBinary(b, little, true, false, exponent, budget, op)
}

// byteOrderLittle recognizes the standard byte orders by identity and
// never calls a caller-defined ByteOrder.
func byteOrderLittle(order binary.ByteOrder) (little, ok bool) {
	switch order {
	case binary.ByteOrder(binary.BigEndian):
		return false, true
	case binary.ByteOrder(binary.LittleEndian):
		return true, true
	case binary.ByteOrder(binary.NativeEndian):
		var probe [2]byte
		binary.NativeEndian.PutUint16(probe[:], 1)
		return probe[0] == 1, true
	}
	return false, false
}

// binaryReader reads a coefficient's bytes from most to least significant.
type binaryReader struct {
	b      []byte
	little bool
}

func (r binaryReader) at(i int) byte {
	if r.little {
		return r.b[len(r.b)-1-i]
	}
	return r.b[i]
}

// fromBinary converts a two's-complement (signed) or unsigned magnitude
// coefficient. Inputs of at most 16 bytes run on the 0-alloc inline fast path
// whenever physical digit and fast-path work (1) caps admit them.
func fromBinary(b []byte, little, signed, negativeFlag bool, exponent int32, budget Budget, op string) (Decimal, error) {
	if len(b) <= 16 && (budget.MaxWork == 0 || budget.MaxWork >= 1) {
		d := inlineBinary(b, little, signed, negativeFlag, exponent)
		if budget.MaxInputDigits != 0 || budget.MaxDigits != 0 {
			digits := d.CoefficientDigits()
			if budget.MaxInputDigits != 0 && digits > budget.MaxInputDigits {
				return Decimal{}, budgetError(op, AxisInputDigits, budget.MaxInputDigits)
			}
			if budget.MaxDigits != 0 && digits > budget.MaxDigits {
				return Decimal{}, budgetError(op, AxisDigits, budget.MaxDigits)
			}
		}
		return d, nil
	}
	return fromBinaryGeneral(b, little, signed, negativeFlag, exponent, budget, op)
}

// fromBinaryGeneral is the general conversion: it owns every refusal and
// every length.
func fromBinaryGeneral(b []byte, little, signed, negativeFlag bool, exponent int32, budget Budget, op string) (Decimal, error) {
	r := binaryReader{b: b, little: little}
	negative := negativeFlag
	pad := byte(0)
	if signed {
		negative = r.at(0)&0x80 != 0
		if negative {
			pad = 0xff
		}
	}
	rawBits, ok := arithmeticMul(uint64(len(b)), 8)
	if !ok {
		return Decimal{}, newError(op, ErrInsufficientStorage)
	}
	u, w, ok := binaryEnvelope(rawBits)
	if !ok {
		return Decimal{}, newError(op, ErrInsufficientStorage)
	}
	if budget.MaxInputDigits != 0 && u > budget.MaxInputDigits {
		return Decimal{}, budgetError(op, AxisInputDigits, budget.MaxInputDigits)
	}
	if budget.MaxDigits != 0 && u > budget.MaxDigits {
		return Decimal{}, budgetError(op, AxisDigits, budget.MaxDigits)
	}
	if budget.MaxWork != 0 && w > budget.MaxWork {
		return Decimal{}, budgetError(op, AxisWork, budget.MaxWork)
	}
	if !binaryAdmitted(uint64(len(b)), u) {
		return Decimal{}, newError(op, ErrInsufficientStorage)
	}
	if err := publishAllocCheck(budgetArith(budget), u, digitLimbs(u), op); err != nil {
		return Decimal{}, err
	}
	start := 0
	for start < len(b) && r.at(start) == pad {
		start++
	}
	if signed && negative && (start == len(b) || r.at(start)&0x80 == 0) {
		start-- // keep one sign byte so the remaining bytes stay negative
	}
	if start == len(b) {
		return zeroDecimal(exponent), nil
	}
	if len(b)-start <= 16 {
		rest := b[start:]
		if little {
			rest = b[:len(b)-start]
		}
		return inlineBinary(rest, little, signed && negative, negative, exponent), nil
	}
	return binaryHorner(r, start, signed && negative, negative, exponent), nil
}

// inlineBinary converts 1 to 16 bytes: two's complement when signed,
// otherwise a magnitude with the given sign.
func inlineBinary(b []byte, little, signed, negative bool, exponent int32) Decimal {
	var words uint128
	if little {
		words = littleEndian128(b)
	} else {
		words = bigEndian128(b)
	}
	if signed {
		top := b[0]
		if little {
			top = b[len(b)-1]
		}
		if negative = top&0x80 != 0; negative {
			// Sign-extend from the input width, then negate to the magnitude.
			if used := uint(len(b)) * 8; used < 64 {
				words.lo |= ^uint64(0) << used
				words.hi = ^uint64(0)
			} else {
				words.hi |= ^uint64(0) << (used - 64)
			}
			var borrow uint64
			words.lo, borrow = bits.Sub64(0, words.lo, 0)
			words.hi, _ = bits.Sub64(0, words.hi, borrow)
		}
	}
	return inlineDecimal(words, exponent, negative)
}

// bigEndian128 returns the unsigned value of at most 16 big-endian bytes.
func bigEndian128(b []byte) uint128 {
	n := len(b)
	if n > 8 {
		return uint128{binary.BigEndian.Uint64(b[n-8:]), binary.BigEndian.Uint64(b) >> ((uint(16-n) & 7) * 8)}
	}
	if n == 8 {
		return uint128{lo: binary.BigEndian.Uint64(b)}
	}
	if n >= 4 {
		return uint128{lo: uint64(binary.BigEndian.Uint32(b))<<((uint(n-4)&3)*8) | uint64(binary.BigEndian.Uint32(b[n-4:]))}
	}
	if n >= 2 {
		return uint128{lo: uint64(binary.BigEndian.Uint16(b))<<((uint(n-2)&1)*8) | uint64(binary.BigEndian.Uint16(b[n-2:]))}
	}
	if n == 1 {
		return uint128{lo: uint64(b[0])}
	}
	return uint128{}
}

// littleEndian128 returns the unsigned value of at most 16 little-endian bytes.
func littleEndian128(b []byte) uint128 {
	n := len(b)
	if n > 8 {
		return uint128{binary.LittleEndian.Uint64(b), binary.LittleEndian.Uint64(b[n-8:]) >> ((uint(16-n) & 7) * 8)}
	}
	if n == 8 {
		return uint128{lo: binary.LittleEndian.Uint64(b)}
	}
	if n >= 4 {
		return uint128{lo: uint64(binary.LittleEndian.Uint32(b)) | uint64(binary.LittleEndian.Uint32(b[n-4:]))<<((uint(n-4)&3)*8)}
	}
	if n >= 2 {
		return uint128{lo: uint64(binary.LittleEndian.Uint16(b)) | uint64(binary.LittleEndian.Uint16(b[n-2:]))<<((uint(n-2)&1)*8)}
	}
	if n == 1 {
		return uint128{lo: uint64(b[0])}
	}
	return uint128{}
}

// binaryHorner is the general conversion: Horner over bytes from index
// start into base-10^18 limbs. With invert, a negative two's-complement
// input converts as ~x + 1 without mutating the caller's bytes. A result
// whose envelope fits conversionScratchLimbs is built on the stack and
// published with one allocation.
func binaryHorner(r binaryReader, start int, invert, negative bool, exponent int32) Decimal {
	strippedBits := uint64(len(r.b)-start) * 8
	digits, _, _ := binaryEnvelope(strippedBits)
	count := digitLimbs(digits) + 1
	if count <= conversionScratchLimbs {
		var scratch [conversionScratchLimbs]uint64
		used := hornerFill(scratch[:count], r, start, invert)
		return publishScratch(scratch[:used], exponent, negative)
	}
	out := make([]uint64, count)
	used := hornerFill(out, r, start, invert)
	return publishOwned(out[:used], exponent, negative)
}

// hornerFill writes binaryHorner's base-10^18 limbs into out, sized by the
// envelope, using subquadratic core/limbs.FromWords64 for > 32 words and
// 64-bit Horner below, and returns the count used.
func hornerFill(out []uint64, r binaryReader, start int, invert bool) int {
	nBytes := len(r.b) - start
	if nBytes > 256 {
		if !r.little && !invert {
			return len(limbs.FromBigEndianBytes(out, r.b[start:]))
		}
		nWords := (nBytes + 7) / 8
		var wStack [512]uint64
		var w64 []uint64
		if nWords <= len(wStack) {
			w64 = wStack[:nWords]
		} else {
			w64 = make([]uint64, nWords)
		}
		wi := nWords - 1
		i := start
		if lead := nBytes % 8; lead > 0 {
			var leadVal uint64
			for range lead {
				v := r.at(i)
				if invert {
					v = ^v
				}
				leadVal = leadVal<<8 | uint64(v)
				i++
			}
			w64[wi] = leadVal
			wi--
		}
		for ; i < len(r.b); i += 8 {
			var w uint64
			if r.little {
				w = binary.LittleEndian.Uint64(r.b[len(r.b)-8-i:])
			} else {
				w = binary.BigEndian.Uint64(r.b[i:])
			}
			if invert {
				w = ^w
			}
			w64[wi] = w
			wi--
		}
		used := len(limbs.FromWords64(out, w64))
		if invert {
			carry := uint64(1)
			for j := 0; carry != 0; j++ {
				if j == used {
					out[used] = 0
					used++
				}
				s := out[j] + carry
				if s >= decimalLimbBase {
					out[j] = s - decimalLimbBase
					carry = 1
				} else {
					out[j] = s
					carry = 0
				}
			}
		}
		return used
	}
	used := 0
	i := start
	var leadVal uint64
	for lead := (len(r.b) - start) % 8; lead > 0; lead-- {
		v := r.at(i)
		if invert {
			v = ^v
		}
		leadVal = leadVal<<8 | uint64(v)
		i++
	}
	if leadVal != 0 {
		out[0] = leadVal // < 2^56 < 10^18
		used = 1
	}
	for ; i < len(r.b); i += 8 {
		var w uint64
		if r.little {
			w = binary.LittleEndian.Uint64(r.b[len(r.b)-8-i:])
		} else {
			w = binary.BigEndian.Uint64(r.b[i:])
		}
		if invert {
			w = ^w
		}
		carry := w
		for j := range used {
			q, rem := limbs.DivBase128(out[j], carry)
			out[j] = rem
			carry = q
		}
		for carry != 0 {
			q := carry / decimalLimbBase
			out[used] = carry - q*decimalLimbBase
			carry = q
			used++
		}
	}
	if invert {
		carry := uint64(1)
		for j := 0; carry != 0; j++ {
			if j == used {
				out[used] = 0
				used++
			}
			s := out[j] + carry
			if s >= decimalLimbBase {
				out[j] = s - decimalLimbBase
				carry = 1
			} else {
				out[j] = s
				carry = 0
			}
		}
	}
	return used
}

// binaryEnvelope is the FromBigInt envelope for an n-bit magnitude:
// U = floor(n·30103/100000)+1 digits and W = (2⌈U/9⌉)^2 + 2⌈U/9⌉ work.
func binaryEnvelope(n uint64) (u, w uint64, ok bool) {
	q, rem := n/100000, n%100000
	u, ok = arithmeticMul(q, 30103)
	if !ok {
		return 0, 0, false
	}
	if u, ok = arithmeticAdd(u, rem*30103/100000+1); !ok {
		return 0, 0, false
	}
	t, ok := arithmeticMul(1+(u-1)/9, 2)
	if !ok {
		return 0, 0, false
	}
	square, ok := arithmeticMul(t, t)
	if !ok {
		return 0, 0, false
	}
	w, ok = arithmeticAdd(square, t)
	return u, w, ok
}

// binaryAdmitted checks the combined live bytes of the caller's source and
// the planned coefficient against the target's address window.
func binaryAdmitted(sourceBytes, digits uint64) bool {
	rt := tariff.RuntimeTarget()
	if rt.MaxObjectBytes == 0 {
		return false
	}
	count := digitLimbs(digits)
	if count > maxPhysicalLimbs {
		return false
	}
	result, ok := tariff.RoundPage(count*8 + slowHolderBytes)
	if !ok || result > rt.MaxObjectBytes {
		return false
	}
	source, ok := tariff.RoundPage(sourceBytes)
	if !ok {
		return false
	}
	total, ok := arithmeticAdd(result, source)
	return ok && total <= rt.MaxAddressBytes
}

// AppendTwosComplement appends d's coefficient (not the value; the exponent
// is separate) as exactly width sign-extended two's-complement bytes in the
// given byte order. width < 1 or an unknown order returns
// ErrInvalidOperation; a width beyond the addressable window returns
// ErrInsufficientStorage; a coefficient outside [−2^(8w−1), 2^(8w−1)−1]
// returns ErrIntegerRange. dst is returned unchanged on every error.
func AppendTwosComplement(dst []byte, d Decimal, width int, order binary.ByteOrder) ([]byte, error) {
	const op = "AppendTwosComplement"
	little, ok := byteOrderLittle(order)
	if !ok || width < 1 {
		return dst, newError(op, ErrInvalidOperation)
	}
	rt := tariff.RuntimeTarget()
	if rt.MaxObjectBytes == 0 || width > math.MaxInt-len(dst) || uint64(width) > math.MaxUint64/8 || uint64(len(dst)+width) > rt.MaxObjectBytes {
		return dst, newError(op, ErrInsufficientStorage)
	}
	if d.slow == nil {
		return d.appendInlineTwosComplement(dst, width, little)
	}
	return d.appendSlowTwosComplement(dst, width, little)
}

//go:noinline
func (d Decimal) appendSlowTwosComplement(dst []byte, width int, little bool) ([]byte, error) {
	const op = "AppendTwosComplement"
	// Digit pre-check: more digits than 2^(8w-1) has cannot fit.
	v := coefficientViewOf(d)
	digits, _ := arithmeticDigits(&v)
	if bound, ok := twosComplementDigitBound(width); ok && v.count > 0 && digits > bound {
		return dst, newError(op, ErrIntegerRange)
	}
	// Magnitude as little-endian bytes in scratch; dst is untouched until the
	// value is known to fit.
	var stack [40]byte
	mag := limbsToBytes(stack[:0], &v)
	if !twosComplementFits(mag, width, d.negative()) {
		return dst, newError(op, ErrIntegerRange)
	}
	start := len(dst)
	dst = slices.Grow(dst, width)[:start+width]
	out := dst[start:]
	carry := uint16(1)
	for i := range width {
		var m byte
		if i < len(mag) {
			m = mag[i]
		}
		if d.negative() {
			s := uint16(^m) + carry
			m, carry = byte(s), s>>8
		}
		if little {
			out[i] = m
		} else {
			out[width-1-i] = m
		}
	}
	return dst, nil
}

// appendInlineTwosComplement is AppendTwosComplement for an inline
// coefficient after the order, width and storage checks: the 128-bit
// magnitude is range-checked against 2^(8w−1), negated in two words and
// stored with two word writes, sign-extended beyond 16 bytes.
func (d Decimal) appendInlineTwosComplement(dst []byte, width int, little bool) ([]byte, error) {
	lo, hi := d.words.lo, d.words.hi
	negative := d.negative()
	if width <= 16 {
		// limit = 2^(8w−1): a positive magnitude must be below it, a
		// negative one at most equal to it.
		var limitLo, limitHi uint64
		if n := uint(8*width - 1); n >= 64 {
			limitHi = 1 << (n - 64)
		} else {
			limitLo = 1 << n
		}
		if hi > limitHi || hi == limitHi && (lo > limitLo || lo == limitLo && !negative) {
			return dst, newError("AppendTwosComplement", ErrIntegerRange)
		}
	}
	fill := byte(0)
	if negative {
		var borrow uint64
		lo, borrow = bits.Sub64(0, lo, 0)
		hi, _ = bits.Sub64(0, hi, borrow)
		fill = 0xff
	}
	start := len(dst)
	dst = slices.Grow(dst, width)[:start+width]
	out := dst[start:]
	if little {
		if width == 16 {
			binary.LittleEndian.PutUint64(out, lo)
			binary.LittleEndian.PutUint64(out[8:], hi)
			return dst, nil
		}
		var le [16]byte
		binary.LittleEndian.PutUint64(le[:8], lo)
		binary.LittleEndian.PutUint64(le[8:], hi)
		n := copy(out, le[:])
		for i := n; i < width; i++ {
			out[i] = fill
		}
		return dst, nil
	}
	if width == 16 {
		binary.BigEndian.PutUint64(out, hi)
		binary.BigEndian.PutUint64(out[8:], lo)
		return dst, nil
	}
	var be [16]byte
	binary.BigEndian.PutUint64(be[:8], hi)
	binary.BigEndian.PutUint64(be[8:], lo)
	n := min(width, 16)
	copy(out[width-n:], be[16-n:])
	for i := range width - n {
		out[i] = fill
	}
	return dst, nil
}

// twosComplementDigitBound is a digit count no fitting coefficient exceeds
// at the given width (2^(8w−1) has at most this many digits). ok is false
// when the bound overflows; the exact check then decides alone.
func twosComplementDigitBound(width int) (uint64, bool) {
	bitCount, ok := arithmeticMul(uint64(width), 8)
	if !ok {
		return 0, false
	}
	scaled, ok := arithmeticMul(bitCount-1, 30103)
	if !ok {
		return 0, false
	}
	return scaled/100000 + 2, true
}

// twosComplementFits reports whether a little-endian magnitude with the given
// sign fits width two's-complement bytes: at most 2^(8w−1)−1 when positive,
// at most 2^(8w−1) when negative.
func twosComplementFits(mag []byte, width int, negative bool) bool {
	if len(mag) < width {
		return true
	}
	if len(mag) > width {
		return false
	}
	top := mag[width-1]
	if top < 0x80 {
		return true
	}
	if !negative || top != 0x80 {
		return false
	}
	for _, b := range mag[:width-1] {
		if b != 0 {
			return false
		}
	}
	return true
}

// limbsToBytes appends the minimal little-endian binary magnitude of
// base-10^18 limbs using core/limbs.AppendLittleEndianBytes (Horner for small
// inputs, subquadratic divide-and-conquer above 32 limbs).
func limbsToBytes(dst []byte, v *coefficientView) []byte {
	return limbs.AppendLittleEndianBytes(dst, v.limbs())
}

// limbWords is ⌈60·count/64⌉ = ⌈15·count/16⌉, the 64-bit words that hold
// count base-10^18 limbs, computed without overflowing a 32-bit int.
func limbWords(count int) int {
	return count/16*15 + (count%16*15+15)/16
}

// putBigEndianShort writes the lowest len(dst) bytes (1..8) of v in big-endian
// order using overlapping word stores.
func putBigEndianShort(dst []byte, v uint64) {
	n := len(dst)
	switch {
	case n == 8:
		binary.BigEndian.PutUint64(dst, v)
	case n >= 4:
		binary.BigEndian.PutUint32(dst, uint32(v>>((uint(n-4)&3)*8)))
		binary.BigEndian.PutUint32(dst[n-4:], uint32(v))
	case n >= 2:
		binary.BigEndian.PutUint16(dst, uint16(v>>((uint(n-2)&1)*8)))
		binary.BigEndian.PutUint16(dst[n-2:], uint16(v))
	case n == 1:
		dst[0] = byte(v)
	}
}

// appendMagnitude appends the minimal big-endian magnitude of d's
// coefficient. When dst lacks room it allocates once, with exactly the
// needed length and capacity.
func appendMagnitude(dst []byte, d Decimal) []byte {
	if d.slow == nil {
		hi, lo := d.words.hi, d.words.lo
		if hi == 0 {
			if lo == 0 {
				return dst
			}
			n := (bits.Len64(lo) + 7) >> 3
			out, tail := growExact(dst, n)
			putBigEndianShort(tail, lo)
			return out
		}
		n := 8 + (bits.Len64(hi)+7)>>3
		out, tail := growExact(dst, n)
		putBigEndianShort(tail[:n-8], hi)
		binary.BigEndian.PutUint64(tail[n-8:], lo)
		return out
	}
	return appendMagnitudeSlow(dst, d)
}

func appendMagnitudeSlow(dst []byte, d Decimal) []byte {
	v := coefficientViewOf(d)
	// Every limb is below 2^30, so the magnitude fits ⌈30·count/64⌉
	// words: limbsToBytes never grows this scratch.
	bound := limbWords(v.count) * 8
	var scratch [64]byte
	little := scratch[:0]
	if bound > len(scratch) {
		little = make([]byte, 0, bound)
	}
	little = limbsToBytes(little, &v)
	out, tail := growExact(dst, len(little))
	for i, b := range little {
		tail[len(tail)-1-i] = b
	}
	return out
}

// growExact extends dst by n bytes, returning the extended slice and its
// last n bytes. It reslices dst when the capacity suffices and otherwise
// allocates exactly len(dst)+n bytes once.
func growExact(dst []byte, n int) (out, tail []byte) {
	length := len(dst)
	if cap(dst)-length >= n {
		out = dst[:length+n]
	} else if length == 0 {
		out = make([]byte, n)
		return out, out
	} else {
		out = make([]byte, length+n)
		copy(out, dst)
	}
	return out, out[length:]
}
