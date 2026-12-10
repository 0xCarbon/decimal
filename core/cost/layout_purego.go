// SPDX-License-Identifier: Apache-2.0

//go:build purego

package cost

// slowHolderBytes is the 3-word slice-header holder allocated per slow Decimal
// under -tags purego.
const slowHolderBytes = 3 * wordBytes
