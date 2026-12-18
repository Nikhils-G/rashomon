# Rashomon. The repo path contains a space, so every path below is relative
# and quoted; never use $(CURDIR) unquoted.
#
#   make kat      every real harness against its known answers (oracle/kat)
#   make slice    family A up to length 3 (8,421 cases), D and F, each run twice
#   make certify  every family, each run twice (hours: bash dominates)
#
# A driver exit status of 2 means the records were written but the
# quarantine list (testdata/real/quarantine-<family>.json) is not empty.

GO ?= go
RUN = $(GO) run "./oracle/run"

.PHONY: kat slice certify

kat:
	$(GO) test -tags real -count=1 -v "./oracle/katrun"

# D last: its ${C:?} fixtures refuse in env0 only, so D exits 2 (quarantine) until
# the record has a kind for an env-dependent refusal.
slice:
	$(RUN) -family A -from 0 -to 8421 -twice
	$(RUN) -family F -twice
	$(RUN) -family D -twice

certify:
	$(RUN) -family A -twice
	$(RUN) -family A2 -twice
	$(RUN) -family B -twice
	$(RUN) -family C -twice
	$(RUN) -family E -twice
	$(RUN) -family D -twice
	$(RUN) -family F -twice
