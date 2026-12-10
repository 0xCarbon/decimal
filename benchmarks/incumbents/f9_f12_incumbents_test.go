// SPDX-License-Identifier: Apache-2.0

// Incumbent head-to-head rows for families F9–F12.

package incumbents

import (
	"fmt"
	"io"
	"math/big"
	"runtime"
	"strconv"
	"strings"
	"testing"

	"github.com/0xCarbon/decimal/benchmarks/workloads"
	"github.com/cockroachdb/apd/v3"
	eric "github.com/ericlagergren/decimal"
	gv "github.com/govalues/decimal"
	ss "github.com/shopspring/decimal"
)

func apdCtx(prec uint32) *apd.Context {
	c := apd.BaseContext.WithPrecision(prec)
	c.Rounding = apd.RoundHalfEven
	return c
}

func ericCtx(prec uint32) eric.Context {
	return eric.Context{
		Precision:     int(prec),
		RoundingMode:  eric.ToNearestEven,
		OperatingMode: eric.GDA,
		MaxScale:      100000,
		MinScale:      -100000,
	}
}

// ------------------------------------------------------------ F9 Transcendentals

func init() {
	for _, op := range workloads.F9Ops {
		for _, prec := range workloads.F9Precisions {
			variant := op + "-p" + strconv.FormatUint(uint64(prec), 10)
			p := int(prec)

			// Precompute independent 1400-bit oracle values lazily inside check closures
			// so init() stays instantaneous.
			oracleFor := func() []*big.Float {
				switch op {
				case "pow":
					ins := workloads.F9PowIntInputs()
					out := make([]*big.Float, len(ins))
					for i, in := range ins {
						out[i] = workloads.F9OracleValue(op, in.Base, strconv.FormatInt(int64(in.Exp), 10))
					}
					return out
				case "powdec":
					ins := workloads.F9PowDecInputs()
					out := make([]*big.Float, len(ins))
					for i, in := range ins {
						out[i] = workloads.F9OracleValue(op, in.A, in.B)
					}
					return out
				case "atan2":
					ins := workloads.F9Atan2Inputs()
					out := make([]*big.Float, len(ins))
					for i, in := range ins {
						out[i] = workloads.F9OracleValue(op, in.A, in.B)
					}
					return out
				default:
					ins := workloads.F9UnaryInputs(op)
					out := make([]*big.Float, len(ins))
					for i, s := range ins {
						out[i] = workloads.F9OracleValue(op, s, "")
					}
					return out
				}
			}

			// ---- apd/v3: Exp, Ln, Log10, Pow, PowDecimal, Sqrt at p=16,34,100,300
			switch op {
			case "exp", "ln", "log10", "pow", "powdec", "sqrt":
				ctx := apdCtx(prec)
				addRow("F9Transcendentals", "apd", variant, "within 1 ulp at p="+strconv.Itoa(p), func() error {
					oracles := oracleFor()
					var z apd.Decimal
					switch op {
					case "pow":
						ins := workloads.F9PowIntInputs()
						return eachIndex(len(ins), func(i int) error {
							a, err := apdParse(ins[i].Base)
							if err != nil {
								return err
							}
							e := apd.New(int64(ins[i].Exp), 0)
							if _, err := ctx.Pow(&z, &a, e); err != nil {
								return err
							}
							_, err = workloads.CheckF9WithinULP(z.String(), oracles[i], p, 1.0)
							return err
						})
					case "powdec":
						ins := workloads.F9PowDecInputs()
						return eachIndex(len(ins), func(i int) error {
							a, err := apdParse(ins[i].A)
							if err != nil {
								return err
							}
							b, err := apdParse(ins[i].B)
							if err != nil {
								return err
							}
							if _, err := ctx.Pow(&z, &a, &b); err != nil {
								return err
							}
							_, err = workloads.CheckF9WithinULP(z.String(), oracles[i], p, 1.0)
							return err
						})
					default:
						ins := workloads.F9UnaryInputs(op)
						return eachIndex(len(ins), func(i int) error {
							a, err := apdParse(ins[i])
							if err != nil {
								return err
							}
							switch op {
							case "exp":
								_, err = ctx.Exp(&z, &a)
							case "ln":
								_, err = ctx.Ln(&z, &a)
							case "log10":
								_, err = ctx.Log10(&z, &a)
							case "sqrt":
								_, err = ctx.Sqrt(&z, &a)
							}
							if err != nil {
								return err
							}
							_, err = workloads.CheckF9WithinULP(z.String(), oracles[i], p, 1.0)
							return err
						})
					}
				}, func(b *testing.B) {
					var z apd.Decimal
					switch op {
					case "pow":
						ins := workloads.F9PowIntInputs()
						as := make([]apd.Decimal, len(ins))
						es := make([]*apd.Decimal, len(ins))
						for i, in := range ins {
							as[i], _ = apdParse(in.Base)
							es[i] = apd.New(int64(in.Exp), 0)
						}
						i := 0
						for b.Loop() {
							if _, err := ctx.Pow(&z, &as[i], es[i]); err != nil {
								b.Fatal(err)
							}
							if i++; i == len(as) {
								i = 0
							}
						}
					case "powdec":
						ins := workloads.F9PowDecInputs()
						as, bs := make([]apd.Decimal, len(ins)), make([]apd.Decimal, len(ins))
						for i, in := range ins {
							as[i], _ = apdParse(in.A)
							bs[i], _ = apdParse(in.B)
						}
						i := 0
						for b.Loop() {
							if _, err := ctx.Pow(&z, &as[i], &bs[i]); err != nil {
								b.Fatal(err)
							}
							if i++; i == len(as) {
								i = 0
							}
						}
					default:
						ins := workloads.F9UnaryInputs(op)
						as, _ := parseEach(ins, apdParse)
						i := 0
						for b.Loop() {
							var err error
							switch op {
							case "exp":
								_, err = ctx.Exp(&z, &as[i])
							case "ln":
								_, err = ctx.Ln(&z, &as[i])
							case "log10":
								_, err = ctx.Log10(&z, &as[i])
							case "sqrt":
								_, err = ctx.Sqrt(&z, &as[i])
							}
							if err != nil {
								b.Fatal(err)
							}
							if i++; i == len(as) {
								i = 0
							}
						}
					}
					sinkAPD = z
				})
			default:
				excluded("F9Transcendentals", "apd", variant, "no "+op+" in apd/v3")
			}

			// ---- ericlagergren/decimal: Exp, Ln, Log10, Pow, PowDecimal, Sin, Cos, Tan, Asin, Acos, Atan, Atan2, Sqrt
			switch op {
			case "exp", "ln", "log10", "pow", "powdec", "sin", "cos", "tan", "asin", "acos", "atan", "atan2", "sqrt":
				ctx := ericCtx(prec)
				evalEric := func(z, a, b *eric.Big) {
					switch op {
					case "exp":
						ctx.Exp(z, a)
					case "ln":
						ctx.Log(z, a)
					case "log10":
						ctx.Log10(z, a)
					case "pow", "powdec":
						ctx.Pow(z, a, b)
					case "sin":
						ctx.Sin(z, a)
					case "cos":
						ctx.Cos(z, a)
					case "tan":
						ctx.Tan(z, a)
					case "asin":
						ctx.Asin(z, a)
					case "acos":
						ctx.Acos(z, a)
					case "atan":
						ctx.Atan(z, a)
					case "atan2":
						ctx.Atan2(z, a, b)
					case "sqrt":
						ctx.Sqrt(z, a)
					}
				}
				maxULP := 1.0
				label := "within 1 ulp at p=" + strconv.Itoa(p)
				if op == "atan" {
					maxULP = 4.0
					label = "within 4 ulps at p=" + strconv.Itoa(p)
				}
				addRow("F9Transcendentals", "ericlagergren", variant, label, func() error {
					oracles := oracleFor()
					z := newEric(ctx)
					switch op {
					case "pow":
						ins := workloads.F9PowIntInputs()
						return eachIndex(len(ins), func(i int) error {
							a, err := ericParse(ctx)(ins[i].Base)
							if err != nil {
								return err
							}
							e := eric.New(int64(ins[i].Exp), 0)
							evalEric(z, a, e)
							if err := z.Context.Err(); err != nil {
								return err
							}
							_, err = workloads.CheckF9WithinULP(z.String(), oracles[i], p, maxULP)
							return err
						})
					case "powdec", "atan2":
						var ins []workloads.F9PairInput
						if op == "powdec" {
							ins = workloads.F9PowDecInputs()
						} else {
							ins = workloads.F9Atan2Inputs()
						}
						return eachIndex(len(ins), func(i int) error {
							a, err := ericParse(ctx)(ins[i].A)
							if err != nil {
								return err
							}
							b, err := ericParse(ctx)(ins[i].B)
							if err != nil {
								return err
							}
							evalEric(z, a, b)
							if err := z.Context.Err(); err != nil {
								return err
							}
							_, err = workloads.CheckF9WithinULP(z.String(), oracles[i], p, maxULP)
							return err
						})
					default:
						ins := workloads.F9UnaryInputs(op)
						return eachIndex(len(ins), func(i int) error {
							a, err := ericParse(ctx)(ins[i])
							if err != nil {
								return err
							}
							evalEric(z, a, nil)
							if err := z.Context.Err(); err != nil {
								return err
							}
							_, err = workloads.CheckF9WithinULP(z.String(), oracles[i], p, maxULP)
							return err
						})
					}
				}, func(b *testing.B) {
					z := newEric(ctx)
					switch op {
					case "pow":
						ins := workloads.F9PowIntInputs()
						as := make([]*eric.Big, len(ins))
						es := make([]*eric.Big, len(ins))
						for i, in := range ins {
							as[i], _ = ericParse(ctx)(in.Base)
							es[i] = eric.New(int64(in.Exp), 0)
						}
						i := 0
						for b.Loop() {
							evalEric(z, as[i], es[i])
							if i++; i == len(as) {
								i = 0
							}
						}
					case "powdec", "atan2":
						var ins []workloads.F9PairInput
						if op == "powdec" {
							ins = workloads.F9PowDecInputs()
						} else {
							ins = workloads.F9Atan2Inputs()
						}
						as, bs := make([]*eric.Big, len(ins)), make([]*eric.Big, len(ins))
						for i, in := range ins {
							as[i], _ = ericParse(ctx)(in.A)
							bs[i], _ = ericParse(ctx)(in.B)
						}
						i := 0
						for b.Loop() {
							evalEric(z, as[i], bs[i])
							if i++; i == len(as) {
								i = 0
							}
						}
					default:
						ins := workloads.F9UnaryInputs(op)
						as, _ := parseEach(ins, ericParse(ctx))
						i := 0
						for b.Loop() {
							evalEric(z, as[i], nil)
							if i++; i == len(as) {
								i = 0
							}
						}
					}
					sinkEric = z
				})
			default:
				excluded("F9Transcendentals", "ericlagergren", variant, "no "+op+" in ericlagergren/decimal")
			}

			// ---- govalues/decimal: Exp, Log, Log10, PowInt, Pow, Sqrt at p=16 (max 19 digits)
			if prec == 16 && (op == "exp" || op == "ln" || op == "log10" || op == "pow" || op == "powdec" || op == "sqrt") {
				addRow("F9Transcendentals", "govalues", variant, "19-digit max precision; checked within 1 ulp at p=16", func() error {
					oracles := oracleFor()
					switch op {
					case "pow":
						ins := workloads.F9PowIntInputs()
						return eachIndex(len(ins), func(i int) error {
							a, err := gv.Parse(ins[i].Base)
							if err != nil {
								return err
							}
							got, err := a.PowInt(int(ins[i].Exp))
							if err != nil {
								return err
							}
							_, err = workloads.CheckF9WithinULP(got.String(), oracles[i], p, 1.0)
							return err
						})
					case "powdec":
						ins := workloads.F9PowDecInputs()
						return eachIndex(len(ins), func(i int) error {
							a, err := gv.Parse(ins[i].A)
							if err != nil {
								return err
							}
							b, err := gv.Parse(ins[i].B)
							if err != nil {
								return err
							}
							got, err := a.Pow(b)
							if err != nil {
								return err
							}
							_, err = workloads.CheckF9WithinULP(got.String(), oracles[i], p, 1.0)
							return err
						})
					default:
						ins := workloads.F9UnaryInputs(op)
						return eachIndex(len(ins), func(i int) error {
							a, err := gv.Parse(ins[i])
							if err != nil {
								return err
							}
							var got gv.Decimal
							switch op {
							case "exp":
								got, err = a.Exp()
							case "ln":
								got, err = a.Log()
							case "log10":
								got, err = a.Log10()
							case "sqrt":
								got, err = a.Sqrt()
							}
							if err != nil {
								return err
							}
							_, err = workloads.CheckF9WithinULP(got.String(), oracles[i], p, 1.0)
							return err
						})
					}
				}, func(b *testing.B) {
					switch op {
					case "pow":
						ins := workloads.F9PowIntInputs()
						as := make([]gv.Decimal, len(ins))
						for i, in := range ins {
							as[i], _ = gv.Parse(in.Base)
						}
						i := 0
						for b.Loop() {
							var err error
							if sinkGV, err = as[i].PowInt(int(ins[i].Exp)); err != nil {
								b.Fatal(err)
							}
							if i++; i == len(as) {
								i = 0
							}
						}
					case "powdec":
						ins := workloads.F9PowDecInputs()
						as, bs := make([]gv.Decimal, len(ins)), make([]gv.Decimal, len(ins))
						for i, in := range ins {
							as[i], _ = gv.Parse(in.A)
							bs[i], _ = gv.Parse(in.B)
						}
						i := 0
						for b.Loop() {
							var err error
							if sinkGV, err = as[i].Pow(bs[i]); err != nil {
								b.Fatal(err)
							}
							if i++; i == len(as) {
								i = 0
							}
						}
					default:
						ins := workloads.F9UnaryInputs(op)
						as, _ := parseEach(ins, gvParse)
						i := 0
						for b.Loop() {
							var err error
							switch op {
							case "exp":
								sinkGV, err = as[i].Exp()
							case "ln":
								sinkGV, err = as[i].Log()
							case "log10":
								sinkGV, err = as[i].Log10()
							case "sqrt":
								sinkGV, err = as[i].Sqrt()
							}
							if err != nil {
								b.Fatal(err)
							}
							if i++; i == len(as) {
								i = 0
							}
						}
					}
				})
			} else if prec > 16 {
				excluded("F9Transcendentals", "govalues", variant, "19-digit max precision")
			} else {
				excluded("F9Transcendentals", "govalues", variant, "no "+op+" in govalues/decimal")
			}
		}
	}
}

func BenchmarkF9Transcendentals(b *testing.B) {
	workloads.BenchDecimalF9Transcendentals(b)
	runIncumbents(b, "F9Transcendentals")
}

// ------------------------------------------------------------ F10 WideArith

func init() {
	// 1. DivWithContext at p=16, 34, 100
	for _, prec := range []uint32{16, 34, 100} {
		p := int(prec)
		variant := "div-p" + strconv.Itoa(p)
		pairs := workloads.F10DivPairs(p)
		wants := make([]*big.Rat, len(pairs))
		for i, pair := range pairs {
			q := new(big.Rat).Quo(mustRat(pair[0]), mustRat(pair[1]))
			neg, coeff, exp, _ := workloads.RoundRatToPrecision(q, p)
			sign := ""
			if neg {
				sign = "-"
			}
			wants[i] = mustRat(sign + coeff.String() + "E" + strconv.FormatInt(exp, 10))
		}
		// apd
		{
			ctx := apdCtx(prec)
			xs, ys := make([]apd.Decimal, len(pairs)), make([]apd.Decimal, len(pairs))
			for i, pair := range pairs {
				xs[i], _ = apdParse(pair[0])
				ys[i], _ = apdParse(pair[1])
			}
			addRow("F10WideArith", "apd", variant, "", func() error {
				var z apd.Decimal
				return eachIndex(len(pairs), func(i int) error {
					if _, err := ctx.Quo(&z, &xs[i], &ys[i]); err != nil {
						return err
					}
					return sameValue(z.String(), wants[i])
				})
			}, func(b *testing.B) {
				var z apd.Decimal
				i := 0
				for b.Loop() {
					if _, err := ctx.Quo(&z, &xs[i], &ys[i]); err != nil {
						b.Fatal(err)
					}
					if i++; i == len(xs) {
						i = 0
					}
				}
				sinkAPD = z
			})
		}
		// ericlagergren
		{
			ctx := ericCtx(prec)
			xs, ys := make([]*eric.Big, len(pairs)), make([]*eric.Big, len(pairs))
			for i, pair := range pairs {
				xs[i], _ = ericParse(ctx)(pair[0])
				ys[i], _ = ericParse(ctx)(pair[1])
			}
			addRow("F10WideArith", "ericlagergren", variant, "", func() error {
				z := newEric(ctx)
				return eachIndex(len(pairs), func(i int) error {
					ctx.Quo(z, xs[i], ys[i])
					if err := z.Context.Err(); err != nil {
						return err
					}
					return sameValue(z.String(), wants[i])
				})
			}, func(b *testing.B) {
				z := newEric(ctx)
				i := 0
				for b.Loop() {
					ctx.Quo(z, xs[i], ys[i])
					if i++; i == len(xs) {
						i = 0
					}
				}
				sinkEric = z
			})
		}
		// govalues (p=16 only, 19-digit max)
		if prec == 16 {
			xs, ys := make([]gv.Decimal, len(pairs)), make([]gv.Decimal, len(pairs))
			var parseErr error
			for i, pair := range pairs {
				if xs[i], parseErr = gv.Parse(pair[0]); parseErr != nil {
					break
				}
				if ys[i], parseErr = gv.Parse(pair[1]); parseErr != nil {
					break
				}
			}
			if parseErr == nil {
				addRow("F10WideArith", "govalues", variant, "19-digit Quo (within 1 ulp at p=16)", func() error {
					return eachIndex(len(pairs), func(i int) error {
						q, err := xs[i].Quo(ys[i])
						if err != nil {
							return err
						}
						oracle := new(big.Float).SetPrec(256).SetRat(new(big.Rat).Quo(mustRat(pairs[i][0]), mustRat(pairs[i][1])))
						_, err = workloads.CheckF9WithinULP(q.String(), oracle, p, 1.0)
						return err
					})
				}, func(b *testing.B) {
					i := 0
					for b.Loop() {
						var err error
						if sinkGV, err = xs[i].Quo(ys[i]); err != nil {
							b.Fatal(err)
						}
						if i++; i == len(xs) {
							i = 0
						}
					}
				})
			} else {
				excluded("F10WideArith", "govalues", variant, parseErr.Error())
			}
		} else {
			excluded("F10WideArith", "govalues", variant, "19-digit max precision")
		}
	}

	// 2. QuoRem (d128, wide)
	for _, tc := range []struct {
		variant string
		wide    bool
		prec    uint32
	}{{"quorem-d128", false, 40}, {"quorem-wide", true, 150}} {
		pairs := workloads.F10QuoRemPairs(tc.wide)
		wantQ := make([]*big.Rat, len(pairs))
		wantR := make([]*big.Rat, len(pairs))
		for i, pair := range pairs {
			xr, yr := mustRat(pair[0]), mustRat(pair[1])
			div := new(big.Rat).Quo(xr, yr)
			qInt := new(big.Int).Quo(div.Num(), div.Denom())
			wantQ[i] = new(big.Rat).SetInt(qInt)
			wantR[i] = new(big.Rat).Sub(xr, new(big.Rat).Mul(wantQ[i], yr))
		}
		// apd
		{
			ctx := apdCtx(tc.prec)
			xs, ys := make([]apd.Decimal, len(pairs)), make([]apd.Decimal, len(pairs))
			for i, pair := range pairs {
				xs[i], _ = apdParse(pair[0])
				ys[i], _ = apdParse(pair[1])
			}
			addRow("F10WideArith", "apd", tc.variant, "QuoInteger + Rem", func() error {
				var q, r apd.Decimal
				return eachIndex(len(pairs), func(i int) error {
					if _, err := ctx.QuoInteger(&q, &xs[i], &ys[i]); err != nil {
						return err
					}
					if _, err := ctx.Rem(&r, &xs[i], &ys[i]); err != nil {
						return err
					}
					if err := sameValue(q.String(), wantQ[i]); err != nil {
						return err
					}
					return sameValue(r.String(), wantR[i])
				})
			}, func(b *testing.B) {
				var q, r apd.Decimal
				i := 0
				for b.Loop() {
					if _, err := ctx.QuoInteger(&q, &xs[i], &ys[i]); err != nil {
						b.Fatal(err)
					}
					if _, err := ctx.Rem(&r, &xs[i], &ys[i]); err != nil {
						b.Fatal(err)
					}
					if i++; i == len(xs) {
						i = 0
					}
				}
				sinkAPD = r
			})
		}
		// ericlagergren
		{
			ctx := ericCtx(tc.prec)
			xs, ys := make([]*eric.Big, len(pairs)), make([]*eric.Big, len(pairs))
			for i, pair := range pairs {
				xs[i], _ = ericParse(ctx)(pair[0])
				ys[i], _ = ericParse(ctx)(pair[1])
			}
			addRow("F10WideArith", "ericlagergren", tc.variant, "QuoInt + Rem", func() error {
				q, r := newEric(ctx), newEric(ctx)
				return eachIndex(len(pairs), func(i int) error {
					ctx.QuoInt(q, xs[i], ys[i])
					ctx.Rem(r, xs[i], ys[i])
					if err := sameValue(q.String(), wantQ[i]); err != nil {
						return err
					}
					return sameValue(r.String(), wantR[i])
				})
			}, func(b *testing.B) {
				q, r := newEric(ctx), newEric(ctx)
				i := 0
				for b.Loop() {
					ctx.QuoInt(q, xs[i], ys[i])
					ctx.Rem(r, xs[i], ys[i])
					if i++; i == len(xs) {
						i = 0
					}
				}
				sinkEric = r
			})
		}
	}

	// 3. ContextAddGap (1E+40 + 0, 1.5 + 0E-40)
	for _, tc := range []struct {
		variant, xs, ys string
		want            *big.Rat
	}{
		{"addgap-zero-above", "1E+40", "0", mustRat("1E+40")},
		{"addgap-zero-below", "1.5", "0E-40", mustRat("1.5")},
	} {
		// apd
		{
			ctx := apdCtx(34)
			ax, _ := apdParse(tc.xs)
			ay, _ := apdParse(tc.ys)
			addRow("F10WideArith", "apd", tc.variant, "", func() error {
				var z apd.Decimal
				if _, err := ctx.Add(&z, &ax, &ay); err != nil {
					return err
				}
				return sameValue(z.String(), tc.want)
			}, func(b *testing.B) {
				var z apd.Decimal
				for b.Loop() {
					if _, err := ctx.Add(&z, &ax, &ay); err != nil {
						b.Fatal(err)
					}
				}
				sinkAPD = z
			})
		}
		// ericlagergren
		{
			ctx := ericCtx(34)
			ex, _ := ericParse(ctx)(tc.xs)
			ey, _ := ericParse(ctx)(tc.ys)
			addRow("F10WideArith", "ericlagergren", tc.variant, "", func() error {
				z := newEric(ctx)
				ctx.Add(z, ex, ey)
				return sameValue(z.String(), tc.want)
			}, func(b *testing.B) {
				z := newEric(ctx)
				for b.Loop() {
					ctx.Add(z, ex, ey)
				}
				sinkEric = z
			})
		}
	}

	// 4. MulWithContext 200d & 1500d
	for _, digits := range []int{200, 1500} {
		variant := "mulctx-" + strconv.Itoa(digits) + "d"
		xs, ys := workloads.F10MulContextPair(digits)
		prod := new(big.Rat).Mul(mustRat(xs), mustRat(ys))
		neg, coeff, exp, _ := workloads.RoundRatToPrecision(prod, 34)
		sign := ""
		if neg {
			sign = "-"
		}
		want := mustRat(sign + coeff.String() + "E" + strconv.FormatInt(exp, 10))
		// apd
		{
			ctx := apdCtx(34)
			ax, _ := apdParse(xs)
			ay, _ := apdParse(ys)
			addRow("F10WideArith", "apd", variant, "", func() error {
				var z apd.Decimal
				if _, err := ctx.Mul(&z, &ax, &ay); err != nil {
					return err
				}
				return sameValue(z.String(), want)
			}, func(b *testing.B) {
				var z apd.Decimal
				for b.Loop() {
					if _, err := ctx.Mul(&z, &ax, &ay); err != nil {
						b.Fatal(err)
					}
				}
				sinkAPD = z
			})
		}
		// ericlagergren
		{
			ctx := ericCtx(34)
			ex, _ := ericParse(ctx)(xs)
			ey, _ := ericParse(ctx)(ys)
			addRow("F10WideArith", "ericlagergren", variant, "", func() error {
				z := newEric(ctx)
				ctx.Mul(z, ex, ey)
				return sameValue(z.String(), want)
			}, func(b *testing.B) {
				z := newEric(ctx)
				for b.Loop() {
					ctx.Mul(z, ex, ey)
				}
				sinkEric = z
			})
		}
	}

	// 5. FromBigInt / BigInt at 500d and 5000d
	for _, digits := range []int{500, 5000} {
		strs := workloads.F10BigIntStrings(digits)
		bigs := make([]*big.Int, len(strs))
		wants := make([]*big.Rat, len(strs))
		for i, s := range strs {
			bigs[i], _ = new(big.Int).SetString(s, 10)
			wants[i] = new(big.Rat).SetInt(bigs[i])
		}
		tag := strconv.Itoa(digits) + "d"
		// shopspring
		{
			ssVals := make([]ss.Decimal, len(bigs))
			for i, v := range bigs {
				ssVals[i] = ss.NewFromBigInt(v, 0)
			}
			addRow("F10WideArith", "shopspring", "frombigint-"+tag, "", func() error {
				return eachIndex(len(bigs), func(i int) error {
					return sameValue(ss.NewFromBigInt(bigs[i], 0).String(), wants[i])
				})
			}, func(b *testing.B) {
				i := 0
				for b.Loop() {
					sinkSS = ss.NewFromBigInt(bigs[i], 0)
					if i++; i == len(bigs) {
						i = 0
					}
				}
			})
			addRow("F10WideArith", "shopspring", "bigint-"+tag, "", func() error {
				return eachIndex(len(ssVals), func(i int) error {
					if ssVals[i].BigInt().Cmp(bigs[i]) != 0 {
						return fmt.Errorf("BigInt mismatch")
					}
					return nil
				})
			}, func(b *testing.B) {
				i := 0
				for b.Loop() {
					sinkAny = ssVals[i].BigInt()
					if i++; i == len(ssVals) {
						i = 0
					}
				}
			})
		}
		// ericlagergren
		{
			ctx := ericCtx(uint32(digits + 10))
			eVals := make([]*eric.Big, len(bigs))
			for i, v := range bigs {
				eVals[i] = newEric(ctx).SetBigMantScale(v, 0)
			}
			addRow("F10WideArith", "ericlagergren", "frombigint-"+tag, "", func() error {
				z := newEric(ctx)
				return eachIndex(len(bigs), func(i int) error {
					z.SetBigMantScale(bigs[i], 0)
					return sameValue(z.String(), wants[i])
				})
			}, func(b *testing.B) {
				z := newEric(ctx)
				i := 0
				for b.Loop() {
					z.SetBigMantScale(bigs[i], 0)
					if i++; i == len(bigs) {
						i = 0
					}
				}
				sinkEric = z
			})
			addRow("F10WideArith", "ericlagergren", "bigint-"+tag, "", func() error {
				return eachIndex(len(eVals), func(i int) error {
					got := eVals[i].Int(nil)
					if got.Cmp(bigs[i]) != 0 {
						return fmt.Errorf("Int mismatch")
					}
					return nil
				})
			}, func(b *testing.B) {
				i := 0
				for b.Loop() {
					sinkAny = eVals[i].Int(nil)
					if i++; i == len(eVals) {
						i = 0
					}
				}
			})
		}
	}

	// 6. FromRat / Rat at Decimal128 width
	{
		ratStrs := workloads.F10RatInputs()
		rats := make([]*big.Rat, len(ratStrs))
		for i, s := range ratStrs {
			rats[i] = mustRat(s)
		}
		ctx := ericCtx(34)
		eVals, _ := parseEach(ratStrs, ericParse(ctx))
		addRow("F10WideArith", "ericlagergren", "fromrat-d128", "", func() error {
			z := newEric(ctx)
			return eachIndex(len(rats), func(i int) error {
				ctx.SetRat(z, rats[i])
				return sameValue(z.String(), rats[i])
			})
		}, func(b *testing.B) {
			z := newEric(ctx)
			i := 0
			for b.Loop() {
				ctx.SetRat(z, rats[i])
				if i++; i == len(rats) {
					i = 0
				}
			}
			sinkEric = z
		})
		addRow("F10WideArith", "ericlagergren", "rat-d128", "", func() error {
			return eachIndex(len(eVals), func(i int) error {
				got := eVals[i].Rat(nil)
				if got.Cmp(rats[i]) != 0 {
					return fmt.Errorf("got %s, want %s", got.RatString(), rats[i].RatString())
				}
				return nil
			})
		}, func(b *testing.B) {
			i := 0
			for b.Loop() {
				sinkAny = eVals[i].Rat(nil)
				if i++; i == len(eVals) {
					i = 0
				}
			}
		})
		ssVals, _ := parseEach(ratStrs, ssParse)
		addRow("F10WideArith", "shopspring", "rat-d128", "", func() error {
			return eachIndex(len(ssVals), func(i int) error {
				if ssVals[i].Rat().Cmp(rats[i]) != 0 {
					return fmt.Errorf("Rat mismatch")
				}
				return nil
			})
		}, func(b *testing.B) {
			i := 0
			for b.Loop() {
				sinkAny = ssVals[i].Rat()
				if i++; i == len(ssVals) {
					i = 0
				}
			}
		})
	}
}

func BenchmarkF10WideArith(b *testing.B) {
	workloads.BenchDecimalF10WideArith(b)
	runIncumbents(b, "F10WideArith")
}

// ------------------------------------------------------------ F11 I/O & SIMD

func init() {
	// 1. 22d & 34d Parse, UnmarshalJSON, Scan
	for _, digits := range []int{22, 34} {
		tag := strconv.Itoa(digits) + "d"
		corpus := workloads.F11InlineDigitsCorpus(digits)
		raw := make([][]byte, len(corpus))
		wants := make([]*big.Rat, len(corpus))
		for i, s := range corpus {
			raw[i] = []byte(s)
			wants[i] = mustRat(s)
		}
		n := len(corpus)

		// Parse
		addRow("F11IOSIMD", "shopspring", "parse-"+tag, "", func() error {
			return eachIndex(n, func(i int) error {
				d, err := ss.NewFromString(corpus[i])
				if err != nil {
					return err
				}
				return sameValue(d.String(), wants[i])
			})
		}, func(b *testing.B) {
			i := 0
			for b.Loop() {
				var err error
				if sinkSS, err = ss.NewFromString(corpus[i]); err != nil {
					b.Fatal(err)
				}
				if i++; i == n {
					i = 0
				}
			}
		})
		addRow("F11IOSIMD", "apd", "parse-"+tag, "", func() error {
			return eachIndex(n, func(i int) error {
				d, err := apdParse(corpus[i])
				if err != nil {
					return err
				}
				return sameValue(d.String(), wants[i])
			})
		}, func(b *testing.B) {
			i := 0
			for b.Loop() {
				if _, _, err := sinkAPD.SetString(corpus[i]); err != nil {
					b.Fatal(err)
				}
				if i++; i == n {
					i = 0
				}
			}
		})
		addRow("F11IOSIMD", "ericlagergren", "parse-"+tag, "", func() error {
			z := newEric(ericExact)
			return eachIndex(n, func(i int) error {
				if _, ok := z.SetString(corpus[i]); !ok {
					return fmt.Errorf("SetString(%q) failed", corpus[i])
				}
				return sameValue(z.String(), wants[i])
			})
		}, func(b *testing.B) {
			z := newEric(ericExact)
			i := 0
			for b.Loop() {
				if _, ok := z.SetString(corpus[i]); !ok {
					b.Fatal("SetString")
				}
				if i++; i == n {
					i = 0
				}
			}
			sinkEric = z
		})
		excluded("F11IOSIMD", "govalues", "parse-"+tag, "19-digit max precision")

		// UnmarshalJSON
		addRow("F11IOSIMD", "shopspring", "unmarshaljson-"+tag, "", func() error {
			return eachIndex(n, func(i int) error {
				var d ss.Decimal
				if err := d.UnmarshalJSON(raw[i]); err != nil {
					return err
				}
				return sameValue(d.String(), wants[i])
			})
		}, func(b *testing.B) {
			i := 0
			for b.Loop() {
				var d ss.Decimal
				if err := d.UnmarshalJSON(raw[i]); err != nil {
					b.Fatal(err)
				}
				sinkSS = d
				if i++; i == n {
					i = 0
				}
			}
		})
		addRow("F11IOSIMD", "ericlagergren", "unmarshaljson-"+tag, "", func() error {
			z := newEric(ericExact)
			return eachIndex(n, func(i int) error {
				if err := z.UnmarshalJSON(raw[i]); err != nil {
					return err
				}
				return sameValue(z.String(), wants[i])
			})
		}, func(b *testing.B) {
			z := newEric(ericExact)
			i := 0
			for b.Loop() {
				if err := z.UnmarshalJSON(raw[i]); err != nil {
					b.Fatal(err)
				}
				if i++; i == n {
					i = 0
				}
			}
			sinkEric = z
		})

		// Scan
		addRow("F11IOSIMD", "shopspring", "scan-"+tag, "", func() error {
			return eachIndex(n, func(i int) error {
				var d ss.Decimal
				if err := d.Scan(raw[i]); err != nil {
					return err
				}
				return sameValue(d.String(), wants[i])
			})
		}, func(b *testing.B) {
			i := 0
			for b.Loop() {
				var d ss.Decimal
				if err := d.Scan(raw[i]); err != nil {
					b.Fatal(err)
				}
				sinkSS = d
				if i++; i == n {
					i = 0
				}
			}
		})
		addRow("F11IOSIMD", "apd", "scan-"+tag, "", func() error {
			return eachIndex(n, func(i int) error {
				var d apd.Decimal
				if err := d.Scan(raw[i]); err != nil {
					return err
				}
				return sameValue(d.String(), wants[i])
			})
		}, func(b *testing.B) {
			i := 0
			for b.Loop() {
				var d apd.Decimal
				if err := d.Scan(raw[i]); err != nil {
					b.Fatal(err)
				}
				sinkAPD = d
				if i++; i == n {
					i = 0
				}
			}
		})
	}

	// 2. AppendText at financial scales (govalues implements AppendText)
	for _, scaleVar := range []string{"1m-e2", "e4", "e6", "e8"} {
		corpus := workloads.F11AppendTextCorpus(scaleVar)
		gvVals, err := parseEach(corpus, gvParse)
		if err == nil {
			n := len(gvVals)
			addRow("F11IOSIMD", "govalues", "appendtext-"+scaleVar, "", func() error {
				var buf []byte
				return eachIndex(n, func(i int) error {
					var err error
					buf, err = gvVals[i].AppendText(buf[:0])
					if err != nil {
						return err
					}
					if string(buf) != corpus[i] {
						return fmt.Errorf("got %q, want %q", string(buf), corpus[i])
					}
					return nil
				})
			}, func(b *testing.B) {
				buf := make([]byte, 0, 64)
				i := 0
				for b.Loop() {
					var err error
					buf, err = gvVals[i].AppendText(buf[:0])
					if err != nil {
						b.Fatal(err)
					}
					sinkInt = len(buf)
					if i++; i == n {
						i = 0
					}
				}
			})
		}
	}

	// 3. Format via fmt.Fprintf (govalues, apd, ericlagergren)
	{
		fmtCorpus := workloads.PortfolioF4Inputs["fixed2dp"]
		n := len(fmtCorpus)
		wantFmt := make([]string, n)
		for i, s := range fmtCorpus {
			body := workloads.F4ExpectedFixed2dp(s)
			wantFmt[i] = strings.Repeat(" ", max(0, 12-len(body))) + body
		}
		if gvVals, err := parseEach(fmtCorpus, gvParse); err == nil {
			addRow("F11IOSIMD", "govalues", "format-fprintf", "", func() error {
				return eachIndex(n, func(i int) error {
					got := fmt.Sprintf("%12.2f", gvVals[i])
					if got != wantFmt[i] {
						return fmt.Errorf("got %q, want %q", got, wantFmt[i])
					}
					return nil
				})
			}, func(b *testing.B) {
				i := 0
				for b.Loop() {
					k, err := fmt.Fprintf(io.Discard, "%12.2f", gvVals[i])
					if err != nil {
						b.Fatal(err)
					}
					sinkInt = k
					if i++; i == n {
						i = 0
					}
				}
			})
		}
		if eVals, err := parseEach(fmtCorpus, ericParse(ericExact)); err == nil {
			addRow("F11IOSIMD", "ericlagergren", "format-fprintf", "", func() error {
				return eachIndex(n, func(i int) error {
					got := fmt.Sprintf("%12.2f", eVals[i])
					if got != wantFmt[i] {
						return fmt.Errorf("got %q, want %q", got, wantFmt[i])
					}
					return nil
				})
			}, func(b *testing.B) {
				i := 0
				for b.Loop() {
					k, err := fmt.Fprintf(io.Discard, "%12.2f", eVals[i])
					if err != nil {
						b.Fatal(err)
					}
					sinkInt = k
					if i++; i == n {
						i = 0
					}
				}
			})
		}
	}
}

func BenchmarkF11IOSIMD(b *testing.B) {
	workloads.BenchDecimalF11IOSIMD(b)
	runIncumbents(b, "F11IOSIMD")
}

// ------------------------------------------------------------ F12 GC & Batch

func init() {
	// 1. GC slice scan (1M live elements)
	addRow("F12GCBatch", "govalues", "gc-slice-1m", "pointer-free noscan 16B value slice", func() error {
		d, err := gv.New(1234567, 2)
		if err != nil {
			return err
		}
		return sameValue(d.String(), mustRat("12345.67"))
	}, func(b *testing.B) {
		slice := make([]gv.Decimal, workloads.F12GCSliceLen)
		for i := range slice {
			slice[i], _ = gv.New(int64(i+1), 2)
		}
		runtime.GC()
		b.ResetTimer()
		for b.Loop() {
			runtime.GC()
		}
		b.StopTimer()
		sinkGV = slice[len(slice)-1]
		runtime.KeepAlive(slice)
	})

	addRow("F12GCBatch", "apd", "gc-slice-1m", "1M live apd.Decimal slice", func() error {
		d := apd.New(1234567, -2)
		return sameValue(d.String(), mustRat("12345.67"))
	}, func(b *testing.B) {
		slice := make([]apd.Decimal, workloads.F12GCSliceLen)
		for i := range slice {
			slice[i] = *apd.New(int64(i+1), -2)
		}
		runtime.GC()
		b.ResetTimer()
		for b.Loop() {
			runtime.GC()
		}
		b.StopTimer()
		sinkAPD = slice[len(slice)-1]
		runtime.KeepAlive(slice)
	})

	addRow("F12GCBatch", "shopspring", "gc-slice-1m", "1M live shopspring.Decimal slice", func() error {
		d := ss.New(1234567, -2)
		return sameValue(d.String(), mustRat("12345.67"))
	}, func(b *testing.B) {
		slice := make([]ss.Decimal, workloads.F12GCSliceLen)
		for i := range slice {
			slice[i] = ss.New(int64(i+1), -2)
		}
		runtime.GC()
		b.ResetTimer()
		for b.Loop() {
			runtime.GC()
		}
		b.StopTimer()
		sinkSS = slice[len(slice)-1]
		runtime.KeepAlive(slice)
	})

	// 2. Same-scale and mixed-scale Sum (1000 values)
	for _, tc := range []struct {
		variant string
		inputs  []string
	}{
		{"sum-samescale-1k", workloads.F12SameScaleInputs()},
		{"sum-mixedscale-1k", workloads.PortfolioF2Inputs},
	} {
		want := new(big.Rat)
		for _, s := range tc.inputs {
			want.Add(want, mustRat(s))
		}
		// govalues
		{
			vals, _ := parseEach(tc.inputs, gvParse)
			addRow("F12GCBatch", "govalues", tc.variant, "gv.Sum", func() error {
				got, err := gv.Sum(vals...)
				if err != nil {
					return err
				}
				return sameValue(got.String(), want)
			}, func(b *testing.B) {
				for b.Loop() {
					var err error
					if sinkGV, err = gv.Sum(vals...); err != nil {
						b.Fatal(err)
					}
				}
			})
		}
		// shopspring
		{
			vals, _ := parseEach(tc.inputs, ssParse)
			addRow("F12GCBatch", "shopspring", tc.variant, "ss.Sum", func() error {
				got := ss.Sum(vals[0], vals[1:]...)
				return sameValue(got.String(), want)
			}, func(b *testing.B) {
				for b.Loop() {
					sinkSS = ss.Sum(vals[0], vals[1:]...)
				}
			})
		}
		// apd
		{
			vals, _ := parseEach(tc.inputs, apdParse)
			addRow("F12GCBatch", "apd", tc.variant, "in-place add loop", func() error {
				var acc apd.Decimal
				for i := range vals {
					if _, err := apdExact.Add(&acc, &acc, &vals[i]); err != nil {
						return err
					}
				}
				return sameValue(acc.String(), want)
			}, func(b *testing.B) {
				for b.Loop() {
					var acc apd.Decimal
					for i := range vals {
						if _, err := apdExact.Add(&acc, &acc, &vals[i]); err != nil {
							b.Fatal(err)
						}
					}
					sinkAPD = acc
				}
			})
		}
		// ericlagergren
		{
			vals, _ := parseEach(tc.inputs, ericParse(ericExact))
			addRow("F12GCBatch", "ericlagergren", tc.variant, "in-place add loop", func() error {
				acc := newEric(ericExact)
				for _, v := range vals {
					acc.Add(acc, v)
				}
				return sameValue(acc.String(), want)
			}, func(b *testing.B) {
				for b.Loop() {
					acc := newEric(ericExact)
					for _, v := range vals {
						acc.Add(acc, v)
					}
					sinkEric = acc
				}
			})
		}
	}
}

func BenchmarkF12GCBatch(b *testing.B) {
	workloads.BenchDecimalF12GCBatch(b)
	runIncumbents(b, "F12GCBatch")
}
