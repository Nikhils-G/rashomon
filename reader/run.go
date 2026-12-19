// Run and Trace: the fold of a model's events into an Outcome.
package reader

// Run reads a whole file with a machine and returns its Outcome.
func Run(m Machine, src []byte) Outcome {
	o, _ := run(m, src, false)
	return o
}

// Trace is Run, but it also returns every event, in order. Tests use it to
// check which rule produced each byte; no command uses it.
func Trace(m Machine, src []byte) (Outcome, []Event) {
	return run(m, src, true)
}

func run(m Machine, src []byte, keep bool) (Outcome, []Event) {
	var (
		st      = m.Start()
		buf     []Event
		trace   []Event
		vars    = map[string]Var{}
		curKey  string
		curVal  []byte
		inAssgn bool
		exec    bool
		stopped bool
		envRef  bool
		unknown bool
	)
	// apply folds a batch of events into the result. It returns false when the
	// file is refused.
	apply := func(evs []Event) bool {
		if keep {
			trace = append(trace, evs...)
		}
		for _, e := range evs {
			if stopped {
				return true
			}
			switch e.Op {
			case OpBegin:
				curKey, curVal, inAssgn = e.Key, curVal[:0], true
			case OpByte:
				if inAssgn {
					curVal = append(curVal, e.B)
				}
			case OpBytes:
				if inAssgn {
					curVal = append(curVal, e.Key...)
				}
			case OpCommit:
				if inAssgn {
					v := Var{Key: curKey, Kind: e.Kind}
					if e.Kind == Value {
						v.Val = string(curVal)
					}
					vars[curKey] = v
				}
				inAssgn = false
			case OpDrop:
				inAssgn = false
			case OpExec:
				exec = true
			case OpStop:
				stopped = true
			case OpReject:
				return false
			case OpEnvRefuse:
				envRef = true
			case OpUnknown:
				unknown = true
			}
		}
		return true
	}
	if bm, ok := m.(Batcher); ok {
		// chunks keep the event buffer small and let a refusal stop the read early
		const chunk = 64 << 10
		for len(src) > 0 {
			n := min(chunk, len(src))
			st, buf = bm.StepAll(st, src[:n], buf[:0])
			src = src[n:]
			if !apply(buf) {
				return Outcome{OK: false, Exec: exec, Unknown: unknown}, trace
			}
		}
	} else {
		for _, b := range src {
			st, buf = m.Step(st, b, buf[:0])
			if !apply(buf) {
				return Outcome{OK: false, Exec: exec, Unknown: unknown}, trace
			}
		}
	}
	if !apply(m.End(st, buf[:0])) {
		return Outcome{OK: false, Exec: exec, Unknown: unknown}, trace
	}
	out := Outcome{OK: true, Exec: exec, Vars: make([]Var, 0, len(vars)), Unknown: unknown}
	for _, v := range vars {
		if envRef && v.Kind != Unknown { // an abstention stays visible
			v = Var{Key: v.Key, Kind: Env}
		}
		out.Vars = append(out.Vars, v)
	}
	SortVars(out.Vars)
	return out, trace
}
