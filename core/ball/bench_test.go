// SPDX-License-Identifier: Apache-2.0

package ball_test

import (
	"testing"

	"github.com/0xCarbon/decimal/core/arith"
	"github.com/0xCarbon/decimal/core/ball"
)

var (
	benchSinkLo   uint64
	benchSinkHi   uint64
	benchSinkExp  int32
	benchSinkBall ball.Ball
)

// Full end-to-end decimal -> Ball128 -> op -> RoundToDecimalInline benchmarks (p=16).

func BenchmarkExp_p16(b *testing.B) {
	b.ReportAllocs()
	var lo, hi uint64
	var e int32
	for b.Loop() {
		x := ball.FromDecimalInline128(1234567890123456, 0, -15, false) // 1.234567890123456
		lo, hi, e, _, _, _, _ = x.Exp().RoundToDecimalInline(16, arith.TiesToEven)
	}
	benchSinkLo, benchSinkHi, benchSinkExp = lo, hi, e
}

func BenchmarkAtan_p16(b *testing.B) {
	b.ReportAllocs()
	var lo, hi uint64
	var e int32
	for b.Loop() {
		x := ball.FromDecimalInline128(1234567890123456, 0, -15, false)
		lo, hi, e, _, _, _, _ = x.Atan().RoundToDecimalInline(16, arith.TiesToEven)
	}
	benchSinkLo, benchSinkHi, benchSinkExp = lo, hi, e
}

func BenchmarkSin_p16(b *testing.B) {
	b.ReportAllocs()
	var lo, hi uint64
	var e int32
	for b.Loop() {
		x := ball.FromDecimalInline128(1234567890123456, 0, -15, false)
		lo, hi, e, _, _, _, _ = x.Sin().RoundToDecimalInline(16, arith.TiesToEven)
	}
	benchSinkLo, benchSinkHi, benchSinkExp = lo, hi, e
}

func BenchmarkLn_p16(b *testing.B) {
	b.ReportAllocs()
	var lo, hi uint64
	var e int32
	for b.Loop() {
		x := ball.FromDecimalInline128(2718281828459045, 0, -15, false)
		lo, hi, e, _, _, _, _ = x.Ln().RoundToDecimalInline(16, arith.TiesToEven)
	}
	benchSinkLo, benchSinkHi, benchSinkExp = lo, hi, e
}

// Full end-to-end decimal -> Ball256 -> op -> RoundToDecimalInline benchmarks (p=34).

func BenchmarkExp_p34(b *testing.B) {
	b.ReportAllocs()
	var lo, hi uint64
	var e int32
	for b.Loop() {
		x := ball.FromDecimalInline256(1234567890123456, 0, -15, false)
		lo, hi, e, _, _, _, _ = x.Exp().RoundToDecimalInline(34, arith.TiesToEven)
	}
	benchSinkLo, benchSinkHi, benchSinkExp = lo, hi, e
}

func BenchmarkLn_p34(b *testing.B) {
	b.ReportAllocs()
	var lo, hi uint64
	var e int32
	for b.Loop() {
		x := ball.FromDecimalInline256(2718281828459045, 0, -15, false)
		lo, hi, e, _, _, _, _ = x.Ln().RoundToDecimalInline(34, arith.TiesToEven)
	}
	benchSinkLo, benchSinkHi, benchSinkExp = lo, hi, e
}

func BenchmarkAtan_p34(b *testing.B) {
	b.ReportAllocs()
	var lo, hi uint64
	var e int32
	for b.Loop() {
		x := ball.FromDecimalInline256(1234567890123456, 0, -15, false)
		lo, hi, e, _, _, _, _ = x.Atan().RoundToDecimalInline(34, arith.TiesToEven)
	}
	benchSinkLo, benchSinkHi, benchSinkExp = lo, hi, e
}

func BenchmarkSin_p34(b *testing.B) {
	b.ReportAllocs()
	var lo, hi uint64
	var e int32
	for b.Loop() {
		x := ball.FromDecimalInline256(1234567890123456, 0, -15, false)
		lo, hi, e, _, _, _, _ = x.Sin().RoundToDecimalInline(34, arith.TiesToEven)
	}
	benchSinkLo, benchSinkHi, benchSinkExp = lo, hi, e
}

func BenchmarkTan_p34(b *testing.B) {
	b.ReportAllocs()
	var lo, hi uint64
	var e int32
	for b.Loop() {
		x := ball.FromDecimalInline256(1234567890123456, 0, -15, false)
		lo, hi, e, _, _, _, _ = x.Tan().RoundToDecimalInline(34, arith.TiesToEven)
	}
	benchSinkLo, benchSinkHi, benchSinkExp = lo, hi, e
}

func BenchmarkTanh_p34(b *testing.B) {
	b.ReportAllocs()
	var lo, hi uint64
	var e int32
	for b.Loop() {
		x := ball.FromDecimalInline256(1234567890123456, 0, -15, false)
		lo, hi, e, _, _, _, _ = x.Tanh().RoundToDecimalInline(34, arith.TiesToEven)
	}
	benchSinkLo, benchSinkHi, benchSinkExp = lo, hi, e
}

// Tier-2 arbitrary-precision benchmarks (p=100 with reusable Workspace).

func BenchmarkExp_p100(b *testing.B) {
	b.ReportAllocs()
	ws := ball.NewWorkspace(0)
	coeff := []uint64{1234567890123456}
	var out ball.Ball
	for b.Loop() {
		ws.Reset()
		x := ball.DecimalToBall(ws, coeff, -15, false, 384)
		out = ball.Exp(ws, x, 384)
		_, _, _, _, _ = ball.BallRoundDecimal(ws, out, 100, 0, false)
	}
	benchSinkBall = out
}

func BenchmarkAtan_p100(b *testing.B) {
	b.ReportAllocs()
	ws := ball.NewWorkspace(0)
	coeff := []uint64{1234567890123456}
	var out ball.Ball
	for b.Loop() {
		ws.Reset()
		x := ball.DecimalToBall(ws, coeff, -15, false, 384)
		out = ball.Atan(ws, x, 384)
		_, _, _, _, _ = ball.BallRoundDecimal(ws, out, 100, 0, false)
	}
	benchSinkBall = out
}
