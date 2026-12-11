// SPDX-License-Identifier: Apache-2.0

package decimal

import (
	"bytes"
	"encoding/json"
	"encoding/json/jsontext"
	jsonv2 "encoding/json/v2"
	"errors"
	"fmt"
	"math/big"
	"math/rand"
	"slices"
	"strconv"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/0xCarbon/decimal/internal/codec"
)

var (
	_ json.Marshaler         = Decimal{}
	_ json.Unmarshaler       = (*Decimal)(nil)
	_ jsonv2.MarshalerTo     = Decimal{}
	_ jsonv2.UnmarshalerFrom = (*Decimal)(nil)
	_ json.Marshaler         = NullDecimal{}
	_ json.Unmarshaler       = (*NullDecimal)(nil)
	_ jsonv2.MarshalerTo     = NullDecimal{}
	_ jsonv2.UnmarshalerFrom = (*NullDecimal)(nil)
	_ json.Marshaler         = QuotedDecimal{}
	_ json.Unmarshaler       = (*QuotedDecimal)(nil)
	_ jsonv2.MarshalerTo     = QuotedDecimal{}
	_ jsonv2.UnmarshalerFrom = (*QuotedDecimal)(nil)
	_ json.Marshaler         = NullQuotedDecimal{}
	_ json.Unmarshaler       = (*NullQuotedDecimal)(nil)
	_ jsonv2.MarshalerTo     = NullQuotedDecimal{}
	_ jsonv2.UnmarshalerFrom = (*NullQuotedDecimal)(nil)
)

func TestInteropJSONMarshalRoundTripCohort(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		input, digits, canonical string
		exponent                 int32
	}{
		{"1.10", "110", "1.10", -2},
		{"-12.300", "12300", "-12.300", -3},
		{"0E+2", "0", "0E+2", 2},
		{"-0.00", "0", "0.00", -2},
		{"1E-7", "1", "1E-7", -7},
		{strings.Repeat("9", 70) + ".00", strings.Repeat("9", 70) + "00", strings.Repeat("9", 70) + ".00", -2},
	} {
		t.Run(tc.input, func(t *testing.T) {
			original := MustParse(tc.input)
			raw, err := original.MarshalJSON()
			if err != nil || string(raw) != tc.canonical || !json.Valid(raw) || raw[0] == '"' {
				t.Fatalf("MarshalJSON=%q, %v", raw, err)
			}
			std, err := json.Marshal(original)
			if err != nil || !bytes.Equal(std, raw) {
				t.Fatalf("json.Marshal=%q, %v", std, err)
			}
			var decoded Decimal
			if err := json.Unmarshal(std, &decoded); err != nil {
				t.Fatal(err)
			}
			if decoded.coefficientDigits() != tc.digits || decoded.exponent() != tc.exponent || decoded.negative() != original.negative() {
				t.Fatalf("round-trip cohort: digits=%q exponent=%d negative=%v", decoded.coefficientDigits(), decoded.exponent(), decoded.negative())
			}
			got, ok := new(big.Rat).SetString(decoded.String())
			if !ok || got.Cmp(inboundTextOracle(tc.digits, tc.exponent, decoded.negative())) != 0 {
				t.Fatal("round-trip numerical oracle disagrees")
			}
		})
	}
}

func TestInteropJSONFramingAndBudget(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, raw, canonical, digits string
		exponent                     int32
	}{
		{"bare-cohort", ` 1.10 `, "1.10", "110", -2},
		{"quoted-scale", `"2.50"`, "2.50", "250", -2},
		{"escaped-digit", ` "\u0031.10" `, "1.10", "110", -2},
		{"quoted-liberal", `"01"`, "1", "1", 0},
		{"quoted-exponent", `"+1e2"`, "1E+2", "1", 2},
		{"integer-above-binary64-exact-range", `9007199254740993`, "9007199254740993", "9007199254740993", 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			raw := []byte(tc.raw)
			got, err := BudgetContext(Budget{MaxInputBytes: uint64(len(raw)), MaxDigits: uint64(len(tc.digits))}).ParseJSON(raw)
			if err != nil {
				t.Fatal(err)
			}
			if got.String() != tc.canonical || got.coefficientDigits() != tc.digits || got.exponent() != tc.exponent {
				t.Fatalf("cohort=%q/%q/%d", got.String(), got.coefficientDigits(), got.exponent())
			}
			var method Decimal
			if err := method.UnmarshalJSON(raw); err != nil || !method.Equal(got) || method.exponent() != got.exponent() {
				t.Fatalf("UnmarshalJSON=%q, %v", method.String(), err)
			}
			for i := range raw {
				raw[i] = '!'
			}
			if got.String() != tc.canonical || method.String() != tc.canonical {
				t.Fatal("result aliases caller raw bytes")
			}
		})
	}

	raw := []byte(` "\u0031.10" `)
	checkJSONOperationError(t, raw, Budget{MaxInputBytes: uint64(len(raw) - 1)}, "Context.ParseJSON", ErrInsufficientStorage)
	// A decoded digit-cap refusal is a resource refusal of bytes: an
	// *Error without a copy.
	checkJSONOperationError(t, raw, Budget{MaxInputBytes: uint64(len(raw)), MaxDigits: 2}, "Context.ParseJSON", ErrInsufficientStorage)
	checkJSONOperationError(t, []byte(`01`), Budget{MaxInputBytes: 1}, "Context.ParseJSON", ErrInsufficientStorage)
	checkJSONParseError(t, []byte(`01`), Budget{}, "Context.ParseJSON", ErrConversionSyntax, "01")
	checkJSONParseError(t, []byte(`"123e9999999999999999999"`), Budget{MaxDigits: 1}, "Context.ParseJSON", ErrExponentRange, "123e9999999999999999999")
	for _, raw := range [][]byte{[]byte(`null`), []byte(`true`), []byte(`[]`), []byte(`{}`), []byte("\v\"1\"")} {
		checkJSONParseError(t, raw, Budget{}, "Context.ParseJSON", ErrConversionSyntax, string(bytes.Trim(raw, " \t\r\n")))
	}
	checkJSONParseError(t, []byte(`"null"`), Budget{}, "Context.ParseJSON", ErrConversionSyntax, "null")
	badUTF8 := []byte{'"', 0xff, '"'}
	if !json.Valid(badUTF8) {
		t.Fatal("active Go JSON validity path changed")
	}
	checkJSONParseError(t, badUTF8, Budget{}, "Context.ParseJSON", ErrConversionSyntax, string(badUTF8))
	checkJSONParseError(t, []byte(`"\ud800"`), Budget{}, "Context.ParseJSON", ErrConversionSyntax, string(utf8.RuneError))
}

func checkJSONOperationError(t *testing.T, raw []byte, budget Budget, op string, code ErrorCode) {
	t.Helper()
	got, err := BudgetContext(budget).ParseJSON(raw)
	var oe *Error
	if !errors.Is(err, code) || !errors.As(err, &oe) || oe.Op != op || oe.Code != code || oe.Condition != InsufficientStorage || got.coefficientDigits() != "0" || got.exponent() != 0 {
		t.Fatalf("operation error: result=%q error=%#v", got.String(), err)
	}
}

func checkJSONParseError(t *testing.T, raw []byte, budget Budget, op string, code ErrorCode, input string) {
	t.Helper()
	got, err := BudgetContext(budget).ParseJSON(raw)
	var pe *Error
	condition := ConversionSyntax
	if code == ErrExponentRange {
		condition = 0
	} else if code == ErrInsufficientStorage {
		condition = InsufficientStorage
	}
	if !errors.Is(err, code) || !errors.As(err, &pe) || pe.Op != op || pe.Input != input || pe.Code != code || pe.Condition != condition || got.coefficientDigits() != "0" || got.exponent() != 0 {
		t.Fatalf("parse error: result=%q error=%#v; want input %q", got.String(), err, input)
	}
}

func TestInteropJSONReceiverAtomicityAndPointerSlot(t *testing.T) {
	t.Parallel()
	previous := MustParse(strings.Repeat("9", 70) + ".00")
	before := previous.slow
	for _, tc := range []struct {
		raw, input []byte
	}{
		{[]byte(`null`), []byte(`null`)},
		{[]byte(`01`), []byte(`01`)},
		{[]byte(`"invalid"`), []byte(`invalid`)},
		{[]byte{'"', 0xff, '"'}, []byte{'"', 0xff, '"'}},
	} {
		got := previous
		err := got.UnmarshalJSON(tc.raw)
		var pe *Error
		if !errors.Is(err, ErrConversionSyntax) || !errors.As(err, &pe) || pe.Op != "UnmarshalJSON" || got.slow != before || got.String() != previous.String() {
			t.Fatalf("receiver changed on %q: error=%v", tc.raw, err)
		}
		tc.raw[0] = '!'
		if pe.Input != string(tc.input) {
			t.Fatalf("error Input aliases caller bytes: got %q, want %q", pe.Input, tc.input)
		}
	}
	var nilReceiver *Decimal
	err := nilReceiver.UnmarshalJSON([]byte(`01`))
	var oe *Error
	if !errors.Is(err, ErrInvalidOperation) || !errors.As(err, &oe) || oe.Op != "UnmarshalJSON" || oe.Condition != InvalidOperation {
		t.Fatalf("nil receiver precedence: %v", err)
	}
	var invalidArgument *json.InvalidUnmarshalError
	if err := json.Unmarshal([]byte(`01`), nilReceiver); !errors.As(err, &invalidArgument) {
		t.Fatalf("top-level nil destination must retain stdlib error: %v", err)
	}
	var slot struct{ Value *Decimal }
	if err := json.Unmarshal([]byte(`{"Value":"invalid"}`), &slot); err == nil || slot.Value == nil {
		t.Fatalf("stdlib pointer slot behavior: slot=%+v error=%v", slot, err)
	}
	if err := json.Unmarshal([]byte(`{"Value":null}`), &slot); err != nil || slot.Value != nil {
		t.Fatalf("stdlib null slot behavior: slot=%+v error=%v", slot, err)
	}
	preloaded := previous
	err = json.Unmarshal([]byte(`null`), &preloaded)
	if !errors.Is(err, ErrConversionSyntax) || preloaded.slow != before || preloaded.String() != previous.String() {
		t.Fatalf("stdlib bare Decimal null behavior: result=%q error=%v", preloaded.String(), err)
	}
}

func TestJSONDecodeEnvelopeBoundaries(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		raw, decoded, maxObject uint64
		ok                      bool
	}{
		{2, 0, 2, true}, {10, 8, 10, true}, {10, 9, 10, false}, {10, 8, 9, false},
		{(1 << 32) - 1, (1 << 32) - 3, (1 << 32) - 1, true},
		{^uint64(0), ^uint64(0) - 2, ^uint64(0), false},
	} {
		_, ok := codec.JSONDecodeEnvelope(tc.raw, tc.decoded, tc.maxObject)
		if ok != tc.ok {
			t.Fatalf("codec.JSONDecodeEnvelope(%d,%d,%d)=%v", tc.raw, tc.decoded, tc.maxObject, ok)
		}
	}
}

func TestJSONQuotedDecoderMatchesStdlib(t *testing.T) {
	t.Parallel()
	atoms := []string{"0", "1", ".", "e", "-", "+", `\u0031`, `\uD800`, `\uD834\uDD1E`, `\n`, "é", `/`, `\/`}
	count := 0
	for _, a := range atoms {
		for _, b := range atoms {
			token := []byte(`"` + a + b + `"`)
			if !json.Valid(token) {
				continue
			}
			var want string
			if err := json.Unmarshal(token, &want); err != nil {
				t.Fatal(err)
			}
			n, ok := codec.WalkJSONQuoted(token, nil)
			if !ok {
				t.Fatalf("count refused %q", token)
			}
			buf := make([]byte, n)
			m, ok := codec.WalkJSONQuoted(token, buf)
			if !ok || m != n || string(buf) != want {
				t.Fatalf("decode %q = %q, want %q", token, buf, want)
			}
			count++
		}
	}
	for value := range 256 {
		token := []byte(fmt.Sprintf("\"\\u%04x\"", value))
		var want string
		if err := json.Unmarshal(token, &want); err != nil {
			t.Fatal(err)
		}
		n, ok := codec.WalkJSONQuoted(token, nil)
		if !ok {
			t.Fatalf("hex count refused %q", token)
		}
		buf := make([]byte, n)
		m, ok := codec.WalkJSONQuoted(token, buf)
		if !ok || m != n || string(buf) != want {
			t.Fatalf("hex decode %q = %q, want %q", token, buf, want)
		}
		count++
	}
	if count != 425 {
		t.Fatalf("valid pair count=%d", count)
	}
}

// TestJSONNullIntoPointerField decodes JSON null into a pointer
// slot directly.
func TestJSONNullIntoPointerField(t *testing.T) {
	t.Parallel()
	preloaded := MustParse(strings.Repeat("9", 70) + ".00")
	holder := preloaded.slow
	err := preloaded.UnmarshalJSON([]byte(`null`))
	var parse *Error
	if !errors.Is(err, ErrConversionSyntax) || !errors.As(err, &parse) ||
		parse.Op != "UnmarshalJSON" || parse.Input != "null" ||
		preloaded.slow != holder || preloaded.exponent() != -2 {
		t.Fatalf("direct null changed preloaded Decimal: error=%#v", err)
	}
	var nilReceiver *Decimal
	err = nilReceiver.UnmarshalJSON([]byte(`1.10`))
	var operation *Error
	if !errors.Is(err, ErrInvalidOperation) || !errors.As(err, &operation) ||
		operation.Op != "UnmarshalJSON" || operation.Condition != InvalidOperation {
		t.Fatalf("valid input on direct nil receiver: error=%#v", err)
	}
	var slot struct{ Value *Decimal }
	err = json.Unmarshal([]byte(`{"Value":"bad"}`), &slot)
	if !errors.Is(err, ErrConversionSyntax) || slot.Value == nil {
		t.Fatalf("failed callback did not retain allocated pointer slot: slot=%+v error=%v", slot, err)
	}
}

// TestInteropJSONQuotedInputAccepted accepts quoted JSON input.
func TestInteropJSONQuotedInputAccepted(t *testing.T) {
	t.Parallel()
	var got Decimal
	if err := got.UnmarshalJSON([]byte(`"2.50"`)); err != nil {
		t.Fatal(err)
	}
	if got.coefficientDigits() != "250" || got.exponent() != -2 || got.negative() {
		t.Fatalf("quoted scale lost: digits=%q exponent=%d negative=%v", got.coefficientDigits(), got.exponent(), got.negative())
	}
}

// TestInteropJSONQuotedLiberalBeforeParser applies the quoted-literal
// syntax before the parser.
func TestInteropJSONQuotedLiberalBeforeParser(t *testing.T) {
	t.Parallel()
	scaled, err := BudgetContext(Budget{}).ParseJSON([]byte(`"1.10"`))
	if err != nil || scaled.coefficientDigits() != "110" || scaled.exponent() != -2 {
		t.Fatalf("quoted 1.10 scale changed: digits=%q exponent=%d error=%v", scaled.coefficientDigits(), scaled.exponent(), err)
	}
	got, err := BudgetContext(Budget{}).ParseJSON([]byte(`"01"`))
	if err != nil || got.coefficientDigits() != "1" || got.exponent() != 0 {
		t.Fatalf("quoted liberal decimal=%q, %v", got.String(), err)
	}
	_, err = BudgetContext(Budget{}).ParseJSON([]byte(`01`))
	var parse *Error
	if !errors.Is(err, ErrConversionSyntax) || !errors.As(err, &parse) || parse.Op != "Context.ParseJSON" || parse.Input != "01" {
		t.Fatalf("bare invalid JSON number=%#v", err)
	}
}

// TestInteropJSONRawPrechargeAndDecodedDigitCap covers the raw-byte
// precharge and the decoded digit cap.
func TestInteropJSONRawPrechargeAndDecodedDigitCap(t *testing.T) {
	t.Parallel()
	raw := []byte(` "\u0031.10" `)
	R := uint64(len(raw))
	value, err := BudgetContext(Budget{MaxInputBytes: R - 1}).ParseJSON(raw)
	var operation *Error
	if !errors.Is(err, ErrInsufficientStorage) || !errors.As(err, &operation) ||
		operation.Op != "Context.ParseJSON" || operation.Condition != InsufficientStorage ||
		value.coefficientDigits() != "0" || value.exponent() != 0 {
		t.Fatalf("R-1 precharge: value=%q error=%#v", value.String(), err)
	}
	// The decoded digit-cap refusal is a resource refusal of bytes: an
	// *Error without a copy.
	value, err = BudgetContext(Budget{MaxInputBytes: R, MaxDigits: 2}).ParseJSON(raw)
	operation = nil
	if !errors.Is(err, ErrInsufficientStorage) || !errors.As(err, &operation) ||
		operation.Op != "Context.ParseJSON" || operation.Condition != InsufficientStorage ||
		value.coefficientDigits() != "0" || value.exponent() != 0 {
		t.Fatalf("decoded d-1 cap: value=%q error=%#v", value.String(), err)
	}
	value, err = BudgetContext(Budget{MaxInputBytes: R, MaxDigits: 3}).ParseJSON(raw)
	if err != nil || value.coefficientDigits() != "110" || value.exponent() != -2 {
		t.Fatalf("R/d exact admission: value=%q error=%v", value.String(), err)
	}
	_, err = BudgetContext(Budget{MaxInputBytes: 1}).ParseJSON([]byte(`01`))
	if !errors.Is(err, ErrInsufficientStorage) || !errors.As(err, &operation) {
		t.Fatalf("invalid JSON must still be precharged before framing: %v", err)
	}
	_, err = BudgetContext(Budget{MaxDigits: 1}).ParseJSON([]byte(`"12x"`))
	var parse *Error
	if !errors.Is(err, ErrConversionSyntax) || !errors.As(err, &parse) || parse.Input != "12x" {
		t.Fatalf("decoded syntax must precede digit cap: %v", err)
	}
}

// TestJSONNumberAgainstEncodingJSON pins the direct number-token validator
// to encoding/json on random strings over the number alphabet: a string is a
// number token exactly when json.Valid accepts it and it starts like one.
func TestJSONNumberAgainstEncodingJSON(t *testing.T) {
	t.Parallel()
	r := rand.New(rand.NewSource(20261005))
	const alphabet = "-+0123456789.eE"
	accepted := 0
	for range 500_000 {
		b := make([]byte, 1+r.Intn(8))
		for i := range b {
			b[i] = alphabet[r.Intn(len(alphabet))]
		}
		want := json.Valid(b) && (b[0] == '-' || '0' <= b[0] && b[0] <= '9')
		if got := jsonNumber(b); got != want {
			t.Fatalf("jsonNumber(%q) = %v, encoding/json says %v", b, got, want)
		}
		if want {
			accepted++
		}
	}
	if accepted < 10_000 {
		t.Fatalf("only %d valid numbers sampled", accepted)
	}
}

// TestInteropJSONInboundCarriersAndReceiverOwnership covers the inbound
// predecode and postdecode error carriers, error identity and receiver
// ownership with escaped quoted tokens, so the
// decoded text differs from the raw bytes:
//   - a nil *Decimal receiver gives UnmarshalJSON
//     *Error / ErrInvalidOperation before reading its input;
//   - a raw byte cap of R−1 refuses before decode with ParseJSONWithBudget
//     *Error / ErrInsufficientStorage;
//   - decoded syntax ("\u0031_0" decodes to 1_0) and decoded exponent range
//     ("\u0031e2147483648") give *Error carrying the decoded Input
//     with ErrConversionSyntax/ConversionSyntax and ErrExponentRange with
//     zero condition respectively;
//   - a decoded coefficient-budget failure is an *Error with
//     ErrInsufficientStorage and an empty Input;
//   - after each receiver failure a preexisting slow-band Decimal keeps its
//     holder, exponent, sign and text.
func TestInteropJSONInboundCarriersAndReceiverOwnership(t *testing.T) {
	t.Parallel()
	syntax := []byte("\"\\u0031_0\"")
	rangeToken := []byte("\"\\u0031e2147483648\"")
	digits := []byte("\"\\u0031234\"")
	for _, raw := range [][]byte{syntax, rangeToken, digits} {
		if !bytes.Contains(raw, []byte(`\u0031`)) || raw[0] != '"' {
			t.Fatalf("token %q lost its escape", raw)
		}
	}
	var nilReceiver *Decimal
	err := nilReceiver.UnmarshalJSON(syntax)
	var op *Error
	if !errors.Is(err, ErrInvalidOperation) || !errors.As(err, &op) || op.Op != "UnmarshalJSON" || op.Condition != InvalidOperation {
		t.Fatalf("nil receiver: %#v", err)
	}
	value, err := BudgetContext(Budget{MaxInputBytes: uint64(len(digits)) - 1}).ParseJSON(digits)
	op = nil
	if !errors.Is(err, ErrInsufficientStorage) || !errors.As(err, &op) || op.Op != "Context.ParseJSON" ||
		op.Condition != InsufficientStorage || !isZeroValue(value) {
		t.Fatalf("predecode R-1 refusal: %v, %#v", value, err)
	}
	value, err = BudgetContext(Budget{MaxDigits: 3}).ParseJSON(digits)
	op = nil
	if !errors.Is(err, ErrInsufficientStorage) || !errors.As(err, &op) || op.Op != "Context.ParseJSON" ||
		op.Condition != InsufficientStorage || op.Input != "" || !isZeroValue(value) {
		t.Fatalf("decoded coefficient cap: %v, %#v", value, err)
	}
	if value, err = BudgetContext(Budget{MaxDigits: 4}).ParseJSON(digits); err != nil || value.String() != "1234" {
		t.Fatalf("decoded coefficient at cap: %v, %v", value, err)
	}
	holder := MustParse(strings.Repeat("9", 70) + ".00")
	slow, exponent, text := holder.slow, holder.exponent(), holder.String()
	for _, tc := range []struct {
		raw       []byte
		input     string
		code      error
		condition Conditions
	}{
		{syntax, "1_0", ErrConversionSyntax, ConversionSyntax},
		{rangeToken, "1e2147483648", ErrExponentRange, 0},
	} {
		got := holder
		err := got.UnmarshalJSON(tc.raw)
		var parse *Error
		if !errors.Is(err, tc.code) || !errors.As(err, &parse) || parse.Op != "UnmarshalJSON" ||
			parse.Input != tc.input || parse.Condition != tc.condition {
			t.Fatalf("UnmarshalJSON(%s): %#v; want Error input %q", tc.raw, err, tc.input)
		}
		if got.slow != slow || got.exponent() != exponent || got.negative() || got.String() != text {
			t.Fatalf("UnmarshalJSON(%s) changed its receiver to %v", tc.raw, got)
		}
	}
	got := holder
	if err := got.UnmarshalJSON([]byte("\"\\u0031.10\"")); err != nil || got.String() != "1.10" || got.exponent() != -2 {
		t.Fatalf("escaped success: %v, %v", got, err)
	}
}

// TestJSONQuotedDecoderAllocationPlan checks the JSON decoder allocation
// plan on the actual quoted decoder, with
// counted allocations (testing.AllocsPerRun) and allocated bytes
// (runtime.MemStats) on every executed target, including js/wasm:
//   - predecode refusal: a raw byte cap of R−1 refuses with one small
//     allocation (the error) whose bytes do not grow with R (64 KiB and
//     256 KiB tokens);
//   - an escaped token of D = 64 KiB decoded bytes succeeds with exactly
//     one more allocation than the equivalent unescaped token (the single
//     decode buffer), and the extra bytes lie in [D − 1 KiB, D + 8 KiB]
//     (size classes of the other objects differ by a few bytes);
//   - a decoded coefficient-budget refusal allocates only the decode buffer
//     and the error, with no copy of the input (two allocations);
//   - a short escaped token decodes without heap allocation.
func TestJSONQuotedDecoderAllocationPlan(t *testing.T) {
	const d = 64 << 10
	token := func(n int, escaped bool) []byte {
		body := strings.Repeat("7", n-1)
		if escaped {
			return []byte("\"\\u0031" + body + "\"")
		}
		return []byte("\"1" + body + "\"")
	}
	allocs := func(raw []byte, budget Budget) (float64, uint64) {
		ctx := BudgetContext(budget)
		run := func() { _, _ = ctx.ParseJSON(raw) }
		// Both operands of the byte comparison need an uncontaminated
		// sample. A zero limit takes the least of all three cold readings;
		// unrelated goroutines can only add to TotalAlloc.
		bytes := coldAllocatedWithin(run, 0)
		return testing.AllocsPerRun(20, run), bytes
	}
	var refusalBytes []uint64
	for _, n := range []int{d, 4 * d} {
		raw := token(n, true)
		count, bytes := allocs(raw, Budget{MaxInputBytes: uint64(len(raw)) - 1})
		if count != 1 || bytes >= 256 {
			t.Fatalf("predecode refusal at R=%d: %v allocations, %d bytes; want one small error", len(raw), count, bytes)
		}
		refusalBytes = append(refusalBytes, bytes)
	}
	if refusalBytes[0] != refusalBytes[1] {
		t.Fatalf("predecode refusal bytes grow with R: %v", refusalBytes)
	}
	escaped, plain := token(d, true), token(d, false)
	if n, ok := codec.WalkJSONQuoted(escaped, nil); !ok || n != d {
		t.Fatalf("escaped token decodes to %d bytes, %v; want %d", n, ok, d)
	}
	escapedCount, escapedBytes := allocs(escaped, Budget{})
	plainCount, plainBytes := allocs(plain, Budget{})
	if escapedCount != plainCount+1 || escapedBytes+1<<10 < plainBytes+d || escapedBytes > plainBytes+d+8<<10 {
		t.Fatalf("escaped success: %v allocations, %d bytes; unescaped %v, %d; want one D-byte decode buffer more",
			escapedCount, escapedBytes, plainCount, plainBytes)
	}
	capCount, capBytes := allocs(escaped, Budget{MaxDigits: 2})
	if capCount != 2 || capBytes+1<<10 < d || capBytes > d+8<<10 {
		t.Fatalf("decoded digit-cap refusal: %v allocations, %d bytes; want the decode buffer and the error only", capCount, capBytes)
	}
	if count := testing.AllocsPerRun(20, func() { _, _ = BudgetContext(Budget{}).ParseJSON([]byte("\"\\u0031.10\"")) }); count != 0 {
		t.Fatalf("short escaped token: %v allocations, want 0", count)
	}
}

// jsonFastPins counts the tokens checked by checkJSONDecodeFast and how the
// fast path treated them; the counts are the test's.
type jsonFastPins struct {
	cases, fastBare, fastQuoted, deferred, deferredValid, budgetDeferred int
}

// checkJSONDecodeFast pins parseJSONWithBudget (with decodeJSONInline) to
// parseJSONGeneral, result for result and error for error, and every
// fast-path result to independent oracles: encoding/json.Valid and
// json.Unmarshal for the token's text, then parseOracle (regexp, math/big)
// and big.Rat for its value.
func checkJSONDecodeFast(t *testing.T, raw string, budget Budget, pins *jsonFastPins) {
	pins.cases++
	token := codec.TrimJSONSpace([]byte(raw))
	_, inline := decodeJSONInline(token, 0)
	_, fast := decodeJSONInline(token, budget.MaxDigits)
	fast = fast && (budget.MaxInputBytes == 0 || uint64(len(raw)) <= budget.MaxInputBytes)
	got, gotErr := parseJSONWithBudget([]byte(raw), budgetText(budget), "Context.ParseJSON")
	general, generalErr := parseJSONGeneral([]byte(raw), budgetText(budget), "Context.ParseJSON")
	if !sameParseFailure(gotErr, generalErr) || got.words != general.words || got.meta != general.meta ||
		(got.slow == nil) != (general.slow == nil) || got.slow != nil && !slices.Equal(got.slowLimbs(), general.slowLimbs()) {
		t.Fatalf("%q under %+v: (%+v %#x, %v) differs from the general path (%+v %#x, %v)", raw, budget,
			got.words, uint64(got.meta), gotErr, general.words, uint64(general.meta), generalErr)
	}
	valid := json.Valid([]byte(raw))
	if !fast {
		pins.deferred++
		if inline {
			pins.budgetDeferred++
		} else if valid && gotErr == nil {
			pins.deferredValid++
		}
		return
	}
	if !valid || gotErr != nil {
		t.Fatalf("%q under %+v: fast path accepted an input encoding/json rejects (valid=%v, err=%v)", raw, budget, valid, gotErr)
	}
	text := string(token)
	if token[0] == '"' {
		pins.fastQuoted++
		if err := json.Unmarshal([]byte(raw), &text); err != nil || text != string(token[1:len(token)-1]) {
			t.Fatalf("%q: quoted fast path on a token whose decoded text %q is not its raw body (%v)", raw, text, err)
		}
	} else {
		pins.fastBare++
	}
	want := parseOracle(text, Budget{MaxDigits: budget.MaxDigits})
	gotCoeff := new(big.Int).Lsh(new(big.Int).SetUint64(got.words.hi), 64)
	gotCoeff.Or(gotCoeff, new(big.Int).SetUint64(got.words.lo))
	if want.code != nil || got.slow != nil || gotCoeff.Cmp(want.coefficient) != 0 ||
		got.exponent() != want.exponent || got.negative() != want.negative {
		t.Fatalf("%q: fast path (%+v E%d negative=%v), oracle %+v", raw, got.words, got.exponent(), got.negative(), want)
	}
	if want.exponent > -400 && want.exponent < 400 {
		rat, ok := new(big.Rat).SetString(text)
		mine, ok2 := new(big.Rat).SetString(got.String())
		if !ok || !ok2 || rat.Cmp(mine) != 0 {
			t.Fatalf("%q: big.Rat %v, decoded %v", raw, rat, got)
		}
	}
}

// TestJSONDecodeFastPathMatchesGeneralPath pins the fused JSON decode
// fast path to the general JSON path (parseJSONGeneral) and to
// encoding/json.Valid, json.Unmarshal and big.Rat: every token up to five
// bytes over a JSON-stressing alphabet (with and without whitespace),
// RFC 8259 edge forms (01, -, 1., .5, +1, -0, escaped quoted tokens such as
// "1\u0030"), 19 and 20 digits, random F7-shaped and malformed tokens, and
// input and coefficient-digit budgets at their boundaries with error
// identity. Fast-path counts for bare and quoted tokens and for deferrals
// must exceed floors, and the fast path allocates nothing.
func TestJSONDecodeFastPathMatchesGeneralPath(t *testing.T) {
	for _, raw := range []string{
		"123456.78", `"123456.78"`, "-0.000", `"1.5e-3"`,
		"1234567890123456.123456", `"1234567890123456.123456"`,
		"-1234567890123456789012345678.123456", `"-1234567890123456789012345678.123456"`,
	} {
		b := []byte(raw)
		var d Decimal
		if n := testing.AllocsPerRun(100, func() { _ = d.UnmarshalJSON(b) }); n != 0 {
			t.Errorf("UnmarshalJSON(%s) allocates %v", raw, n)
		}
	}
	t.Parallel()
	var pins jsonFastPins
	alphabet := []byte("019.+-eE\"\\ u")
	var exhaustive func(prefix []byte)
	exhaustive = func(prefix []byte) {
		checkJSONDecodeFast(t, string(prefix), Budget{}, &pins)
		if len(prefix) == 5 {
			return
		}
		for _, c := range alphabet {
			exhaustive(append(prefix, c))
		}
	}
	exhaustive(make([]byte, 0, 5))
	exhaustiveBare, exhaustiveQuoted := pins.fastBare, pins.fastQuoted

	tokens := []string{
		"0", "-0", "01", "-01", "00", "-", "1.", "-1.", ".5", "-.5", "+1", "1e", "1e+", "1E-0", "1.5e-3", "-0.000",
		"0.0e00", "1e000000005", "1e0000000005", "1e999999999", "1e-999999999", "1e2147483648", " 1", "1 ", "\t-2.50\r\n",
		`"1"`, `"01"`, `"+1"`, `".5"`, `"1."`, `"-0.000"`, `"1e5"`, `"1\u0030"`, `"\u0031"`, `"1\/"`, `"1`, `1"`, `"`, `""`,
		`" 1"`, `"1 "`, " \"12.5\" ", `"1x"`, `"NaN"`, "9999999999999999999", "-9999999999999999999", "10000000000000000000",
		"18446744073709551616", `"18446744073709551616"`, "1234567890.123456789", "1234567890.1234567890",
		"0.0000000000000000000000001", `"0.00000000000000000000000001"`, "123456789012345678901234567890",
		"1234567890123456789012345678901", "[1]", "true", "null", "{}",
	}
	rng := rand.New(rand.NewSource(79))
	for range 20000 {
		// F7-shaped tokens, bare and quoted, with occasional exponents.
		v := strconv.Itoa(rng.Intn(1_000_000)) + "." + strconv.Itoa(10+rng.Intn(90))
		if rng.Intn(4) == 0 {
			v = "-" + v
		}
		if rng.Intn(4) == 0 {
			v += "e" + []string{"", "+", "-"}[rng.Intn(3)] + strconv.Itoa(rng.Intn(1000))
		}
		tokens = append(tokens, v, `"`+v+`"`)
	}
	for range 20000 {
		n := rng.Intn(34)
		b := make([]byte, n)
		for i := range b {
			if r := rng.Intn(10); r < 7 {
				b[i] = byte('0' + rng.Intn(10))
			} else {
				b[i] = "-+.eE\" \\"[rng.Intn(8)]
			}
		}
		tokens = append(tokens, string(b))
	}
	for range 3000 {
		// Valid tokens the fast path must defer: 39+ digits, escapes.
		v := strconv.Itoa(1+rng.Intn(9)) + strconv.FormatUint(rng.Uint64(), 10) + strconv.FormatUint(rng.Uint64(), 10) + "." + strconv.Itoa(100_000+rng.Intn(900_000))
		tokens = append(tokens, v, `"`+v+`"`, `"\u003`+v+`"`, `"`+v[:2]+`\u002e5"`)
	}
	for digits := 1; digits <= 41; digits++ {
		body := "9" + strings.Repeat("1", digits-1)
		tokens = append(tokens, body, "-"+body, `"`+body+`"`, "0."+body, body[:1]+"."+body[1:]+"E-3")
	}
	for _, raw := range tokens {
		checkJSONDecodeFast(t, raw, Budget{}, &pins)
		for _, n := range []int{len(raw) - 1, len(raw)} {
			if n > 0 {
				checkJSONDecodeFast(t, raw, Budget{MaxInputBytes: uint64(n)}, &pins)
			}
		}
		token := codec.TrimJSONSpace([]byte(raw))
		if len(token) > 1 && token[0] == '"' {
			token = token[1 : len(token)-1]
		}
		if want := parseOracle(string(token), Budget{}); want.code == nil {
			for _, digits := range []int{want.significant - 1, want.significant, want.significant + 1} {
				if digits > 0 {
					checkJSONDecodeFast(t, raw, Budget{MaxDigits: uint64(digits)}, &pins)
				}
			}
		}
	}
	t.Logf("exhaustive bare %d quoted %d; total %+v", exhaustiveBare, exhaustiveQuoted, pins)
	if exhaustiveBare < 500 || exhaustiveQuoted < 100 || pins.fastBare < 40000 || pins.fastQuoted < 40000 ||
		pins.deferred < 250000 || pins.deferredValid < 5000 || pins.budgetDeferred < 20000 {
		t.Fatalf("vacuous coverage: %+v", pins)
	}

	// Refusals keep the general path's identity: the input-byte refusal is an
	// Error, the digit refusal of a quoted or bare token too.
	for _, raw := range []string{"12.50", `"12.50"`} {
		for _, budget := range []Budget{{MaxInputBytes: uint64(len(raw) - 1)}, {MaxDigits: 3}} {
			_, err := BudgetContext(budget).ParseJSON([]byte(raw))
			var oe *Error
			if !errors.As(err, &oe) || oe.Op != "Context.ParseJSON" || !errors.Is(err, ErrInsufficientStorage) || oe.Condition != InsufficientStorage {
				t.Fatalf("%s under %+v: %#v", raw, budget, err)
			}
		}
	}
}

// TestNullDecimalJSON checks that NullDecimal round-trips JSON
// null and numbers through encoding/json (the oracle), a null field clears
// a populated value, invalid input leaves both fields unchanged, and a bare
// Decimal still refuses null.
func TestNullDecimalJSON(t *testing.T) {
	t.Parallel()
	type row struct {
		Price NullDecimal `json:"price"`
	}
	for _, tc := range []struct {
		value NullDecimal
		want  string
	}{
		{NullDecimal{}, `{"price":null}`},
		{NullDecimal{Decimal: MustParse("-1.250"), Valid: true}, `{"price":-1.250}`},
	} {
		out, err := json.Marshal(row{tc.value})
		if err != nil || string(out) != tc.want {
			t.Fatalf("Marshal(%+v) = %s, %v; want %s", tc.value, out, err, tc.want)
		}
		back := row{Price: NullDecimal{Decimal: MustParse("7"), Valid: true}}
		if err := json.Unmarshal(out, &back); err != nil || back.Price.Valid != tc.value.Valid || !sameCohort(back.Price.Decimal, tc.value.Decimal) {
			t.Fatalf("Unmarshal(%s) = %+v, %v", out, back, err)
		}
	}
	populated := NullDecimal{Decimal: MustParse("7"), Valid: true}
	if err := populated.UnmarshalJSON([]byte(`"x"`)); !errors.Is(err, ErrConversionSyntax) || !populated.Valid || populated.Decimal.String() != "7" {
		t.Fatalf("invalid input: %+v, %v", populated, err)
	}
	var bare Decimal
	if err := json.Unmarshal([]byte(`null`), &bare); !errors.Is(err, ErrConversionSyntax) {
		t.Fatalf("bare Decimal accepted null: %v", err)
	}
	if err := (*NullDecimal)(nil).UnmarshalJSON([]byte(`1`)); !errors.Is(err, ErrInvalidOperation) {
		t.Fatalf("nil receiver: %v", err)
	}
}

// TestUnmarshalJSONFastPathMatchesFallback pins the direct inline dispatch in
// (*Decimal).UnmarshalJSON and (*NullDecimal).UnmarshalJSON to their fallback
// paths across bare, quoted, whitespace-framed, null and malformed inputs.
func TestUnmarshalJSONFastPathMatchesFallback(t *testing.T) {
	t.Parallel()
	rng := rand.New(rand.NewSource(20261207))
	tokens := [][]byte{
		[]byte(`0`), []byte(`-0`), []byte(`-0.00`), []byte(`"0"`), []byte(`"-0.00"`),
		[]byte(`null`), []byte(` null `), []byte(` 12.34 `), []byte(` "12.34" `),
		[]byte(`""`), []byte(`"`), []byte(`""extra""`), []byte(`"1\u0032"`),
		[]byte(`+1.23`), []byte(`01`), []byte(`1.`), []byte(`.5`), []byte(`bad`),
		[]byte(`12345678901234567890123456789012345`),
		[]byte(`"12345678901234567890123456789012345"`),
		[]byte(`12345678901234567890123456789012345678901`),
		[]byte(`"12345678901234567890123456789012345678901"`),
	}
	for range 1000 {
		s := strconv.Itoa(rng.Intn(2_000_000)-1_000_000) + "." + strconv.Itoa(10+rng.Intn(90))
		tokens = append(tokens, []byte(s), []byte(`"`+s+`"`))
	}
	sentinel := MustParse("77.88")
	var bareFast, quotedFast, nullFast, fallbackHit int
	for _, raw := range tokens {
		gotD, wantD := sentinel, sentinel
		gErr := gotD.UnmarshalJSON(raw)
		wErr := wantD.unmarshalJSONFallback(raw)
		if (gErr == nil) != (wErr == nil) || !sameCohort(gotD, wantD) {
			t.Fatalf("Decimal.UnmarshalJSON(%q) = (%v, %v); fallback = (%v, %v)", raw, gotD, gErr, wantD, wErr)
		}
		gotN := NullDecimal{Decimal: sentinel, Valid: true}
		wantN := NullDecimal{Decimal: sentinel, Valid: true}
		gnErr := gotN.UnmarshalJSON(raw)
		wnErr := wantN.unmarshalJSONFallback(raw)
		if (gnErr == nil) != (wnErr == nil) || gotN.Valid != wantN.Valid || !sameCohort(gotN.Decimal, wantN.Decimal) {
			t.Fatalf("NullDecimal.UnmarshalJSON(%q) = (%+v, %v); fallback = (%+v, %v)", raw, gotN, gnErr, wantN, wnErr)
		}
		token := codec.TrimJSONSpace(raw)
		if len(token) > 0 {
			if string(token) == "null" {
				nullFast++
			} else if token[0] == '"' && len(token) >= 2 && token[len(token)-1] == '"' {
				if _, _, _, st := parseInline128(token[1:len(token)-1], false); st == inlineOK {
					quotedFast++
				} else {
					fallbackHit++
				}
			} else if _, _, _, st := parseInline128(token, true); st == inlineOK {
				bareFast++
			} else {
				fallbackHit++
			}
		} else {
			fallbackHit++
		}
	}
	if bareFast < 500 || quotedFast < 500 || nullFast < 2 || fallbackHit < 10 {
		t.Fatalf("vacuous UnmarshalJSON coverage: bare=%d quoted=%d null=%d fallback=%d", bareFast, quotedFast, nullFast, fallbackHit)
	}
}

func TestNullDecimalJSONWhitespaceNull(t *testing.T) {
	t.Parallel()
	for _, raw := range []string{"null", " null ", "\t\r\nnull\n "} {
		n := NullOf(MustParse("99.95"))
		if err := n.UnmarshalJSON([]byte(raw)); err != nil || n.Valid || !isZeroValue(n.Decimal) {
			t.Fatalf("NullDecimal.UnmarshalJSON(%q) = (%+v, %v), want invalid zero", raw, n, err)
		}
		nf := NullOf(MustParse("99.95"))
		if err := nf.unmarshalJSONFallback([]byte(raw)); err != nil || nf.Valid || !isZeroValue(nf.Decimal) {
			t.Fatalf("NullDecimal.unmarshalJSONFallback(%q) = (%+v, %v), want invalid zero", raw, nf, err)
		}
	}
	// Non-JSON whitespace (vertical tab) must still be refused.
	n := NullOf(MustParse("12.34"))
	if err := n.UnmarshalJSON([]byte("\vnull")); !errors.Is(err, ErrConversionSyntax) || !n.Valid || n.Decimal.String() != "12.34" {
		t.Fatalf("NullDecimal.UnmarshalJSON(\\vnull) = (%+v, %v), want ErrConversionSyntax", n, err)
	}
}

func TestAppendJSONAndAppendJSONString(t *testing.T) {
	// Verify zero allocations for inline values before marking parallel.
	inlineCases := []Decimal{
		MustParse("0"),
		MustParse("-0.00"),
		MustParse("12345.67"),
		MustParse("-1234567890123456789012345678.123456"),
		MustParse("1.5E+20"),
	}
	buf := make([]byte, 0, 128)
	for _, d := range inlineCases {
		if n := testing.AllocsPerRun(50, func() {
			out, err := d.AppendJSON(buf[:0])
			if err != nil || len(out) == 0 {
				t.Fatalf("AppendJSON(%v): %q, %v", d, out, err)
			}
		}); n != 0 {
			t.Fatalf("AppendJSON(%v) allocs = %v, want 0", d, n)
		}
		if n := testing.AllocsPerRun(50, func() {
			out, err := d.AppendJSONString(buf[:0])
			if err != nil || len(out) < 2 || out[0] != '"' || out[len(out)-1] != '"' {
				t.Fatalf("AppendJSONString(%v): %q, %v", d, out, err)
			}
		}); n != 0 {
			t.Fatalf("AppendJSONString(%v) allocs = %v, want 0", d, n)
		}
	}
	t.Parallel()
	slow := MustParse("-" + strings.Repeat("9876543210", 6) + ".250")
	for _, d := range append(inlineCases, slow) {
		want := d.String()
		got, err := d.AppendJSON([]byte("k:"))
		if err != nil || string(got) != "k:"+want {
			t.Fatalf("AppendJSON(%v) = (%q, %v), want %q", d, got, err, "k:"+want)
		}
		gotStr, err := d.AppendJSONString([]byte("k:"))
		if err != nil || string(gotStr) != `k:"`+want+`"` {
			t.Fatalf("AppendJSONString(%v) = (%q, %v), want %q", d, gotStr, err, `k:"`+want+`"`)
		}
	}
}

func TestJSONv2MarshalUnmarshalAndStringifyNumbers(t *testing.T) {
	// Verify 0 allocs/op on reused jsontext.Encoder / jsontext.Decoder for inline values.
	inlineD := MustParse("-1234567890123456789012345678.123456")
	inlineN := NullOf(inlineD)
	nullN := NullDecimal{}
	var outBuf bytes.Buffer
	outBuf.Grow(128)
	enc := jsontext.NewEncoder(&outBuf)
	if n := testing.AllocsPerRun(50, func() {
		outBuf.Reset()
		enc.Reset(&outBuf)
		if err := inlineD.MarshalJSONTo(enc); err != nil {
			t.Fatal(err)
		}
	}); n != 0 {
		t.Fatalf("Decimal.MarshalJSONTo(inline) allocs = %v, want 0", n)
	}
	if n := testing.AllocsPerRun(50, func() {
		outBuf.Reset()
		enc.Reset(&outBuf, jsonv2.StringifyNumbers(true))
		if err := inlineD.MarshalJSONTo(enc); err != nil {
			t.Fatal(err)
		}
	}); n != 0 {
		t.Fatalf("Decimal.MarshalJSONTo(inline, StringifyNumbers) allocs = %v, want 0", n)
	}
	if n := testing.AllocsPerRun(50, func() {
		outBuf.Reset()
		enc.Reset(&outBuf)
		if err := nullN.MarshalJSONTo(enc); err != nil {
			t.Fatal(err)
		}
	}); n != 0 {
		t.Fatalf("NullDecimal(null).MarshalJSONTo allocs = %v, want 0", n)
	}
	if n := testing.AllocsPerRun(50, func() {
		outBuf.Reset()
		enc.Reset(&outBuf)
		if err := inlineN.MarshalJSONTo(enc); err != nil {
			t.Fatal(err)
		}
	}); n != 0 {
		t.Fatalf("NullDecimal(valid).MarshalJSONTo allocs = %v, want 0", n)
	}

	rawBare := []byte("-1234567890123456789012345678.123456")
	rawQuoted := []byte(`"-1234567890123456789012345678.123456"`)
	rawNull := []byte("null")
	var rdr bytes.Reader
	dec := jsontext.NewDecoder(&rdr)
	var decD Decimal
	var decN NullDecimal
	if n := testing.AllocsPerRun(50, func() {
		rdr.Reset(rawBare)
		dec.Reset(&rdr)
		if err := decD.UnmarshalJSONFrom(dec); err != nil {
			t.Fatal(err)
		}
	}); n != 0 {
		t.Fatalf("Decimal.UnmarshalJSONFrom(bare) allocs = %v, want 0", n)
	}
	if n := testing.AllocsPerRun(50, func() {
		rdr.Reset(rawQuoted)
		dec.Reset(&rdr, jsonv2.StringifyNumbers(true))
		if err := decD.UnmarshalJSONFrom(dec); err != nil {
			t.Fatal(err)
		}
	}); n != 0 {
		t.Fatalf("Decimal.UnmarshalJSONFrom(StringifyNumbers) allocs = %v, want 0", n)
	}
	if n := testing.AllocsPerRun(50, func() {
		rdr.Reset(rawNull)
		dec.Reset(&rdr)
		if err := decN.UnmarshalJSONFrom(dec); err != nil {
			t.Fatal(err)
		}
	}); n != 0 {
		t.Fatalf("NullDecimal.UnmarshalJSONFrom(null) allocs = %v, want 0", n)
	}
	if n := testing.AllocsPerRun(50, func() {
		rdr.Reset(rawBare)
		dec.Reset(&rdr)
		if err := decN.UnmarshalJSONFrom(dec); err != nil {
			t.Fatal(err)
		}
	}); n != 0 {
		t.Fatalf("NullDecimal.UnmarshalJSONFrom(valid) allocs = %v, want 0", n)
	}

	t.Parallel()

	values := []Decimal{
		MustParse("0"),
		MustParse("0.00"),
		MustParse("-123.450"),
		MustParse("1234567890123456.123456"),
		MustParse("-1234567890123456789012345678.123456"),
		MustParse(strings.Repeat("9", 70) + ".00"),
	}
	for _, v := range values {
		// Default v2: bare JSON number.
		raw, err := jsonv2.Marshal(v)
		if err != nil || string(raw) != v.String() {
			t.Fatalf("jsonv2.Marshal(%v) = (%q, %v)", v, raw, err)
		}
		var back Decimal
		if err := jsonv2.Unmarshal(raw, &back); err != nil || !sameCohort(back, v) {
			t.Fatalf("jsonv2.Unmarshal(%q) = (%v, %v)", raw, back, err)
		}
		// StringifyNumbers(true): quoted JSON string.
		rawStr, err := jsonv2.Marshal(v, jsonv2.StringifyNumbers(true))
		if err != nil || string(rawStr) != `"`+v.String()+`"` {
			t.Fatalf("jsonv2.Marshal(%v, StringifyNumbers) = (%q, %v)", v, rawStr, err)
		}
		var backStr Decimal
		if err := jsonv2.Unmarshal(rawStr, &backStr, jsonv2.StringifyNumbers(true)); err != nil || !sameCohort(backStr, v) {
			t.Fatalf("jsonv2.Unmarshal(%q, StringifyNumbers) = (%v, %v)", rawStr, backStr, err)
		}
		// With StringifyNumbers(true), bare JSON number MUST be refused.
		kept := MustParse("7.5")
		if err := jsonv2.Unmarshal(raw, &kept, jsonv2.StringifyNumbers(true)); !errors.Is(err, ErrConversionSyntax) || !sameCohort(kept, MustParse("7.5")) {
			t.Fatalf("jsonv2.Unmarshal bare under StringifyNumbers = (%v, %v), want ErrConversionSyntax", kept, err)
		}
		// Without StringifyNumbers, quoted JSON string is also accepted.
		var backFromQuoted Decimal
		if err := jsonv2.Unmarshal(rawStr, &backFromQuoted); err != nil || !sameCohort(backFromQuoted, v) {
			t.Fatalf("jsonv2.Unmarshal(%q) = (%v, %v)", rawStr, backFromQuoted, err)
		}
	}

	// Struct fields with `json:",string"` tag in encoding/json/v2.
	type order struct {
		Bare     Decimal     `json:"bare"`
		Str      Decimal     `json:"str,string"`
		NullBare NullDecimal `json:"null_bare"`
		NullStr  NullDecimal `json:"null_str,string"`
		EmptyStr NullDecimal `json:"empty_str,string"`
	}
	in := order{
		Bare:     MustParse("10.50"),
		Str:      MustParse("12345678901234567890.123456"),
		NullBare: NullOf(MustParse("-3.25")),
		NullStr:  NullOf(MustParse("99.990")),
		EmptyStr: NullDecimal{},
	}
	encoded, err := jsonv2.Marshal(in)
	wantJSON := `{"bare":10.50,"str":"12345678901234567890.123456","null_bare":-3.25,"null_str":"99.990","empty_str":null}`
	if err != nil || string(encoded) != wantJSON {
		t.Fatalf("jsonv2.Marshal(order) = (%s, %v), want %s", encoded, err, wantJSON)
	}
	decoded := order{EmptyStr: NullOf(MustParse("1"))}
	if err := jsonv2.Unmarshal(encoded, &decoded); err != nil {
		t.Fatalf("jsonv2.Unmarshal(order): %v", err)
	}
	if !sameCohort(decoded.Bare, in.Bare) || !sameCohort(decoded.Str, in.Str) ||
		!decoded.NullBare.Valid || !sameCohort(decoded.NullBare.Decimal, in.NullBare.Decimal) ||
		!decoded.NullStr.Valid || !sameCohort(decoded.NullStr.Decimal, in.NullStr.Decimal) ||
		decoded.EmptyStr.Valid || !isZeroValue(decoded.EmptyStr.Decimal) {
		t.Fatalf("jsonv2 round-trip order mismatch: %+v", decoded)
	}

	// Bare Decimal refuses null; NullDecimal accepts null; escaped string works.
	kept := MustParse("42.0")
	if err := jsonv2.Unmarshal([]byte("null"), &kept); !errors.Is(err, ErrConversionSyntax) || !sameCohort(kept, MustParse("42.0")) {
		t.Fatalf("jsonv2.Unmarshal(null, &Decimal) = (%v, %v), want ErrConversionSyntax", kept, err)
	}
	var esc Decimal
	if err := jsonv2.Unmarshal([]byte(`"\u0031.25"`), &esc, jsonv2.StringifyNumbers(true)); err != nil || esc.String() != "1.25" {
		t.Fatalf("jsonv2 escaped StringifyNumbers = (%v, %v)", esc, err)
	}
	// Nil receiver checks.
	if err := (*Decimal)(nil).UnmarshalJSONFrom(jsontext.NewDecoder(strings.NewReader("1"))); !errors.Is(err, ErrInvalidOperation) {
		t.Fatalf("nil Decimal.UnmarshalJSONFrom = %v", err)
	}
	if err := (*NullDecimal)(nil).UnmarshalJSONFrom(jsontext.NewDecoder(strings.NewReader("null"))); !errors.Is(err, ErrInvalidOperation) {
		t.Fatalf("nil NullDecimal.UnmarshalJSONFrom = %v", err)
	}
}

func TestQuotedDecimalAndNullQuotedDecimal(t *testing.T) {
	// Zero-alloc check for QuotedDecimal / NullQuotedDecimal under json/v2.
	q := QuotedDecimal{Decimal: MustParse("-12345678901234567890.123456")}
	nqValid := NullQuotedDecimal{Decimal: q.Decimal, Valid: true}
	nqNull := NullQuotedDecimal{}
	var outBuf bytes.Buffer
	outBuf.Grow(128)
	enc := jsontext.NewEncoder(&outBuf)
	for name, fn := range map[string]func() error{
		"QuotedDecimal.MarshalJSONTo":            func() error { return q.MarshalJSONTo(enc) },
		"NullQuotedDecimal(valid).MarshalJSONTo": func() error { return nqValid.MarshalJSONTo(enc) },
		"NullQuotedDecimal(null).MarshalJSONTo":  func() error { return nqNull.MarshalJSONTo(enc) },
	} {
		if n := testing.AllocsPerRun(50, func() {
			outBuf.Reset()
			enc.Reset(&outBuf)
			if err := fn(); err != nil {
				t.Fatal(err)
			}
		}); n != 0 {
			t.Fatalf("%s allocs = %v, want 0", name, n)
		}
	}

	t.Parallel()

	type payload struct {
		Amount QuotedDecimal     `json:"amount"`
		Opt    NullQuotedDecimal `json:"opt"`
		Empty  NullQuotedDecimal `json:"empty"`
	}
	slow := MustParse("-" + strings.Repeat("1234567890", 5) + ".50")
	for _, tc := range []struct {
		name string
		val  Decimal
	}{
		{"money", MustParse("12345.67")},
		{"wide34", MustParse("-1234567890123456789012345678.123456")},
		{"slow", slow},
	} {
		in := payload{
			Amount: QuotedDecimal{Decimal: tc.val},
			Opt:    NullQuotedDecimal{Decimal: tc.val, Valid: true},
			Empty:  NullQuotedDecimal{},
		}
		want := fmt.Sprintf(`{"amount":%q,"opt":%q,"empty":null}`, tc.val.String(), tc.val.String())
		// v1 encoding/json round-trip.
		v1Bytes, err := json.Marshal(in)
		if err != nil || string(v1Bytes) != want {
			t.Fatalf("v1 json.Marshal(%s) = (%s, %v), want %s", tc.name, v1Bytes, err, want)
		}
		v1Back := payload{Empty: NullQuotedDecimal{Decimal: MustParse("1"), Valid: true}}
		if err := json.Unmarshal(v1Bytes, &v1Back); err != nil {
			t.Fatalf("v1 json.Unmarshal(%s): %v", tc.name, err)
		}
		if !sameCohort(v1Back.Amount.Decimal, tc.val) || !v1Back.Opt.Valid || !sameCohort(v1Back.Opt.Decimal, tc.val) || v1Back.Empty.Valid {
			t.Fatalf("v1 round-trip(%s) mismatch: %+v", tc.name, v1Back)
		}
		// v1 accepts bare JSON numbers too.
		bareJSON := fmt.Sprintf(`{"amount":%s,"opt":%s,"empty": null }`, tc.val.String(), tc.val.String())
		var v1Bare payload
		if err := json.Unmarshal([]byte(bareJSON), &v1Bare); err != nil ||
			!sameCohort(v1Bare.Amount.Decimal, tc.val) || !v1Bare.Opt.Valid || !sameCohort(v1Bare.Opt.Decimal, tc.val) || v1Bare.Empty.Valid {
			t.Fatalf("v1 bare unmarshal(%s) = (%+v, %v)", tc.name, v1Bare, err)
		}
		// v2 encoding/json/v2 round-trip.
		v2Bytes, err := jsonv2.Marshal(in)
		if err != nil || string(v2Bytes) != want {
			t.Fatalf("v2 jsonv2.Marshal(%s) = (%s, %v), want %s", tc.name, v2Bytes, err, want)
		}
		v2Back := payload{Empty: NullQuotedDecimal{Decimal: MustParse("1"), Valid: true}}
		if err := jsonv2.Unmarshal(v2Bytes, &v2Back); err != nil {
			t.Fatalf("v2 jsonv2.Unmarshal(%s): %v", tc.name, err)
		}
		if !sameCohort(v2Back.Amount.Decimal, tc.val) || !v2Back.Opt.Valid || !sameCohort(v2Back.Opt.Decimal, tc.val) || v2Back.Empty.Valid {
			t.Fatalf("v2 round-trip(%s) mismatch: %+v", tc.name, v2Back)
		}
	}

	// Atomicity and error cases.
	keptQ := QuotedDecimal{Decimal: MustParse("5.5")}
	if err := keptQ.UnmarshalJSON([]byte("null")); !errors.Is(err, ErrConversionSyntax) || !sameCohort(keptQ.Decimal, MustParse("5.5")) {
		t.Fatalf("QuotedDecimal(null) = (%+v, %v)", keptQ, err)
	}
	keptNQ := NullQuotedDecimal{Decimal: MustParse("5.5"), Valid: true}
	if err := keptNQ.UnmarshalJSON([]byte(`"bad"`)); !errors.Is(err, ErrConversionSyntax) || !keptNQ.Valid || !sameCohort(keptNQ.Decimal, MustParse("5.5")) {
		t.Fatalf("NullQuotedDecimal(bad) = (%+v, %v)", keptNQ, err)
	}
	if err := (*QuotedDecimal)(nil).UnmarshalJSON([]byte(`"1"`)); !errors.Is(err, ErrInvalidOperation) {
		t.Fatalf("nil QuotedDecimal.UnmarshalJSON = %v", err)
	}
	if err := (*NullQuotedDecimal)(nil).UnmarshalJSON([]byte(`null`)); !errors.Is(err, ErrInvalidOperation) {
		t.Fatalf("nil NullQuotedDecimal.UnmarshalJSON = %v", err)
	}
	if err := (*QuotedDecimal)(nil).UnmarshalJSONFrom(jsontext.NewDecoder(strings.NewReader(`"1"`))); !errors.Is(err, ErrInvalidOperation) {
		t.Fatalf("nil QuotedDecimal.UnmarshalJSONFrom = %v", err)
	}
	if err := (*NullQuotedDecimal)(nil).UnmarshalJSONFrom(jsontext.NewDecoder(strings.NewReader(`null`))); !errors.Is(err, ErrInvalidOperation) {
		t.Fatalf("nil NullQuotedDecimal.UnmarshalJSONFrom = %v", err)
	}
}

func BenchmarkJSONv2Inline(b *testing.B) {
	val := MustParse("-1234567890123456789012345678.123456")
	nval := NullOf(val)
	rawBare := []byte("-1234567890123456789012345678.123456")
	rawQuoted := []byte(`"-1234567890123456789012345678.123456"`)

	b.Run("MarshalJSONTo/bare", func(b *testing.B) {
		var buf bytes.Buffer
		buf.Grow(64)
		enc := jsontext.NewEncoder(&buf)
		b.ReportAllocs()
		b.ResetTimer()
		for b.Loop() {
			buf.Reset()
			enc.Reset(&buf)
			if err := val.MarshalJSONTo(enc); err != nil {
				b.Fatal(err)
			}
		}
	})
	b.Run("MarshalJSONTo/string", func(b *testing.B) {
		var buf bytes.Buffer
		buf.Grow(64)
		enc := jsontext.NewEncoder(&buf)
		opts := jsonv2.StringifyNumbers(true)
		b.ReportAllocs()
		b.ResetTimer()
		for b.Loop() {
			buf.Reset()
			enc.Reset(&buf, opts)
			if err := val.MarshalJSONTo(enc); err != nil {
				b.Fatal(err)
			}
		}
	})
	b.Run("UnmarshalJSONFrom/bare-34d", func(b *testing.B) {
		var rdr bytes.Reader
		dec := jsontext.NewDecoder(&rdr)
		var d Decimal
		b.ReportAllocs()
		b.ResetTimer()
		for b.Loop() {
			rdr.Reset(rawBare)
			dec.Reset(&rdr)
			if err := d.UnmarshalJSONFrom(dec); err != nil {
				b.Fatal(err)
			}
		}
	})
	b.Run("UnmarshalJSONFrom/string-34d", func(b *testing.B) {
		var rdr bytes.Reader
		dec := jsontext.NewDecoder(&rdr)
		opts := jsonv2.StringifyNumbers(true)
		var d Decimal
		b.ReportAllocs()
		b.ResetTimer()
		for b.Loop() {
			rdr.Reset(rawQuoted)
			dec.Reset(&rdr, opts)
			if err := d.UnmarshalJSONFrom(dec); err != nil {
				b.Fatal(err)
			}
		}
	})
	b.Run("NullDecimal/MarshalJSONTo/valid", func(b *testing.B) {
		var buf bytes.Buffer
		buf.Grow(64)
		enc := jsontext.NewEncoder(&buf)
		b.ReportAllocs()
		b.ResetTimer()
		for b.Loop() {
			buf.Reset()
			enc.Reset(&buf)
			if err := nval.MarshalJSONTo(enc); err != nil {
				b.Fatal(err)
			}
		}
	})
	b.Run("NullDecimal/MarshalJSONTo/null", func(b *testing.B) {
		var buf bytes.Buffer
		buf.Grow(64)
		enc := jsontext.NewEncoder(&buf)
		var null NullDecimal
		b.ReportAllocs()
		b.ResetTimer()
		for b.Loop() {
			buf.Reset()
			enc.Reset(&buf)
			if err := null.MarshalJSONTo(enc); err != nil {
				b.Fatal(err)
			}
		}
	})
}

func TestJSONInlineWideOverwriteSlowAndFraming(t *testing.T) {
	t.Parallel()

	slowVal := MustParse("-" + strings.Repeat("1234567890", 6) + ".50")
	if slowVal.slow == nil {
		t.Fatal("expected slow-band Decimal fixture")
	}

	wideTokens := []string{
		"1234567890123456.123456",
		"-1234567890123456.123456",
		"1234567890123456789012345678.123456",
		"-1234567890123456789012345678.123456",
		"1234567890123456789012345678901234",
		"-12345678901234567890123456789012345678",
		"123456789012345678901234567890123.12345",
		"123456789012345678901234567.1234",
		"123456789012345678901234567890.1234567",
		" 1234567890123456789012345678.123456 ",
		`"1234567890123456789012345678.123456"`,
		`"-1234567890123456789012345678901234"`,
	}
	for _, tok := range wideTokens {
		want, err := parseJSONGeneral([]byte(tok), textLimits{}, "UnmarshalJSON")
		if err != nil {
			t.Fatalf("parseJSONGeneral(%s): %v", tok, err)
		}
		// Overwrite a populated slow-band Decimal via UnmarshalJSON.
		d := slowVal
		if err := d.UnmarshalJSON([]byte(tok)); err != nil {
			t.Fatalf("UnmarshalJSON(%s): %v", tok, err)
		}
		if d.slow != nil || !sameCohort(d, want) {
			t.Fatalf("UnmarshalJSON(%s) onto slow receiver = (%s, slow=%v), want (%s, slow=nil)", tok, d, d.slow != nil, want)
		}
		// Overwrite a populated slow-band NullDecimal via UnmarshalJSON.
		nd := NullOf(slowVal)
		if err := nd.UnmarshalJSON([]byte(tok)); err != nil {
			t.Fatalf("NullDecimal.UnmarshalJSON(%s): %v", tok, err)
		}
		if !nd.Valid || nd.Decimal.slow != nil || !sameCohort(nd.Decimal, want) {
			t.Fatalf("NullDecimal.UnmarshalJSON(%s) = (%+v), want valid %s", tok, nd, want)
		}
		// Overwrite a populated slow-band Decimal via UnmarshalJSONFrom.
		d2 := slowVal
		dec := jsontext.NewDecoder(strings.NewReader(tok))
		if err := d2.UnmarshalJSONFrom(dec); err != nil {
			t.Fatalf("UnmarshalJSONFrom(%s): %v", tok, err)
		}
		if d2.slow != nil || !sameCohort(d2, want) {
			t.Fatalf("UnmarshalJSONFrom(%s) onto slow receiver = (%s, slow=%v), want (%s, slow=nil)", tok, d2, d2.slow != nil, want)
		}
	}

	// Leading-zero, plus-sign, trailing-dot, and framing rejections must match
	// parseJSONGeneral and leave a slow receiver untouched.
	invalidWide := []string{
		"0123456789012345.123456",
		"-0123456789012345678901234567.123456",
		"0123456789012345678901234567890123",
		"+1234567890123456789012345678.123456",
		"1234567890123456789012345678.",
		".1234567890123456789012345678",
		"1234567890123456789012345678.123456.",
		"1234567890123456789012345678..123456",
		"0.12345678901234567890.123456",
		"null",
		"",
		" ",
		"\t1234567890123456789012345678.123456x",
	}
	for _, tok := range invalidWide {
		if _, err := parseJSONGeneral([]byte(tok), textLimits{}, "UnmarshalJSON"); err == nil {
			t.Fatalf("parseJSONGeneral(%q) unexpectedly succeeded", tok)
		}
		d := slowVal
		if err := d.UnmarshalJSON([]byte(tok)); !errors.Is(err, ErrConversionSyntax) {
			t.Fatalf("UnmarshalJSON(%q) err = %v, want ErrConversionSyntax", tok, err)
		}
		if d.slow == nil || !sameCohort(d, slowVal) {
			t.Fatalf("UnmarshalJSON(%q) mutated slow receiver on error", tok)
		}
	}

	// Verify framing parity across all single-byte leading/trailing ASCII values.
	for b := range 128 {
		for _, tok := range [][]byte{
			append([]byte{byte(b)}, []byte("123456789012345678901234567.123456")...),
			append([]byte("123456789012345678901234567.123456"), byte(b)),
		} {
			want, werr := parseJSONGeneral(tok, textLimits{}, "UnmarshalJSON")
			var got Decimal
			gerr := got.UnmarshalJSON(tok)
			if (gerr == nil) != (werr == nil) {
				t.Fatalf("UnmarshalJSON(%q): err=%v, parseJSONGeneral err=%v", tok, gerr, werr)
			}
			if werr == nil && !sameCohort(got, want) {
				t.Fatalf("UnmarshalJSON(%q) = %s, want %s", tok, got, want)
			}
		}
	}
}
