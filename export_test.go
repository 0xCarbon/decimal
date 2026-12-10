// SPDX-License-Identifier: Apache-2.0

package decimal

// ValidRepresentationForTest exposes the representation invariant to the
// external public-API fuzz suite. It exists only in the test build.
func ValidRepresentationForTest(d Decimal) bool { return d.validRepresentation() }
