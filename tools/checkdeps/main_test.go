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

func TestDependencyPolicy(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, graph string
		policy      policy
		valid       bool
	}{
		{"stdlib-root", `{"Path":"github.com/0xCarbon/decimal","Main":true}`, stdlibOnly, true},
		{"root-is-stdlib-only", `{"Path":"golang.org/x/tools"}`, stdlibOnly, false},
		{"official-tool", `{"Path":"golang.org/x/tools"}`, toolPolicy, true},
		{"transitive-tool-violation", `{"Path":"golang.org/x/perf"} {"Path":"github.com/aclements/go-moremath"}`, toolPolicy, false},
		{"lookalike", `{"Path":"golang.org/xevil/tools"}`, toolPolicy, false},
		{"replacement", `{"Path":"golang.org/x/tools","Replace":{"Path":"example.org/tools"}}`, toolPolicy, false},
		{"local-replacement", `{"Path":"golang.org/x/tools","Replace":{"Path":"../tools"}}`, toolPolicy, false},
		{"incumbent", `{"Path":"github.com/shopspring/decimal"}`, comparison, true},
		{"incumbent-transitive", `{"Path":"github.com/lib/pq"}`, comparison, true},
		{"comparison-refuses-other", `{"Path":"github.com/example/bigdecimal"}`, comparison, false},
		{"comparison-local-library", `{"Path":"github.com/0xCarbon/decimal","Replace":{"Path":"../.."}}`, comparison, true},
		{"comparison-refuses-replacement", `{"Path":"github.com/shopspring/decimal","Replace":{"Path":"example.org/fork"}}`, comparison, false},
		{"tool-refuses-incumbent", `{"Path":"github.com/shopspring/decimal"}`, toolPolicy, false},
		{"empty", ``, toolPolicy, false},
		{"malformed", `{`, toolPolicy, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			err := auditGraph([]byte(tc.graph), tc.policy)
			if (err == nil) != tc.valid {
				t.Fatalf("auditGraph = %v, want valid %v", err, tc.valid)
			}
		})
	}
}

func TestGoListFailureIsFatal(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	writeFiles(t, root, map[string]string{
		"go.mod": "not a module file\n",
	})
	if err := audit(root); err == nil || !strings.Contains(err.Error(), "go list failed") {
		t.Fatalf("invalid maintained module accepted: %v", err)
	}
}

func TestUnsafeImportPolicy(t *testing.T) {
	t.Parallel()

	// Rejected in root, core/*, other internal/*, and nested tools/dist.
	for _, rel := range []string{
		"bad.go",
		"core/arith/bad.go",
		"internal/simd/bad.go",
		"tools/dist/bad.go",
	} {
		t.Run("reject-"+rel, func(t *testing.T) {
			t.Parallel()
			root := t.TempDir()
			writeFiles(t, root, map[string]string{
				rel: "package p\nimport \"unsafe\"\n",
			})
			err := audit(root)
			if err == nil || !strings.Contains(err.Error(), "unsafe") || !strings.Contains(err.Error(), rel) {
				t.Fatalf("unsafe import in %s accepted: %v", rel, err)
			}
		})
	}

	// Comments and .cache downloads remain allowed.
	t.Run("allow-comments-and-cache", func(t *testing.T) {
		t.Parallel()
		root := t.TempDir()
		writeFiles(t, root, map[string]string{
			"safe.go":                  "package decimal\n// import \"unsafe\" is only a comment\n",
			".cache/download/probe.go": "package probe\nimport \"unsafe\"\n",
		})
		if err := audit(root); err != nil {
			t.Fatalf("safe source and downloaded material rejected: %v", err)
		}
	})

	// Allowlisted strictly inside internal/unsafeutil when gated with !purego + purego twin.
	t.Run("allow-internal-unsafeutil-with-purego-twin", func(t *testing.T) {
		t.Parallel()
		root := t.TempDir()
		writeFiles(t, root, map[string]string{
			"go.mod":                        "module github.com/0xCarbon/decimal\n\ngo 1.27\n",
			"d.go":                          "package decimal\nimport \"github.com/0xCarbon/decimal/internal/unsafeutil\"\nvar _ = unsafeutil.Size\n",
			"internal/unsafeutil/unsafe.go": "//go:build !purego\n\npackage unsafeutil\nimport \"unsafe\"\nfunc Size() uintptr { return unsafe.Sizeof(int(0)) }\n",
			"internal/unsafeutil/purego.go": "//go:build purego\n\npackage unsafeutil\nfunc Size() uintptr { return 8 }\n",
		})
		if err := audit(root); err != nil {
			t.Fatalf("allowlisted internal/unsafeutil with purego twin rejected: %v", err)
		}
	})

	// Rejected if internal/unsafeutil leaks unsafe into the purego build profile.
	t.Run("reject-unsafe-under-purego", func(t *testing.T) {
		t.Parallel()
		root := t.TempDir()
		writeFiles(t, root, map[string]string{
			"go.mod":                        "module github.com/0xCarbon/decimal\n\ngo 1.27\n",
			"d.go":                          "package decimal\nimport \"github.com/0xCarbon/decimal/internal/unsafeutil\"\nvar _ = unsafeutil.Size\n",
			"internal/unsafeutil/unsafe.go": "package unsafeutil\nimport \"unsafe\"\nfunc Size() uintptr { return unsafe.Sizeof(int(0)) }\n",
		})
		err := audit(root)
		if err == nil || !strings.Contains(err.Error(), "purego") || !strings.Contains(err.Error(), "unsafe") {
			t.Fatalf("unsafe import under purego accepted: %v", err)
		}
	})
}

// TestLibraryModuleRefusesEveryRequire pins that the library go.mod has no
// require line at all, so embedding projects with std-only policies can adopt
// it. A 0xCarbon sibling module is refused for the library module too.
func TestLibraryModuleRefusesEveryRequire(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	writeFiles(t, root, map[string]string{
		"sibling/go.mod": "module github.com/0xCarbon/sibling\n\ngo 1.27\n",
		"sibling/s.go":   "package sibling\n",
		"go.mod": "module github.com/0xCarbon/decimal\n\ngo 1.27\n\n" +
			"require github.com/0xCarbon/sibling v0.0.0\n\nreplace github.com/0xCarbon/sibling => ./sibling\n",
		"d.go": "package decimal\n",
	})
	err := audit(root)
	if err == nil || !strings.Contains(err.Error(), "prohibited dependency github.com/0xCarbon/sibling") {
		t.Fatalf("library module require accepted: %v", err)
	}
}

// TestCorePurityPolicy pins assembly/object bans and the simd/archsimd
// allowlist strictly inside internal/simd.
func TestCorePurityPolicy(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct{ file, content, want string }{
		{"add_amd64.s", "TEXT ·add(SB),4,$0\n", "assembly"},
		{"blob.syso", "x", "assembly"},
		{"k.go", "package decimal\nimport \"simd/archsimd\"\n", "simd/archsimd"},
		{"core/text/k.go", "package text\nimport \"simd/archsimd\"\n", "simd/archsimd"},
		{"internal/tables/k.go", "package tables\nimport \"simd/archsimd\"\n", "simd/archsimd"},
	} {
		t.Run("reject-"+tc.file, func(t *testing.T) {
			t.Parallel()
			root := t.TempDir()
			writeFiles(t, root, map[string]string{tc.file: tc.content})
			if err := audit(root); err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("%s accepted: %v", tc.file, err)
			}
		})
	}

	// simd/archsimd is allowlisted strictly inside internal/simd.
	t.Run("allow-archsimd-in-internal-simd", func(t *testing.T) {
		t.Parallel()
		root := t.TempDir()
		writeFiles(t, root, map[string]string{
			"go.mod":                          "module github.com/0xCarbon/decimal\n\ngo 1.27\n",
			"d.go":                            "package decimal\nimport \"github.com/0xCarbon/decimal/internal/simd\"\nvar _ = simd.HasAVX2\n",
			"internal/simd/dispatch_amd64.go": "//go:build goexperiment.simd && amd64\n\npackage simd\nimport \"simd/archsimd\"\nfunc HasAVX2() bool { return archsimd.X86.AVX2() }\n",
			"internal/simd/dispatch_other.go": "//go:build !goexperiment.simd || !amd64\n\npackage simd\nfunc HasAVX2() bool { return false }\n",
		})
		if err := audit(root); err != nil {
			t.Fatalf("allowlisted simd/archsimd in internal/simd rejected: %v", err)
		}
	})

	// Portable "simd" is prohibited everywhere, including inside internal/simd.
	for _, rel := range []string{"k.go", "core/text/k.go", "internal/simd/k.go"} {
		t.Run("reject-portable-simd-"+rel, func(t *testing.T) {
			t.Parallel()
			root := t.TempDir()
			writeFiles(t, root, map[string]string{
				rel: "package p\nimport \"simd\"\n",
			})
			if err := audit(root); err == nil || !strings.Contains(err.Error(), "portable simd") {
				t.Fatalf("portable simd import in %s accepted: %v", rel, err)
			}
		})
	}
}

// TestThreeTierDAGPolicy verifies the 3-tier acyclic DAG:
// root -> core/* -> internal/*, rejecting all upward or lateral boundary
// violations, including behind target- or profile-gated build tags.
func TestThreeTierDAGPolicy(t *testing.T) {
	t.Parallel()

	t.Run("valid-three-tier-dag", func(t *testing.T) {
		t.Parallel()
		root := t.TempDir()
		writeFiles(t, root, map[string]string{
			"go.mod": "module github.com/0xCarbon/decimal\n\ngo 1.27\n",
			"d.go": `package decimal
import (
	"github.com/0xCarbon/decimal/core/arith"
	"github.com/0xCarbon/decimal/core/cost"
	"github.com/0xCarbon/decimal/internal/tables"
)
var _ = arith.One
var _ = cost.Zero
var _ = tables.N
`,
			"core/arith/arith.go": `package arith
import "github.com/0xCarbon/decimal/internal/tables"
const One = 1
var _ = tables.N
`,
			"core/cost/cost.go": `package cost
import "github.com/0xCarbon/decimal/core/arith"
const Zero = arith.One - 1
`,
			"internal/tables/tables.go": `package tables
import "github.com/0xCarbon/decimal/internal/tariff"
const N = tariff.Unit
`,
			"internal/tariff/tariff.go": `package tariff
const Unit = 1
`,
			"tools/helper/main.go": `package main
import "github.com/0xCarbon/decimal"
var _ = decimal.One
func main() {}
`,
			"one.go": `package decimal
const One = 1
`,
		})
		if err := audit(root); err != nil {
			t.Fatalf("valid 3-tier DAG rejected: %v", err)
		}
	})

	for _, tc := range []struct {
		name  string
		files map[string]string
		want  string
	}{
		{
			name: "internal-imports-core",
			files: map[string]string{
				"go.mod":              "module github.com/0xCarbon/decimal\n\ngo 1.27\n",
				"d.go":                "package decimal\n",
				"core/arith/arith.go": "package arith\nconst X = 1\n",
				"internal/bad/bad.go": "package bad\nimport \"github.com/0xCarbon/decimal/core/arith\"\nvar _ = arith.X\n",
			},
			want: "internal package must not import core package",
		},
		{
			name: "internal-imports-root",
			files: map[string]string{
				"go.mod":              "module github.com/0xCarbon/decimal\n\ngo 1.27\n",
				"d.go":                "package decimal\nconst X = 1\n",
				"internal/bad/bad.go": "package bad\nimport \"github.com/0xCarbon/decimal\"\nvar _ = decimal.X\n",
			},
			want: "internal package must not import root",
		},
		{
			name: "core-imports-root",
			files: map[string]string{
				"go.mod":              "module github.com/0xCarbon/decimal\n\ngo 1.27\n",
				"d.go":                "package decimal\nconst X = 1\n",
				"core/arith/arith.go": "package arith\nimport \"github.com/0xCarbon/decimal\"\nvar _ = decimal.X\n",
			},
			want: "core package must not import root",
		},
		{
			name: "core-test-imports-root",
			files: map[string]string{
				"go.mod":                   "module github.com/0xCarbon/decimal\n\ngo 1.27\n",
				"d.go":                     "package decimal\nconst X = 1\n",
				"core/arith/arith.go":      "package arith\n",
				"core/arith/arith_test.go": "package arith_test\nimport \"github.com/0xCarbon/decimal\"\nvar _ = decimal.X\n",
			},
			want: "core package must not import root",
		},
		{
			name: "root-imports-tools",
			files: map[string]string{
				"go.mod":            "module github.com/0xCarbon/decimal\n\ngo 1.27\n",
				"d.go":              "package decimal\nimport \"github.com/0xCarbon/decimal/tools/helper\"\nvar _ = helper.X\n",
				"tools/helper/h.go": "package helper\nconst X = 1\n",
			},
			want: "root package must not import",
		},
		{
			name: "gated-core-imports-root-386",
			files: map[string]string{
				"go.mod":                  "module github.com/0xCarbon/decimal\n\ngo 1.27\n",
				"d.go":                    "package decimal\nconst X = 1\n",
				"core/arith/arith.go":     "package arith\n",
				"core/arith/arith_386.go": "//go:build 386\n\npackage arith\nimport \"github.com/0xCarbon/decimal\"\nvar _ = decimal.X\n",
			},
			want: "core package must not import root",
		},
		{
			name: "gated-internal-imports-core-wasm",
			files: map[string]string{
				"go.mod":                   "module github.com/0xCarbon/decimal\n\ngo 1.27\n",
				"d.go":                     "package decimal\n",
				"core/arith/arith.go":      "package arith\nconst X = 1\n",
				"internal/bad/bad.go":      "package bad\n",
				"internal/bad/bad_wasm.go": "//go:build wasm\n\npackage bad\nimport \"github.com/0xCarbon/decimal/core/arith\"\nvar _ = arith.X\n",
			},
			want: "internal package must not import core package",
		},
		{
			name: "core-import-cycle",
			files: map[string]string{
				"go.mod":      "module github.com/0xCarbon/decimal\n\ngo 1.27\n",
				"d.go":        "package decimal\n",
				"core/a/a.go": "package a\nimport \"github.com/0xCarbon/decimal/core/b\"\nvar _ = b.X\nconst X = 1\n",
				"core/b/b.go": "package b\nimport \"github.com/0xCarbon/decimal/core/a\"\nvar _ = a.X\nconst X = 1\n",
			},
			want: "import cycle",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			root := t.TempDir()
			writeFiles(t, root, tc.files)
			err := audit(root)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("audit = %v, want error containing %q", err, tc.want)
			}
		})
	}
}

func TestCheckAcyclic(t *testing.T) {
	t.Parallel()
	if err := checkAcyclic(map[string][]string{
		"m":        {"m/core/a", "m/core/b"},
		"m/core/a": {"m/core/b", "m/internal/x"},
		"m/core/b": {"m/internal/x"},
	}); err != nil {
		t.Fatalf("acyclic graph rejected: %v", err)
	}
	if err := checkAcyclic(map[string][]string{
		"m/core/a": {"m/core/b"},
		"m/core/b": {"m/core/a"},
	}); err == nil || !strings.Contains(err.Error(), "cycle") {
		t.Fatalf("cycle accepted: %v", err)
	}
}
