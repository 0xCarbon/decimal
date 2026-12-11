// SPDX-License-Identifier: Apache-2.0

package decimal

import (
	"encoding/json/jsontext"
	jsonv2 "encoding/json/v2"
	"slices"

	"github.com/0xCarbon/decimal/internal/codec"
)

// jsonInlineBuf bounds canonical JSON text (with optional surrounding quotes)
// for every inline uint128 coefficient (at most inlineTextMax+2 <= 58 bytes).
const jsonInlineBuf = 64

// MarshalJSON emits checked canonical text as a bare JSON number.
func (d Decimal) MarshalJSON() ([]byte, error) {
	return d.marshalCanonical()
}

// AppendJSON appends checked canonical text as a bare JSON number to dst.
// On refusal it returns dst unchanged. Inline values append without allocating
// when dst has sufficient capacity.
func (d Decimal) AppendJSON(dst []byte) ([]byte, error) {
	return d.AppendText(dst)
}

// AppendJSONString appends checked canonical text wrapped in JSON quotes
// ("...") to dst. On refusal it returns dst unchanged. Inline values append
// without allocating when dst has sufficient capacity.
func (d Decimal) AppendJSONString(dst []byte) ([]byte, error) {
	if d.slow == nil {
		var buf [jsonInlineBuf]byte
		buf[0] = '"'
		out, err := d.AppendText(buf[:1])
		if err != nil {
			return dst, err
		}
		out = append(out, '"')
		return append(dst, out...), nil
	}
	return d.appendJSONStringSlow(dst)
}

//go:noinline
func (d Decimal) appendJSONStringSlow(dst []byte) ([]byte, error) {
	text, err := d.MarshalText()
	if err != nil {
		return dst, err
	}
	dst = slices.Grow(dst, len(text)+2)
	dst = append(dst, '"')
	dst = append(dst, text...)
	return append(dst, '"'), nil
}

// MarshalJSONTo implements encoding/json/v2.MarshalerTo. It emits canonical
// text as a bare JSON number, or as a quoted JSON string when the encoder's
// json.StringifyNumbers option (including struct tag `json:",string"`) is set.
// Inline values format directly on the stack with zero heap allocations.
func (d Decimal) MarshalJSONTo(enc *jsontext.Encoder) error {
	stringify, _ := jsonv2.GetOption(enc.Options(), jsonv2.StringifyNumbers)
	if d.slow == nil {
		var buf [jsonInlineBuf]byte
		var out []byte
		var err error
		if stringify {
			buf[0] = '"'
			out, err = d.AppendText(buf[:1])
			if err != nil {
				return err
			}
			out = append(out, '"')
		} else {
			out, err = d.AppendText(buf[:0])
			if err != nil {
				return err
			}
		}
		return enc.WriteValue(jsontext.Value(out))
	}
	return d.marshalJSONToSlow(enc, stringify)
}

//go:noinline
func (d Decimal) marshalJSONToSlow(enc *jsontext.Encoder, stringify bool) error {
	if stringify {
		b, err := d.AppendJSONString(nil)
		if err != nil {
			return err
		}
		return enc.WriteValue(jsontext.Value(b))
	}
	b, err := d.MarshalJSON()
	if err != nil {
		return err
	}
	return enc.WriteValue(jsontext.Value(b))
}

// UnmarshalJSON accepts one JSON number or string and assigns only on
// success. JSON null is refused as ErrConversionSyntax, because Decimal has
// no null state: decode nullable fields into NullDecimal.
func (d *Decimal) UnmarshalJSON(raw []byte) error {
	if d != nil && uint(len(raw)-1) < inlineParseMax && raw[0] >= '-' && raw[len(raw)-1] > ' ' {
		var v Decimal
		var st inlineParseStatus
		if len(raw) <= 19 {
			v, st = parseInline64(raw, true)
		} else {
			v, st = parseInlineWide(raw, true)
		}
		if st == inlineOK {
			if d.slow != nil {
				d.slow = nil
			}
			d.words = v.words
			d.meta = v.meta
			return nil
		}
		return d.unmarshalJSONSlow(raw, st)
	}
	return d.unmarshalJSONSlow(raw, inlineDefer)
}

//go:noinline
func (d *Decimal) unmarshalJSONSlow(raw []byte, st inlineParseStatus) error {
	if d == nil {
		return newError("UnmarshalJSON", ErrInvalidOperation)
	}
	if st == inlineSyntax {
		return jsonSyntaxErr("UnmarshalJSON", raw)
	}
	if len(raw) >= 2 && raw[0] == '"' && raw[len(raw)-1] == '"' {
		body := raw[1 : len(raw)-1]
		if uint(len(body)-1) < inlineParseMax {
			var v Decimal
			var qst inlineParseStatus
			if len(body) <= 19 {
				v, qst = parseInline64(body, false)
			} else {
				v, qst = parseInlineWide(body, false)
			}
			if qst == inlineOK {
				if d.slow != nil {
					d.slow = nil
				}
				d.words = v.words
				d.meta = v.meta
				return nil
			}
		}
	}
	return d.unmarshalJSONFallback(raw)
}

//go:noinline
func (d *Decimal) unmarshalJSONFallback(raw []byte) error {
	if d == nil {
		return newError("UnmarshalJSON", ErrInvalidOperation)
	}
	value, err := parseJSONGeneral(raw, textLimits{}, "UnmarshalJSON")
	if err != nil {
		return err
	}
	*d = value
	return nil
}

// UnmarshalJSONFrom implements encoding/json/v2.UnmarshalerFrom. When the
// decoder's json.StringifyNumbers option (including struct tag `json:",string"`)
// is enabled, it requires a JSON string token; otherwise it accepts both JSON
// numbers and JSON strings. JSON null is refused with ErrConversionSyntax. On
// error the receiver is unchanged. Inline values decode with zero allocations.
func (d *Decimal) UnmarshalJSONFrom(dec *jsontext.Decoder) error {
	if d == nil {
		return newError("UnmarshalJSONFrom", ErrInvalidOperation)
	}
	val, err := dec.ReadValue()
	if err != nil {
		return err
	}
	if len(val) == 0 {
		return jsonSyntaxErr("UnmarshalJSONFrom", val)
	}
	stringify, _ := jsonv2.GetOption(dec.Options(), jsonv2.StringifyNumbers)
	if stringify {
		if val[0] != '"' {
			return jsonSyntaxErr("UnmarshalJSONFrom", val)
		}
		if len(val) >= 2 && val[len(val)-1] == '"' {
			body := val[1 : len(val)-1]
			if uint(len(body)-1) < inlineParseMax {
				var v Decimal
				var st inlineParseStatus
				if len(body) <= 19 {
					v, st = parseInline64(body, false)
				} else {
					v, st = parseInlineWide(body, false)
				}
				if st == inlineOK {
					if d.slow != nil {
						d.slow = nil
					}
					d.words = v.words
					d.meta = v.meta
					return nil
				}
			}
		}
	} else if val[0] == '"' {
		if len(val) >= 2 && val[len(val)-1] == '"' {
			body := val[1 : len(val)-1]
			if uint(len(body)-1) < inlineParseMax {
				var v Decimal
				var st inlineParseStatus
				if len(body) <= 19 {
					v, st = parseInline64(body, false)
				} else {
					v, st = parseInlineWide(body, false)
				}
				if st == inlineOK {
					if d.slow != nil {
						d.slow = nil
					}
					d.words = v.words
					d.meta = v.meta
					return nil
				}
			}
		}
	} else if uint(len(val)-1) < inlineParseMax {
		var v Decimal
		var st inlineParseStatus
		if len(val) <= 19 {
			v, st = parseInline64(val, true)
		} else {
			v, st = parseInlineWide(val, true)
		}
		if st == inlineOK {
			if d.slow != nil {
				d.slow = nil
			}
			d.words = v.words
			d.meta = v.meta
			return nil
		}
		if st == inlineSyntax {
			return jsonSyntaxErr("UnmarshalJSONFrom", val)
		}
	}
	return d.unmarshalJSONFromFallback(val)
}

//go:noinline
func (d *Decimal) unmarshalJSONFromFallback(val []byte) error {
	value, err := parseJSONGeneral(val, textLimits{}, "UnmarshalJSONFrom")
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

// MarshalJSONTo implements encoding/json/v2.MarshalerTo. It writes JSON null
// when Valid is false (with zero allocations) and delegates to
// Decimal.MarshalJSONTo otherwise, respecting json.StringifyNumbers.
func (n NullDecimal) MarshalJSONTo(enc *jsontext.Encoder) error {
	if !n.Valid {
		return enc.WriteToken(jsontext.Null)
	}
	return n.Decimal.MarshalJSONTo(enc)
}

// UnmarshalJSON sets Valid false and clears Decimal for JSON null (with or
// without surrounding JSON whitespace), and otherwise decodes as
// Decimal.UnmarshalJSON does with Valid true. On error both fields are
// unchanged.
func (n *NullDecimal) UnmarshalJSON(raw []byte) error {
	if n != nil && len(raw) > 0 && raw[0] > ' ' && raw[len(raw)-1] > ' ' {
		if string(raw) == "null" {
			*n = NullDecimal{}
			return nil
		}
		if raw[0] == '"' {
			if len(raw) >= 2 && raw[len(raw)-1] == '"' {
				body := raw[1 : len(raw)-1]
				if uint(len(body)-1) < inlineParseMax {
					var v Decimal
					var st inlineParseStatus
					if len(body) <= 19 {
						v, st = parseInline64(body, false)
					} else {
						v, st = parseInlineWide(body, false)
					}
					if st == inlineOK {
						if n.Decimal.slow != nil {
							n.Decimal.slow = nil
						}
						n.Decimal.words = v.words
						n.Decimal.meta = v.meta
						n.Valid = true
						return nil
					}
				}
			}
		} else if len(raw) <= inlineParseMax {
			var v Decimal
			var st inlineParseStatus
			if len(raw) <= 19 {
				v, st = parseInline64(raw, true)
			} else {
				v, st = parseInlineWide(raw, true)
			}
			if st == inlineOK {
				if n.Decimal.slow != nil {
					n.Decimal.slow = nil
				}
				n.Decimal.words = v.words
				n.Decimal.meta = v.meta
				n.Valid = true
				return nil
			}
			if st == inlineSyntax {
				return jsonSyntaxErr("UnmarshalJSON", raw)
			}
		}
	}
	return n.unmarshalJSONFallback(raw)
}

//go:noinline
func (n *NullDecimal) unmarshalJSONFallback(raw []byte) error {
	if n == nil {
		return newError("UnmarshalJSON", ErrInvalidOperation)
	}
	if string(codec.TrimJSONSpace(raw)) == "null" {
		*n = NullDecimal{}
		return nil
	}
	value, err := parseJSONGeneral(raw, textLimits{}, "UnmarshalJSON")
	if err != nil {
		return err
	}
	*n = NullDecimal{Decimal: value, Valid: true}
	return nil
}

// UnmarshalJSONFrom implements encoding/json/v2.UnmarshalerFrom. JSON null
// clears the receiver with Valid false (zero allocations); otherwise it
// decodes via Decimal.UnmarshalJSONFrom with Valid true. On error both fields
// are unchanged.
func (n *NullDecimal) UnmarshalJSONFrom(dec *jsontext.Decoder) error {
	if n == nil {
		return newError("UnmarshalJSONFrom", ErrInvalidOperation)
	}
	if dec.PeekKind() == 'n' {
		if _, err := dec.ReadToken(); err != nil {
			return err
		}
		*n = NullDecimal{}
		return nil
	}
	var v Decimal
	if err := v.UnmarshalJSONFrom(dec); err != nil {
		return err
	}
	*n = NullDecimal{Decimal: v, Valid: true}
	return nil
}

// QuotedDecimal wraps a Decimal so both encoding/json (v1) and
// encoding/json/v2 marshal it as a quoted canonical JSON string ("123.45")
// rather than a bare JSON number, preventing IEEE 754 float64 precision loss
// in JavaScript and other JSON consumers without any global state.
// Unmarshaling accepts both JSON strings and bare JSON numbers (refusing JSON
// null with ErrConversionSyntax).
type QuotedDecimal struct {
	Decimal Decimal
}

// MarshalJSON emits checked canonical text wrapped in JSON quotes ("...").
func (q QuotedDecimal) MarshalJSON() ([]byte, error) {
	if q.Decimal.slow == nil {
		var buf [jsonInlineBuf]byte
		buf[0] = '"'
		out, err := q.Decimal.AppendText(buf[:1])
		if err != nil {
			return nil, err
		}
		out = append(out, '"')
		res := make([]byte, len(out))
		copy(res, out)
		return res, nil
	}
	return q.Decimal.AppendJSONString(nil)
}

// UnmarshalJSON accepts one JSON string or number and assigns only on success.
func (q *QuotedDecimal) UnmarshalJSON(raw []byte) error {
	if q == nil {
		return newError("UnmarshalJSON", ErrInvalidOperation)
	}
	return q.Decimal.UnmarshalJSON(raw)
}

// MarshalJSONTo implements encoding/json/v2.MarshalerTo, emitting canonical
// text wrapped in JSON quotes ("...") with zero heap allocations for inline
// values.
func (q QuotedDecimal) MarshalJSONTo(enc *jsontext.Encoder) error {
	if q.Decimal.slow == nil {
		var buf [jsonInlineBuf]byte
		buf[0] = '"'
		out, err := q.Decimal.AppendText(buf[:1])
		if err != nil {
			return err
		}
		out = append(out, '"')
		return enc.WriteValue(jsontext.Value(out))
	}
	return q.Decimal.marshalJSONToSlow(enc, true)
}

// UnmarshalJSONFrom implements encoding/json/v2.UnmarshalerFrom, delegating
// to Decimal.UnmarshalJSONFrom.
func (q *QuotedDecimal) UnmarshalJSONFrom(dec *jsontext.Decoder) error {
	if q == nil {
		return newError("UnmarshalJSONFrom", ErrInvalidOperation)
	}
	return q.Decimal.UnmarshalJSONFrom(dec)
}

// NullQuotedDecimal carries a nullable Decimal that marshals as JSON null when
// Valid is false and as a quoted canonical JSON string ("123.45") when Valid is
// true. Unmarshaling accepts JSON null, JSON strings, and bare JSON numbers.
type NullQuotedDecimal struct {
	Decimal Decimal
	Valid   bool
}

// MarshalJSON emits null when Valid is false and a quoted canonical JSON string
// otherwise.
func (n NullQuotedDecimal) MarshalJSON() ([]byte, error) {
	if !n.Valid {
		return []byte("null"), nil
	}
	return QuotedDecimal{Decimal: n.Decimal}.MarshalJSON()
}

// UnmarshalJSON sets Valid false and clears Decimal for JSON null, and
// otherwise decodes one JSON string or number with Valid true. On error both
// fields are unchanged.
func (n *NullQuotedDecimal) UnmarshalJSON(raw []byte) error {
	if n == nil {
		return newError("UnmarshalJSON", ErrInvalidOperation)
	}
	var nd NullDecimal
	if err := nd.UnmarshalJSON(raw); err != nil {
		return err
	}
	*n = NullQuotedDecimal{Decimal: nd.Decimal, Valid: nd.Valid}
	return nil
}

// MarshalJSONTo implements encoding/json/v2.MarshalerTo, emitting JSON null
// when Valid is false and a quoted canonical JSON string otherwise (zero
// allocations for null and inline values).
func (n NullQuotedDecimal) MarshalJSONTo(enc *jsontext.Encoder) error {
	if !n.Valid {
		return enc.WriteToken(jsontext.Null)
	}
	return QuotedDecimal{Decimal: n.Decimal}.MarshalJSONTo(enc)
}

// UnmarshalJSONFrom implements encoding/json/v2.UnmarshalerFrom. JSON null
// clears the receiver with Valid false; otherwise it decodes via
// Decimal.UnmarshalJSONFrom with Valid true. On error both fields are
// unchanged.
func (n *NullQuotedDecimal) UnmarshalJSONFrom(dec *jsontext.Decoder) error {
	if n == nil {
		return newError("UnmarshalJSONFrom", ErrInvalidOperation)
	}
	if dec.PeekKind() == 'n' {
		if _, err := dec.ReadToken(); err != nil {
			return err
		}
		*n = NullQuotedDecimal{}
		return nil
	}
	var v Decimal
	if err := v.UnmarshalJSONFrom(dec); err != nil {
		return err
	}
	*n = NullQuotedDecimal{Decimal: v, Valid: true}
	return nil
}

// ParseJSON parses one JSON number or string under c's budget: MaxInputBytes
// bounds len(raw) before framing, MaxDigits caps decoded coefficient digits,
// and MaxAllocBytes caps heap allocation.
func (c Context) ParseJSON(raw []byte) (Decimal, error) {
	return parseJSONWithBudget(raw, c.textLimits(), "Context.ParseJSON")
}

// parseJSONWithBudget runs decodeJSONInline's single 128-bit pass once:
// inlineOK returns immediately (or reports a digit-budget refusal directly),
// bare inlineSyntax reports ErrConversionSyntax without rescanning, and only
// inlineDefer falls through to parseJSONGeneral.
func parseJSONWithBudget(raw []byte, budget textLimits, op string) (Decimal, error) {
	if budget.MaxInputBytes != 0 && uint64(len(raw)) > budget.MaxInputBytes {
		return Decimal{}, budgetError(op, AxisInputBytes, budget.MaxInputBytes)
	}
	token := codec.TrimJSONSpace(raw)
	if len(token) == 0 {
		return jsonSyntaxError(op, token)
	}
	if token[0] == '"' {
		if len(token) >= 2 && token[len(token)-1] == '"' {
			if w, exponent, negative, st := parseInline128(token[1:len(token)-1], false); st == inlineOK {
				if budget.MaxDigits == 0 || inlineDigits(w) <= budget.MaxDigits {
					return inlineDecimal(w, exponent, negative), nil
				}
				return Decimal{}, budgetError(op, AxisDigits, budget.MaxDigits)
			}
		}
	} else {
		w, exponent, negative, st := parseInline128(token, true)
		if st == inlineOK {
			if budget.MaxDigits == 0 || inlineDigits(w) <= budget.MaxDigits {
				return inlineDecimal(w, exponent, negative), nil
			}
			return Decimal{}, budgetError(op, AxisDigits, budget.MaxDigits)
		}
		if st == inlineSyntax {
			return jsonSyntaxError(op, token)
		}
	}
	return parseJSONGeneral(raw, budget, op)
}

// parseJSONGeneral owns JSON decoding for tokens outside the 128-bit inline
// fast path: input-byte budget, framing, RFC 8259 number and string
// validation, escape decoding and direct decimal parsing via parseGeneral.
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
			// means no escapes: parse the quoted body directly in place
			// without re-entering parseInline128.
			return parseGeneral(token[1:len(token)-1], digits, op)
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
		return parseGeneral(token, digits, op)
	default:
		return jsonSyntaxError(op, token)
	}
}

// decodeJSONInline is the fused one-pass 128-bit decode of a trimmed token:
// a bare token in the strict RFC 8259 number subset, or an unescaped quoted
// token whose body parseInline128 accepts. ok is false whenever the general
// path might decide anything else, including a digit refusal.
func decodeJSONInline(token []byte, maxDigits uint64) (Decimal, bool) {
	if len(token) == 0 {
		return Decimal{}, false
	}
	var w uint128
	var exponent int32
	var negative bool
	var st inlineParseStatus
	if token[0] == '"' {
		if len(token) < 2 || token[len(token)-1] != '"' {
			return Decimal{}, false
		}
		w, exponent, negative, st = parseInline128(token[1:len(token)-1], false)
	} else {
		w, exponent, negative, st = parseInline128(token, true)
	}
	if st != inlineOK || maxDigits != 0 && inlineDigits(w) > maxDigits {
		return Decimal{}, false
	}
	return inlineDecimal(w, exponent, negative), true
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

//go:noinline
func jsonSyntaxErr(op string, token []byte) error {
	return &Error{Op: op, Input: truncateInput(token), Code: ErrConversionSyntax, Condition: ConversionSyntax}
}
