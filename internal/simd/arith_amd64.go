// SPDX-License-Identifier: Apache-2.0

//go:build goexperiment.simd && amd64

package simd

// ActiveTier reports the highest runtime x86-64 SIMD tier available to kernels
// in this package ("avx512", "avx2", "avx", or "scalar").
//
// Wave 4 populates this file with vectorized batch/columnar Sum and multi-limb
// arithmetic kernels (Int64x8/Uint64x8, Int64x4/Uint64x4, Uint32x8.MulWidenEven)
// dispatched through HasAVX512() -> HasAVX2() -> HasAVX() -> scalar.
func ActiveTier() string {
	if HasAVX512() {
		return "avx512"
	}
	if HasAVX2() {
		return "avx2"
	}
	if HasAVX() {
		return "avx"
	}
	return "scalar"
}
