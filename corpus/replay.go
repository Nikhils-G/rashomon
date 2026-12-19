// Replay checks reader models against the committed real-program readings in
// testdata/real (docs/PROTOCOL.md "Canonical record"): the record files
// <family>-<from>-<to>.jsonl.gz, which the driver oracle/run writes, are
// compared case by case and reader by reader; the per-reader chunk digests in
// digests-<family>.json are recomputed from the models for every chunk the
// records do not fully cover. Each (family, chunk, reader) digest is checked
// on its own, with that reader's model only. Where sparse records
// (sparse-<family>-<from>-<to>.jsonl.gz, see sparse.go) hold a reader's real
// reading of a case, the rebuilt line uses that reading instead of the
// model's, and the model is compared with it case by case, as for records.
//
// A case where the model reads any key as Unknown is an abstention for that
// reader: it is counted, never compared (docs/PROTOCOL.md "Comparing a model
// with the records"). Every other case must match exactly.
// Missing or malformed testdata is an error, never a silent skip.
package corpus

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"hash"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"sync"

	"github.com/Nikhils-G/rashomon/reader"
)

// CaseSource gives the bytes of a case. Families D and F are built outside
// this package (testdata/hostile, demo.env), so the caller supplies them.
type CaseSource interface {
	File(family string, i int) ([]byte, error)
}

// Sources is a CaseSource over the generated families plus the given extra
// ones (an extra family with the name of a generated one replaces it).
type Sources []Family

// File returns case i of the named family.
func (s Sources) File(family string, i int) ([]byte, error) {
	f, ok := Family{}, false
	for _, e := range s {
		if e.Name == family {
			f, ok = e, true
		}
	}
	for _, g := range generated() {
		if !ok && g.Name == family {
			f, ok = g, true
		}
	}
	if !ok {
		return nil, fmt.Errorf("no source for family %s (D and F must be supplied by the caller)", family)
	}
	if i < 0 || i >= f.Count {
		return nil, fmt.Errorf("case %s is outside family %s (%d cases): the source and the records disagree", CaseID(family, i), family, f.Count)
	}
	return f.File(i), nil
}

// generated builds the families once: FamilyA2 enumerates its values on every
// call, far too slow to repeat per case as FamilyByName would.
var generated = sync.OnceValue(Families)

// ReplayOptions configures Replay.
type ReplayOptions struct {
	Dir    string           // testdata/real
	Models []reader.Machine // the models to check; a reader's digests need its model
	Source CaseSource
	Family string // only this family; "" = every family found
	Show   int    // how many shortest mismatches to keep; 0 = 20
}

// ReaderCounts are the record comparisons of one model.
type ReaderCounts struct {
	Matched, Mismatched, Unknown int
	NotRecorded                  int // the record has no reading for this reader (quarantined)
}

// Mismatch is one case where a model and the real program differ.
type Mismatch struct {
	Case, Reader string
	File         []byte
	Real, Model  reader.Outcome
}

// DigestResult is the check of one reader's digest of a chunk that the
// records do not cover.
type DigestResult struct {
	Digest
	Abstained int      // cases outside the sparse records where this reader's model read Unknown: this reader's chunk cannot be decided
	Lines     [][]byte // the first 3 regenerated reader lines, kept when the digest differs
	Sparse    int      // cases whose line holds the real reading from a sparse record
	// Counts compares the model with every case of the chunk; Replay adds it
	// to ReplayReport.Digested only when the digest matches. Outside the
	// sparse records a match means the model reading is the real one.
	Counts ReaderCounts
	mism   []Mismatch // the model against the sparse readings, kept like Counts
}

// Differs reports a decided chunk whose recomputed digest is not the recorded one.
func (d DigestResult) Differs() bool { return d.Abstained == 0 && d.Lines != nil }

// Rerun is the command that reads this chunk again with the real programs,
// into a scratch directory so the committed testdata is left alone.
func (d DigestResult) Rerun() string {
	from := d.Chunk * ChunkSize
	return fmt.Sprintf("go run ./oracle/run -family %s -from %d -to %d -readers %s -twice -out rerun -ledger rerun", d.Family, from, from+d.Cases, d.Reader)
}

// ReplayReport is the result of Replay.
type ReplayReport struct {
	Dir          string
	RecordFiles  []string
	DigestFiles  []string
	Cases        int // recorded cases replayed
	Readers      map[string]*ReaderCounts
	Shortest     []Mismatch // the Show shortest mismatches, shortest file first
	Mismatches   int        // all mismatches, across readers
	Covered      int        // reader digests whose chunk the records fully cover (checked through the records)
	Digests      []DigestResult
	SparseFiles  []string
	Digested     map[string]*ReaderCounts // per reader, the cases of digest-only chunks whose digest matched
	Unchecked    int                      // digest-only reader digests not checked because their model is missing
	MissingModel []string                 // the readers of those digests, in reader.Names order
	show         int
}

// Failed reports a mismatch or a differing digest.
func (r *ReplayReport) Failed() bool {
	if r.Mismatches > 0 {
		return true
	}
	for _, d := range r.Digests {
		if d.Differs() {
			return true
		}
	}
	return false
}

// Replay compares the models with every record and digest in o.Dir.
func Replay(o ReplayOptions) (*ReplayReport, error) {
	if o.Source == nil {
		return nil, errors.New("replay: no case source")
	}
	if len(o.Models) == 0 {
		return nil, errors.New("replay: no models to check")
	}
	if o.Show <= 0 {
		o.Show = 20
	}
	rep := &ReplayReport{Dir: o.Dir, Readers: map[string]*ReaderCounts{}, Digested: map[string]*ReaderCounts{}, show: o.Show}
	for _, m := range o.Models {
		rep.Readers[m.Name()] = &ReaderCounts{}
		rep.Digested[m.Name()] = &ReaderCounts{}
	}
	prefix := "*"
	if o.Family != "" {
		prefix = o.Family
	}
	files, err := filepath.Glob(filepath.Join(o.Dir, prefix+"-*.jsonl.gz"))
	if err != nil {
		return nil, err
	}
	for _, f := range files {
		if !isSparse(f) {
			rep.RecordFiles = append(rep.RecordFiles, f)
		}
	}
	if rep.SparseFiles, err = filepath.Glob(filepath.Join(o.Dir, "sparse-"+prefix+"-*.jsonl.gz")); err != nil {
		return nil, err
	}
	if rep.DigestFiles, err = filepath.Glob(filepath.Join(o.Dir, "digests-"+prefix+".json")); err != nil {
		return nil, err
	}
	if len(rep.RecordFiles) == 0 && len(rep.DigestFiles) == 0 {
		what := "any family"
		if o.Family != "" {
			what = "family " + o.Family
		}
		return nil, fmt.Errorf("replay: no records (*.jsonl.gz) or digests (digests-*.json) for %s in %q: the real readings are missing; produce them with make slice or make certify (docs/PROTOCOL.md)", what, o.Dir)
	}

	// covered[family][chunk] counts recorded cases, to find digest-only chunks.
	covered := map[string]map[int]int{}
	for _, path := range rep.RecordFiles {
		if err := replayFile(path, o, rep, covered); err != nil {
			return nil, err
		}
	}
	sparse, err := readSparse(rep.SparseFiles)
	if err != nil {
		return nil, err
	}
	return rep, checkDigests(o, rep, covered, sparse)
}

func replayFile(path string, o ReplayOptions, rep *ReplayReport, covered map[string]map[int]int) error {
	return ReadRecords(path, func(_ int, rec Record) error {
		fam, i, _ := ParseCaseID(rec.Case) // ParseRecord checked it
		for name, out := range rec.Out {
			if Abstains(out) {
				return fmt.Errorf("real reading %s/%s holds Unknown, which only models may emit", rec.Case, name)
			}
		}
		file, err := o.Source.File(fam, i)
		if err != nil {
			return err
		}
		if covered[fam] == nil {
			covered[fam] = map[int]int{}
		}
		covered[fam][i/ChunkSize]++
		rep.Cases++
		for _, m := range o.Models {
			c := rep.Readers[m.Name()]
			real, ok := rec.Out[m.Name()]
			if !ok {
				c.NotRecorded++
				continue
			}
			got := reader.Run(m, file)
			if compareInto(c, real, got) {
				rep.addMismatch(Mismatch{Case: rec.Case, Reader: m.Name(), File: file, Real: real, Model: got})
			}
		}
		return nil
	})
}

// compareInto counts one comparison of a model with a real reading and
// reports whether it is a mismatch.
func compareInto(c *ReaderCounts, real, model reader.Outcome) bool {
	switch match, abstain := CompareOutcome(real, model); {
	case !match:
		c.Mismatched++
		return true
	case abstain:
		c.Unknown++
	default:
		c.Matched++
	}
	return false
}

// CompareOutcome follows the PROTOCOL abstention rule: if the model reads any
// key as Unknown, or could not follow the whole file (Outcome.Unknown), the
// case is an abstention (abstain true); otherwise every field must be
// identical. An abstention with Unknown keys is still checked where the model
// is sure: every key it reads as something other than Unknown must be in the
// real reading with the same kind and value, unless the real program refused
// the file. OK, Exec and real keys the model does not name are not compared
// then (the unknown construct may refuse, run a command or name another key).
func CompareOutcome(real, model reader.Outcome) (match, abstain bool) {
	if model.Unknown {
		return true, true
	}
	if !Abstains(model) {
		return real.Equal(model), false
	}
	if !real.OK {
		return true, true
	}
	got := make(map[string]reader.Var, len(real.Vars))
	for _, v := range real.Vars {
		got[v.Key] = v
	}
	for _, v := range model.Vars {
		if r, ok := got[v.Key]; v.Kind != reader.Unknown && (!ok || r != v) {
			return false, true
		}
	}
	return true, true
}

// Abstains reports whether a model's reading is an abstention.
func Abstains(o reader.Outcome) bool {
	if o.Unknown {
		return true
	}
	for _, v := range o.Vars {
		if v.Kind == reader.Unknown {
			return true
		}
	}
	return false
}

func lessMismatch(a, b Mismatch) bool {
	if len(a.File) != len(b.File) {
		return len(a.File) < len(b.File)
	}
	if a.Case != b.Case {
		return a.Case < b.Case
	}
	return a.Reader < b.Reader
}

func (r *ReplayReport) addMismatch(m Mismatch) {
	r.Mismatches++
	r.Shortest = append(r.Shortest, m)
	if len(r.Shortest) >= 2*r.show { // trim in batches, so a stub model with millions of mismatches stays cheap
		r.trim()
	}
}

func (r *ReplayReport) trim() {
	sort.Slice(r.Shortest, func(i, j int) bool { return lessMismatch(r.Shortest[i], r.Shortest[j]) })
	if len(r.Shortest) > r.show {
		r.Shortest = r.Shortest[:r.show]
	}
}

// readQuarantine returns, per case ID, the readers the driver left out of that
// record (ok differed between env0 and env1). The digest covers those lines
// without the reader, so the rebuilt lines must leave it out too.
func readQuarantine(dir, family string) (map[string]map[string]bool, error) {
	path := filepath.Join(dir, "quarantine-"+family+".json")
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("replay: %w (the driver writes it next to the digests; the digests of family %s cannot be rebuilt without it)", err, family)
	}
	var entries []struct {
		Case   string   `json:"case"`
		Reader string   `json:"reader"`
		Reason string   `json:"reason"`
		Detail []string `json:"detail"`
	}
	if err := json.Unmarshal(b, &entries); err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	out := map[string]map[string]bool{}
	for _, e := range entries {
		if e.Reader == "" { // "the two runs differ": the record keeps pass 1 with every reader
			continue
		}
		if out[e.Case] == nil {
			out[e.Case] = map[string]bool{}
		}
		out[e.Case][e.Reader] = true
	}
	return out, nil
}

type chunkKey struct {
	family string
	chunk  int
}

func checkDigests(o ReplayOptions, rep *ReplayReport, covered map[string]map[int]int, sparse map[string]Record) error {
	byName := map[string]reader.Machine{}
	for _, m := range o.Models {
		byName[m.Name()] = m
	}
	missing := map[string]bool{}
	groups := map[chunkKey][]Digest{} // digest-only chunks, all their reader digests together
	var keys []chunkKey
	quar := map[string]map[string]map[string]bool{}
	only := map[string]int{} // "family/chunk/reader" of digest-only entries -> cases
	for _, path := range rep.DigestFiles {
		b, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		var ds []Digest
		if err := json.Unmarshal(b, &ds); err != nil {
			return fmt.Errorf("%s: %w", path, err)
		}
		fam := strings.TrimSuffix(strings.TrimPrefix(filepath.Base(path), "digests-"), ".json")
		seen := map[string]bool{}
		for _, d := range ds {
			if d.Reader == "" {
				return fmt.Errorf("%s: digest entry %+v has no reader: the old all-reader format, regenerate it per reader (docs/PROTOCOL.md \"Chunk digest\")", path, d)
			}
			id := fmt.Sprintf("%d/%s", d.Chunk, d.Reader)
			if d.Family != fam || !knownReader(d.Reader) || d.Cases <= 0 || d.Cases > ChunkSize || d.Chunk < 0 || len(d.SHA256) != 64 || seen[id] {
				return fmt.Errorf("%s: bad or duplicate digest entry %+v", path, d)
			}
			seen[id] = true
			switch n := covered[fam][d.Chunk]; {
			case n == d.Cases:
				rep.Covered++
				continue
			case n > d.Cases:
				return fmt.Errorf("%s: chunk %d has %d cases but the records hold %d of them (duplicate records?)", path, d.Chunk, d.Cases, n)
			}
			only[fam+"/"+id] = d.Cases
			if byName[d.Reader] == nil {
				rep.Unchecked++
				missing[d.Reader] = true
				continue
			}
			if quar[fam] == nil {
				q, err := readQuarantine(o.Dir, fam)
				if err != nil {
					return err
				}
				quar[fam] = q
			}
			k := chunkKey{fam, d.Chunk}
			if groups[k] == nil {
				keys = append(keys, k)
			}
			groups[k] = append(groups[k], d)
		}
	}
	for _, n := range reader.Names {
		if missing[n] {
			rep.MissingModel = append(rep.MissingModel, n)
		}
	}
	// A sparse reading no digest checks would be trusted for nothing.
	for id, rec := range sparse {
		fam, i, _ := ParseCaseID(id)
		for name := range rec.Out {
			if n, ok := only[fmt.Sprintf("%s/%d/%s", fam, i/ChunkSize, name)]; !ok || i%ChunkSize >= n {
				return fmt.Errorf("replay: sparse reading %s/%s is not in a digest-only chunk of %s: the sparse file does not belong to these records and digests", id, name, name)
			}
		}
	}
	if len(keys) == 0 {
		return nil
	}

	// Chunks are independent: check them on every core. Models are values
	// with pure Step functions, so sharing them across goroutines is safe.
	results := make([][]DigestResult, len(keys))
	errs := make([]error, len(keys))
	next := make(chan int)
	var wg sync.WaitGroup
	for w := 0; w < runtime.GOMAXPROCS(0); w++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for k := range next {
				results[k], errs[k] = checkChunk(groups[keys[k]], byName, o.Source, quar[keys[k].family], sparse)
			}
		}()
	}
	for k := range keys {
		next <- k
	}
	close(next)
	wg.Wait()
	for k := range keys {
		if errs[k] != nil {
			return errs[k]
		}
		for _, d := range results[k] {
			if d.Abstained == 0 && !d.Differs() {
				c := rep.Digested[d.Reader]
				c.Matched += d.Counts.Matched
				c.Mismatched += d.Counts.Mismatched
				c.Unknown += d.Counts.Unknown
				c.NotRecorded += d.Counts.NotRecorded
				for _, m := range d.mism {
					rep.addMismatch(m)
				}
			}
			d.mism = nil
			rep.Digests = append(rep.Digests, d)
		}
	}
	return nil
}

// checkChunk rebuilds each reader's lines of one chunk with that reader's
// model alone and compares them with the reader's digest. ds are the
// digests of one (family, chunk); a reader quarantined for a case has no
// reading in the record, so its rebuilt line leaves it out too. A case with a
// sparse reading for the reader gets that reading in its line, and the model
// is compared with it.
func checkChunk(ds []Digest, byName map[string]reader.Machine, src CaseSource, quar map[string]map[string]bool, sparse map[string]Record) ([]DigestResult, error) {
	res := make([]DigestResult, len(ds))
	hs := make([]hash.Hash, len(ds))   // each digest's lines, hashed as they are made
	shown := make([][][]byte, len(ds)) // the first 3 lines, for a differing digest
	ms := make([]reader.Machine, len(ds))
	n := 0
	for k, d := range ds {
		res[k].Digest = d
		hs[k], ms[k] = sha256.New(), byName[d.Reader]
		n = max(n, d.Cases)
	}
	var line []byte
	first := ds[0].Chunk * ChunkSize
	for i := first; i < first+n; i++ {
		file, err := src.File(ds[0].Family, i)
		if err != nil {
			return nil, err
		}
		id := CaseID(ds[0].Family, i)
		q, sp := quar[id], sparse[id].Out
		for k, d := range ds {
			if i-first >= d.Cases {
				continue
			}
			var kept reader.Outcome // the reading this line holds
			has := true
			real, inSparse := sp[d.Reader]
			switch out := reader.Run(ms[k], file); {
			case q[d.Reader]:
				if inSparse {
					return nil, fmt.Errorf("replay: sparse reading %s/%s, but the quarantine list says the driver kept no reading for it", id, d.Reader)
				}
				res[k].Counts.NotRecorded++
				has = false
			case inSparse:
				res[k].Sparse++
				kept = real
				if compareInto(&res[k].Counts, real, out) {
					res[k].mism = append(res[k].mism, Mismatch{Case: id, Reader: d.Reader, File: file, Real: real, Model: out})
				}
			default:
				if Abstains(out) {
					res[k].Abstained++
				}
				res[k].Counts.Matched++ // stands only if the digest matches
				kept = out
			}
			line = appendReaderLine(line[:0], id, d.Reader, kept, has)
			hs[k].Write(line)
			hs[k].Write(newline)
			if len(shown[k]) < 3 {
				shown[k] = append(shown[k], bytes.Clone(line))
			}
		}
	}
	for k, d := range ds {
		if hex.EncodeToString(hs[k].Sum(nil)) != d.SHA256 {
			res[k].Lines = shown[k]
		}
	}
	return res, nil
}

var newline = []byte{'\n'}

// WriteReport prints the report: per reader counts, the digest checks, and
// the shortest mismatches with a byte-level diff.
func (r *ReplayReport) WriteReport(w io.Writer) {
	r.trim()
	sparseFiles := ""
	if len(r.SparseFiles) > 0 {
		sparseFiles = fmt.Sprintf(", %d sparse files", len(r.SparseFiles))
	}
	fmt.Fprintf(w, "replay %s: %d record files, %d digest files%s, %d recorded cases\n", r.Dir, len(r.RecordFiles), len(r.DigestFiles), sparseFiles, r.Cases)
	writeCounts(w, r.Readers)

	var matched, differ, undecided, withSparse int
	undecidedBy := map[string][2]int{} // reader -> chunks, abstained cases
	for _, d := range r.Digests {
		switch {
		case d.Abstained > 0:
			undecided++
			u := undecidedBy[d.Reader]
			undecidedBy[d.Reader] = [2]int{u[0] + 1, u[1] + d.Abstained}
		case d.Differs():
			differ++
		default:
			matched++
			if d.Sparse > 0 {
				withSparse++
			}
		}
	}
	viaSparse := ""
	if withSparse > 0 {
		viaSparse = fmt.Sprintf(" (%d of them with sparse readings)", withSparse)
	}
	fmt.Fprintf(w, "digests (one per family, chunk and reader): %d covered by records, %d recomputed and matched%s, %d differ, %d undecided (the reader's model read Unknown), %d unchecked\n",
		r.Covered, matched, viaSparse, differ, undecided, r.Unchecked)
	if matched > 0 {
		fmt.Fprintln(w, "cases of the matched digest-only chunks, each compared with its real reading:")
		writeCounts(w, r.Digested)
	}
	if r.Unchecked > 0 {
		fmt.Fprintf(w, "  unchecked: no model here for %s\n", strings.Join(r.MissingModel, ", "))
	}
	for _, n := range reader.Names {
		if u, ok := undecidedBy[n]; ok {
			fmt.Fprintf(w, "UNDECIDED %s: %d chunks, where its model read Unknown in %d cases\n", n, u[0], u[1])
		}
	}
	for _, d := range r.Digests {
		if !d.Differs() {
			continue
		}
		first := d.Chunk * ChunkSize
		span := fmt.Sprintf("%s..%s", CaseID(d.Family, first), CaseID(d.Family, first+d.Cases-1))
		fmt.Fprintf(w, "DIGEST DIFFERS %s chunk %d %s (%s): recorded %s\n", d.Family, d.Chunk, d.Reader, span, d.SHA256)
		for _, l := range d.Lines {
			fmt.Fprintf(w, "  model: %s\n", l)
		}
		fmt.Fprintf(w, "  re-run on the real programs: %s\n", d.Rerun())
	}

	if r.Mismatches == 0 {
		fmt.Fprintln(w, "mismatches: 0")
		return
	}
	fmt.Fprintf(w, "mismatches: %d; the %d shortest:\n", r.Mismatches, len(r.Shortest))
	for _, m := range r.Shortest {
		fmt.Fprintf(w, "--- %s %s (%d bytes) %q\n", m.Case, m.Reader, len(m.File), m.File)
		for _, l := range DiffOutcomes(m.Real, m.Model) {
			fmt.Fprintf(w, "    %s\n", l)
		}
	}
}

func writeCounts(w io.Writer, counts map[string]*ReaderCounts) {
	fmt.Fprintf(w, "%-14s %10s %10s %10s %8s %12s\n", "reader", "matched", "mismatched", "unknown", "unknown%", "not-recorded")
	for _, n := range reader.Names {
		c, ok := counts[n]
		if !ok {
			continue
		}
		pct := 0.0
		if t := c.Matched + c.Mismatched + c.Unknown; t > 0 {
			pct = 100 * float64(c.Unknown) / float64(t)
		}
		fmt.Fprintf(w, "%-14s %10d %10d %10d %7.2f%% %12d\n", n, c.Matched, c.Mismatched, c.Unknown, pct, c.NotRecorded)
	}
}

// DiffOutcomes lists every difference between a real reading and a model's,
// one line each, with values Go-quoted so every byte shows.
func DiffOutcomes(real, model reader.Outcome) []string {
	var out []string
	if real.OK != model.OK {
		out = append(out, fmt.Sprintf("ok: real %v, model %v", real.OK, model.OK))
	}
	if real.Exec != model.Exec {
		out = append(out, fmt.Sprintf("exec: real %v, model %v", real.Exec, model.Exec))
	}
	rv, mv := map[string]reader.Var{}, map[string]reader.Var{}
	var keys []string
	for _, v := range real.Vars {
		rv[v.Key] = v
		keys = append(keys, v.Key)
	}
	for _, v := range model.Vars {
		mv[v.Key] = v
		if _, ok := rv[v.Key]; !ok {
			keys = append(keys, v.Key)
		}
	}
	sort.Strings(keys)
	for _, k := range keys {
		r, inR := rv[k]
		m, inM := mv[k]
		switch {
		case !inM:
			out = append(out, fmt.Sprintf("%q: real %s, model has no such key", k, showVar(r)))
		case !inR:
			out = append(out, fmt.Sprintf("%q: real has no such key, model %s", k, showVar(m)))
		case m.Kind == reader.Unknown:
			// an abstention, not a difference
		case r != m:
			line := fmt.Sprintf("%q: real %s, model %s", k, showVar(r), showVar(m))
			if r.Kind == m.Kind {
				line += "; " + firstByteDiff(r.Val, m.Val)
			}
			out = append(out, line)
		}
	}
	return out
}

func showVar(v reader.Var) string {
	if v.Kind == reader.Value {
		return fmt.Sprintf("%s %q", v.Kind, v.Val)
	}
	return v.Kind.String()
}

func firstByteDiff(a, b string) string {
	i := 0
	for i < len(a) && i < len(b) && a[i] == b[i] {
		i++
	}
	at := func(s string) string {
		if i < len(s) {
			return fmt.Sprintf("%q (0x%02x)", s[i:i+1], s[i])
		}
		return "end"
	}
	return fmt.Sprintf("first difference at byte %d: real %s, model %s", i, at(a), at(b))
}
