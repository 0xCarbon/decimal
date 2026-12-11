// SPDX-License-Identifier: Apache-2.0

//go:build goexperiment.simd && amd64

package simd

import "testing"

func TestAMD64ArithTiersMatchScalar(t *testing.T) {
	t.Parallel()
	tiers := []struct {
		name      string
		supported bool
		kernels   arithKernelSet
	}{
		{
			name:      "avx",
			supported: HasAVX(),
			kernels: arithKernelSet{
				name:             "avx",
				sumDec64:         SumDec64PairsAVX,
				sumDec64Mixed:    SumDec64PairsMixedAVX,
				sumDecQuads:      SumDecimalQuadsAVX,
				sumDecQuadsMixed: SumDecimalQuadsMixedAVX,
				addDec64:         AddDec64PairsAVX,
				subDec64:         SubDec64PairsAVX,
				cmpDec64:         CmpDec64PairsAVX,
				sumInt64:         SumInt64AVX,
				addInt64:         AddSliceInt64AVX,
				subInt64:         SubSliceInt64AVX,
				cmpInt64:         CmpSliceInt64AVX,
				scaleAccumU32:    ScaleAccumUint32AVX,
				scaleU32ToU64:    ScaleUint32ToUint64AVX,
				limbAdd18:        LimbAddBase18AVX,
				limbSub18:        LimbSubBase18AVX,
				limbCmp18:        LimbCmpBase18AVX,
				limbMulSmall18:   LimbMulSmallBase18AVX,
				limbMulAdd9:      LimbMulAddBase9AVX,
			},
		},
		{
			name:      "avx2",
			supported: HasAVX2(),
			kernels: arithKernelSet{
				name:             "avx2",
				sumDec64:         SumDec64PairsAVX2,
				sumDec64Mixed:    SumDec64PairsMixedAVX2,
				sumDecQuads:      SumDecimalQuadsAVX2,
				sumDecQuadsMixed: SumDecimalQuadsMixedAVX2,
				addDec64:         AddDec64PairsAVX2,
				subDec64:         SubDec64PairsAVX2,
				cmpDec64:         CmpDec64PairsAVX2,
				sumInt64:         SumInt64AVX2,
				addInt64:         AddSliceInt64AVX2,
				subInt64:         SubSliceInt64AVX2,
				cmpInt64:         CmpSliceInt64AVX2,
				scaleAccumU32:    ScaleAccumUint32AVX2,
				scaleU32ToU64:    ScaleUint32ToUint64AVX2,
				limbAdd18:        LimbAddBase18AVX2,
				limbSub18:        LimbSubBase18AVX2,
				limbCmp18:        LimbCmpBase18AVX2,
				limbMulSmall18:   LimbMulSmallBase18AVX2,
				limbMulAdd9:      LimbMulAddBase9AVX2,
			},
		},
		{
			name:      "avx512",
			supported: HasAVX512(),
			kernels: arithKernelSet{
				name:             "avx512",
				sumDec64:         SumDec64PairsAVX512,
				sumDec64Mixed:    SumDec64PairsMixedAVX512,
				sumDecQuads:      SumDecimalQuadsAVX512,
				sumDecQuadsMixed: SumDecimalQuadsMixedAVX512,
				addDec64:         AddDec64PairsAVX512,
				subDec64:         SubDec64PairsAVX512,
				cmpDec64:         CmpDec64PairsAVX512,
				sumInt64:         SumInt64AVX512,
				addInt64:         AddSliceInt64AVX512,
				subInt64:         SubSliceInt64AVX512,
				cmpInt64:         CmpSliceInt64AVX512,
				scaleAccumU32:    ScaleAccumUint32AVX512,
				scaleU32ToU64:    ScaleUint32ToUint64AVX512,
				limbAdd18:        LimbAddBase18AVX512,
				limbSub18:        LimbSubBase18AVX512,
				limbCmp18:        LimbCmpBase18AVX512,
				limbMulSmall18:   LimbMulSmallBase18AVX512,
				limbMulAdd9:      LimbMulAddBase9AVX512,
			},
		},
	}

	for _, tr := range tiers {
		t.Run(tr.name, func(t *testing.T) {
			t.Parallel()
			if !tr.supported {
				t.Skipf("CPU does not support %s", tr.name)
			}
			runArithDifferentialSuite(t, tr.kernels)
		})
	}
}
