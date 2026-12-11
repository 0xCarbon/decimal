# SPDX-License-Identifier: Apache-2.0
#
# Development targets for github.com/0xCarbon/decimal (Go 1.27.5+). Every
# non-race target builds with CGO_ENABLED=0. The default build profile is
# GOEXPERIMENT=simd; the scalar profile (GOEXPERIMENT=) and -tags purego
# must build and pass the same suite.

export CGO_ENABLED := 0
GOEXPERIMENT ?= simd
export GOEXPERIMENT
GO ?= go

# The decTest corpus is downloaded here, never committed (see testdata/dectest).
DECTEST_DIR := $(CURDIR)/.cache/dectest

# Every fuzz target of the library package; TestFuzzCorpusPromotion keeps
# this list complete.
FUZZ_TARGETS := FuzzScanDecimal FuzzParse FuzzRoundtrip FuzzArithmetic FuzzDivision FuzzFromRat FuzzFloat64Egress FuzzCompareFloat64 FuzzFromFloat64 FuzzParseToExponent FuzzScan FuzzTwosComplement FuzzQuoRem FuzzQuantize FuzzJSON FuzzEqualityScaleInvariant FuzzBinaryRoundtrip FuzzJSONv2 FuzzParsePrefix FuzzBallTranscendentals
FUZZ_TIME ?= 20s
FUZZ_TARGET ?=
FUZZ_JOBS ?= 4
FUZZ_PARALLEL ?= 1

ORACLE_SEED ?= 0xDEC055B
ORACLE_RANDOM ?= 1000
ORACLE_TIES ?= 500
ORACLE_LAWS ?= 1000
ORACLE_OP ?=

BENCH ?= .
BENCH_PKG ?= ./benchmarks
BENCH_COUNT ?= 10
BENCH_TIME ?= 1s

LAYOUTS ?= 8
LAYOUT_SAMPLES ?= 3
LAYOUT_BAND ?= 16
LAYOUT_NULL ?=

.PHONY: all help check test test-short test-simd test-scalar test-race test-purego \
	vet fmt fmt-check lint checkdeps checkstate conformance oracle fuzz-smoke \
	bench bench-compare bench-ab bench-layouts bench-simd-tiers bench-incumbents \
	generate clean

all: check

help:
	@echo "make check             vet, fmt-check, checkdeps, checkstate, test (simd+scalar) and test-purego"
	@echo "make test              go test ./... in the simd and the scalar profile"
	@echo "make test-short        fast parallel inner loop (go test -short ./..., default GOEXPERIMENT=simd)"
	@echo "make test-simd         go test -count=1 ./... with GOEXPERIMENT=simd"
	@echo "make test-scalar       go test -count=1 ./... with GOEXPERIMENT= (scalar)"
	@echo "make test-race         CGO_ENABLED=1 go test -race -short ./... (default GOEXPERIMENT=simd)"
	@echo "make test-purego       GOEXPERIMENT= go test -tags purego -short ./..."
	@echo "make vet               go vet ./... in simd, scalar and purego profiles"
	@echo "make fmt-check         fail on gofmt differences"
	@echo "make lint              vet and fmt-check, plus 'go fix -diff' modernizations"
	@echo "make checkdeps         dependency, unsafe and assembly policy of every module"
	@echo "make checkstate        no mutable package state, no init, panic only in Must*"
	@echo "make conformance       download the decTest corpus and run it"
	@echo "make oracle            run tools/oracle differential & property-law verification suite"
	@echo "make fuzz-smoke        auto-discovered parallel fuzz smoke (FUZZ_TARGET=, FUZZ_TIME=20s, FUZZ_JOBS=4)"
	@echo "make bench             run the benchmark portfolio and summarize it"
	@echo "make bench-compare     A/B statistics: OLD=old.txt NEW=new.txt (go test -bench output)"
	@echo "make bench-ab          interleaved A/B run: OLD_BIN=old.test [NEW_BIN=new.test]"
	@echo "make bench-layouts     layout-randomized A/B via tools/benchcmp -layouts (OLD/NEW or OLD_DIR/LAYOUT_NULL)"
	@echo "make bench-simd-tiers  interleaved GOEXPERIMENT=simd vs GOEXPERIMENT= (scalar) via tools/benchcmp"
	@echo "make bench-incumbents  interleaved portfolio against other Go decimal libraries"
	@echo "make generate          regenerate internal/tables/float64_table.go"

check: vet fmt-check checkdeps checkstate test test-purego

test: test-simd test-scalar

test-short:
	$(GO) test -short ./...

test-simd:
	GOEXPERIMENT=simd $(GO) test -count=1 ./...

test-scalar:
	GOEXPERIMENT= $(GO) test -count=1 ./...

test-race:
	CGO_ENABLED=1 $(GO) test -race -short -count=1 ./...

test-purego:
	GOEXPERIMENT= $(GO) test -tags purego -short -count=1 ./...

vet:
	GOEXPERIMENT=simd $(GO) vet ./...
	GOEXPERIMENT= $(GO) vet ./...
	GOEXPERIMENT= $(GO) vet -tags purego ./...

fmt:
	gofmt -s -w .

fmt-check:
	@out=$$(gofmt -s -l .); if [ -n "$$out" ]; then echo "gofmt -s differences (run make fmt):"; echo "$$out"; exit 1; fi

lint: vet fmt-check
	@out="$$($(GO) fix -diff ./... 2>&1)"; if [ -n "$$out" ]; then echo "$$out"; echo "go fix suggests modernizations"; exit 1; fi

checkdeps:
	$(GO) run ./tools/checkdeps

checkstate:
	$(GO) run ./tools/checkstate ./...

# Provisioning downloads the corpus once and verifies every file's size and
# SHA-256; a missing or altered corpus fails, it is never skipped.
conformance:
	$(GO) run ./tools/dectestconv -provision -downloads testdata/dectest/downloads.txt -dir $(DECTEST_DIR)
	DECIMAL_DECTEST_DIR=$(DECTEST_DIR) $(GO) test -count=1 -run '^(TestDecTestCorpus|TestDecTestFixtures)$$' ./tools/dectestconv

oracle:
	$(GO) test -count=1 ./tools/oracle
	$(GO) run ./tools/oracle -seed $(ORACLE_SEED) -random $(ORACLE_RANDOM) -ties $(ORACLE_TIES) -laws $(ORACLE_LAWS)$(if $(ORACLE_OP), -op '$(ORACLE_OP)')

fuzz-smoke:
	@set -e; \
	raw="$$($(GO) test -list '^Fuzz' ./...)"; \
	pairs="$$(printf '%s\n' "$$raw" | awk '/^Fuzz/{b[n++]=$$1;next} /^ok[[:space:]]+/{for(i=0;i<n;i++)print $$2,b[i];n=0;next} /^\?[[:space:]]+/{n=0;next}')"; \
	if [ -n "$(FUZZ_TARGET)" ]; then \
		pairs="$$(printf '%s\n' "$$pairs" | awk -v pat='$(FUZZ_TARGET)' '$$2 ~ pat')"; \
	fi; \
	if [ -z "$$pairs" ]; then \
		echo "fuzz-smoke: no fuzz targets matched$(if $(FUZZ_TARGET), FUZZ_TARGET=$(FUZZ_TARGET))" >&2; \
		exit 2; \
	fi; \
	printf '%s\n' "$$pairs" | xargs -P $(FUZZ_JOBS) -n 2 sh -c 'echo "==> $$2 ($$1, $(FUZZ_TIME))"; $(GO) test -run "^\$$" -fuzz "^$$2\$$" -fuzztime "$(FUZZ_TIME)" -parallel "$(FUZZ_PARALLEL)" "$$1"' _

bench:
	@mkdir -p dist
	$(GO) test -run '^$$' -bench '$(BENCH)' -benchtime $(BENCH_TIME) -count $(BENCH_COUNT) -benchmem $(BENCH_PKG) | tee dist/bench.txt
	$(GO) run ./tools/benchcmp -summary dist/bench.txt

bench-compare:
	@test -n "$(OLD)" && test -n "$(NEW)" || { echo "usage: make bench-compare OLD=old.txt NEW=new.txt"; exit 2; }
	$(GO) run ./tools/benchcmp $(OLD) $(NEW)

bench-ab:
	@set -e; \
	if [ -z "$(OLD_BIN)" ]; then \
		echo "usage: make bench-ab OLD_BIN=old.test [NEW_BIN=new.test] [BENCH=.] [BENCH_COUNT=10] [BENCH_TIME=1s]" >&2; \
		echo "  build a baseline binary: $(GO) test -c -o dist/old.test $(BENCH_PKG)" >&2; \
		exit 2; \
	fi; \
	mkdir -p dist; \
	old_bin="$(OLD_BIN)"; case "$$old_bin" in */*) ;; *) old_bin="./$$old_bin" ;; esac; \
	new_bin="$(NEW_BIN)"; \
	if [ -z "$$new_bin" ]; then \
		new_bin="./dist/ab-new.test"; \
		$(GO) test -c -o "$$new_bin" $(BENCH_PKG); \
	else \
		case "$$new_bin" in */*) ;; *) new_bin="./$$new_bin" ;; esac; \
	fi; \
	rm -f dist/ab-old.txt dist/ab-new.txt; \
	i=1; while [ $$i -le $(BENCH_COUNT) ]; do \
		echo "==> bench-ab round $$i/$(BENCH_COUNT)"; \
		"$$old_bin" -test.run '^$$' -test.bench '$(BENCH)' -test.benchtime $(BENCH_TIME) -test.count 1 -test.benchmem >> dist/ab-old.txt; \
		"$$new_bin" -test.run '^$$' -test.bench '$(BENCH)' -test.benchtime $(BENCH_TIME) -test.count 1 -test.benchmem >> dist/ab-new.txt; \
		i=$$((i + 1)); \
	done
	$(GO) run ./tools/benchcmp dist/ab-old.txt dist/ab-new.txt

bench-layouts:
	@set -e; \
	if [ -n "$(OLD)" ] && [ -n "$(NEW)" ]; then \
		$(GO) run ./tools/benchcmp -layouts -band $(LAYOUT_BAND) -min-layouts $(LAYOUTS)$(if $(LAYOUT_NULL), -null) $(OLD) $(NEW); \
		exit 0; \
	fi; \
	if [ -z "$(OLD_DIR)" ] && [ -z "$(LAYOUT_NULL)" ]; then \
		echo "usage: make bench-layouts OLD=a.txt NEW=b.txt" >&2; \
		echo "   or: make bench-layouts OLD_DIR=/path/to/old [NEW_DIR=.] [LAYOUTS=8] [LAYOUT_SAMPLES=3] [BENCH=.] [BENCH_TIME=1s]" >&2; \
		echo "   or: make bench-layouts LAYOUT_NULL=1 [LAYOUTS=8] [LAYOUT_SAMPLES=3] [BENCH=.]" >&2; \
		exit 2; \
	fi; \
	old_dir="$(or $(OLD_DIR),.)"; \
	new_dir="$(or $(NEW_DIR),.)"; \
	mkdir -p dist; \
	rm -f dist/layouts-a.txt dist/layouts-b.txt; \
	i=1; while [ $$i -le $(LAYOUTS) ]; do \
		seed_a=$$i; \
		seed_b=$$((i + $(LAYOUTS))); \
		echo "==> bench-layouts layout $$i/$(LAYOUTS) (seeds $$seed_a, $$seed_b)"; \
		(cd "$$old_dir" && $(GO) test -c -ldflags="-randlayout=$$seed_a" -o "$(CURDIR)/dist/layout-a.test" $(BENCH_PKG)); \
		(cd "$$new_dir" && $(GO) test -c -ldflags="-randlayout=$$seed_b" -o "$(CURDIR)/dist/layout-b.test" $(BENCH_PKG)); \
		printf '# layout %s\n' "$$seed_a" >> dist/layouts-a.txt; \
		printf '# layout %s\n' "$$seed_b" >> dist/layouts-b.txt; \
		j=1; while [ $$j -le $(LAYOUT_SAMPLES) ]; do \
			"$(CURDIR)/dist/layout-a.test" -test.run '^$$' -test.bench '$(BENCH)' -test.benchtime $(BENCH_TIME) -test.count 1 -test.benchmem >> dist/layouts-a.txt; \
			"$(CURDIR)/dist/layout-b.test" -test.run '^$$' -test.bench '$(BENCH)' -test.benchtime $(BENCH_TIME) -test.count 1 -test.benchmem >> dist/layouts-b.txt; \
			j=$$((j + 1)); \
		done; \
		i=$$((i + 1)); \
	done; \
	$(GO) run ./tools/benchcmp -layouts -band $(LAYOUT_BAND) -min-layouts $(LAYOUTS)$(if $(LAYOUT_NULL), -null) dist/layouts-a.txt dist/layouts-b.txt

bench-simd-tiers:
	@set -e; \
	mkdir -p dist; \
	GOEXPERIMENT= $(GO) test -c -o dist/bench-scalar.test $(BENCH_PKG); \
	GOEXPERIMENT=simd $(GO) test -c -o dist/bench-simd.test $(BENCH_PKG); \
	rm -f dist/simd-scalar.txt dist/simd-simd.txt; \
	i=1; while [ $$i -le $(BENCH_COUNT) ]; do \
		echo "==> bench-simd-tiers round $$i/$(BENCH_COUNT)"; \
		./dist/bench-scalar.test -test.run '^$$' -test.bench '$(BENCH)' -test.benchtime $(BENCH_TIME) -test.count 1 -test.benchmem >> dist/simd-scalar.txt; \
		./dist/bench-simd.test -test.run '^$$' -test.bench '$(BENCH)' -test.benchtime $(BENCH_TIME) -test.count 1 -test.benchmem >> dist/simd-simd.txt; \
		i=$$((i + 1)); \
	done
	$(GO) run ./tools/benchcmp dist/simd-scalar.txt dist/simd-simd.txt

bench-incumbents:
	@set -e; \
	mkdir -p dist; \
	(cd benchmarks/incumbents && $(GO) test -c -o $(CURDIR)/dist/incumbents.test .); \
	rm -f dist/incumbents.txt; \
	i=1; while [ $$i -le $(BENCH_COUNT) ]; do \
		echo "==> bench-incumbents round $$i/$(BENCH_COUNT)"; \
		(cd benchmarks/incumbents && $(CURDIR)/dist/incumbents.test -test.run '^$$' -test.bench '$(BENCH)' -test.benchtime $(BENCH_TIME) -test.count 1 -test.benchmem) >> dist/incumbents.txt; \
		i=$$((i + 1)); \
	done
	$(GO) run ./tools/benchcmp -dominance -ref decimal dist/incumbents.txt

generate:
	$(GO) run ./tools/float64table -pkg tables -out internal/tables/float64_table.go

clean:
	rm -rf dist
