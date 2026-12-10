// SPDX-License-Identifier: Apache-2.0

//go:build !goexperiment.simd || (!amd64 && !arm64)

package simd

// ActiveTier reports the active execution tier ("scalar") when GOEXPERIMENT=simd
// is disabled or when compiling for targets without dedicated archsimd kernels.
//
// Wave 4 populates this file with bit-identical scalar twins for batch/columnar
// and multi-limb arithmetic kernels.
func ActiveTier() string { return "scalar" }
