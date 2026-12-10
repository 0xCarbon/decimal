// SPDX-License-Identifier: Apache-2.0

package decimal

import "github.com/0xCarbon/decimal/internal/codec"

// MarshalJSON emits checked canonical text as a bare JSON number.
func (d Decimal) MarshalJSON() ([]byte, error) {
	return d.marshalCanonical()
}

// UnmarshalJSON accepts one JSON number or string and assigns only on
// success. JSON null is refused as ErrConversionSyntax, because Decimal has
// no null state: decode nullable fields into NullDecimal.
func (d *Decimal) UnmarshalJSON(raw []byte) error {
	if d != nil && len(raw) > 0 && raw[0] > ' ' && raw[len(raw)-1] > ' ' {
		var c uint64
		var exponent int32
		var negative, ok bool
		if raw[0] == '"' {
			if len(raw) >= 2 && raw[len(raw)-1] == '"' {
				c, exponent, negative, ok = parseInline(raw[1 : len(raw)-1])
			}
		} else {
			c, exponent, negative, ok = parseJSONBareInline(raw)
		}
		if ok {
			*d = inlineDecimal(uint128{lo: c}, exponent, negative)
			return nil
		}
	}
	return d.unmarshalJSONFallback(raw)
}

//go:noinline
func (d *Decimal) unmarshalJSONFallback(raw []byte) error {
	if d == nil {
		return newError("UnmarshalJSON", ErrInvalidOperation)
	}
	value, err := parseJSONWithBudget(raw, textLimits{}, "UnmarshalJSON")
	if err != nil {
		return err
	}
	*d = value
	return nil
}

// MarshalJSON emits null for an invalid value and the Decimal's bare JSON
// number otherwise.
func (n NullDecimal) MarshalJSON() ([]byte, error) {
	if !n.Valid {
		return []byte("null"), nil
	}
	return n.Decimal.MarshalJSON()
}

// UnmarshalJSON sets Valid false and clears Decimal for JSON null, and
// otherwise decodes as Decimal.UnmarshalJSON does with Valid true. On error
// both fields are unchanged.
func (n *NullDecimal) UnmarshalJSON(raw []byte) error {
	if n != nil && len(raw) > 0 && raw[0] > ' ' && raw[len(raw)-1] > ' ' {
		if string(raw) == "null" {
			*n = NullDecimal{}
			return nil
		}
		var c uint64
		var exponent int32
		var negative, ok bool
		if raw[0] == '"' {
			if len(raw) >= 2 && raw[len(raw)-1] == '"' {
				c, exponent, negative, ok = parseInline(raw[1 : len(raw)-1])
			}
		} else {
			c, exponent, negative, ok = parseJSONBareInline(raw)
		}
		if ok {
			*n = NullDecimal{Decimal: inlineDecimal(uint128{lo: c}, exponent, negative), Valid: true}
			return nil
		}
	}
	return n.unmarshalJSONFallback(raw)
}

//go:noinline
func (n *NullDecimal) unmarshalJSONFallback(raw []byte) error {
	if n == nil {
		return newError("UnmarshalJSON", ErrInvalidOperation)
	}
	if string(raw) == "null" {
		*n = NullDecimal{}
		return nil
	}
	value, err := parseJSONWithBudget(raw, textLimits{}, "UnmarshalJSON")
	if err != nil {
		return err
	}
	*n = NullDecimal{Decimal: value, Valid: true}
	return nil
}

// ParseJSON parses one JSON number or string under c's budget: MaxInputBytes
// bounds len(raw) before framing, MaxDigits caps decoded coefficient digits,
// and MaxAllocBytes caps heap allocation.
func (c Context) ParseJSON(raw []byte) (Decimal, error) {
	return parseJSONWithBudget(raw, c.textLimits(), "Context.ParseJSON")
}

// parseJSONWithBudget returns a short token within both budgets from
// decodeJSONInline's single pass; everything else, including
// every refusal, is parseJSONGeneral's.
func parseJSONWithBudget(raw []byte, budget textLimits, op string) (Decimal, error) {
	if budget.MaxInputBytes == 0 || uint64(len(raw)) <= budget.MaxInputBytes {
		if d, ok := decodeJSONInline(codec.TrimJSONSpace(raw), budget.MaxDigits); ok {
			return d, nil
		}
	}
	return parseJSONGeneral(raw, budget, op)
}

// parseJSONGeneral owns JSON decoding: the input-byte budget, framing,
// RFC 8259 number and string validation, escape decoding and the decimal
// parse of the decoded text.
func parseJSONGeneral(raw []byte, budget textLimits, op string) (Decimal, error) {
	if budget.MaxInputBytes != 0 && uint64(len(raw)) > budget.MaxInputBytes {
		return Decimal{}, budgetError(op, AxisInputBytes, budget.MaxInputBytes)
	}
	token := codec.TrimJSONSpace(raw)
	if len(token) == 0 {
		return jsonSyntaxError(op, token)
	}
	digits := textLimits{MaxDigits: budget.MaxDigits, MaxAllocBytes: budget.MaxAllocBytes}
	switch {
	case token[0] == '"':
		// WalkJSONQuoted is a complete validator for one JSON string.
		n, ok := codec.WalkJSONQuoted(token, nil)
		if !ok {
			return jsonSyntaxError(op, token)
		}
		if n == len(token)-2 {
			// Every escape shortens the decoded text, so an equal length
			// means no escapes: parse the quoted body in place.
			return parseWithBudget(token[1:len(token)-1], digits, op)
		}
		if _, ok := codec.JSONDecodeEnvelope(uint64(len(raw)), uint64(n), uint64(len(raw))); !ok {
			return Decimal{}, newError(op, ErrInsufficientStorage)
		}
		if err := (limits{MaxAllocBytes: budget.MaxAllocBytes}).checkAlloc(op, uint64(n)); err != nil {
			return Decimal{}, err
		}
		buf := make([]byte, n)
		filled, ok := codec.WalkJSONQuoted(token, buf)
		if !ok || filled != n {
			return jsonSyntaxError(op, token)
		}
		return parseWithBudget(buf, digits, op)
	case jsonNumber(token):
		return parseWithBudget(token, digits, op)
	default:
		return jsonSyntaxError(op, token)
	}
}

// decodeJSONInline is the fused one-pass decode of a short token:
// a bare token in the strict RFC 8259 number subset, or a quoted token
// whose body parseInline accepts. That body's alphabet [0-9.eE+-] has no
// escape, quote, control or non-ASCII byte, so walkJSONQuoted would accept
// it unchanged, and parseJSONBareInline enforces RFC 8259's stricter bare
// number rules (no '+', no leading integral zero, digits on both sides of
// '.') in the same single pass without rescanning. ok is false whenever
// the general path might decide anything else, including a digit refusal.
func decodeJSONInline(token []byte, maxDigits uint64) (Decimal, bool) {
	if len(token) == 0 {
		return Decimal{}, false
	}
	var c uint64
	var exponent int32
	var negative, ok bool
	if token[0] == '"' {
		if len(token) < 2 || token[len(token)-1] != '"' {
			return Decimal{}, false
		}
		c, exponent, negative, ok = parseInline(token[1 : len(token)-1])
	} else {
		c, exponent, negative, ok = parseJSONBareInline(token)
	}
	if !ok || maxDigits != 0 && uint64(wordDigits(c)) > maxDigits {
		return Decimal{}, false
	}
	return inlineDecimal(uint128{lo: c}, exponent, negative), true
}

// parseJSONBareInline is parseInline fused with RFC 8259's bare number
// grammar (-?(0|[1-9][0-9]*)(\.[0-9]+)?([eE][+-]?[0-9]+)?) in one pass.
func parseJSONBareInline(s []byte) (c uint64, exponent int32, negative, ok bool) {
	if len(s) == 0 || len(s) > inlineParseMax {
		return 0, 0, false, false
	}
	i := 0
	if s[0] == '-' {
		negative = true
		i = 1
	}
	start := i
	for ; len(s)-i >= 8; i += 8 {
		x := load64(s[i : i+8])
		if !eightDigitsIn(x) {
			break
		}
		c = c*100_000_000 + uint64(eightDigits(x))
	}
	for ; i < len(s) && s[i]-'0' <= 9; i++ {
		c = c*10 + uint64(s[i]-'0')
	}
	integral := i - start
	if integral == 0 || integral > 1 && s[start] == '0' {
		return 0, 0, false, false
	}
	digits, fraction := integral, 0
	if i < len(s) && s[i] == '.' {
		i++
		fstart := i
		for ; len(s)-i >= 8; i += 8 {
			x := load64(s[i : i+8])
			if !eightDigitsIn(x) {
				break
			}
			c = c*100_000_000 + uint64(eightDigits(x))
		}
		for ; i < len(s) && s[i]-'0' <= 9; i++ {
			c = c*10 + uint64(s[i]-'0')
		}
		fraction = i - fstart
		if fraction == 0 {
			return 0, 0, false, false
		}
		digits += fraction
	}
	if digits > 19 {
		lead := zeroSpan(s[start : start+integral])
		if lead == integral && fraction != 0 {
			lead += zeroSpan(s[i-fraction : i])
		}
		if digits-lead > 19 {
			return 0, 0, false, false
		}
	}
	if i < len(s) {
		if s[i]|0x20 != 'e' {
			return 0, 0, false, false
		}
		i++
		negativeExp := false
		if i < len(s) && (s[i] == '+' || s[i] == '-') {
			negativeExp = s[i] == '-'
			i++
		}
		if n := len(s) - i; n == 0 || n > 9 {
			return 0, 0, false, false
		}
		for ; i < len(s); i++ {
			d := s[i] - '0'
			if d > 9 {
				return 0, 0, false, false
			}
			exponent = exponent*10 + int32(d)
		}
		if negativeExp {
			exponent = -exponent
		}
	}
	return c, exponent - int32(fraction), negative, true
}

// jsonNumber reports whether b is exactly one RFC 8259 number token:
// -?(0|[1-9][0-9]*)(.[0-9]+)?([eE][+-]?[0-9]+)?
func jsonNumber(b []byte) bool {
	i := 0
	if i < len(b) && b[i] == '-' {
		i++
	}
	switch {
	case i == len(b):
		return false
	case b[i] == '0':
		i++
	case '1' <= b[i] && b[i] <= '9':
		i += digitSpan(b[i:])
	default:
		return false
	}
	if i < len(b) && b[i] == '.' {
		i++
		n := digitSpan(b[i:])
		if n == 0 {
			return false
		}
		i += n
	}
	if i < len(b) && (b[i] == 'e' || b[i] == 'E') {
		i++
		if i < len(b) && (b[i] == '+' || b[i] == '-') {
			i++
		}
		n := digitSpan(b[i:])
		if n == 0 {
			return false
		}
		i += n
	}
	return i == len(b)
}

func jsonSyntaxError(op string, token []byte) (Decimal, error) {
	return Decimal{}, &Error{Op: op, Input: truncateInput(token), Code: ErrConversionSyntax, Condition: ConversionSyntax}
}
