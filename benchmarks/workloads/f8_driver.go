// SPDX-License-Identifier: Apache-2.0

package workloads

import (
	"database/sql"
	"database/sql/driver"
	"errors"
	"fmt"
	"io"
	"math/big"
	"strings"
	"sync"
	"testing"

	decimal "github.com/0xCarbon/decimal"
	"github.com/0xCarbon/decimal/core/fixed"
)

// F8DriverName is the registered database/sql driver name for the F8 fake driver.
const F8DriverName = "decimal-f8"

type f8Driver struct{}

// RegisterF8 registers the in-tree stdlib-only fake database/sql driver once.
var RegisterF8 = sync.OnceFunc(func() { sql.Register(F8DriverName, f8Driver{}) })

func (f8Driver) Open(string) (driver.Conn, error) { return f8Conn{}, nil }

type f8Conn struct{}

func (f8Conn) Prepare(string) (driver.Stmt, error) { return f8Stmt{}, nil }
func (f8Conn) Close() error                        { return nil }
func (f8Conn) Begin() (driver.Tx, error)           { return nil, errors.New("f8: no transactions") }
func (f8Conn) CheckNamedValue(nv *driver.NamedValue) error {
	if _, ok := nv.Value.(interface {
		Decompose([]byte) (byte, bool, []byte, int32)
	}); ok {
		return nil
	}
	return driver.ErrSkip
}

type f8Stmt struct{}

func (f8Stmt) Close() error  { return nil }
func (f8Stmt) NumInput() int { return -1 }
func (f8Stmt) Exec([]driver.Value) (driver.Result, error) {
	return driver.RowsAffected(0), nil
}
func (f8Stmt) Query(args []driver.Value) (driver.Rows, error) {
	row := make([]driver.Value, len(args))
	for i, v := range args {
		if s, ok := v.(string); ok {
			v = []byte(s)
		}
		row[i] = v
	}
	return &f8Rows{row: row}, nil
}

type f8Rows struct {
	row  []driver.Value
	done bool
}

func (r *f8Rows) Columns() []string { return []string{"v"} }
func (r *f8Rows) Close() error      { return nil }
func (r *f8Rows) Next(dest []driver.Value) error {
	if r.done {
		return io.EOF
	}
	r.done = true
	copy(dest, r.row)
	return nil
}

// OpenF8 opens an in-memory connection to the fake F8 database/sql driver.
func OpenF8(tb testing.TB) *sql.DB {
	tb.Helper()
	RegisterF8()
	db, err := sql.Open(F8DriverName, "")
	if err != nil {
		tb.Fatal(err)
	}
	db.SetMaxIdleConns(1)
	return db
}

// F8Oracle is the library-independent canonical form of a fixed-point corpus entry.
type F8Oracle struct {
	Text        string
	Negative    bool
	Coefficient *big.Int
	Exponent    int32
}

// NewF8Oracle derives the canonical oracle for a fixed-point literal.
func NewF8Oracle(entry string) F8Oracle {
	negative := strings.HasPrefix(entry, "-")
	body := strings.TrimPrefix(entry, "-")
	integral, fraction, _ := strings.Cut(body, ".")
	coefficient, ok := new(big.Int).SetString(integral+fraction, 10)
	if !ok {
		panic("f8 corpus entry " + entry)
	}
	negative = negative && coefficient.Sign() != 0
	digits := coefficient.String()
	if len(digits) <= len(fraction) {
		digits = strings.Repeat("0", len(fraction)-len(digits)+1) + digits
	}
	text := digits
	if len(fraction) > 0 {
		text = digits[:len(digits)-len(fraction)] + "." + digits[len(digits)-len(fraction):]
	}
	if negative {
		text = "-" + text
	}
	return F8Oracle{Text: text, Negative: negative, Coefficient: coefficient, Exponent: -int32(len(fraction))}
}

// F8Captured records a decompose value as it arrives back from the driver.
type F8Captured struct {
	Form        byte
	Negative    bool
	Coefficient []byte
	Exponent    int32
}

// Scan implements sql.Scanner for capturing a decompose value.
func (c *F8Captured) Scan(src any) error {
	s, ok := src.(interface {
		Decompose([]byte) (byte, bool, []byte, int32)
	})
	if !ok {
		return fmt.Errorf("f8: %T is not a decompose value", src)
	}
	c.Form, c.Negative, c.Coefficient, c.Exponent = s.Decompose(nil)
	return nil
}

// F8Corpus returns the F4 fixed2dp values, their oracles and the NULL pattern.
func F8Corpus() ([]decimal.Decimal, []F8Oracle, []bool) {
	entries := F4FormatInputs()["fixed2dp"]
	values := make([]decimal.Decimal, len(entries))
	oracles := make([]F8Oracle, len(entries))
	for i, entry := range entries {
		values[i] = decimal.MustParse(entry)
		oracles[i] = NewF8Oracle(entry)
	}
	return values, oracles, F8NullPattern(len(entries))
}

// F8Accuracy runs one variant's round trip over the corpus against the
// independent oracle and returns got/want strings for the matched-accuracy check.
func F8Accuracy(tb testing.TB, db *sql.DB, variant string) (got, want []string) {
	tb.Helper()
	values, oracles, valid := F8Corpus()
	for i, v := range values {
		o := oracles[i]
		switch variant {
		case "valuer-scan":
			var wire []byte
			if err := db.QueryRow("echo", v).Scan(&wire); err != nil {
				tb.Fatal(err)
			}
			var out decimal.Decimal
			if err := db.QueryRow("echo", v).Scan(&out); err != nil {
				tb.Fatal(err)
			}
			got = append(got, string(wire)+" "+out.String())
			want = append(want, o.Text+" "+o.Text)
		case "sqldecimal-compose":
			sqlVal := decimal.SQLDecimal{Decimal: v}
			var wire F8Captured
			if err := db.QueryRow("echo", &sqlVal).Scan(&wire); err != nil {
				tb.Fatal(err)
			}
			var out decimal.Decimal
			if err := db.QueryRow("echo", &sqlVal).Scan(&out); err != nil {
				tb.Fatal(err)
			}
			got = append(got, fmt.Sprintf("%d %t %x %d %s", wire.Form, wire.Negative, new(big.Int).SetBytes(wire.Coefficient), wire.Exponent, out.String()))
			want = append(want, fmt.Sprintf("0 %t %x %d %s", o.Negative, o.Coefficient, o.Exponent, o.Text))
		case "null-roundtrip":
			arg := decimal.NullDecimal{Decimal: v, Valid: valid[i]}
			var out decimal.NullDecimal
			if err := db.QueryRow("echo", arg).Scan(&out); err != nil {
				tb.Fatal(err)
			}
			got = append(got, fmt.Sprintf("%t %s", out.Valid, out.Decimal.String()))
			if valid[i] {
				want = append(want, "true "+o.Text)
			} else {
				want = append(want, "false 0")
			}
		case "fixed64-valuer-scan":
			fv, ok := decimal.ToFixed64(v)
			if !ok {
				tb.Fatalf("f8: %v does not fit fixed.Dec64", v)
			}
			var wire []byte
			if err := db.QueryRow("echo", fv).Scan(&wire); err != nil {
				tb.Fatal(err)
			}
			var out fixed.Dec64
			if err := db.QueryRow("echo", fv).Scan(&out); err != nil {
				tb.Fatal(err)
			}
			got = append(got, string(wire)+" "+out.String())
			want = append(want, o.Text+" "+o.Text)
		case "fixed64-null-roundtrip":
			fv, ok := decimal.ToFixed64(v)
			if !ok {
				tb.Fatalf("f8: %v does not fit fixed.Dec64", v)
			}
			arg := fixed.NullDec64{Dec64: fv, Valid: valid[i]}
			var out fixed.NullDec64
			if err := db.QueryRow("echo", arg).Scan(&out); err != nil {
				tb.Fatal(err)
			}
			got = append(got, fmt.Sprintf("%t %s", out.Valid, out.Dec64.String()))
			if valid[i] {
				want = append(want, "true "+o.Text)
			} else {
				want = append(want, "false 0")
			}
		case "fixed128-valuer-scan":
			fv, ok := decimal.ToFixed128(v)
			if !ok {
				tb.Fatalf("f8: %v does not fit fixed.Dec128", v)
			}
			var wire []byte
			if err := db.QueryRow("echo", fv).Scan(&wire); err != nil {
				tb.Fatal(err)
			}
			var out fixed.Dec128
			if err := db.QueryRow("echo", fv).Scan(&out); err != nil {
				tb.Fatal(err)
			}
			got = append(got, string(wire)+" "+out.String())
			want = append(want, o.Text+" "+o.Text)
		case "fixed128-null-roundtrip":
			fv, ok := decimal.ToFixed128(v)
			if !ok {
				tb.Fatalf("f8: %v does not fit fixed.Dec128", v)
			}
			arg := fixed.NullDec128{Dec128: fv, Valid: valid[i]}
			var out fixed.NullDec128
			if err := db.QueryRow("echo", arg).Scan(&out); err != nil {
				tb.Fatal(err)
			}
			got = append(got, fmt.Sprintf("%t %s", out.Valid, out.Dec128.String()))
			if valid[i] {
				want = append(want, "true "+o.Text)
			} else {
				want = append(want, "false 0")
			}
		default:
			tb.Fatalf("f8: unknown variant %s", variant)
		}
	}
	return got, want
}
