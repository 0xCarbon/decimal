// SPDX-License-Identifier: Apache-2.0

package workloads

import (
	"fmt"
	"io"
	"math/big"
	"runtime"
	"strconv"
	"strings"
	"testing"

	decimal "github.com/0xCarbon/decimal"
	"github.com/0xCarbon/decimal/core/fixed"
)

// ------------------------------------------------------------------ F9 Transcendentals

// F9Context returns the decimal.Context for one F9 precision (16, 34, 100, 300).
func F9Context(prec uint32) decimal.Context {
	switch prec {
	case 16:
		return decimal.Decimal64()
	case 34:
		return decimal.Decimal128()
	default:
		return decimal.MustNewContext(decimal.ContextConfig{
			Precision: prec,
			Rounding:  decimal.TiesToEven,
		})
	}
}

func evalDecimalF9(op string, a, b decimal.Decimal, n int32, ctx decimal.Context) (decimal.Decimal, error) {
	var d decimal.Decimal
	var err error
	switch op {
	case "exp":
		d, _, err = ctx.Exp(a)
	case "ln":
		d, _, err = ctx.Ln(a)
	case "log10":
		d, _, err = ctx.Log10(a)
	case "pow":
		d, _, err = ctx.Pow(a, n)
	case "powdec":
		d, _, err = ctx.PowDecimal(a, b)
	case "sin":
		d, _, err = ctx.Sin(a)
	case "cos":
		d, _, err = ctx.Cos(a)
	case "tan":
		d, _, err = ctx.Tan(a)
	case "asin":
		d, _, err = ctx.Asin(a)
	case "acos":
		d, _, err = ctx.Acos(a)
	case "atan":
		d, _, err = ctx.Atan(a)
	case "atan2":
		d, _, err = ctx.Atan2(a, b)
	case "sinh":
		d, _, err = ctx.Sinh(a)
	case "cosh":
		d, _, err = ctx.Cosh(a)
	case "tanh":
		d, _, err = ctx.Tanh(a)
	case "asinh":
		d, _, err = ctx.Asinh(a)
	case "acosh":
		d, _, err = ctx.Acosh(a)
	case "atanh":
		d, _, err = ctx.Atanh(a)
	case "sqrt":
		d, _, err = ctx.Sqrt(a)
	default:
		return decimal.Decimal{}, fmt.Errorf("unknown F9 op %q", op)
	}
	return d, err
}

// VerifyDecimalF9Row checks one (op, prec) combination against the independent
// 1400-bit math/big.Float oracle with exact correct rounding (0.5 ULP).
func VerifyDecimalF9Row(op string, prec uint32) error {
	ctx := F9Context(prec)
	switch op {
	case "pow":
		inputs := F9PowIntInputs()
		for i, in := range inputs {
			a := decimal.MustParse(in.Base)
			got, err := evalDecimalF9(op, a, decimal.Decimal{}, in.Exp, ctx)
			if err != nil {
				return fmt.Errorf("%s p=%d entry %d: %w", op, prec, i, err)
			}
			oracle := F9OracleValue(op, in.Base, strconv.FormatInt(int64(in.Exp), 10))
			if err := CheckF9Exact(got.String(), oracle, int(prec)); err != nil {
				return fmt.Errorf("%s p=%d entry %d (%s^%d): %w", op, prec, i, in.Base, in.Exp, err)
			}
		}
	case "powdec":
		inputs := F9PowDecInputs()
		for i, in := range inputs {
			a, b := decimal.MustParse(in.A), decimal.MustParse(in.B)
			got, err := evalDecimalF9(op, a, b, 0, ctx)
			if err != nil {
				return fmt.Errorf("%s p=%d entry %d: %w", op, prec, i, err)
			}
			oracle := F9OracleValue(op, in.A, in.B)
			if err := CheckF9Exact(got.String(), oracle, int(prec)); err != nil {
				return fmt.Errorf("%s p=%d entry %d (%s^%s): %w", op, prec, i, in.A, in.B, err)
			}
		}
	case "atan2":
		inputs := F9Atan2Inputs()
		for i, in := range inputs {
			a, b := decimal.MustParse(in.A), decimal.MustParse(in.B)
			got, err := evalDecimalF9(op, a, b, 0, ctx)
			if err != nil {
				return fmt.Errorf("%s p=%d entry %d: %w", op, prec, i, err)
			}
			oracle := F9OracleValue(op, in.A, in.B)
			if err := CheckF9Exact(got.String(), oracle, int(prec)); err != nil {
				return fmt.Errorf("%s p=%d entry %d atan2(%s,%s): %w", op, prec, i, in.A, in.B, err)
			}
		}
	default:
		inputs := F9UnaryInputs(op)
		for i, s := range inputs {
			a := decimal.MustParse(s)
			got, err := evalDecimalF9(op, a, decimal.Decimal{}, 0, ctx)
			if err != nil {
				return fmt.Errorf("%s p=%d entry %d: %w", op, prec, i, err)
			}
			oracle := F9OracleValue(op, s, "")
			if err := CheckF9Exact(got.String(), oracle, int(prec)); err != nil {
				return fmt.Errorf("%s p=%d entry %d (%s): %w", op, prec, i, s, err)
			}
		}
	}
	return nil
}

// BenchDecimalF9Transcendentals benchmarks all 19 transcendental/algebraic ops
// across p=16, 34, 100, 300 with exact oracle preconditions.
func BenchDecimalF9Transcendentals(b *testing.B) {
	for _, op := range F9Ops {
		for _, prec := range F9Precisions {
			variant := op + "-p" + strconv.FormatUint(uint64(prec), 10)
			ctx := F9Context(prec)
			b.Run("decimal/"+variant, func(b *testing.B) {
				if err := VerifyDecimalF9Row(op, prec); err != nil {
					b.Fatalf("%s: %v (timing void)", variant, err)
				}
				switch op {
				case "pow":
					raw := F9PowIntInputs()
					bases := make([]decimal.Decimal, len(raw))
					exps := make([]int32, len(raw))
					for i, in := range raw {
						bases[i], exps[i] = decimal.MustParse(in.Base), in.Exp
					}
					b.ReportAllocs()
					b.ResetTimer()
					i := 0
					for b.Loop() {
						var err error
						SinkDecimal, _, err = ctx.Pow(bases[i], exps[i])
						if err != nil {
							b.Fatal(err)
						}
						if i++; i == len(bases) {
							i = 0
						}
					}
				case "powdec":
					raw := F9PowDecInputs()
					as, bs := make([]decimal.Decimal, len(raw)), make([]decimal.Decimal, len(raw))
					for i, in := range raw {
						as[i], bs[i] = decimal.MustParse(in.A), decimal.MustParse(in.B)
					}
					b.ReportAllocs()
					b.ResetTimer()
					i := 0
					for b.Loop() {
						var err error
						SinkDecimal, _, err = ctx.PowDecimal(as[i], bs[i])
						if err != nil {
							b.Fatal(err)
						}
						if i++; i == len(as) {
							i = 0
						}
					}
				case "atan2":
					raw := F9Atan2Inputs()
					ys, xs := make([]decimal.Decimal, len(raw)), make([]decimal.Decimal, len(raw))
					for i, in := range raw {
						ys[i], xs[i] = decimal.MustParse(in.A), decimal.MustParse(in.B)
					}
					b.ReportAllocs()
					b.ResetTimer()
					i := 0
					for b.Loop() {
						var err error
						SinkDecimal, _, err = ctx.Atan2(ys[i], xs[i])
						if err != nil {
							b.Fatal(err)
						}
						if i++; i == len(ys) {
							i = 0
						}
					}
				default:
					raw := F9UnaryInputs(op)
					xs := make([]decimal.Decimal, len(raw))
					for i, s := range raw {
						xs[i] = decimal.MustParse(s)
					}
					b.ReportAllocs()
					b.ResetTimer()
					i := 0
					for b.Loop() {
						var err error
						SinkDecimal, err = evalDecimalF9(op, xs[i], decimal.Decimal{}, 0, ctx)
						if err != nil {
							b.Fatal(err)
						}
						if i++; i == len(xs) {
							i = 0
						}
					}
				}
			})
		}
	}
}

// ------------------------------------------------------------------ F10 Wide Arithmetic

// F10Row describes one F10 wide-arithmetic benchmark row.
type F10Row struct {
	Variant string
	Check   func() error
	Bench   func(b *testing.B)
}

// DecimalF10Rows constructs all F10 decimal rows with math/big accuracy checks.
func DecimalF10Rows() []F10Row {
	var rows []F10Row

	// 1. Context.Div at p=16, 34, 100
	for _, prec := range []uint32{16, 34, 100} {
		p := int(prec)
		ctx := F9Context(prec)
		pairs := F10DivPairs(p)
		xs := make([]decimal.Decimal, len(pairs))
		ys := make([]decimal.Decimal, len(pairs))
		for i, pair := range pairs {
			xs[i], ys[i] = decimal.MustParse(pair[0]), decimal.MustParse(pair[1])
		}
		rows = append(rows, F10Row{
			Variant: "div-p" + strconv.Itoa(p),
			Check: func() error {
				return EachIndex(len(pairs), func(i int) error {
					got, _, err := ctx.Div(xs[i], ys[i])
					if err != nil {
						return err
					}
					q := new(big.Rat).Quo(MustRat(pairs[i][0]), MustRat(pairs[i][1]))
					neg, coeff, exp, _ := RoundRatToPrecision(q, p)
					return SameCohort(got, neg, coeff, exp)
				})
			},
			Bench: func(b *testing.B) {
				i := 0
				for b.Loop() {
					var err error
					SinkDecimal, _, err = ctx.Div(xs[i], ys[i])
					if err != nil {
						b.Fatal(err)
					}
					if i++; i == len(xs) {
						i = 0
					}
				}
			},
		})
	}

	// 2. QuoRem (Quo + Rem) at d128 and wide
	for _, tc := range []struct {
		variant string
		wide    bool
	}{{"quorem-d128", false}, {"quorem-wide", true}} {
		pairs := F10QuoRemPairs(tc.wide)
		xs, ys := make([]decimal.Decimal, len(pairs)), make([]decimal.Decimal, len(pairs))
		for i, pair := range pairs {
			xs[i], ys[i] = decimal.MustParse(pair[0]), decimal.MustParse(pair[1])
		}
		rows = append(rows, F10Row{
			Variant: tc.variant,
			Check: func() error {
				return EachIndex(len(pairs), func(i int) error {
					q, err := xs[i].Quo(ys[i])
					if err != nil {
						return err
					}
					r, err := xs[i].Rem(ys[i])
					if err != nil {
						return err
					}
					xr, yr := MustRat(pairs[i][0]), MustRat(pairs[i][1])
					div := new(big.Rat).Quo(xr, yr)
					wantQ := new(big.Int).Quo(div.Num(), div.Denom())
					wantR := new(big.Rat).Sub(xr, new(big.Rat).Mul(new(big.Rat).SetInt(wantQ), yr))
					if err := SameValue(q.String(), new(big.Rat).SetInt(wantQ)); err != nil {
						return fmt.Errorf("quo: %w", err)
					}
					if err := SameValue(r.String(), wantR); err != nil {
						return fmt.Errorf("rem: %w", err)
					}
					return nil
				})
			},
			Bench: func(b *testing.B) {
				i := 0
				for b.Loop() {
					q, err := xs[i].Quo(ys[i])
					if err != nil {
						b.Fatal(err)
					}
					r, err := xs[i].Rem(ys[i])
					if err != nil {
						b.Fatal(err)
					}
					SinkDecimal = q
					SinkDecimal = r
					if i++; i == len(xs) {
						i = 0
					}
				}
			},
		})
	}

	// 3. ContextAddGap (1E+40 + 0, 1.5 + 0E-40)
	d128 := decimal.Decimal128()
	for _, tc := range []struct {
		variant string
		xs, ys  string
		xc, yc  int64
		xe, ye  int64
	}{
		{"addgap-zero-above", "1E+40", "0", 1, 0, 40, 0},
		{"addgap-zero-below", "1.5", "0E-40", 15, 0, -1, -40},
	} {
		x, y := decimal.MustParse(tc.xs), decimal.MustParse(tc.ys)
		rows = append(rows, F10Row{
			Variant: tc.variant,
			Check: func() error {
				got, cond, err := d128.Add(x, y)
				if err != nil {
					return err
				}
				digits, exp, wantCond := ContextAddOracle(big.NewInt(tc.xc), big.NewInt(tc.yc), tc.xe, tc.ye, 34)
				wantCoeff, _ := new(big.Int).SetString(digits, 10)
				if err := SameCohort(got, false, wantCoeff, exp); err != nil {
					return err
				}
				if cond != wantCond {
					return fmt.Errorf("conditions %v, oracle %v", cond, wantCond)
				}
				return nil
			},
			Bench: func(b *testing.B) {
				for b.Loop() {
					var err error
					SinkDecimal, _, err = d128.Add(x, y)
					if err != nil {
						b.Fatal(err)
					}
				}
			},
		})
	}

	// 4. Context.Mul at 200d (control) and 1500d (>128 base-10^9 limbs cliff)
	for _, digits := range []int{200, 1500} {
		xs, ys := F10MulContextPair(digits)
		x, y := decimal.MustParse(xs), decimal.MustParse(ys)
		rows = append(rows, F10Row{
			Variant: "mulctx-" + strconv.Itoa(digits) + "d",
			Check: func() error {
				got, _, err := d128.Mul(x, y)
				if err != nil {
					return err
				}
				prod := new(big.Rat).Mul(MustRat(xs), MustRat(ys))
				neg, coeff, exp, _ := RoundRatToPrecision(prod, 34)
				return SameCohort(got, neg, coeff, exp)
			},
			Bench: func(b *testing.B) {
				for b.Loop() {
					var err error
					SinkDecimal, _, err = d128.Mul(x, y)
					if err != nil {
						b.Fatal(err)
					}
				}
			},
		})
	}

	// 5. FromBigInt / BigInt at 500d and 5000d
	for _, digits := range []int{500, 5000} {
		strs := F10BigIntStrings(digits)
		bigs := make([]*big.Int, len(strs))
		decs := make([]decimal.Decimal, len(strs))
		for i, s := range strs {
			bigs[i], _ = new(big.Int).SetString(s, 10)
			decs[i] = decimal.MustParse(s)
		}
		rows = append(rows,
			F10Row{
				Variant: "frombigint-" + strconv.Itoa(digits) + "d",
				Check: func() error {
					return EachIndex(len(bigs), func(i int) error {
						got, err := decimal.FromBigInt(bigs[i])
						if err != nil {
							return err
						}
						return SameCohort(got, bigs[i].Sign() < 0, new(big.Int).Abs(bigs[i]), 0)
					})
				},
				Bench: func(b *testing.B) {
					i := 0
					for b.Loop() {
						var err error
						SinkDecimal, err = decimal.FromBigInt(bigs[i])
						if err != nil {
							b.Fatal(err)
						}
						if i++; i == len(bigs) {
							i = 0
						}
					}
				},
			},
			F10Row{
				Variant: "bigint-" + strconv.Itoa(digits) + "d",
				Check: func() error {
					return EachIndex(len(decs), func(i int) error {
						got, err := decs[i].BigInt(nil)
						if err != nil {
							return err
						}
						if got.Cmp(bigs[i]) != 0 {
							return fmt.Errorf("BigInt mismatch")
						}
						return nil
					})
				},
				Bench: func(b *testing.B) {
					i := 0
					for b.Loop() {
						var err error
						SinkBigInt, err = decs[i].BigInt(nil)
						if err != nil {
							b.Fatal(err)
						}
						if i++; i == len(decs) {
							i = 0
						}
					}
				},
			},
		)
	}

	// 6. FromRat / Rat at Decimal128 width
	ratStrs := F10RatInputs()
	rats := make([]*big.Rat, len(ratStrs))
	ratDecs := make([]decimal.Decimal, len(ratStrs))
	for i, s := range ratStrs {
		rats[i] = MustRat(s)
		ratDecs[i] = decimal.MustParse(s)
	}
	rows = append(rows,
		F10Row{
			Variant: "fromrat-d128",
			Check: func() error {
				return EachIndex(len(rats), func(i int) error {
					got, err := decimal.FromRat(rats[i])
					if err != nil {
						return err
					}
					return SameValue(got.String(), rats[i])
				})
			},
			Bench: func(b *testing.B) {
				i := 0
				for b.Loop() {
					var err error
					SinkDecimal, err = decimal.FromRat(rats[i])
					if err != nil {
						b.Fatal(err)
					}
					if i++; i == len(rats) {
						i = 0
					}
				}
			},
		},
		F10Row{
			Variant: "rat-d128",
			Check: func() error {
				return EachIndex(len(ratDecs), func(i int) error {
					got, err := ratDecs[i].Rat(nil)
					if err != nil {
						return err
					}
					if got.Cmp(rats[i]) != 0 {
						return fmt.Errorf("got %s, want %s", got.RatString(), rats[i].RatString())
					}
					return nil
				})
			},
			Bench: func(b *testing.B) {
				i := 0
				for b.Loop() {
					var err error
					SinkBigRat, err = ratDecs[i].Rat(nil)
					if err != nil {
						b.Fatal(err)
					}
					if i++; i == len(ratDecs) {
						i = 0
					}
				}
			},
		},
	)

	return rows
}

// BenchDecimalF10WideArith benchmarks all F10 wide arithmetic rows with oracle checks.
func BenchDecimalF10WideArith(b *testing.B) {
	for _, row := range DecimalF10Rows() {
		b.Run("decimal/"+row.Variant, func(b *testing.B) {
			if err := row.Check(); err != nil {
				b.Fatalf("%s: %v (timing void)", row.Variant, err)
			}
			b.ReportAllocs()
			b.ResetTimer()
			row.Bench(b)
		})
	}
}

// ------------------------------------------------------------------ F11 I/O & SIMD

// F11Row describes one F11 I/O & SIMD benchmark row.
type F11Row struct {
	Variant string
	Bytes   int64 // >0 calls b.SetBytes
	Check   func() error
	Bench   func(b *testing.B)
}

// DecimalF11Rows constructs all F11 decimal rows with math/big accuracy checks.
func DecimalF11Rows() []F11Row {
	var rows []F11Row

	// 1. 20–38 digit inline Parse, UnmarshalJSON, Scan (22d and 34d)
	type inlineCorpus struct {
		tag    string
		corpus []string
		raw    [][]byte
	}
	inlines := make([]inlineCorpus, 0, 2)
	for _, digits := range []int{22, 34} {
		corpus := F11InlineDigitsCorpus(digits)
		raw := make([][]byte, len(corpus))
		for i, s := range corpus {
			raw[i] = []byte(s)
		}
		inlines = append(inlines, inlineCorpus{tag: strconv.Itoa(digits) + "d", corpus: corpus, raw: raw})
	}
	for _, ic := range inlines {
		rows = append(rows, F11Row{
			Variant: "parse-" + ic.tag,
			Check: func() error {
				return EachIndex(len(ic.corpus), func(i int) error {
					d, err := decimal.Parse(ic.corpus[i])
					if err != nil {
						return err
					}
					if d.String() != ic.corpus[i] {
						return fmt.Errorf("got %q, want %q", d.String(), ic.corpus[i])
					}
					return SameValue(d.String(), MustRat(ic.corpus[i]))
				})
			},
			Bench: func(b *testing.B) {
				i := 0
				for b.Loop() {
					var err error
					SinkDecimal, err = decimal.Parse(ic.corpus[i])
					if err != nil {
						b.Fatal(err)
					}
					if i++; i == len(ic.corpus) {
						i = 0
					}
				}
			},
		})
	}
	for _, ic := range inlines {
		rows = append(rows, F11Row{
			Variant: "unmarshaljson-" + ic.tag,
			Check: func() error {
				return EachIndex(len(ic.raw), func(i int) error {
					var d decimal.Decimal
					if err := d.UnmarshalJSON(ic.raw[i]); err != nil {
						return err
					}
					if d.String() != ic.corpus[i] {
						return fmt.Errorf("got %q, want %q", d.String(), ic.corpus[i])
					}
					return SameValue(d.String(), MustRat(ic.corpus[i]))
				})
			},
			Bench: func(b *testing.B) {
				i := 0
				for b.Loop() {
					var d decimal.Decimal
					if err := d.UnmarshalJSON(ic.raw[i]); err != nil {
						b.Fatal(err)
					}
					SinkDecimal = d
					if i++; i == len(ic.raw) {
						i = 0
					}
				}
			},
		})
	}
	for _, ic := range inlines {
		rows = append(rows, F11Row{
			Variant: "scan-" + ic.tag,
			Check: func() error {
				return EachIndex(len(ic.raw), func(i int) error {
					var d decimal.Decimal
					if err := d.Scan(ic.raw[i]); err != nil {
						return err
					}
					if d.String() != ic.corpus[i] {
						return fmt.Errorf("got %q, want %q", d.String(), ic.corpus[i])
					}
					return SameValue(d.String(), MustRat(ic.corpus[i]))
				})
			},
			Bench: func(b *testing.B) {
				i := 0
				for b.Loop() {
					var d decimal.Decimal
					if err := d.Scan(ic.raw[i]); err != nil {
						b.Fatal(err)
					}
					SinkDecimal = d
					if i++; i == len(ic.raw) {
						i = 0
					}
				}
			},
		})
	}

	// 2. AppendText at $1M+ (e=-2), e=-4, e=-6, e=-8
	for _, scaleVar := range []string{"1m-e2", "e4", "e6", "e8"} {
		corpus := F11AppendTextCorpus(scaleVar)
		values := make([]decimal.Decimal, len(corpus))
		for i, s := range corpus {
			values[i] = decimal.MustParse(s)
		}
		rows = append(rows, F11Row{
			Variant: "appendtext-" + scaleVar,
			Check: func() error {
				var buf []byte
				return EachIndex(len(values), func(i int) error {
					var err error
					buf, err = values[i].AppendText(buf[:0])
					if err != nil {
						return err
					}
					if string(buf) != corpus[i] {
						return fmt.Errorf("got %q, want %q", string(buf), corpus[i])
					}
					return nil
				})
			},
			Bench: func(b *testing.B) {
				buf := make([]byte, 0, 64)
				i := 0
				for b.Loop() {
					var err error
					buf, err = values[i].AppendText(buf[:0])
					if err != nil {
						b.Fatal(err)
					}
					SinkBytes = buf
					if i++; i == len(values) {
						i = 0
					}
				}
			},
		})
	}

	// 3. Slow Fixed / Scientific
	slowStrs := F11SlowDisplayCorpus()
	slowVals := make([]decimal.Decimal, len(slowStrs))
	for i, s := range slowStrs {
		slowVals[i] = decimal.MustParse(s)
	}
	rows = append(rows,
		F11Row{
			Variant: "fixed-slow",
			Check: func() error {
				return EachIndex(len(slowVals), func(i int) error {
					got, err := slowVals[i].Fixed(20, decimal.TiesToEven)
					if err != nil {
						return err
					}
					want := ExpectedFixed(slowStrs[i], 20)
					if got != want {
						return fmt.Errorf("got %q, want %q", got, want)
					}
					return nil
				})
			},
			Bench: func(b *testing.B) {
				i := 0
				for b.Loop() {
					var err error
					SinkString, err = slowVals[i].Fixed(20, decimal.TiesToEven)
					if err != nil {
						b.Fatal(err)
					}
					if i++; i == len(slowVals) {
						i = 0
					}
				}
			},
		},
		F11Row{
			Variant: "scientific-slow",
			Check: func() error {
				return EachIndex(len(slowVals), func(i int) error {
					got, err := slowVals[i].Scientific(50, decimal.TiesToEven)
					if err != nil {
						return err
					}
					want := ExpectedScientific(slowStrs[i], 50)
					if got != want {
						return fmt.Errorf("got %q, want %q", got, want)
					}
					return nil
				})
			},
			Bench: func(b *testing.B) {
				i := 0
				for b.Loop() {
					var err error
					SinkString, err = slowVals[i].Scientific(50, decimal.TiesToEven)
					if err != nil {
						b.Fatal(err)
					}
					if i++; i == len(slowVals) {
						i = 0
					}
				}
			},
		},
	)

	// 4. Decimal.Format via fmt.Fprintf
	fmtCorpus := PortfolioF4Inputs["fixed2dp"]
	fmtVals := make([]decimal.Decimal, len(fmtCorpus))
	for i, s := range fmtCorpus {
		fmtVals[i] = decimal.MustParse(s)
	}
	rows = append(rows, F11Row{
		Variant: "format-fprintf",
		Check: func() error {
			return EachIndex(len(fmtVals), func(i int) error {
				got := fmt.Sprintf("%12.2f", fmtVals[i])
				body := F4ExpectedFixed2dp(fmtCorpus[i])
				want := strings.Repeat(" ", max(0, 12-len(body))) + body
				if got != want {
					return fmt.Errorf("got %q, want %q", got, want)
				}
				return nil
			})
		},
		Bench: func(b *testing.B) {
			i := 0
			for b.Loop() {
				n, err := fmt.Fprintf(io.Discard, "%12.2f", fmtVals[i])
				if err != nil {
					b.Fatal(err)
				}
				SinkInt = n
				if i++; i == len(fmtVals) {
					i = 0
				}
			}
		},
	})

	// 5. Context.FromFloat64 (1e-6, normal-min)
	d128 := decimal.Decimal128()
	for _, tc := range []struct {
		variant string
		val     float64
	}{
		{"fromfloat64ctx-1e6neg", 1e-6},
		{"fromfloat64ctx-normalmin", 0x1p-1022},
	} {
		rows = append(rows, F11Row{
			Variant: tc.variant,
			Check: func() error {
				got, _, err := d128.FromFloat64(tc.val)
				if err != nil {
					return err
				}
				neg, coeff, exp, _ := RoundRatToPrecision(new(big.Rat).SetFloat64(tc.val), 34)
				return SameCohort(got, neg, coeff, exp)
			},
			Bench: func(b *testing.B) {
				for b.Loop() {
					var err error
					SinkDecimal, _, err = d128.FromFloat64(tc.val)
					if err != nil {
						b.Fatal(err)
					}
				}
			},
		})
	}

	// 6. Digit-scan sweep across 6B..64KB for both string and []byte
	type scanEntry struct {
		label      string
		str        string
		bs         []byte
		wantNeg    bool
		wantCoeff  *big.Int
		wantExp    int64
		wantDigits uint64
	}
	scanEntries := make([]scanEntry, len(F11ScanSizes))
	for i, sz := range F11ScanSizes {
		str := F11ScanLiteral(sz.Bytes)
		wantNeg, wantCoeff, wantExp, err := DecimalParts(str)
		if err != nil {
			panic(err)
		}
		scanEntries[i] = scanEntry{
			label: sz.Label, str: str, bs: []byte(str),
			wantNeg: wantNeg, wantCoeff: wantCoeff, wantExp: wantExp,
			wantDigits: uint64(sz.Bytes - 1),
		}
	}
	checkScanEntry := func(e scanEntry, d decimal.Decimal) error {
		if d.CoefficientDigits() != e.wantDigits || int64(d.Exponent()) != e.wantExp {
			return fmt.Errorf("digits=%d exp=%d, want digits=%d exp=%d", d.CoefficientDigits(), d.Exponent(), e.wantDigits, e.wantExp)
		}
		return SameCohort(d, e.wantNeg, e.wantCoeff, e.wantExp)
	}
	for _, e := range scanEntries {
		rows = append(rows, F11Row{
			Variant: "scan-string-" + e.label,
			Bytes:   int64(len(e.str)),
			Check: func() error {
				d, err := decimal.Parse(e.str)
				if err != nil {
					return err
				}
				return checkScanEntry(e, d)
			},
			Bench: func(b *testing.B) {
				for b.Loop() {
					var err error
					SinkDecimal, err = decimal.Parse(e.str)
					if err != nil {
						b.Fatal(err)
					}
				}
			},
		})
	}
	for _, e := range scanEntries {
		rows = append(rows, F11Row{
			Variant: "scan-bytes-" + e.label,
			Bytes:   int64(len(e.bs)),
			Check: func() error {
				d, err := decimal.Parse(e.bs)
				if err != nil {
					return err
				}
				return checkScanEntry(e, d)
			},
			Bench: func(b *testing.B) {
				for b.Loop() {
					var err error
					SinkDecimal, err = decimal.Parse(e.bs)
					if err != nil {
						b.Fatal(err)
					}
				}
			},
		})
	}

	return rows
}

// BenchDecimalF11IOSIMD benchmarks all F11 I/O & SIMD rows with oracle checks.
func BenchDecimalF11IOSIMD(b *testing.B) {
	for _, row := range DecimalF11Rows() {
		b.Run("decimal/"+row.Variant, func(b *testing.B) {
			if err := row.Check(); err != nil {
				b.Fatalf("%s: %v (timing void)", row.Variant, err)
			}
			b.ReportAllocs()
			if row.Bytes > 0 {
				b.SetBytes(row.Bytes)
			}
			b.ResetTimer()
			row.Bench(b)
		})
	}
}

// ------------------------------------------------------------------ F12 GC & Batch

// F12Row describes one F12 GC or batch benchmark row.
type F12Row struct {
	Variant string
	Check   func() error
	Bench   func(b *testing.B)
}

// DecimalF12Rows constructs all F12 GC mark/scan and batch Sum rows, including
// pointer-free noscan core/fixed.Dec64 and core/fixed.Dec128 comparisons.
func DecimalF12Rows() []F12Row {
	sameInputs := F12SameScaleInputs()
	sameVals := make([]decimal.Decimal, len(sameInputs))
	sameFixed64 := make([]fixed.Dec64, len(sameInputs))
	sameFixed128 := make([]fixed.Dec128, len(sameInputs))
	sameOracle := new(big.Rat)
	for i, s := range sameInputs {
		sameVals[i] = decimal.MustParse(s)
		sameFixed64[i] = fixed.MustParse64(s)
		sameFixed128[i] = sameFixed64[i].To128()
		sameOracle.Add(sameOracle, MustRat(s))
	}

	mixedInputs := PortfolioF2Inputs
	mixedVals := make([]decimal.Decimal, len(mixedInputs))
	mixedFixed64 := make([]fixed.Dec64, len(mixedInputs))
	mixedFixed128 := make([]fixed.Dec128, len(mixedInputs))
	mixedOracle := new(big.Rat)
	mixedScale := 0
	for i, s := range mixedInputs {
		mixedVals[i] = decimal.MustParse(s)
		mixedFixed64[i] = fixed.MustParse64(s)
		mixedFixed128[i] = mixedFixed64[i].To128()
		mixedOracle.Add(mixedOracle, MustRat(s))
		if dot := strings.IndexByte(s, '.'); dot >= 0 {
			mixedScale = max(mixedScale, len(s)-dot-1)
		}
	}

	return []F12Row{
		{
			Variant: "gc-slice-1m",
			Check: func() error {
				// Sanity check representative inline element encoding.
				d := decimal.New(1234567, -2)
				return SameValue(d.String(), MustRat("12345.67"))
			},
			Bench: func(b *testing.B) {
				slice := make([]decimal.Decimal, F12GCSliceLen)
				for i := range slice {
					slice[i] = decimal.New(int64(i+1), -2)
				}
				runtime.GC()
				b.ResetTimer()
				for b.Loop() {
					runtime.GC()
				}
				b.StopTimer()
				SinkDecimal = slice[len(slice)-1]
				runtime.KeepAlive(slice)
			},
		},
		{
			Variant: "gc-slice-fixed128-1m",
			Check: func() error {
				d := fixed.New64(1234567, -2).To128()
				return SameValue(d.String(), MustRat("12345.67"))
			},
			Bench: func(b *testing.B) {
				slice := make([]fixed.Dec128, F12GCSliceLen)
				for i := range slice {
					slice[i] = fixed.New64(int64(i+1), -2).To128()
				}
				runtime.GC()
				b.ResetTimer()
				for b.Loop() {
					runtime.GC()
				}
				b.StopTimer()
				SinkDec128 = slice[len(slice)-1]
				runtime.KeepAlive(slice)
			},
		},
		{
			Variant: "gc-slice-fixed64-1m",
			Check: func() error {
				d := fixed.New64(1234567, -2)
				return SameValue(d.String(), MustRat("12345.67"))
			},
			Bench: func(b *testing.B) {
				slice := make([]fixed.Dec64, F12GCSliceLen)
				for i := range slice {
					slice[i] = fixed.New64(int64(i+1), -2)
				}
				runtime.GC()
				b.ResetTimer()
				for b.Loop() {
					runtime.GC()
				}
				b.StopTimer()
				SinkDec64 = slice[len(slice)-1]
				runtime.KeepAlive(slice)
			},
		},
		{
			Variant: "sum-samescale-1k",
			Check: func() error {
				got, err := decimal.Sum(sameVals...)
				if err != nil {
					return err
				}
				if got.Exponent() != -2 {
					return fmt.Errorf("exponent %d, want -2", got.Exponent())
				}
				return SameValue(got.String(), sameOracle)
			},
			Bench: func(b *testing.B) {
				for b.Loop() {
					var err error
					SinkDecimal, err = decimal.Sum(sameVals...)
					if err != nil {
						b.Fatal(err)
					}
				}
			},
		},
		{
			Variant: "sum-samescale-fixed64-1k",
			Check: func() error {
				got, err := fixed.SumDec64(sameFixed64)
				if err != nil {
					return err
				}
				if got.Exponent() != -2 {
					return fmt.Errorf("exponent %d, want -2", got.Exponent())
				}
				return SameValue(got.String(), sameOracle)
			},
			Bench: func(b *testing.B) {
				for b.Loop() {
					var err error
					SinkDec64, err = fixed.SumDec64(sameFixed64)
					if err != nil {
						b.Fatal(err)
					}
				}
			},
		},
		{
			Variant: "sum-samescale-fixed128-1k",
			Check: func() error {
				got, err := fixed.SumDec128(sameFixed128)
				if err != nil {
					return err
				}
				if got.Exponent() != -2 {
					return fmt.Errorf("exponent %d, want -2", got.Exponent())
				}
				return SameValue(got.String(), sameOracle)
			},
			Bench: func(b *testing.B) {
				for b.Loop() {
					var err error
					SinkDec128, err = fixed.SumDec128(sameFixed128)
					if err != nil {
						b.Fatal(err)
					}
				}
			},
		},
		{
			Variant: "sum-mixedscale-1k",
			Check: func() error {
				got, err := decimal.Sum(mixedVals...)
				if err != nil {
					return err
				}
				if int(-got.Exponent()) != mixedScale {
					return fmt.Errorf("exponent %d, want %d", got.Exponent(), -mixedScale)
				}
				return SameValue(got.String(), mixedOracle)
			},
			Bench: func(b *testing.B) {
				for b.Loop() {
					var err error
					SinkDecimal, err = decimal.Sum(mixedVals...)
					if err != nil {
						b.Fatal(err)
					}
				}
			},
		},
		{
			Variant: "sum-mixedscale-fixed64-1k",
			Check: func() error {
				got, err := fixed.SumDec64(mixedFixed64)
				if err != nil {
					return err
				}
				if int(-got.Exponent()) != mixedScale {
					return fmt.Errorf("exponent %d, want %d", got.Exponent(), -mixedScale)
				}
				return SameValue(got.String(), mixedOracle)
			},
			Bench: func(b *testing.B) {
				for b.Loop() {
					var err error
					SinkDec64, err = fixed.SumDec64(mixedFixed64)
					if err != nil {
						b.Fatal(err)
					}
				}
			},
		},
		{
			Variant: "sum-mixedscale-fixed128-1k",
			Check: func() error {
				got, err := fixed.SumDec128(mixedFixed128)
				if err != nil {
					return err
				}
				if int(-got.Exponent()) != mixedScale {
					return fmt.Errorf("exponent %d, want %d", got.Exponent(), -mixedScale)
				}
				return SameValue(got.String(), mixedOracle)
			},
			Bench: func(b *testing.B) {
				for b.Loop() {
					var err error
					SinkDec128, err = fixed.SumDec128(mixedFixed128)
					if err != nil {
						b.Fatal(err)
					}
				}
			},
		},
	}
}

// BenchDecimalF12GCBatch benchmarks GC slice-scan pause and batch Sum throughput.
func BenchDecimalF12GCBatch(b *testing.B) {
	for _, row := range DecimalF12Rows() {
		b.Run("decimal/"+row.Variant, func(b *testing.B) {
			if err := row.Check(); err != nil {
				b.Fatalf("%s: %v (timing void)", row.Variant, err)
			}
			b.ReportAllocs()
			b.ResetTimer()
			row.Bench(b)
		})
	}
}
