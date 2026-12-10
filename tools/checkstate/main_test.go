// SPDX-License-Identifier: Apache-2.0

package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func writeFiles(t *testing.T, root string, files map[string]string) {
	t.Helper()
	for rel, content := range files {
		full := filepath.Join(root, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(full), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
}

func auditSource(t *testing.T, src string) []string {
	t.Helper()
	dir := t.TempDir()
	writeFiles(t, dir, map[string]string{
		"lib.go": src,
		// Test files are outside the audit even when they hold state.
		"lib_test.go": "package d\nvar Hits int\nfunc init() { Hits++; panic(1) }\n",
	})
	findings, err := auditDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	return findings
}

// TestStateAuditRejectsEachViolation is the deliberate-failure control for
// the audit: each fixture seeds one violation that must be named, including
// every shape a name-based audit would miss.
func TestStateAuditRejectsEachViolation(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct{ name, src, want string }{
		{"counter", "package d\nvar calls int\nfunc F() { calls++ }\n", "write to package variable calls"},
		{"assign", "package d\nvar mode = 1\nfunc Set(m int) { mode = m }\n", "write to package variable mode"},
		{"table-element", "package d\nvar table = [2]int{1, 2}\nfunc F() { table[1] = 3 }\n", "write to package variable table"},
		{"field", "package d\nvar cfg struct{ p int }\nfunc F() { cfg.p = 3 }\n", "write to package variable cfg"},
		{"address", "package d\nvar table [2]int\nfunc F() *int { return &table[0] }\n", "address of package variable table"},
		{"exported-knob", "package d\nvar DivisionPrecision = 16\nfunc P() int { return DivisionPrecision }\n", "exported package variable DivisionPrecision"},
		{"slice-type", "package d\nvar names = []string{\"a\"}\nfunc N() string { return names[0] }\n", "package variable names has reference type"},
		{"map-type", "package d\nvar seen = map[int]bool{}\nfunc S(i int) bool { return seen[i] }\n", "package variable seen has reference type"},
		{"func-literal-initializer", "package d\nvar calls int\nvar bump = func() { calls++ }\n", "write to package variable calls"},
		{"pointer-receiver-method", "package d\nimport \"sync/atomic\"\nvar hits atomic.Int64\nfunc F() { hits.Add(1) }\n", "pointer-receiver method on package variable hits"},
		{"method-value", "package d\nimport \"sync/atomic\"\nvar hits atomic.Int64\nfunc F() { add := hits.Add; add(1) }\n", "pointer-receiver method on package variable hits"},
		{"alias-slice", "package d\nvar table [4]byte\nfunc F() { s := table[:]; s[0] = 1 }\n", "aliasing slice of package variable table"},
		{"copy-into", "package d\nvar table [4]byte\nfunc F(b []byte) { copy(table[:], b) }\n", "aliasing slice of package variable table"},
		{"range-assign", "package d\nvar last int\nfunc F(xs []int) { for _, last = range xs {} }\n", "write to package variable last"},
		{"inner-shadow", "package d\nvar calls int\nfunc F() { { calls := 1; _ = calls }; calls++ }\n", "write to package variable calls"},
		{"init", "package d\nfunc init() {}\n", "init function"},
		{"panic", "package d\nfunc Parse() { panic(\"x\") }\n", "panic outside a Must function (Parse)"},
		{"panic-mustard", "package d\nfunc Mustard() { panic(\"x\") }\n", "panic outside a Must function (Mustard)"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			findings := auditSource(t, tc.src)
			found := false
			for _, f := range findings {
				found = found || strings.Contains(f, tc.want)
			}
			if !found {
				t.Fatalf("findings %q, want one containing %q", findings, tc.want)
			}
		})
	}
}

func TestStateAuditAcceptsReadOnlyTablesAndMust(t *testing.T) {
	t.Parallel()
	src := `package d

import "strings"

var powers = [3]uint32{1, 10, 100}
var names = [...]string{"a", "b"}
var spaces = strings.Repeat(" ", 8)
var wide = func() (table [3]uint64) {
	for i := range table {
		table[i] = uint64(i)
	}
	return table
}()
var _ = powers

func Pow(i int) uint32   { return powers[i] }
func Name(i int) string  { return names[i] }
func Pad(n int) string   { return spaces[:n] }
func Wide(i int) uint64  { return wide[i] }
func Shadow() int        { powers := 3; powers++; return powers }
func Param(names []string) { names[0] = "x" }
func MustParse(s string) int {
	if s == "" {
		panic("empty")
	}
	return len(s)
}
`
	if findings := auditSource(t, src); len(findings) != 0 {
		t.Fatalf("read-only library flagged: %q", findings)
	}
}

// TestStateAuditCoversEveryBuildConfiguration pins that files selected only by
// the scalar profile, by 386, by arm64, by wasm, or by purego are audited too,
// not just the host's selection.
func TestStateAuditCoversEveryBuildConfiguration(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct{ name, constraint string }{
		{"scalar-only", "//go:build !goexperiment.simd"},
		{"simd-only", "//go:build goexperiment.simd"},
		{"386-only", "//go:build 386"},
		{"wasm-only", "//go:build wasm"},
		{"arm64-only", "//go:build arm64"},
		{"purego-only", "//go:build purego"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			dir := t.TempDir()
			writeFiles(t, dir, map[string]string{
				"lib.go":   "package d\nfunc F() int { return 1 }\n",
				"state.go": tc.constraint + "\n\npackage d\nvar calls int\nfunc G() { calls++ }\n",
			})
			findings, err := auditDir(dir)
			if err != nil {
				t.Fatal(err)
			}
			if len(findings) != 1 || !strings.Contains(findings[0], "write to package variable calls") {
				t.Fatalf("findings %q, want the %s write", findings, tc.name)
			}
		})
	}
}

// TestStateAuditCoversCoreAndInternalSubpackages verifies that checkstate
// audits root, core/..., and internal/... (including cross-package in-module
// imports and cross-arch arm64 simd/archsimd files) while excluding tools/ and
// benchmarks/.
func TestStateAuditCoversCoreAndInternalSubpackages(t *testing.T) {
	t.Parallel()

	t.Run("clean-three-tier-module-with-archsimd-and-purego", func(t *testing.T) {
		t.Parallel()
		root := t.TempDir()
		writeFiles(t, root, map[string]string{
			"go.mod": "module example.com/dec\n\ngo 1.27\n",
			"root.go": `package dec
import (
	"example.com/dec/core/arith"
	"example.com/dec/internal/simd"
	"example.com/dec/internal/unsafeutil"
)
func Eval(b []byte) int { return arith.Pow(0) + simd.Scan(b) + int(unsafeutil.Size()) }
`,
			"core/arith/arith.go": `package arith
import "example.com/dec/internal/tables"
func Pow(i int) int { return tables.Power(i) }
`,
			"internal/tables/tables.go": `package tables
var powers = [2]int{1, 10}
func Power(i int) int { return powers[i] }
`,
			"internal/unsafeutil/unsafe.go": `//go:build !purego

package unsafeutil
import "unsafe"
func Size() uintptr { return unsafe.Sizeof(int(0)) }
`,
			"internal/unsafeutil/purego.go": `//go:build purego

package unsafeutil
func Size() uintptr { return 8 }
`,
			"internal/simd/scan_amd64.go": `//go:build goexperiment.simd && amd64

package simd
import "simd/archsimd"
func Scan(b []byte) int {
	if archsimd.X86.AVX2() && len(b) >= 32 {
		v := archsimd.LoadUint8x32(b)
		if v.Greater(archsimd.BroadcastUint8x32(9)).ToBits() != 0 {
			return 0
		}
	}
	return len(b)
}
`,
			"internal/simd/scan_arm64.go": `//go:build goexperiment.simd && arm64

package simd
import "simd/archsimd"
func Scan(b []byte) int {
	if len(b) >= 16 {
		v := archsimd.LoadUint8x16(b)
		if v.ReduceMax() > 9 {
			return 0
		}
	}
	return len(b)
}
`,
			"internal/simd/scan_scalar.go": `//go:build !goexperiment.simd || (!amd64 && !arm64)

package simd
func Scan(b []byte) int { return len(b) }
`,
			// tools/ and benchmarks/ are intentionally outside the library state audit.
			"tools/cli/main.go":     "package main\nvar Flag int\nfunc init() { Flag++ }\nfunc main() { panic(1) }\n",
			"benchmarks/b/bench.go": "package b\nvar Sink int\nfunc init() { Sink++ }\n",
		})
		findings, err := auditDir(root + "/...")
		if err != nil {
			t.Fatal(err)
		}
		if len(findings) != 0 {
			t.Fatalf("clean multi-package module flagged: %q", findings)
		}
	})

	for _, tc := range []struct {
		name  string
		files map[string]string
		want  string
	}{
		{
			name: "core-mutable-var",
			files: map[string]string{
				"go.mod":              "module example.com/dec\n\ngo 1.27\n",
				"root.go":             "package dec\n",
				"core/arith/arith.go": "package arith\nvar calls int\nfunc Bump() { calls++ }\n",
			},
			want: "core/arith/arith.go:3: write to package variable calls",
		},
		{
			name: "core-init",
			files: map[string]string{
				"go.mod":            "module example.com/dec\n\ngo 1.27\n",
				"root.go":           "package dec\n",
				"core/cost/cost.go": "package cost\nfunc init() {}\n",
			},
			want: "core/cost/cost.go:2: init function",
		},
		{
			name: "internal-exported-var",
			files: map[string]string{
				"go.mod":                    "module example.com/dec\n\ngo 1.27\n",
				"root.go":                   "package dec\n",
				"internal/tables/tables.go": "package tables\nvar Powers = [2]int{1, 10}\n",
			},
			want: "internal/tables/tables.go:2: exported package variable Powers",
		},
		{
			name: "internal-simd-arm64-state",
			files: map[string]string{
				"go.mod":  "module example.com/dec\n\ngo 1.27\n",
				"root.go": "package dec\n",
				"internal/simd/scan_arm64.go": `//go:build goexperiment.simd && arm64

package simd
import "simd/archsimd"
var hits int
func Scan(b []byte) int {
	hits++
	if len(b) >= 16 && archsimd.LoadUint8x16(b).ReduceMax() > 9 {
		return 0
	}
	return len(b)
}
`,
				"internal/simd/scan_other.go": `//go:build !goexperiment.simd || !arm64

package simd
func Scan(b []byte) int { return len(b) }
`,
			},
			want: "internal/simd/scan_arm64.go:7: write to package variable hits",
		},
		{
			name: "internal-unsafeutil-purego-init",
			files: map[string]string{
				"go.mod":                        "module example.com/dec\n\ngo 1.27\n",
				"root.go":                       "package dec\n",
				"internal/unsafeutil/unsafe.go": "//go:build !purego\n\npackage unsafeutil\nfunc Size() uintptr { return 8 }\n",
				"internal/unsafeutil/purego.go": "//go:build purego\n\npackage unsafeutil\nfunc init() {}\nfunc Size() uintptr { return 8 }\n",
			},
			want: "internal/unsafeutil/purego.go:4: init function",
		},
		{
			name: "internal-codec-panic",
			files: map[string]string{
				"go.mod":                  "module example.com/dec\n\ngo 1.27\n",
				"root.go":                 "package dec\n",
				"internal/codec/codec.go": "package codec\nfunc Decode() { panic(\"boom\") }\n",
			},
			want: "internal/codec/codec.go:2: panic outside a Must function (Decode)",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			root := t.TempDir()
			writeFiles(t, root, tc.files)
			findings, err := auditDir(root)
			if err != nil {
				t.Fatal(err)
			}
			found := false
			for _, f := range findings {
				if strings.Contains(f, tc.want) {
					found = true
					break
				}
			}
			if !found {
				t.Fatalf("findings %q, want one containing %q", findings, tc.want)
			}
		})
	}
}

func TestNormalizeTarget(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct{ in, want string }{
		{"", "."},
		{".", "."},
		{"./...", "."},
		{"...", "."},
		{"core/...", "core"},
		{"/tmp/repo/...", "/tmp/repo"},
	} {
		if got := normalizeTarget(tc.in); got != tc.want {
			t.Errorf("normalizeTarget(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

// TestLibraryHasNoMutablePackageState runs the check on the real library
// (root + core/... + internal/...): no package variable is ever written, so
// no package-level setting can affect a result.
func TestLibraryHasNoMutablePackageState(t *testing.T) {
	t.Parallel()
	findings, err := auditDir(filepath.Join("..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	if len(findings) != 0 {
		t.Fatalf("library state findings: %q", findings)
	}
}
