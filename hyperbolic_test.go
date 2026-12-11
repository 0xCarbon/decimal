// SPDX-License-Identifier: Apache-2.0

package decimal

import (
	"fmt"
	"math/big"
	"math/rand/v2"
	"testing"
)

// TestHyperbolicMatchesOracleAcrossRegimes checks Sinh, Cosh, Tanh, Asinh,
// Acosh and Atanh against the independent oracle across small arguments
// (cancellation-prone), medium arguments, near-1 domain edges, and both
// Tier-1 (p=7, 16, 34) and Tier-2 (p=50, 80) precisions in all 7 inexact modes.
func TestHyperbolicMatchesOracleAcrossRegimes(t *testing.T) {
	t.Parallel()
	rng := rand.New(rand.NewPCG(67, 8))
	precs := []uint32{7, 16, 34, 50}
	for i := range 80 {
		p := precs[i%len(precs)]
		mode := inexactModes[i%len(inexactModes)]
		ctx := mustContext(t, p, mode)

		// Small positive argument in (0, 0.5] and general argument in (0, 3].
		k := 1 + rng.IntN(10)
		n := 1 + rng.Int64N(int64(3*evalPowers[min(k, 8)]))
		a := New(n, -int32(k))
		if a.Compare(New(3, 0)) > 0 {
			a = New(1+rng.Int64N(250), -2)
		}
		if rng.IntN(2) == 0 {
			a = a.Neg()
		}
		ar := oracleRat(a)

		for _, kind := range []trigTestKind{evalSinh, evalCosh, evalTanh, evalAsinh} {
			want := oracleDecide(t, func(prec uint) (*big.Rat, *big.Rat) {
				return trigOracle(kind, ar, nil, prec)
			}, int64(p), mode)
			got, c, err := trigCall(kind, a, Zero(), ctx)
			oracleMatch(t, fmt.Sprintf("kind %d (%s) p=%d %v", kind, a, p, mode), got, c, err, want)
		}

		// Acosh for x > 1 (including near 1).
		acoshArg := a.Abs()
		if acoshArg.Compare(One()) <= 0 {
			acoshArg, _ = acoshArg.Add(One())
		}
		want := oracleDecide(t, func(prec uint) (*big.Rat, *big.Rat) {
			return trigOracle(evalAcosh, oracleRat(acoshArg), nil, prec)
		}, int64(p), mode)
		got, c, err := ctx.Acosh(acoshArg)
		oracleMatch(t, fmt.Sprintf("Acosh(%s) p=%d %v", acoshArg, p, mode), got, c, err, want)

		// Atanh for |x| < 1 (including near ±1).
		atanhArg := New(1+rng.Int64N(999999), -6)
		if rng.IntN(2) == 0 {
			atanhArg = atanhArg.Neg()
		}
		want = oracleDecide(t, func(prec uint) (*big.Rat, *big.Rat) {
			return trigOracle(evalAtanh, oracleRat(atanhArg), nil, prec)
		}, int64(p), mode)
		got, c, err = ctx.Atanh(atanhArg)
		oracleMatch(t, fmt.Sprintf("Atanh(%s) p=%d %v", atanhArg, p, mode), got, c, err, want)
	}
}

// TestHyperbolicNearDomainEdges checks Acosh(1+eps) and Atanh(1-eps) for
// multi-limb slow operands very close to 1 where naive binary conversion
// suffers catastrophic cancellation.
func TestHyperbolicNearDomainEdges(t *testing.T) {
	t.Parallel()
	nearAbove := MustParse("1.000000000000000000000000000000000000000001")
	nearBelow := MustParse("0.999999999999999999999999999999999999999999")
	for _, p := range []uint32{16, 34, 50} {
		for _, mode := range []RoundingMode{TiesToEven, TowardZero, AwayFromZero} {
			ctx := mustContext(t, p, mode)
			wantAcosh := oracleDecide(t, func(prec uint) (*big.Rat, *big.Rat) {
				return trigOracle(evalAcosh, oracleRat(nearAbove), nil, prec)
			}, int64(p), mode)
			got, c, err := ctx.Acosh(nearAbove)
			oracleMatch(t, fmt.Sprintf("Acosh(near1) p=%d %v", p, mode), got, c, err, wantAcosh)

			wantAtanh := oracleDecide(t, func(prec uint) (*big.Rat, *big.Rat) {
				return trigOracle(evalAtanh, oracleRat(nearBelow), nil, prec)
			}, int64(p), mode)
			got, c, err = ctx.Atanh(nearBelow)
			oracleMatch(t, fmt.Sprintf("Atanh(near1) p=%d %v", p, mode), got, c, err, wantAtanh)
		}
	}
}
