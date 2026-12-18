// Command worker runs INSIDE the bash sandbox container only; oracle/harness/bash
// starts it as `/d/worker env0|env1` (static, stdlib only, built with dumpenv).
//
// For each case of /shard/manifest.tsv it starts a fresh
// `bash --norc --noprofile -c <script> rashomon [v1_1..v1_9]` with exactly the
// case's environment (what `env -i` gives), in its own process group, killed
// after 10 s. The script defines command_not_found_handle (execs /d/mark, which
// logs to fd 3), cds into an empty working dir, runs `set -a`, disables every
// builtin except . and exec with `enable -n`, sources the case and execs
// /d/dumpenv (docs/PROTOCOL.md "Sandbox (bash only)"). PATH=/mnt is empty, so
// any command the case tries reaches the handler. One sh.Frame per case goes to stdout.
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
	slots   = 8 // shortcut: fixed; ~4 ms CPU per case, so 8 slots keep 400+ cases/s on a busy 8-core box
)

// script wraps `. <case file>` for slot k. The handler is defined before
// `set -a`, so it is not exported; `set -a` and `cd` run before `enable -n`
// disables them. bash runs the handler in a subshell, so its exec is safe.
// dumpenv writes the source's $? (no printf left) and waits for background
// jobs (no wait left), so their handler lines land in this case's log.
func script(k int, file, disable string) string {
	return fmt.Sprintf(`command_not_found_handle() { exec /d/mark "$@"; }
cd /w/c%[1]d || exit 97
set -a
enable -n %[3]s
. %[2]s
exec /d/dumpenv /w/o%[1]d/st "$?" >/w/o%[1]d/env`, k, file, disable)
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
	for j := range jobs {
		env, err := sh.CaseEnv("/shard", mode, j.id)
		if err != nil {
			return err
		}
		b, err := one(k, j.id, j.file, disable, env, args)
		if err != nil {
			return err
		}
		frames <- b
	}
	return nil
}

// one runs one file in slot k and returns its frame. Errors are infrastructure failures.
func one(k int, id, file, disable string, env, args []string) ([]byte, error) {
	cwd, outd := fmt.Sprintf("/w/c%d", k), fmt.Sprintf("/w/o%d", k)
	for _, f := range []string{"/env", "/st"} {
		if err := os.WriteFile(outd+f, nil, 0o644); err != nil {
			return nil, err
		}
	}
	logf, err := os.Create(outd + "/log")
	if err != nil {
		return nil, err
	}
	defer logf.Close()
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

	argv := append([]string{"bash", "--norc", "--noprofile", "-c", script(k, file, disable), "rashomon"}, args...)
	start := time.Now()
	pid, err := syscall.ForkExec("/usr/local/bin/bash", argv, &syscall.ProcAttr{
		Dir:   "/w",
		Env:   env,
		Files: []uintptr{devnull.Fd(), devnull.Fd(), errf.Fd(), logf.Fd()},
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
	t.Stop()
	if err != nil {
		return nil, err
	}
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
	if line, ok := firstLine(outd + "/log"); ok {
		x = true
		fmt.Fprintf(&why, "command not found: %s; ", line)
	}
	if fi, err := os.Lstat(cwd); err != nil || !fi.IsDir() || !isEmptyDir(cwd) {
		x = true
		why.WriteString("file appeared; ")
		os.Rename(cwd, "/w/dirty."+id) // may fail if the case removed the dir
		if err := os.Mkdir(cwd, 0o755); err != nil {
			return nil, err
		}
	}
	st, _ := os.ReadFile(outd + "/st")
	if len(st) > 0 && string(st) != "0" {
		fmt.Fprintf(&why, "status %s; ", st)
	}
	if line, ok := firstLine(outd + "/err"); ok {
		fmt.Fprintf(&why, "stderr: %s; ", line)
		// evalfile.c: more than 256 NULs -> "cannot execute binary file", status 126, nothing runs.
		if string(st) == "126" && strings.HasSuffix(line, "cannot execute binary file") {
			status = "refused"
		}
	}
	dump, err := os.ReadFile(outd + "/env")
	if err != nil {
		return nil, err
	}
	if status == "ok" && (rc != 0 || len(dump) == 0) {
		status = "nodump"
		fmt.Fprintf(&why, "no dump (exit %d); ", rc)
	}
	return sh.AppendFrame(nil, id, strconv.Itoa(k), status, x, why.String(), dump), nil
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
