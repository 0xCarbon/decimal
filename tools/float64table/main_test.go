// SPDX-License-Identifier: Apache-2.0

package main

import (
	"bytes"
	"errors"
	"go/format"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestGenerateTablesPackage(t *testing.T) {
	t.Parallel()
	src, err := generate("tables")
	if err != nil {
		t.Fatal(err)
	}
	// Verify gofmt-clean valid Go syntax.
	formatted, err := format.Source(src)
	if err != nil {
		t.Fatalf("generated source failed gofmt: %v", err)
	}
	if !bytes.Equal(src, formatted) {
		t.Fatal("generated source is not gofmt-formatted")
	}
	fset := token.NewFileSet()
	file, err := parser.ParseFile(fset, "float64_table.go", src, 0)
	if err != nil {
		t.Fatalf("parse generated source: %v", err)
	}
	if file.Name.Name != "tables" {
		t.Fatalf("package name = %q, want %q", file.Name.Name, "tables")
	}
	text := string(src)
	for _, want := range []string{
		"Float64TableMin",
		"Float64TableMax",
		"Float64TwoPowers",
		"Float64DyadicOffsetsLen",
		"func Float64Power(i int) [2]uint64",
		"func Float64DyadicLimb(i int) uint32",
		"func Float64DyadicOffset(i int) uint16",
		"func Float64DyadicRange(power int) (start, end int)",
		"var float64Powers =",
		"var float64DyadicLimbs =",
		"var float64DyadicOffsets =",
	} {
		if !strings.Contains(text, want) {
			t.Errorf("generated source missing %q", want)
		}
	}
}

func TestFlagsPkgAndOut(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	outPath := filepath.Join(dir, "internal", "tables", "float64_table.go")

	var stdout bytes.Buffer
	if err := run([]string{"-pkg", "tables", "-out", outPath}, &stdout); err != nil {
		t.Fatalf("run -out failed: %v", err)
	}
	if stdout.Len() != 0 {
		t.Fatalf("unexpected stdout output when -out is set: %d bytes", stdout.Len())
	}
	written, err := os.ReadFile(outPath)
	if err != nil {
		t.Fatalf("read written file: %v", err)
	}

	var stdout2 bytes.Buffer
	if err := run([]string{"-pkg", "tables"}, &stdout2); err != nil {
		t.Fatalf("run stdout failed: %v", err)
	}
	if !bytes.Equal(written, stdout2.Bytes()) {
		t.Fatal("-out file contents differ from stdout output")
	}

	// Custom package name.
	var custom bytes.Buffer
	if err := run([]string{"-pkg", "customtbl"}, &custom); err != nil {
		t.Fatalf("run -pkg customtbl failed: %v", err)
	}
	if !strings.Contains(custom.String(), "\npackage customtbl\n") {
		t.Fatal("custom package name not reflected in output")
	}

	// Invalid package name rejected.
	if err := run([]string{"-pkg", "bad-pkg"}, &bytes.Buffer{}); err == nil {
		t.Fatal("invalid package name accepted")
	}
	if err := run([]string{"-pkg", "func"}, &bytes.Buffer{}); err == nil {
		t.Fatal("keyword package name accepted")
	}
}

// TestGeneratedTableIsCurrent keeps internal/tables/float64_table.go equal to
// this generator's output once committed.
func TestGeneratedTableIsCurrent(t *testing.T) {
	t.Parallel()
	target := filepath.Join("..", "..", "internal", "tables", "float64_table.go")
	committed, err := os.ReadFile(target)
	if errors.Is(err, os.ErrNotExist) {
		t.Skip("internal/tables/float64_table.go not yet present (created by internal stage)")
	}
	if err != nil {
		t.Fatal(err)
	}
	want, err := generate("tables")
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(committed, want) {
		t.Fatal("internal/tables/float64_table.go is stale: go run ./tools/float64table -pkg tables -out internal/tables/float64_table.go")
	}
}
