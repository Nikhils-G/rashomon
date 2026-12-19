# Rashomon. The repo path contains a space, so every path below is relative
# and quoted; never use $(CURDIR) unquoted.
#
#   make kat      every real harness against its known answers (oracle/kat)
#   make slice    family A up to length 3 (8,421 cases), D and F, each run twice
#   make certify  every family, each run twice (hours: bash dominates)
#   make len5     A values of length 5: digests, quarantine and ledger only (hours)
#   make release  static rashomon binaries for five platforms in dist/, with SHA256SUMS
#
# Machine budget: GOMAXPROCS=2, 4 harness processes at once under nice, and
# each bulk container capped at half a CPU (RASHOMON_CPUS, read by the
# harnesses). A driver exit status of 2 means the records were written but the
# quarantine list (testdata/real/quarantine-<family>.json) is not empty.

GO ?= go
export GOMAXPROCS = 2
RUN = nice -n 15 $(GO) run "./oracle/run" -workers 4

.PHONY: kat slice certify len5 release

kat:
	$(GO) test -p 2 -tags real -count=1 -v "./oracle/katrun"

slice:
	RASHOMON_CPUS=0.5 $(RUN) -family A -from 0 -to 8421 -twice
	$(RUN) -family F -twice
	$(RUN) -family D -twice

certify: export RASHOMON_CPUS = 0.5
certify:
	$(RUN) -family A -twice
	$(RUN) -family A2 -twice
	$(RUN) -family B -twice
	$(RUN) -family C -twice
	$(RUN) -family E -twice
	$(RUN) -family D -twice
	$(RUN) -family F -twice

# A values of length 5, [168000, 3368421): 3.2M cases are too many to commit as
# records and to run twice in one day, so this keeps the per-reader digests
# (testdata/real/digests-A.json), the quarantine and one ledger fragment per
# 800,000-case range (ledger/len5/A-<from>-<to>/A.json, with the record-time
# model comparison), runs every LEN5_TWICE_EVERY-th shard (20,000 cases) twice
# (a full -twice would take about 12 h at the machine budget), and writes
# the records to work/len5 (gitignored). The driver is built once, so every
# range uses the same models; a range whose ledger fragment exists is skipped,
# so the target resumes after a crash. Exit 2 of a range (quarantine not
# empty) does not stop the others.
LEN5_TWICE_EVERY ?= 10
len5: export RASHOMON_CPUS = 0.5
len5:
	mkdir -p work/len5
	$(GO) build -o work/len5/run "./oracle/run"
	@for from in $$(seq 168000 800000 3368420); do \
		to=$$((from + 800000)); [ $$to -gt 3368421 ] && to=3368421; \
		name=$$(printf 'A-%07d-%07d' $$from $$to); \
		if [ -f "ledger/len5/$$name/A.json" ]; then echo "len5: $$name already done"; continue; fi; \
		echo "len5: $$name started $$(date -u +%FT%TZ)"; \
		nice -n 15 work/len5/run -workers 4 -family A -from $$from -to $$to -twice-every $(LEN5_TWICE_EVERY) \
			-compare-models -records work/len5 -ledger "ledger/len5/$$name"; rc=$$?; \
		echo "len5: $$name exit $$rc $$(date -u +%FT%TZ)"; \
		if [ $$rc -ne 0 ] && [ $$rc -ne 2 ]; then exit $$rc; fi; \
	done

# Static binaries for people without Go (selftest, check, explain, prove, split
# and fix need nothing else; spot and fix --real need the checkout, see README).
# -trimpath: a binary built this way finds no checkout by itself (--repo).
RELEASE = linux/amd64 linux/arm64 darwin/amd64 darwin/arm64 windows/amd64
release:
	mkdir -p dist
	@for t in $(RELEASE); do \
		os=$${t%/*}; arch=$${t#*/}; ext=; [ $$os = windows ] && ext=.exe; \
		GOOS=$$os GOARCH=$$arch CGO_ENABLED=0 $(GO) build -trimpath -ldflags='-s -w' -o "dist/rashomon-$$os-$$arch$$ext" "./cmd/rashomon" || exit 1; \
		echo "dist/rashomon-$$os-$$arch$$ext"; \
	done
	cd dist && sha256sum rashomon-* > SHA256SUMS
	./dist/rashomon-linux-amd64 selftest
