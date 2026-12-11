// SPDX-License-Identifier: Apache-2.0

package decimal

import (
	"math"
	"math/big"

	"github.com/0xCarbon/decimal/core/ball"
	"github.com/0xCarbon/decimal/core/limbs"
)

// Session is a goroutine-local decimal evaluation session derived from a
// Context. It accumulates sticky GDA Conditions across a chain of operations,
// latches the first error, and short-circuits subsequent operations once an
// error is latched so multi-step formulas require only one Err check at the
// end.
//
// A Session retains reusable internal scratch buffers across calls and Reset
// cycles. Unlike Context and Decimal, a Session is mutable and must not be
// shared concurrently across goroutines.
type Session struct {
	ctx        Context
	conditions Conditions
	err        error

	// Reusable scratch buffers and Tier-2 ball workspace across calls.
	limbScratch []uint32
	wideScratch []uint64
	ballWS      ball.Workspace
}

// NewSession creates a goroutine-local evaluation Session bound to c.
func (c Context) NewSession() *Session {
	return &Session{ctx: c}
}

// Context returns the immutable Context bound to the session.
func (s *Session) Context() Context {
	return s.ctx
}

// Conditions returns the sticky bitwise union of all GDA Conditions raised
// since the session was created or last reset/cleared.
func (s *Session) Conditions() Conditions {
	return s.conditions
}

// Err returns the first error latched by the session, or nil if every
// operation succeeded.
func (s *Session) Err() error {
	return s.err
}

// Reset clears the session's sticky conditions and latched error while
// retaining internal scratch buffer capacity for reuse.
func (s *Session) Reset() {
	s.conditions = 0
	s.err = nil
	s.limbScratch = s.limbScratch[:0]
	s.wideScratch = s.wideScratch[:0]
	s.ballWS.Reset()
}

// ClearConditions clears the sticky Conditions without clearing any latched error.
func (s *Session) ClearConditions() {
	s.conditions = 0
}

func (s *Session) record(d Decimal, c Conditions, err error) Decimal {
	s.conditions |= c
	if err != nil {
		s.err = err
		return Decimal{}
	}
	return d
}

// Add returns x + y under the session's Context, or Decimal{} if s.Err() != nil.
func (s *Session) Add(x, y Decimal) Decimal {
	if s.err != nil {
		return Decimal{}
	}
	return s.record(s.ctx.Add(x, y))
}

// Sub returns x - y under the session's Context, or Decimal{} if s.Err() != nil.
func (s *Session) Sub(x, y Decimal) Decimal {
	if s.err != nil {
		return Decimal{}
	}
	return s.record(s.ctx.Sub(x, y))
}

func (s *Session) ensureWideScratch(n int) []uint64 {
	if cap(s.wideScratch) < n {
		s.wideScratch = make([]uint64, n)
	}
	return s.wideScratch[:n]
}

// Mul returns x * y under the session's Context, or Decimal{} if s.Err() != nil.
func (s *Session) Mul(x, y Decimal) Decimal {
	if s.err != nil {
		return Decimal{}
	}
	if s.ctx.precision == 0 && x.slow != nil && y.slow != nil {
		e := int64(x.exponent()) + int64(y.exponent())
		if e >= math.MinInt32 && e <= math.MaxInt32 {
			na, nb := len(x.slowLimbs()), len(y.slowLimbs())
			var need int
			if na == nb && &x.slowLimbs()[0] == &y.slowLimbs()[0] {
				need = limbs.SqrScratch(na)
			} else {
				need = limbs.MulScratch(na, nb)
			}
			var scratch []uint64
			if need > 512 {
				scratch = s.ensureWideScratch(need)
			}
			res, err := x.multiplyLimbsWithScratch(y, s.ctx.limits(), "Context.Mul", int32(e), scratch)
			return s.record(res, 0, err)
		}
	}
	return s.record(s.ctx.Mul(x, y))
}

// Div returns x / y under the session's Context, or Decimal{} if s.Err() != nil.
func (s *Session) Div(x, y Decimal) Decimal {
	if s.err != nil {
		return Decimal{}
	}
	return s.record(s.ctx.Div(x, y))
}

// DivToExponent returns x / y rounded once to exponent under the session's
// Context, or Decimal{} if s.Err() != nil.
func (s *Session) DivToExponent(x, y Decimal, exponent int32) Decimal {
	if s.err != nil {
		return Decimal{}
	}
	return s.record(s.ctx.DivToExponent(x, y, exponent))
}

// Quo returns the truncated integer quotient of x / y under the session's
// Context, or Decimal{} if s.Err() != nil.
func (s *Session) Quo(x, y Decimal) Decimal {
	if s.err != nil {
		return Decimal{}
	}
	return s.record(s.ctx.Quo(x, y))
}

// Rem returns the exact remainder x - Quo(x,y)*y under the session's Context,
// or Decimal{} if s.Err() != nil.
func (s *Session) Rem(x, y Decimal) Decimal {
	if s.err != nil {
		return Decimal{}
	}
	return s.record(s.ctx.Rem(x, y))
}

// RemNear returns the exact IEEE/GDA remainder-near of x / y under the
// session's Context, or Decimal{} if s.Err() != nil.
func (s *Session) RemNear(x, y Decimal) Decimal {
	if s.err != nil {
		return Decimal{}
	}
	return s.record(s.ctx.RemNear(x, y))
}

// FMA returns x*y + z rounded once under the session's Context, or Decimal{}
// if s.Err() != nil.
func (s *Session) FMA(x, y, z Decimal) Decimal {
	if s.err != nil {
		return Decimal{}
	}
	return s.record(s.ctx.FMA(x, y, z))
}

// Sum returns the sum of values under the session's Context, or Decimal{} if
// s.Err() != nil.
func (s *Session) Sum(values ...Decimal) Decimal {
	if s.err != nil {
		return Decimal{}
	}
	return s.record(s.ctx.Sum(values...))
}

// Dot returns the dot product of xs and ys under the session's Context, or
// Decimal{} if s.Err() != nil.
func (s *Session) Dot(xs, ys []Decimal) Decimal {
	if s.err != nil {
		return Decimal{}
	}
	return s.record(s.ctx.Dot(xs, ys))
}

// Quantize rounds d to targetExponent under the session's Context, or returns
// Decimal{} if s.Err() != nil.
func (s *Session) Quantize(d Decimal, targetExponent int32) Decimal {
	if s.err != nil {
		return Decimal{}
	}
	return s.record(s.ctx.Quantize(d, targetExponent))
}

// Round rounds d to places decimal places under the session's Context, or
// returns Decimal{} if s.Err() != nil.
func (s *Session) Round(d Decimal, places int32) Decimal {
	if s.err != nil {
		return Decimal{}
	}
	return s.record(s.ctx.Round(d, places))
}

// RoundToPrecision rounds d to the session Context's precision, or returns
// Decimal{} if s.Err() != nil.
func (s *Session) RoundToPrecision(d Decimal) Decimal {
	if s.err != nil {
		return Decimal{}
	}
	return s.record(s.ctx.RoundToPrecision(d))
}

// RoundToIntegral rounds d to stored exponent 0 under the session's Context,
// or returns Decimal{} if s.Err() != nil.
func (s *Session) RoundToIntegral(d Decimal) Decimal {
	if s.err != nil {
		return Decimal{}
	}
	return s.record(s.ctx.RoundToIntegral(d))
}

// RoundToMultiple rounds d to the nearest multiple of m under the session's
// Context, or returns Decimal{} if s.Err() != nil.
func (s *Session) RoundToMultiple(d, m Decimal) Decimal {
	if s.err != nil {
		return Decimal{}
	}
	return s.record(s.ctx.RoundToMultiple(d, m))
}

// Sqrt returns the square root of x under the session's Context.
func (s *Session) Sqrt(x Decimal) Decimal {
	if s.err != nil {
		return Decimal{}
	}
	return s.record(s.ctx.Sqrt(x))
}

// Pow returns x^n under the session's Context.
func (s *Session) Pow(x Decimal, n int32) Decimal {
	if s.err != nil {
		return Decimal{}
	}
	return s.record(s.ctx.Pow(x, n))
}

// PowDecimal returns x^y under the session's Context.
func (s *Session) PowDecimal(x, y Decimal) Decimal {
	if s.err != nil {
		return Decimal{}
	}
	return s.record(x.powDecimal(y, s.ctx, &s.ballWS, "Context.PowDecimal"))
}

// Exp returns e^x under the session's Context.
func (s *Session) Exp(x Decimal) Decimal {
	if s.err != nil {
		return Decimal{}
	}
	return s.record(x.exp(s.ctx, &s.ballWS, "Context.Exp"))
}

// Ln returns the natural logarithm of x under the session's Context.
func (s *Session) Ln(x Decimal) Decimal {
	if s.err != nil {
		return Decimal{}
	}
	return s.record(x.ln(s.ctx, &s.ballWS, false, "Context.Ln"))
}

// Log10 returns the base-10 logarithm of x under the session's Context.
func (s *Session) Log10(x Decimal) Decimal {
	if s.err != nil {
		return Decimal{}
	}
	return s.record(x.ln(s.ctx, &s.ballWS, true, "Context.Log10"))
}

// Sin returns sin(x) (in radians) under the session's Context.
func (s *Session) Sin(x Decimal) Decimal {
	if s.err != nil {
		return Decimal{}
	}
	return s.record(x.sin(s.ctx, &s.ballWS, "Context.Sin"))
}

// Cos returns cos(x) (in radians) under the session's Context.
func (s *Session) Cos(x Decimal) Decimal {
	if s.err != nil {
		return Decimal{}
	}
	return s.record(x.cos(s.ctx, &s.ballWS, "Context.Cos"))
}

// Tan returns tan(x) (in radians) under the session's Context.
func (s *Session) Tan(x Decimal) Decimal {
	if s.err != nil {
		return Decimal{}
	}
	return s.record(x.tan(s.ctx, &s.ballWS, "Context.Tan"))
}

// Asin returns arcsin(x) under the session's Context.
func (s *Session) Asin(x Decimal) Decimal {
	if s.err != nil {
		return Decimal{}
	}
	return s.record(x.asin(s.ctx, &s.ballWS, "Context.Asin"))
}

// Acos returns arccos(x) under the session's Context.
func (s *Session) Acos(x Decimal) Decimal {
	if s.err != nil {
		return Decimal{}
	}
	return s.record(x.acos(s.ctx, &s.ballWS, "Context.Acos"))
}

// Atan returns arctan(x) under the session's Context.
func (s *Session) Atan(x Decimal) Decimal {
	if s.err != nil {
		return Decimal{}
	}
	return s.record(x.atan(s.ctx, &s.ballWS, "Context.Atan"))
}

// Atan2 returns atan2(y, x) under the session's Context.
func (s *Session) Atan2(y, x Decimal) Decimal {
	if s.err != nil {
		return Decimal{}
	}
	return s.record(y.atan2(x, s.ctx, &s.ballWS, "Context.Atan2"))
}

// Sinh returns sinh(x) under the session's Context.
func (s *Session) Sinh(x Decimal) Decimal {
	if s.err != nil {
		return Decimal{}
	}
	return s.record(x.sinh(s.ctx, &s.ballWS, "Context.Sinh"))
}

// Cosh returns cosh(x) under the session's Context.
func (s *Session) Cosh(x Decimal) Decimal {
	if s.err != nil {
		return Decimal{}
	}
	return s.record(x.cosh(s.ctx, &s.ballWS, "Context.Cosh"))
}

// Tanh returns tanh(x) under the session's Context.
func (s *Session) Tanh(x Decimal) Decimal {
	if s.err != nil {
		return Decimal{}
	}
	return s.record(x.tanh(s.ctx, &s.ballWS, "Context.Tanh"))
}

// Asinh returns asinh(x) under the session's Context.
func (s *Session) Asinh(x Decimal) Decimal {
	if s.err != nil {
		return Decimal{}
	}
	return s.record(x.asinh(s.ctx, &s.ballWS, "Context.Asinh"))
}

// Acosh returns acosh(x) under the session's Context.
func (s *Session) Acosh(x Decimal) Decimal {
	if s.err != nil {
		return Decimal{}
	}
	return s.record(x.acosh(s.ctx, &s.ballWS, "Context.Acosh"))
}

// Atanh returns atanh(x) under the session's Context.
func (s *Session) Atanh(x Decimal) Decimal {
	if s.err != nil {
		return Decimal{}
	}
	return s.record(x.atanh(s.ctx, &s.ballWS, "Context.Atanh"))
}

// FromRat converts r under the session's Context.
func (s *Session) FromRat(r *big.Rat) Decimal {
	if s.err != nil {
		return Decimal{}
	}
	return s.record(s.ctx.FromRat(r))
}

// FromFloat64 converts f under the session's Context.
func (s *Session) FromFloat64(f float64) Decimal {
	if s.err != nil {
		return Decimal{}
	}
	return s.record(s.ctx.FromFloat64(f))
}

// Parse parses src under the session's Context.
func (s *Session) Parse(src string) Decimal {
	if s.err != nil {
		return Decimal{}
	}
	return s.record(ParseContext(s.ctx, src))
}
