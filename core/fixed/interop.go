// SPDX-License-Identifier: Apache-2.0

package fixed

import (
	"database/sql/driver"
	"encoding/binary"
	"math"
	"reflect"
	"strconv"

	"github.com/0xCarbon/decimal/core/arith"
	"github.com/0xCarbon/decimal/internal/codec"
)

// decimalDecomposer is the standard database/sql decimal decompose convention.
type decimalDecomposer interface {
	Decompose(buf []byte) (form byte, negative bool, coefficient []byte, exponent int32)
}

// isJSONNumber reports whether b is one strict RFC 8259 JSON number token:
// -?(0|[1-9][0-9]*)(\.[0-9]+)?([eE][+-]?[0-9]+)?
func isJSONNumber(b []byte) bool {
	n := len(b)
	i := 0
	if i < n && b[i] == '-' {
		i++
	}
	if i == n {
		return false
	}
	switch {
	case b[i] == '0':
		i++
	case '1' <= b[i] && b[i] <= '9':
		i++
		for i < n && b[i]-'0' <= 9 {
			i++
		}
	default:
		return false
	}
	if i < n && b[i] == '.' {
		i++
		start := i
		for i < n && b[i]-'0' <= 9 {
			i++
		}
		if i == start {
			return false
		}
	}
	if i < n && (b[i] == 'e' || b[i] == 'E') {
		i++
		if i < n && (b[i] == '+' || b[i] == '-') {
			i++
		}
		start := i
		for i < n && b[i]-'0' <= 9 {
			i++
		}
		if i == start {
			return false
		}
	}
	return i == n
}

func isJSONNull(b []byte) bool {
	return len(b) == 4 && b[0] == 'n' && b[1] == 'u' && b[2] == 'l' && b[3] == 'l'
}

// MarshalJSON emits d's canonical text as a bare JSON number.
func (d Dec64) MarshalJSON() ([]byte, error) {
	return d.MarshalText()
}

// UnmarshalJSON decodes a JSON number or quoted decimal string into d with
// zero heap allocations on unescaped inputs. JSON null is refused with
// ErrConversionSyntax. On error d is unchanged.
func (d *Dec64) UnmarshalJSON(raw []byte) error {
	if d == nil {
		return ErrInvalidOperation
	}
	token := codec.TrimJSONSpace(raw)
	if len(token) == 0 {
		return ErrConversionSyntax
	}
	if token[0] == '"' {
		if len(token) < 2 || token[len(token)-1] != '"' {
			return ErrConversionSyntax
		}
		body := token[1 : len(token)-1]
		// Every valid decimal character in [0-9.eE+-] needs no JSON unescaping.
		v, err := Parse64(body)
		if err == nil {
			*d = v
			return nil
		}
		if err != ErrConversionSyntax {
			return err
		}
		return d.unmarshalJSONQuotedSlow(token)
	}
	if !isJSONNumber(token) {
		return ErrConversionSyntax
	}
	v, err := Parse64(token)
	if err != nil {
		return err
	}
	*d = v
	return nil
}

//go:noinline
func (d *Dec64) unmarshalJSONQuotedSlow(token []byte) error {
	n, ok := codec.WalkJSONQuoted(token, nil)
	if !ok || n == len(token)-2 {
		return ErrConversionSyntax
	}
	var stack [128]byte
	var buf []byte
	if n <= len(stack) {
		buf = stack[:n]
	} else {
		buf = make([]byte, n)
	}
	if filled, ok := codec.WalkJSONQuoted(token, buf); !ok || filled != n {
		return ErrConversionSyntax
	}
	v, err := Parse64(buf)
	if err != nil {
		return err
	}
	*d = v
	return nil
}

// MarshalJSON emits d's canonical text as a bare JSON number.
func (d Dec128) MarshalJSON() ([]byte, error) {
	return d.MarshalText()
}

// UnmarshalJSON decodes a JSON number or quoted decimal string into d with
// zero heap allocations on unescaped inputs. JSON null is refused with
// ErrConversionSyntax. On error d is unchanged.
func (d *Dec128) UnmarshalJSON(raw []byte) error {
	if d == nil {
		return ErrInvalidOperation
	}
	token := codec.TrimJSONSpace(raw)
	if len(token) == 0 {
		return ErrConversionSyntax
	}
	if token[0] == '"' {
		if len(token) < 2 || token[len(token)-1] != '"' {
			return ErrConversionSyntax
		}
		body := token[1 : len(token)-1]
		v, err := Parse128(body)
		if err == nil {
			*d = v
			return nil
		}
		if err != ErrConversionSyntax {
			return err
		}
		return d.unmarshalJSONQuotedSlow(token)
	}
	if !isJSONNumber(token) {
		return ErrConversionSyntax
	}
	v, err := Parse128(token)
	if err != nil {
		return err
	}
	*d = v
	return nil
}

//go:noinline
func (d *Dec128) unmarshalJSONQuotedSlow(token []byte) error {
	n, ok := codec.WalkJSONQuoted(token, nil)
	if !ok || n == len(token)-2 {
		return ErrConversionSyntax
	}
	var stack [128]byte
	var buf []byte
	if n <= len(stack) {
		buf = stack[:n]
	} else {
		buf = make([]byte, n)
	}
	if filled, ok := codec.WalkJSONQuoted(token, buf); !ok || filled != n {
		return ErrConversionSyntax
	}
	v, err := Parse128(buf)
	if err != nil {
		return err
	}
	*d = v
	return nil
}

// MarshalJSON emits JSON null when invalid, or a bare JSON number otherwise.
func (n NullDec64) MarshalJSON() ([]byte, error) {
	if !n.Valid {
		return []byte("null"), nil
	}
	return n.Dec64.MarshalJSON()
}

// UnmarshalJSON sets Valid false and clears Dec64 for JSON null (including
// surrounding RFC 8259 whitespace), and otherwise decodes as Dec64.UnmarshalJSON
// with Valid true. On error n is unchanged.
func (n *NullDec64) UnmarshalJSON(raw []byte) error {
	if n == nil {
		return ErrInvalidOperation
	}
	token := codec.TrimJSONSpace(raw)
	if isJSONNull(token) {
		*n = NullDec64{}
		return nil
	}
	var v Dec64
	if err := v.UnmarshalJSON(token); err != nil {
		return err
	}
	*n = Null64Of(v)
	return nil
}

// MarshalJSON emits JSON null when invalid, or a bare JSON number otherwise.
func (n NullDec128) MarshalJSON() ([]byte, error) {
	if !n.Valid {
		return []byte("null"), nil
	}
	return n.Dec128.MarshalJSON()
}

// UnmarshalJSON sets Valid false and clears Dec128 for JSON null (including
// surrounding RFC 8259 whitespace), and otherwise decodes as Dec128.UnmarshalJSON
// with Valid true. On error n is unchanged.
func (n *NullDec128) UnmarshalJSON(raw []byte) error {
	if n == nil {
		return ErrInvalidOperation
	}
	token := codec.TrimJSONSpace(raw)
	if isJSONNull(token) {
		*n = NullDec128{}
		return nil
	}
	var v Dec128
	if err := v.UnmarshalJSON(token); err != nil {
		return err
	}
	*n = Null128Of(v)
	return nil
}

// Value implements driver.Valuer, returning canonical decimal text.
func (d Dec64) Value() (driver.Value, error) {
	return d.Text(), nil
}

// Scan implements sql.Scanner. It accepts string, []byte, Dec64, *Dec64,
// all signed and unsigned integer types (except uintptr), finite float64 and
// float32 (shortest round-trip decimal), and database/sql decimalDecomposer
// sources. SQL NULL (src == nil) returns ErrInvalidOperation. On error d is
// unchanged.
func (d *Dec64) Scan(src any) error {
	if d == nil || src == nil {
		return ErrInvalidOperation
	}
	switch s := src.(type) {
	case string:
		v, err := Parse64(s)
		if err != nil {
			return err
		}
		*d = v
		return nil
	case []byte:
		v, err := Parse64(s)
		if err != nil {
			return err
		}
		*d = v
		return nil
	case int64:
		*d = FromInt64(s)
		return nil
	case uint64:
		*d = FromUint64(s)
		return nil
	case Dec64:
		*d = s
		return nil
	case *Dec64:
		if s == nil {
			return ErrConversionSyntax
		}
		*d = *s
		return nil
	case int:
		*d = FromInt64(int64(s))
		return nil
	case int32:
		*d = FromInt64(int64(s))
		return nil
	case int16:
		*d = FromInt64(int64(s))
		return nil
	case int8:
		*d = FromInt64(int64(s))
		return nil
	case uint:
		*d = FromUint64(uint64(s))
		return nil
	case uint32:
		*d = FromUint64(uint64(s))
		return nil
	case uint16:
		*d = FromUint64(uint64(s))
		return nil
	case uint8:
		*d = FromUint64(uint64(s))
		return nil
	case float64:
		v, err := parseFloat64ToDec64(s, 64)
		if err != nil {
			return err
		}
		*d = v
		return nil
	case float32:
		v, err := parseFloat64ToDec64(float64(s), 32)
		if err != nil {
			return err
		}
		*d = v
		return nil
	default:
		return d.scanSlow(src)
	}
}

func parseFloat64ToDec64(f float64, bitSize int) (Dec64, error) {
	if math.IsNaN(f) || math.IsInf(f, 0) {
		return Dec64{}, ErrConversionSyntax
	}
	var buf [32]byte
	return Parse64(strconv.AppendFloat(buf[:0], f, 'g', -1, bitSize))
}

//go:noinline
func (d *Dec64) scanSlow(src any) error {
	dec, ok := src.(decimalDecomposer)
	if !ok {
		return ErrConversionSyntax
	}
	if rv := reflect.ValueOf(dec); rv.Kind() == reflect.Pointer && rv.IsNil() {
		return ErrConversionSyntax
	}
	var stack [16]byte
	form, neg, coeff, exp := dec.Decompose(stack[:0])
	if form != 0 {
		return ErrConversionSyntax
	}
	for len(coeff) > 0 && coeff[0] == 0 {
		coeff = coeff[1:]
	}
	if len(coeff) > 8 {
		return ErrOverflow
	}
	var padded [8]byte
	copy(padded[8-len(coeff):], coeff)
	*d = FromParts64(binary.BigEndian.Uint64(padded[:]), exp, neg)
	return nil
}

// Value implements driver.Valuer, returning canonical decimal text.
func (d Dec128) Value() (driver.Value, error) {
	return d.Text(), nil
}

// Scan implements sql.Scanner. It accepts string, []byte, Dec128, *Dec128,
// Dec64, *Dec64, all signed and unsigned integer types (except uintptr), finite
// float64 and float32 (shortest round-trip decimal), and database/sql
// decimalDecomposer sources. SQL NULL (src == nil) returns ErrInvalidOperation.
// On error d is unchanged.
func (d *Dec128) Scan(src any) error {
	if d == nil || src == nil {
		return ErrInvalidOperation
	}
	switch s := src.(type) {
	case string:
		v, err := Parse128(s)
		if err != nil {
			return err
		}
		*d = v
		return nil
	case []byte:
		v, err := Parse128(s)
		if err != nil {
			return err
		}
		*d = v
		return nil
	case int64:
		*d = FromInt64(s).To128()
		return nil
	case uint64:
		*d = FromUint64(s).To128()
		return nil
	case Dec128:
		*d = s
		return nil
	case *Dec128:
		if s == nil {
			return ErrConversionSyntax
		}
		*d = *s
		return nil
	case Dec64:
		*d = s.To128()
		return nil
	case *Dec64:
		if s == nil {
			return ErrConversionSyntax
		}
		*d = s.To128()
		return nil
	case int:
		*d = FromInt64(int64(s)).To128()
		return nil
	case int32:
		*d = FromInt64(int64(s)).To128()
		return nil
	case int16:
		*d = FromInt64(int64(s)).To128()
		return nil
	case int8:
		*d = FromInt64(int64(s)).To128()
		return nil
	case uint:
		*d = FromUint64(uint64(s)).To128()
		return nil
	case uint32:
		*d = FromUint64(uint64(s)).To128()
		return nil
	case uint16:
		*d = FromUint64(uint64(s)).To128()
		return nil
	case uint8:
		*d = FromUint64(uint64(s)).To128()
		return nil
	case float64:
		v, err := parseFloat64ToDec128(s, 64)
		if err != nil {
			return err
		}
		*d = v
		return nil
	case float32:
		v, err := parseFloat64ToDec128(float64(s), 32)
		if err != nil {
			return err
		}
		*d = v
		return nil
	default:
		return d.scanSlow(src)
	}
}

func parseFloat64ToDec128(f float64, bitSize int) (Dec128, error) {
	if math.IsNaN(f) || math.IsInf(f, 0) {
		return Dec128{}, ErrConversionSyntax
	}
	var buf [32]byte
	return Parse128(strconv.AppendFloat(buf[:0], f, 'g', -1, bitSize))
}

//go:noinline
func (d *Dec128) scanSlow(src any) error {
	dec, ok := src.(decimalDecomposer)
	if !ok {
		return ErrConversionSyntax
	}
	if rv := reflect.ValueOf(dec); rv.Kind() == reflect.Pointer && rv.IsNil() {
		return ErrConversionSyntax
	}
	var stack [16]byte
	form, neg, coeff, exp := dec.Decompose(stack[:0])
	if form != 0 {
		return ErrConversionSyntax
	}
	for len(coeff) > 0 && coeff[0] == 0 {
		coeff = coeff[1:]
	}
	if len(coeff) > 16 {
		return ErrOverflow
	}
	var padded [16]byte
	copy(padded[16-len(coeff):], coeff)
	w := arith.Uint128{
		Hi: binary.BigEndian.Uint64(padded[0:8]),
		Lo: binary.BigEndian.Uint64(padded[8:16]),
	}
	*d = FromUint128(w, exp, neg)
	return nil
}

// Value implements driver.Valuer: nil when invalid, canonical text otherwise.
func (n NullDec64) Value() (driver.Value, error) {
	if !n.Valid {
		return nil, nil
	}
	return n.Dec64.Text(), nil
}

// Scan implements sql.Scanner: nil sets Valid to false and clears Dec64;
// otherwise scans as Dec64 with Valid true. On error n is unchanged.
func (n *NullDec64) Scan(src any) error {
	if n == nil {
		return ErrInvalidOperation
	}
	if src == nil {
		*n = NullDec64{}
		return nil
	}
	var v Dec64
	if err := v.Scan(src); err != nil {
		return err
	}
	*n = Null64Of(v)
	return nil
}

// Value implements driver.Valuer: nil when invalid, canonical text otherwise.
func (n NullDec128) Value() (driver.Value, error) {
	if !n.Valid {
		return nil, nil
	}
	return n.Dec128.Text(), nil
}

// Scan implements sql.Scanner: nil sets Valid to false and clears Dec128;
// otherwise scans as Dec128 with Valid true. On error n is unchanged.
func (n *NullDec128) Scan(src any) error {
	if n == nil {
		return ErrInvalidOperation
	}
	if src == nil {
		*n = NullDec128{}
		return nil
	}
	var v Dec128
	if err := v.Scan(src); err != nil {
		return err
	}
	*n = Null128Of(v)
	return nil
}
