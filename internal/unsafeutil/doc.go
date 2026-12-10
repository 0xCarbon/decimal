// SPDX-License-Identifier: Apache-2.0

// Package unsafeutil isolates the repository's narrowly scoped, audited use of
// package unsafe behind a portable //go:build purego twin. No other package in
// the module may import unsafe.
package unsafeutil
