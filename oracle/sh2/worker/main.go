// Command worker is the bash sandbox v2 worker: a copy of oracle/sh/worker plus
// the exec blocker /d/noexec.so (oracle/sh2/noexec). It runs INSIDE the bash
// sandbox container only; oracle/harness/bash-v2 starts it as `/d/worker env0|env1`.
//
// v2 change: every case bash gets LD_PRELOAD=/d/noexec.so and
// RASHOMON_HIT=/w/o<k>/exec as its first two env entries (the library removes
// both before bash reads its environment). Any attempt to start a program, by
// bare name, by path, or by the exec builtin, in the shell or in any forked
// child, is refused with ENOENT and creates the directory /w/o<k>/exec, which
// sets x. v1 caught only bare names (PATH=/mnt); a path like /bin/echo ran.
//
// For each case of /shard/manifest.tsv it starts a fresh
// `bash --norc --noprofile -c <script> rashomon [v1_1..v1_9]` with exactly the
// case's environment (what `env -i` gives), in its own process group, killed
// after 10 s. The script defines command_not_found_handle (a bare redirection
// that creates /w/o<k>/hit, then a failed exec for status 127), cds into an
// empty working dir, runs `set -a`, disables every builtin except . and exec
// with `enable -n`, sources the case and execs the image's busybox `env -0`
// (docs/PROTOCOL.md "Sandbox (bash only)"). PATH=/mnt is empty, so any command
// the case tries reaches the handler. One sh.Frame per case goes to stdout.
//
// env1 differs from env0 in what it perturbs: the case env (v1_<name> values),
// the positional parameters v1_1..v1_9, and the process id. Both containers
// hand out ids in the same order, so on its own a value holding $$ often read
// the same in both. So env1 starts and reaps throwaway processes (/bin/true,
// not under noexec.so): 64 before the slot's first case, more than the few ids
// the Go runtime's own threads may take in one run and not the other, then one
// before each case, so the gap only grows. Every env1 case's bash then gets a
// process id other than the one the same case gets in env0.
//
// Start values never hide an assignment. sh.BaseEnv (PATH=/mnt, LC_ALL=C) is
// not passed to bash as environment entries: the script sets the same values
// as plain shell variables before `set -a`, so they stay out of the dump unless
// the case assigns them (allexport then exports them, even with the start
// value). The effect rule compares a dump with the start, so an exported
// PATH=/mnt could not tell `PATH=/mnt` in a case from no assignment. A base
// name that env1 sets to its own token (v1_PATH) is passed as imported, like
// any env1 name, and dropped from the dump while it still holds that token.
// PWD and OLDPWD, which bash and the script's cd set, are unexported with
// `export -n` before `set -a` for the same reason (PWD=/w/c0 in a case).
// The baseline gets the same treatment, so oracle/sh/effect sees these names
// as set by bash (absent from the baseline dump) and reports exactly the ones
// the case exported. The image's musl has no locale but C and C.UTF-8, and
// LC_ALL=C still takes effect (bash's sv_locale) before the case is read.
//
// Cases run in `slots` parallel slots, each with its own dirs /w/c<k> (cwd) and
// /w/o<k> (outputs). Each slot first runs an empty file as its baseline, since
// PWD differs per slot. This replaces a bash loop around busybox `timeout`,
// whose watcher lingers up to 1 s per case and hit --pids-limit 256.
package main

import (
	"bufio"
	"bytes"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/Nikhils-G/rashomon/oracle/sh"
)

const (
	// bash's own start-up is quadratic in the environment size: with the ~8,400
	// env1 names of testdata/hostile/size/keys-4000.env it takes 1.3 s on an idle
	// box, so 2 s timed out (a false x) whenever the box was busy.
	timeout = 10 * time.Second
	// shortcut: one slot fits the 0.5-1 CPU cap of every run (measured at 0.5 CPU on
	// length-5 cases: 1 slot 6.1 / 12.3 ms per case env0 / env1, 2 slots 7.2 / 14.6, 8 slots
	// 8.3 / 16.8); a case that times out stalls the call for 10 s. Raise it for caps above 1 CPU.
	slots = 1
)

// script wraps `. <case file>` for slot k. The handler is defined before
// `set -a`, so it is not exported; `set -a` and `cd` run before `enable -n`
// disables them. bash runs the handler in a forked child: its redirection
// creates the hit file (no builtin, no helper), and exec of a missing file
// ends that child with 127, bash's "not found" status, as if no handler ran.
// The source's $? goes into the dump's file name (no printf left); the worker
// waits for background jobs (no wait left), so their hits land in this case.
func script(k int, file, disable, preset string) string {
	return fmt.Sprintf(`%[4]s
command_not_found_handle() { exec /d/not-found 2>>/w/o%[1]d/hit; }
cd /w/c%[1]d || exit 97
export -n PWD OLDPWD
set -a
enable -n %[3]s
. %[2]s
exec /usr/bin/env -0 >/w/o%[1]d/env.$?`, k, file, disable, preset)
}

// startEnv splits a case env into what bash imports and preset, the base
// entries it still holds unchanged, as one assignment statement for the
// script (see the header). imported maps each base name env1 overrides to
// the value bash imports.
func startEnv(env []string) (proc []string, preset string, imported map[string]string) {
	base := sh.EnvMap(sh.BaseEnv)
	imported = map[string]string{}
	var set []string
	for _, e := range env {
		k, v, _ := strings.Cut(e, "=")
		bv, isBase := base[k]
		switch {
		case isBase && v == bv:
			set = append(set, e) // fixed values, no quoting needed
		case isBase:
			imported[k] = v
			proc = append(proc, e)
		default:
			proc = append(proc, e)
		}
	}
	return proc, strings.Join(set, " "), imported
}

// disableList asks this image's bash for its builtins (compgen -b) and returns
// all but . and exec as single-quoted words, with enable itself last.
func disableList() (string, error) {
	out, err := exec.Command("/usr/local/bin/bash", "--norc", "--noprofile", "-c", "compgen -b").Output()
	if err != nil {
		return "", fmt.Errorf("compgen -b: %v", err)
	}
	var words []string
	for _, b := range strings.Fields(string(out)) {
		if b != "." && b != "exec" && b != "enable" {
			words = append(words, "'"+b+"'")
		}
	}
	if len(words) < 50 { // bash 5.2 has 61; fewer means the query broke
		return "", fmt.Errorf("compgen -b listed only %d builtins", len(words))
	}
	return strings.Join(append(words, "'enable'"), " "), nil
}

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, "worker:", err)
		os.Exit(1)
	}
}

type job struct{ id, file string }

func run() error {
	if len(os.Args) != 2 || os.Args[1] != "env0" && os.Args[1] != "env1" {
		return fmt.Errorf("usage: worker env0|env1")
	}
	mode := os.Args[1]
	// Become the subreaper (if not PID 1 already) so a case's orphaned
	// background jobs can be waited for. 36 = PR_SET_CHILD_SUBREAPER.
	if _, _, e := syscall.RawSyscall(syscall.SYS_PRCTL, 36, 1, 0); e != 0 {
		return fmt.Errorf("prctl(PR_SET_CHILD_SUBREAPER): %v", e)
	}
	disable, err := disableList()
	if err != nil {
		return err
	}
	ns, err := sh.Manifest("/shard")
	if err != nil {
		return err
	}
	bl, err := sh.BaselineEnv("/shard", mode, ns)
	if err != nil {
		return err
	}
	if err := os.WriteFile("/w/empty.env", nil, 0o644); err != nil {
		return err
	}
	var args []string
	if mode == "env1" {
		for i := 1; i <= 9; i++ {
			args = append(args, "v1_"+strconv.Itoa(i))
		}
	}

	jobs := make(chan job)
	frames := make(chan []byte, slots)
	var failed atomic.Value
	var wg sync.WaitGroup
	for k := 0; k < slots; k++ {
		wg.Add(1)
		go func(k int) {
			defer wg.Done()
			if err := slot(k, mode, disable, bl, args, jobs, frames); err != nil {
				failed.Store(err)
				for range jobs { // drain so the feeder does not block
				}
			}
		}(k)
	}
	go func() {
		for _, n := range ns {
			jobs <- job{n, "/shard/cases/" + n + ".env"}
		}
		close(jobs)
	}()
	go func() { wg.Wait(); close(frames) }()
	out := bufio.NewWriterSize(os.Stdout, 1<<20)
	for f := range frames {
		out.Write(f)
	}
	if err, _ := failed.Load().(error); err != nil {
		return err
	}
	return out.Flush()
}

// slot runs its baseline, then cases from jobs, sending one frame per run.
func slot(k int, mode, disable string, bl, args []string, jobs <-chan job, frames chan<- []byte) error {
	cwd, outd := fmt.Sprintf("/w/c%d", k), fmt.Sprintf("/w/o%d", k)
	for _, d := range []string{cwd, outd} {
		if err := os.Mkdir(d, 0o755); err != nil {
			return err
		}
	}
	b, err := one(k, "base", "/w/empty.env", disable, bl, args)
	if err != nil {
		return err
	}
	frames <- b
	if mode == "env1" {
		if err := burnPids(64); err != nil {
			return err
		}
	}
	for j := range jobs {
		env, err := sh.CaseEnv("/shard", mode, j.id)
		if err != nil {
			return err
		}
		if mode == "env1" {
			if err := burnPids(1); err != nil {
				return err
			}
		}
		b, err := one(k, j.id, j.file, disable, env, args)
		if err != nil {
			return err
		}
		frames <- b
	}
	return nil
}

// burnPids starts and reaps n throwaway processes, so every later process id
// in env1 is higher than it would be (see the header: $$).
func burnPids(n int) error {
	for ; n > 0; n-- {
		pid, err := syscall.ForkExec("/bin/true", []string{"true"}, &syscall.ProcAttr{})
		if err != nil {
			return fmt.Errorf("throwaway process: %v", err)
		}
		for {
			if _, err = syscall.Wait4(pid, nil, 0, nil); err != syscall.EINTR {
				break
			}
		}
		if err != nil {
			return fmt.Errorf("throwaway process: %v", err)
		}
	}
	return nil
}

// one runs one file in slot k and returns its frame. Errors are infrastructure failures.
func one(k int, id, file, disable string, env, args []string) ([]byte, error) {
	cwd, outd := fmt.Sprintf("/w/c%d", k), fmt.Sprintf("/w/o%d", k)
	// Clear the previous case's hit, exec mark and dump (the dump is named env.<status>).
	// RemoveAll: a case can redirect files into the exec mark directory.
	old, _ := filepath.Glob(outd + "/env.*")
	for _, f := range append(old, outd+"/hit", outd+"/exec") {
		if err := os.RemoveAll(f); err != nil {
			return nil, err
		}
	}
	errf, err := os.Create(outd + "/err")
	if err != nil {
		return nil, err
	}
	defer errf.Close()
	devnull, err := os.Open(os.DevNull)
	if err != nil {
		return nil, err
	}
	defer devnull.Close()

	proc, preset, imported := startEnv(env)
	argv := append([]string{"bash", "--norc", "--noprofile", "-c", script(k, file, disable, preset), "rashomon"}, args...)
	start := time.Now()
	pid, err := syscall.ForkExec("/usr/local/bin/bash", argv, &syscall.ProcAttr{
		Dir:   "/w",
		Env:   append([]string{"LD_PRELOAD=/d/noexec.so", "RASHOMON_HIT=" + outd + "/exec"}, proc...),
		Files: []uintptr{devnull.Fd(), devnull.Fd(), errf.Fd()},
		Sys:   &syscall.SysProcAttr{Setpgid: true},
	})
	if err != nil {
		return nil, err
	}
	var killed atomic.Bool
	t := time.AfterFunc(timeout, func() {
		killed.Store(true)
		syscall.Kill(-pid, syscall.SIGKILL)
	})
	var ws syscall.WaitStatus
	for {
		_, err = syscall.Wait4(pid, &ws, 0, nil)
		if err != syscall.EINTR {
			break
		}
	}
	if err != nil {
		t.Stop()
		return nil, err
	}
	// Background jobs outlive bash's exec of env; the worker is their
	// subreaper, so wait for the rest of the group (their hits count).
	for {
		if _, err := syscall.Wait4(-pid, nil, 0, nil); err != nil && err != syscall.EINTR {
			break // ECHILD: nothing of this case is left
		}
	}
	t.Stop()
	syscall.Kill(-pid, syscall.SIGKILL) // stray background processes of this case
	rc := ws.ExitStatus()
	if ws.Signaled() {
		rc = 128 + int(ws.Signal())
	}

	x, status := false, "ok"
	var why strings.Builder
	if killed.Load() && time.Since(start) >= timeout {
		x = true
		why.WriteString("timeout; ")
	}
	if _, err := os.Lstat(outd + "/hit"); err == nil {
		x = true
		why.WriteString("command not found; ")
	}
	if _, err := os.Lstat(outd + "/exec"); err == nil {
		x = true
		why.WriteString("exec blocked; ")
	}
	if fi, err := os.Lstat(cwd); err != nil || !fi.IsDir() || !isEmptyDir(cwd) {
		x = true
		why.WriteString("file appeared; ")
		os.Rename(cwd, "/w/dirty."+id) // may fail if the case removed the dir
		if err := os.Mkdir(cwd, 0o755); err != nil {
			return nil, err
		}
	}
	var dump []byte
	st := ""
	if dumps, _ := filepath.Glob(outd + "/env.*"); len(dumps) == 1 {
		st = strings.TrimPrefix(dumps[0], outd+"/env.")
		b, err := os.ReadFile(dumps[0])
		if err != nil {
			return nil, err
		}
		dump = pairs(b, imported)
	}
	if st != "" && st != "0" {
		fmt.Fprintf(&why, "status %s; ", st)
	}
	if line, ok := firstLine(outd + "/err"); ok {
		fmt.Fprintf(&why, "stderr: %s; ", line)
		// evalfile.c: more than 256 NULs -> "cannot execute binary file", status 126, nothing runs.
		if st == "126" && strings.HasSuffix(line, "cannot execute binary file") {
			status = "refused"
		}
	}
	if status == "ok" && (rc != 0 || len(dump) == 0) {
		status = "nodump"
		fmt.Fprintf(&why, "no dump (exit %d); ", rc)
	}
	return sh.AppendFrame(nil, id, strconv.Itoa(k), status, x, why.String(), dump), nil
}

// pairs turns `env -0` output (NAME=VALUE\0 ...) into the frame's NAME\0VALUE\0
// pairs, cutting each entry at its first '='. A base name still holding the
// value it was imported with is left out (see the header).
func pairs(b []byte, imported map[string]string) []byte {
	var out []byte
	for _, kv := range bytes.Split(b, []byte{0}) {
		if len(kv) == 0 {
			continue
		}
		k, v, _ := bytes.Cut(kv, []byte("="))
		if iv, ok := imported[string(k)]; ok && iv == string(v) {
			continue
		}
		out = append(append(append(append(out, k...), 0), v...), 0)
	}
	return out
}

// firstLine returns the file's first line (NULs dropped), if the file is not empty.
func firstLine(path string) (string, bool) {
	b, err := os.ReadFile(path)
	if err != nil || len(b) == 0 {
		return "", false
	}
	line, _, _ := bytes.Cut(b, []byte("\n"))
	return string(bytes.ReplaceAll(line, []byte{0}, nil)), true
}

func isEmptyDir(path string) bool {
	f, err := os.Open(path)
	if err != nil {
		return false
	}
	defer f.Close()
	names, _ := f.Readdirnames(1)
	return len(names) == 0
}
