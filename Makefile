# Rashomon. The repo path contains a space, so every path below is relative
# and quoted; never use $(CURDIR) unquoted.
#
#   make kat      every real harness against its known answers (oracle/kat)
#   make slice    family A up to length 3 (8,421 cases), D and F, each run twice
#   make certify  every family, each run twice (hours: bash dominates)
#
# Machine budget: GOMAXPROCS=2, 4 harness processes at once under nice, and
# each bulk container capped at half a CPU (RASHOMON_CPUS, read by the
# harnesses). A driver exit status of 2 means the records were written but the
# quarantine list (testdata/real/quarantine-<family>.json) is not empty.

GO ?= go
export GOMAXPROCS = 2
RUN = nice -n 15 $(GO) run "./oracle/run" -workers 4

.PHONY: kat slice certify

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
