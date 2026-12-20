# Walkthrough of the trusted core

This is a guided reading of the code an IMPOSSIBLE answer rests on, besides the models: `reader/` (the contract every model meets, and the fold that turns events into a reading), `prove/` (the search) and `certcheck/` (the independent check of an IMPOSSIBLE answer). Read it with the code open; each name links to the line it is defined on, and `go test ./internal/claims` (TestWalkthroughAnchors) fails when a link no longer points at its name. Plan on about 90 minutes: 20 for `reader/`, 45 for `prove/`, 25 for `certcheck/`. One short page each follows for a model (`models/compose`), `split/` and `fix/`.

For each file: what it is for, the pieces in reading order, the invariant each one keeps, the test that pins it, and the questions a reviewer asks, with the answers. A test is named by its package and name, for example `reader TestRunFoldsEvents`; run it with `go test ./reader -run TestRunFoldsEvents`.

## 1. `reader/reader.go`: the contract

**What it is for.** Every model of a real program is a `reader.Machine`: a function from (state, byte) to (state, events). The same machine is run over a whole file (`check`, `fix`, the replay against the real records) and stepped one byte at a time by the prover. Nothing in this file knows any reader; it fixes the vocabulary the models and the real records share.

**Reading order.**

1. [`Kind`](../reader/reader.go#L16): what a reader did with one key: `Value`, `NoValue` (python-dotenv's bare `KEY`), `Env` (depends on the environment), `Unknown` (models only). [`Letter`](../reader/reader.go#L31) is the one-letter code in the records (`v n e u`).
2. [`Var`](../reader/reader.go#L53) and [`Outcome`](../reader/reader.go#L60): the reading of one file. `OK` false means the reader refused the whole file; `Exec` means it ran or tried to run a command; `Vars` is sorted by key bytes; `Unknown` means the model lost track of the file. [`Equal`](../reader/reader.go#L71) is exact, byte for byte: this is the comparison every "matched" count in the README is made with.
3. [`Op`](../reader/reader.go#L90) and the events, the language a model speaks: [`OpBegin`](../reader/reader.go#L93) opens an assignment of `Event.Key`, [`OpByte`](../reader/reader.go#L94) appends one value byte, [`OpBytes`](../reader/reader.go#L114) appends a run of them, [`OpCommit`](../reader/reader.go#L95) finishes it with a `Kind`, [`OpDrop`](../reader/reader.go#L96) abandons it. [`OpExec`](../reader/reader.go#L97), [`OpStop`](../reader/reader.go#L98), [`OpReject`](../reader/reader.go#L99), [`OpEnvRefuse`](../reader/reader.go#L104) and [`OpUnknown`](../reader/reader.go#L109) describe the file as a whole. [`OpWarn`](../reader/reader.go#L100) documents an upstream warning and is ignored by every fold.
4. [`Event`](../reader/reader.go#L122): one op plus the rule that produced it.
5. [`State`](../reader/reader.go#L133) and [`Machine`](../reader/reader.go#L139): `Start`, `Step`, `End`. The one hard rule is in the `State` comment: a state must be a comparable value (no slices, maps or pointers), because the prover uses states as map keys.
6. [`Bounded`](../reader/reader.go#L161): `Canon(s, room)`, the one hook the prover adds to a model. When at most `room` more value bytes can still be emitted, a buffer longer than `room+1` can only be dropped, never emitted, so the model may cut it to `room+1` bytes. This is what keeps the set of reachable states finite. A `Canon` may forget a length counter whose limit makes the exact model answer unknown only when the model declares that limit with `LineLimited` (`MaxLine`, `MaxFile`; only systemd has one, see section 3).
7. [`KeyBounded`](../reader/reader.go#L195): `CanonKeys(s, room, keys)`, which the prover and certcheck use instead of `Canon` for docker run, systemd and python-dotenv. It merges a pending key that can no longer become `K` or the sentinel's key with every other such key. That can only add readings, never remove one, so an IMPOSSIBLE still holds; `prove TestCanonKeysDifferential` checks it.
8. [`Batcher`](../reader/reader.go#L218): an optional fast path for whole-file reads. It must emit exactly what `Step` byte by byte emits; the prover never uses it.
9. [`Rule`](../reader/reader.go#L225), [`AddRules`](../reader/reader.go#L258), [`RuleFor`](../reader/reader.go#L265): a registry of one sentence and one upstream permalink per rule. The model tests check it, and `rashomon explain` prints it.
9. [`Names`](../reader/reader.go#L237), [`Register`](../reader/reader.go#L240), [`Get`](../reader/reader.go#L243), [`All`](../reader/reader.go#L246): the seven readers in their fixed order, and the registry `models/all` fills from each model's `init`.

**Invariants and the tests that pin them.**

- States are comparable: `reader TestStatesAreComparable` for the test machine, and each model's own `TestStatesComparable` or `TestStatesAreComparable` (for example `models/compose TestStatesComparable`).
- `OpBytes` means exactly a run of `OpByte`: `reader TestOpBytesIsARunOfOpByte`, and `prove TestOpBytesSameAnswers` for the prover.
- `StepAll` equals `Step` byte by byte: `models/all TestStepAllRandom`, `models/all TestStepAllCorpus`.

**Questions a reviewer asks.**

- *Why bytes and not runes or lines?* The readers disagree below the line level (where a `#` starts a comment, what a backslash does, UTF-8 repair). A byte machine can say exactly which byte decided what, and the prover needs a finite alphabet: 256 bytes.
- *Why is `Unknown` both a `Kind` and an `Outcome` flag?* A model may lose track of one key (an `Unknown` commit) or of the whole file (`OpUnknown`, for example bash after a pipe). The first makes that key an abstention; the second makes the whole reading one, because later keys and `Exec` are unknown too.
- *Who checks that a model's `Canon` is sound?* No proof; a test (`prove TestCanonDifferential`, section 3) and the argument in the `Bounded` comment. `Canon` is part of the trusted base, as the README says.
- *Is `OpWarn` dead code?* Some models emit it, and every fold ignores it. It marks where the upstream program prints a warning, so a reader of the model can match it to the upstream line. Removing it would change no reading.

## 2. `reader/run.go`: the fold

**What it is for.** [`Run`](../reader/run.go#L5) turns a machine and a file into an `Outcome`. [`Trace`](../reader/run.go#L12) also returns every event; tests use it to check which rule produced each byte.

**Reading order.** All the work is in [`run`](../reader/run.go#L16):

1. The fold state: the open key and value, the map of committed keys, and the file-level flags.
2. [`apply`](../reader/run.go#L32) folds one batch of events. `OpBegin` opens an assignment, `OpByte`/`OpBytes` append only while one is open, `OpCommit` stores it (a later commit of the same key replaces an earlier one: last wins), `OpDrop` forgets it, `OpStop` ignores every later event, `OpReject` ends the reading with `OK` false.
3. The loop: through `StepAll` in 64 KiB chunks when the model is a [`Batcher`](../reader/run.go#L76), else `Step` byte by byte; then `End`.
4. The result: an `OpEnvRefuse` anywhere turns every key into `Env` (the merge rule of docs/PROTOCOL.md: a file one environment refuses has an effect that depends on the environment), except a key already `Unknown`, which stays an abstention ([`envRef`](../reader/run.go#L100)); then [`SortVars`](../reader/run.go#L105).

**Invariants.** Last commit wins; nothing after `OpStop` counts; a refusal sets nothing. `reader TestRunFoldsEvents` pins each rule on a tiny line reader; `reader TestTraceKeepsRules` pins `Trace`.

**Questions.**

- *A reader where the first assignment wins?* The `Machine` comment says it: such a model emits `OpDrop` for the later ones. The fold stays the same for all seven.
- *Why does a refused file still report `Exec`?* A command may run before the refusal (bash runs line by line). `check` must still say a command ran.
- *`report` does not call `Run`?* Right: `report.readAll` is a copy of this fold that keeps every commit in order and leaves the map and the sort to `report.Build`, which does them once for all readers. `report TestReadAllIsRun` holds it to `Run`. The prover and `certcheck` fold events their own way (sections 3 and 5).

## 3. `prove/prove.go`: the search

**What it is for.** Given a key `K`, a value `V` and up to eight models, [`Search`](../prove/prove.go#L342) looks for the shortest spelling `s` such that every model reads `K=` `s` LF `Z=end` LF as exactly `K=V` and `Z=end` (`Z0=end` when `K` is `Z`), or shows that none exists in the fragment. Read the package comment first: it defines the fragment, and everything below implements it.

**Reading order.**

1. [`Status`](../prove/prove.go#L55), [`Limits`](../prove/prove.go#L79), [`Result`](../prove/prove.go#L110): the answer is SAT, IMPOSSIBLE or UNDECIDED. UNDECIDED carries a `Reason` in words and a [`Stop`](../prove/prove.go#L66) (state limit, time limit, length bound, alphabet exhausted, a model answered unknown, a declared line or file limit the key and value cannot fit); code branches on `Stop`, never on the words.
2. [`Tree`](../prove/prove.go#L136) and [`Spelling`](../prove/prove.go#L142): the explored states as a breadth-first tree of (parent, byte). This is what becomes a certificate; its comment lists exactly what a checker must verify when the status is IMPOSSIBLE.
3. [`Sentinel`](../prove/prove.go#L162) and [`tailOf`](../prove/prove.go#L171): what follows the spelling, LF `Z=end` LF, or `Z0=end` when the key itself is `Z`, so a user key never collides with the sentinel. `certcheck` derives the same rule on its own.
4. [`slot`](../prove/prove.go#L187): one reader's situation: its model state, which assignment it is inside ([`pos`](../prove/prove.go#L177): outside, the key, another key, the sentinel), how many target bytes match so far, and whether the key and the sentinel were committed correctly. A slot is comparable because model states are.
5. [`lane`](../prove/prove.go#L204): one reader of the search, with its slots interned to `int32` ids by [`id`](../prove/prove.go#L219), so a tuple of eight readers is eight ints.
6. [`feed`](../prove/prove.go#L230): step one byte, fold its events, then call `CanonKeys` when the model has it (docker run, systemd, python-dotenv), else `Canon`, with `room` = the value bytes still to come (at least `len("end")`, because a held buffer could still become the sentinel's value).
7. [`fold`](../prove/prove.go#L253): the fragment in code. Any wrong value byte, a commit of the key with another value or kind, a commit of any other key, `Exec`, `Stop`, `Reject` or `EnvRefuse` returns `dead`; an `Unknown` commit or `OpUnknown` returns `unknown`. Compare it line by line with `reader.run`: the difference is that a wrong byte kills the path at once instead of being forgotten by a later `OpDrop`.
8. [`accepts`](../prove/prove.go#L322): feed the tail and `End` to a copy of the slot; live only if the key and the sentinel were both committed exactly.
9. [`Search`](../prove/prove.go#L342) itself: build the root by feeding `K=` to every lane; if that already kills a reader ([`rootDead`](../prove/prove.go#L363)), the answer is IMPOSSIBLE with an empty tree. Then breadth-first over [`tuple`](../prove/prove.go#L338)s: for each tuple, all bytes of the alphabet in order; a byte that kills any lane is skipped at once ((`continue` [`bytes`](../prove/prove.go#L418))), one where a lane answers unknown is recorded by [`markUnknown`](../prove/prove.go#L505), a tuple already [`seen`](../prove/prove.go#L406) is skipped, and the first new tuple where [`acceptsAll`](../prove/prove.go#L515) holds is SAT. The deadline is checked every 64 tuples ([`Deadline`](../prove/prove.go#L413)). An exhausted queue over all 256 bytes is IMPOSSIBLE.
10. [`finish`](../prove/prove.go#L537): an IMPOSSIBLE with any recorded Unknown becomes UNDECIDED. This one line is why an Unknown the search sees can never produce an IMPOSSIBLE. The one Unknown it cannot see is systemd's past its line limit (an assignment over 131,071 bytes, or a file of 64 MiB or more: the real answer depends on the stack size of the process), because systemd's `Canon` forgets both length counters. systemd declares those limits (`reader.LineLimited`), and `tooLong` answers UNDECIDED before any search when the key and value cannot fit them (`prove TestLongKeyIsUndecided`, `prove TestLineLimitBoundary`).
11. [`Conflicts`](../prove/prove.go#L556) and [`MinimalConflicts`](../prove/prove.go#L575): every reader subset, smallest first; a superset of a known conflict is skipped (adding a reader only kills more tuples), a subset that reads back a spelling already known is SAT without a search, the rest go to `Solve`.

**Invariants.**

- Breadth-first with children in byte order, and no two nodes with equal tuples: the first accepting tuple gives the shortest spelling, ties broken by byte order. `prove TestSAT` and `prove TestImpossible` check every answer against a brute force over all spellings on small test machines (`prove/testmachines_test.go`); `prove TestMinimalConflicts` does the same for conflicts; `prove TestDeterministic` checks that two runs give the same result, tree included.
- An Unknown never lets a spelling through and never yields IMPOSSIBLE, while an Unknown on a byte another reader kills anyway does not count: `prove TestOpUnknownNeverSAT`, `prove TestUndecided` (which also shows a model without `Canon` running into the state limit). A key and value past a declared line or file limit are UNDECIDED without a search and get no certificate: `prove TestLongKeyIsUndecided`, `prove TestFileLimitGuard`.
- The fragment excludes self-reference: `prove TestSelfReferenceIsOutsideFragment` shows `K=aaaa` LF `K=${K}${K}` reading back as `aaaaaaaa` while the prover's shortest is longer.
- `Canon` changes no verdict: `prove TestCanonDifferential` runs every spelling of at most 4 bytes over the hostile bytes it lists, through each model with and without `Canon`, and accepts only the exact verdict or unknown. `prove TestCanonKeepsReadings` checks on random spellings that `Canon` never kills a spelling whose reading works.
- Limits: `prove TestDeadline`, `prove TestPrefixKills`.
- The real models: `prove TestG1` (the README's `PASSWORD` answers), `prove TestEnvRefuseKills`.

**Questions.**

- *Why is the reachable set finite?* Each lane's slot holds a model state, a position and a counter bounded by `len(V)`. Model states are finite because every buffer a model holds back is either bounded by the value length (it must match `V`) or capped by `Canon`. A model whose state could grow without bound and that had no `Canon` would make `Search` run until `MaxStates`, which gives UNDECIDED, never a wrong answer.
- *Why can a dead lane end the whole byte?* A tuple is alive only if every reader is alive, so one dead reader kills the tuple whatever the others say; an Unknown elsewhere on that byte cannot matter.
- *Why does `Stop` kill?* Before the sentinel is read, a stopped reader never sets the sentinel, so it cannot accept.
- *Why does the search start after `K=` and not from an empty file?* The question is how to spell the value of `K` on its own line; the prefix is fixed. A spelling that needs another line before `K=` is outside the question.
- *What does IMPOSSIBLE not cover?* Spellings outside the fragment (a wrong byte later dropped, a key set twice, a self-reference, a spelling that commits another key, for example one that sets `Z=end` itself on an earlier line), spellings with a line or a file past a limit a model declares (systemd: an assignment over 131,071 bytes or a file of 64 MiB or more, which the real program may drop or refuse depending on the process), and anything the models get wrong. The README lists this under "what this does NOT prove".

## 4. `prove/solve.go`: the quick path and the certificate

**What it is for.** The layer the CLI calls: [`Solve`](../prove/solve.go#L39) tries a few spellings people write before searching, falls back to a [`Restricted`](../prove/solve.go#L20) alphabet when the full search hits the state limit, and [`Certificate`](../prove/solve.go#L271) turns an IMPOSSIBLE into a certificate.

**Reading order.**

1. [`Solve`](../prove/solve.go#L39): quick, then `Search` over 256 bytes, then (only on a state limit) a restricted search. A restricted search can only add a SAT; IMPOSSIBLE only ever comes from the full search.
2. [`Candidates`](../prove/solve.go#L166): the spellings people write, which `quick`, `MinimalConflicts`, `split` and `fix` all try before any search: the value bare, in double quotes, in single quotes, and in double quotes with `\ " $` and the backtick escaped.
3. [`quick`](../prove/solve.go#L205): the first candidate every reader reads back is a witness. The long comment above it is the lower-bound argument: no model emits more value bytes than the spelling has, except through self-reference (outside the fragment) and UTF-8 repair (one byte becomes the three bytes of U+FFFD). So a bare value that reads back ([`Shortest`](../prove/prove.go#L113)) with no U+FFFD is the shortest. Otherwise a short breadth-first search over shorter spellings decides, and an unfinished one is reported as "maybe not the shortest".
4. [`ReadsBack`](../prove/solve.go#L252): the ground truth: the whole file through `reader.Run`, compared with `Outcome.Equal`. Every SAT the CLI prints passes it, whatever found it.
5. [`Certificate`](../prove/solve.go#L271): the tree, the key, the readers with their model digests, a fresh 32-byte salt and HMAC-SHA256(salt, value). The value itself is never stored.

**Invariants.** The lower bound: `prove TestLowerBound` on random spellings of every model. The quick path: `prove TestQuick`, and `prove TestShortnessCheckNeverImpossible` (a shortness check that runs out of spellings is never turned into IMPOSSIBLE).

**Questions.**

- *Why can a certificate not leak the value?* It holds the explored tree, whose spellings spell the value up to where the readers part. So it is a secret: the CLI writes it with mode 0600, never over an existing file (README, "Certificates are secrets").
- *Why does `Solve` not return the restricted search's IMPOSSIBLE?* A spelling might need a byte outside the restricted alphabet, so that search can only say UNDECIDED.

## 5. `certcheck/certcheck.go`: the independent check

**What it is for.** [`Check`](../certcheck/certcheck.go#L83) accepts a certificate only if its tree really is a closed set of tuples that contains the start, holds no accepting tuple and no Unknown. It re-steps every node through the models itself. It does not import `prove` (`internal/claims TestCertcheckIndependent`), and its fold, [`apply`](../certcheck/certcheck.go#L279), is written separately from `prove`'s on purpose: a bug in the search's fold does not carry over.

**What it trusts.** The models and their `Canon`, `reader.Get`, `corpus.Sentinel`, and the model source digests compiled into it ([`Digest`](../certcheck/certcheck.go#L76), `certcheck/digests.go`, kept current by `certcheck TestDigestsCurrent`). It does not trust the search, the tree's shape or any count in the certificate.

**Reading order.**

1. [`Cert`](../certcheck/certcheck.go#L57) and [`Reader`](../certcheck/certcheck.go#L48): the format. [`ValueMAC`](../certcheck/certcheck.go#L68) binds the value.
2. [`Check`](../certcheck/certcheck.go#L83), top to bottom: the version, the salt, the HMAC against the value read from the user's file, the reader count, and each reader's digest ([`digests`](../certcheck/certcheck.go#L103)) against the one compiled in, and each reader's declared limits (`fits`: a key and value that cannot fit systemd's line or file limit fail, `certcheck TestLineLimitRejects`); then the start tuple ([`startTuple`](../certcheck/certcheck.go#L185)) (a prefix that kills a reader proves the claim by itself; one that answers unknown fails).
3. Every node is rebuilt from its parent with [`next`](../certcheck/certcheck.go#L356): a parent must be an earlier node, and every node must be live. Nodes go into an index keyed by the full tuple ([`tuple`](../certcheck/certcheck.go#L252) holds the slots themselves, not ids).
4. No node accepts ([`acceptsAny`](../certcheck/certcheck.go#L373)): [`acceptsAny`](../certcheck/certcheck.go#L373) feeds the tail and `End`; live or unknown both fail.
5. Closure: every node on every one of the 256 bytes is dead, or a tuple already in the index ([`index`](../certcheck/certcheck.go#L126)); an unknown fails.
6. [`step`](../certcheck/certcheck.go#L277) and [`apply`](../certcheck/certcheck.go#L279): the same fragment as `prove`'s `feed` and `fold`, including the same `Canon` room.

**Why closure proves IMPOSSIBLE.** Take any spelling `s`. Its prefixes walk from the start tuple through successors. Each step either dies (then `s` is not a clean reading for some reader) or lands on a listed tuple, because the set is closed. So every live prefix of `s`, including `s` itself, is a listed tuple, and no listed tuple accepts. Hence no `s` makes every reader accept. The argument needs only the models' step function and `Canon`, never the search that produced the list.

**Invariants and tests.** `certcheck TestHonestAndTampered` (a dropped state, a redirected parent, a changed byte, a changed digest are all rejected), `certcheck TestInjectedAcceptingState`, `certcheck TestPrefixKills`, `certcheck TestOpUnknownIsUnknown`, `certcheck TestValueMACIsSalted`.

**Questions.**

- *The checker uses the same `Canon` as the search: is that independent?* It is independent of the search, not of the models. A wrong `Canon` could make both agree on a wrong answer; that is why `Canon` is in the trusted base and has its own differential test.
- *What do the digests cover?* Each model package's non-test `.go` files (`sourceDigest` in `certcheck_test.go`). Not `reader/` or `corpus/`, which every model shares: a change there changes every reading, and the replay against the real records would show it.
- *Can a certificate be replayed against another value?* No: the HMAC is checked against the value in the file, with the certificate's salt.
- *How big can a certificate be?* As big as the tree, so at most `MaxStates` nodes. `Check` is linear in nodes times 256.

## 6. One model: `models/compose`

The compose model is a fair example of all seven. Read the package comment at the top of `models/compose/machine.go` first: it names the upstream files at compose-go v2.9.1, the two layers (statements and value text, then interpolation), the exact fragment, and every construct where it commits Unknown instead of guessing.

- [`state`](../models/compose/machine.go#L86): every field is a plain value or a `text` (`models/compose/text.go`: a comparable, append-only string; long ones share a buffer, and `Canon` turns them back into plain strings so the prover sees equal contents as equal states).
- [`Machine`](../models/compose/machine.go#L114) with [`Step`](../models/compose/machine.go#L122), [`StepAll`](../models/compose/machine.go#L129), [`End`](../models/compose/machine.go#L137) and [`Canon`](../models/compose/machine.go#L144): the contract of section 1. `Canon` caps only the pending trailing blanks, and keeps their tail, because a last blank decides whether a following `#` starts a comment.
- [`step`](../models/compose/machine.go#L155): one byte through the phases (BOM, statement start, key, value, quote), then the template layer.
- `models/compose/rules.go`: one `reader.Rule` per rule, each with its upstream permalink.

Tests: `models/compose TestCases` (a table of hand-written cases), `models/compose TestFacts` (the headline lines), `models/compose TestStatesComparable`, `models/compose TestCanon`, a fuzz target; and the replay against every committed real reading (`corpus` and `internal/claims/ledgercheck TestLedgerCurrent`). A reviewer asks: *where does the model come from?* From the upstream source, rule by rule, with the permalink in `rules.go`; *how do we know it is right?* Only from the real records: the model is never compared with another model.

## 7. `split/`

[`Analyze`](../split/split.go#L71) asks the prover, per key, for the minimal conflicting reader sets ([`analyze`](../split/split.go#L102)); every IMPOSSIBLE is turned into a certificate and checked with `certcheck` ([`checkCert`](../split/split.go#L63)) before it is used; a set whose certificate fails the check is kept apart (`Key.Unproved`, with the checker's error in `Key.Errs`) and counts as undecided, never as a conflict. [`cheapSAT`](../split/split.go#L150) skips the subset loop for keys whose plain or quoted spelling already reads back for everyone. [`Status`](../split/split.go#L166) says what is known about a reader set for one key.

[`Partition`](../split/split.go#L249) is the dynamic programme: for every subset `m` of readers, the fewest groups, trying every sub-subset that holds the lowest reader of `m` (so each partition is counted once). [`MinimumFits`](../split/split.go#L309) runs it with "the group can share" as the condition, asks `fits` about each group a candidate layout uses, and recomputes until every group fits; [`Minimum`](../split/split.go#L300) is `MinimumFits` with `fits` nil, which reads no file back. `Layout.Minimal` is true only when a looser partition, which treats every undecided set as shareable, needs as many files. [`Block`](../split/split.go#L279) is one reason fewer files are impossible.

Tests: `split TestSplitMatchesBruteForce` (the minimum against every partition), `split TestPartitionCount`, `split TestUndecidedIsNeverShared`, `split TestSplitRealModels`, `split TestDemoLayout`. A reviewer asks: *is 2^7 subsets times their sub-subsets fast enough?* Yes: 3^7 pairs, a few thousand; the cost is the prover calls, not the partition.

## 8. `fix/`

[`Fix`](../fix/fix.go#L110) reads the file with the truth reader, finds where each key's assignment sits ([`locate`](../fix/fix.go#L527)), asks `split.Analyze` about every key, and builds one [`file`](../fix/fix.go#L209) per group: each key is kept, rewritten with a spelling from the prover ([`spell`](../fix/fix.go#L437)), omitted, or reported, and every other byte is copied. Every file is then read back with the models of its readers ([`readBack`](../fix/fix.go#L480)), whole file at once, so a line that is not an assignment counts too. When that fails, `file` builds the file once more, checking each line inside the input and trying every candidate spelling, because a quote a line leaves open can reach a later line (npm dotenv reads `A='x` then `B=y'` as one value); it keeps that file only if it reads back (`fix TestQuoteSpansLines`). With `Split`, that read-back is the `fits` callback of `split.MinimumFits`. [`WriteFiles`](../fix/write.go#L49) writes atomically: temp files, fsync, rename only when every target is complete, the input file still holds the bytes that were read, and no target that must be new (a sibling file) has appeared; without `--force` the CLI refuses to replace an existing sibling.

Tests: `fix TestProperties` (every other byte kept, idempotent, read-back on generated files), `fix TestDemoSplit`, `fix TestImpossibleWithoutSplit`, `fix TestSplitBlockingLine`, `fix TestWriteFiles`. A reviewer asks: *can fix write a file a reader reads wrongly?* Not by the models: the CLI writes nothing when any file has a read-back problem; with `--real` the real programs read it back too (`realrun/`).
