// SPDX-License-Identifier: Apache-2.0

//go:build goexperiment.simd && arm64

package simd

// ActiveTier reports the SIMD tier available to kernels on arm64 ("neon").
//
// Wave 4 populates this file with baseline 128-bit NEON batch/columnar Sum and
// multi-limb arithmetic kernels (Int64x2/Uint64x2).
func ActiveTier() string { return "neon" }
