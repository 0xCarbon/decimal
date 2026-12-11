# Correct-rounding claims and how they are checked

An operation documented as correctly rounded returns, under a finite
context, the exact mathematical result rounded once in the context's mode,
with exact Conditions, including the direction. This page lists every such
claim made in the package documentation, README, ARCHITECTURE and `docs/`. Each row names the
argument the claim rests on, the test that checks that reduction or
enclosure, and the named cases that validate the public results against an
independent oracle; all of them run in every `go test` of the package.
No claim is an error bound; the decTest corpus and the random
differentials are additional spot checks. A test, `TestCorrectRoundingClaimsCiteReference`,
keeps this table complete against the documentation.

| Operations | Argument | Checker | Named cases |
| --- | --- | --- | --- |
| `Decimal.Sqrt`, `Context.Sqrt` | Reduction: the integer root r = ⌊√N⌋ of the scaled coefficient and its exact remainder decide whether the root is below, at or above the half-way point. | `TestSqrtKernelClass` | `TestSqrtAgainstBigOracle`, `TestSqrtTieCorpus`, `TestSqrtExactRoots`, `TestSqrtDeepStickyDigits` |
| `Decimal.Pow`, `Context.Pow` | Enclosure: truncated powers rounded down and up bracket the power; a shared (p+1)-digit prefix is accepted, otherwise the exact path decides. | `TestPowDirectedEnclosure`, `TestPowDigitBracket` | `TestPowAgainstBigOracle`, `TestPowZivMatchesExact`, `TestPowWitnesses` |
| `Context.Exp`, `Context.Ln`, `Context.Log10`, `Context.PowDecimal` | Enclosure: certified binary-ball bounds (`core/ball`) with Tier-1 zero-alloc stack evaluation (`p ≤ 34`) and Tier-2 doubling working precision (Paterson–Stockmeyer, AGM, and certified analytic tails) until the ball proves the rounding; exact results decided separately. | `TestBallConstantsEncloseOracle`, `TestExpMatchesOracleInEveryMode`, `TestLnLog10MatchOracleInEveryMode` | `TestExpMatchesOracleInEveryMode`, `TestLnLog10MatchOracleInEveryMode`, `TestPowDecimalExactCohortsAndTies`, `TestPowDecimalMatchesPowOnInt32`, `TestEvaluationRefinesAmbiguousStages` |
| `Context.Sin`, `Context.Cos`, `Context.Tan` | Reduction: the argument is reduced modulo π/2 against a certified binary-ball π (precomputed 4096-bit table or binary-splitting Chudnovsky beyond it), sin and cos are enclosed by Paterson–Stockmeyer series and cancellation-free angle doubling with certified tails, tan is the ball quotient, and working precision doubles until the ball proves the rounding. | `TestBallConstantsEncloseOracle`, `TestTrigonometricMatchesOracleInEveryMode`, `TestCosineEnclosesWideReducedIntervals` | `TestTrigonometricMatchesOracleInEveryMode`, `TestTrigonometricExactCasesAndDomains`, `TestTrigonometricTinyArguments`, `TestTrigonometricLargeArgumentsAndSaturation`, `TestCosineEnclosesWideReducedIntervals` |
| `Context.Asin`, `Context.Acos`, `Context.Atan`, `Context.Atan2` | Enclosure: certified binary-ball atan by π/2 − atan(1/a) above one and adaptive half-angle reduction plus Paterson–Stockmeyer series; asin a = 2·atan(a/(1+√((1−a)(1+a)))), acos from 2·atan(√((1−x)/(1+x))) with π − acos(−x) below zero, and atan2 from the atan of the smaller over the larger magnitude with certified π; no reduction modulo π/2; working precision doubles until the ball proves the rounding. | `TestBallConstantsEncloseOracle`, `TestTrigonometricMatchesOracleInEveryMode`, `TestTrigonometricBesideRoundingBoundaries` | `TestTrigonometricMatchesOracleInEveryMode`, `TestTrigonometricExactCasesAndDomains`, `TestTrigonometricTinyArguments` |
| `Context.Sinh`, `Context.Cosh`, `Context.Tanh`, `Context.Asinh`, `Context.Acosh`, `Context.Atanh` | Enclosure, without reduction modulo π/2: certified binary-ball sinh and cosh by Paterson–Stockmeyer series for small arguments and (E ∓ 1/E)/2 from the exp ball E above; tanh as sinh/cosh for small arguments and (1 − t)/(1 + t) with t = e^(−2a) above; asinh a = 2·atanh(a/(1+√(1+a²))) or ln(a + √(a²+1)); acosh x = 2·asinh(√((x−1)/2)); atanh by Paterson–Stockmeyer series or ½·ln((1+a)/(1−a)) with the ball logarithm; working precision doubles until the ball proves the rounding. | `TestBallConstantsEncloseOracle`, `TestHyperbolicMatchesOracleAcrossRegimes`, `TestHyperbolicNearDomainEdges` | `TestTrigonometricMatchesOracleInEveryMode`, `TestTrigonometricExactCasesAndDomains`, `TestTrigonometricTinyArguments`, `TestTrigonometricLargeArgumentsAndSaturation` |

`Decimal.Sqrt`, `Decimal.Pow` and the transcendental methods under
`ExactContext` return the exact value or refuse; every `Context` form
carries the claim under a finite precision, with or without a budget on
the context.
