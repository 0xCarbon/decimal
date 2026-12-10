// SPDX-License-Identifier: Apache-2.0

//go:build !purego

package cost

// slowHolderBytes is zero under the default single-alloc noscan Decimal layout.
const slowHolderBytes = 0
