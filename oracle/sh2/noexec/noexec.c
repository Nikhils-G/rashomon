// noexec.so: the LD_PRELOAD library of the bash sandbox v2 (oracle/sh2/worker,
// docs/PROTOCOL.md "Sandbox (bash only)"). Built for the musl bash:5.2.21 image
// by oracle/sh2/noexec/build; its sha256 is pinned in oracle/sandbox2.lock.
//
// Every way to start a program (the exec family, posix_spawn, system, popen) is
// replaced: the attempt marks the case by creating the directory $RASHOMON_HIT
// and fails with ENOENT, so the program never runs. bash starts programs only
// through execve (path names and the exec builtin, in forked children and in the
// shell itself); a name that PATH does not find goes to command_not_found_handle,
// whose own exec lands here too. Forked subshells keep the library, so command
// substitutions, pipelines and background jobs are covered.
//
// One exec is let through: the worker script's final `exec /usr/bin/env -0`.
// It is recognised by where it runs, not by a secret the case could read: in
// bash's own process (not a fork) with bash's `sourcelevel` at 0. Case code runs
// inside `. <case file>`, so sourcelevel is at least 1 there, and anything a case
// runs at level 0 later (a function it named `exec`) cannot reach the exec builtin.
#define _GNU_SOURCE
#include <errno.h>
#include <spawn.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>
#include <sys/stat.h>
#include <sys/syscall.h>
#include <unistd.h>

extern char **environ;
// bash's nesting depth of `.` (builtins/common.h); bash exports it for loadable builtins.
extern int sourcelevel __attribute__((weak));

static char hit[128];
static pid_t shell_pid;

// The worker puts exactly LD_PRELOAD=... and RASHOMON_HIT=... first in bash's
// environment. They are removed in place, before bash's main reads the array,
// so bash starts with exactly the case's environment. The strings are removed
// from the kernel's env block too (later strings moved up, the freed tail set
// to NUL), so a case reading /proc/self/environ sees v1's bytes plus NULs only.
// Anything else (no bash symbols, a different layout) ends the process: fail closed.
__attribute__((constructor)) static void init(void) {
	static const char pre[] = "LD_PRELOAD=", hv[] = "RASHOMON_HIT=";
	char **e = environ;
	if (!&sourcelevel || !e || !e[0] || !e[1] || strncmp(e[0], pre, sizeof pre - 1) ||
	    strncmp(e[1], hv, sizeof hv - 1) || strlen(e[1] + sizeof hv - 1) >= sizeof hit ||
	    e[1][sizeof hv - 1] != '/')
		_exit(97);
	strcpy(hit, e[1] + sizeof hv - 1);
	size_t n = 0;
	for (; e[n]; n++) // the kernel lays the strings out back to back, in order
		if (n > 0 && e[n] != e[n - 1] + strlen(e[n - 1]) + 1)
			_exit(97);
	char *end = e[n - 1] + strlen(e[n - 1]) + 1, *rest = n > 2 ? e[2] : end;
	size_t shift = rest - e[0];
	memmove(e[0], rest, end - rest);
	memset(end - shift, 0, shift);
	for (size_t i = 2; i <= n; i++) // the n-2 case entries and the NULL
		e[i - 2] = e[i] ? e[i] - shift : NULL;
	shell_pid = getpid();
}

// blocked marks the attempt and fails it. mkdir needs no file descriptor, so a
// case that used up or redirected its fds still leaves the mark.
static int blocked(void) {
	mkdir(hit, 0755);
	errno = ENOENT;
	return -1;
}

int execve(const char *path, char *const argv[], char *const envp[]) {
	if (getpid() == shell_pid && sourcelevel == 0 && path && !strcmp(path, "/usr/bin/env") && argv &&
	    argv[0] && !strcmp(argv[0], "/usr/bin/env") && argv[1] && !strcmp(argv[1], "-0") && !argv[2])
		return syscall(SYS_execve, path, argv, envp);
	return blocked();
}

int execv(const char *p, char *const a[]) { return blocked(); }
int execvp(const char *f, char *const a[]) { return blocked(); }
int execvpe(const char *f, char *const a[], char *const e[]) { return blocked(); }
int execl(const char *p, const char *a, ...) { return blocked(); }
int execlp(const char *f, const char *a, ...) { return blocked(); }
int execle(const char *p, const char *a, ...) { return blocked(); }
int fexecve(int fd, char *const a[], char *const e[]) { return blocked(); }
int execveat(int fd, const char *p, char *const a[], char *const e[], int fl) { return blocked(); }

int posix_spawn(pid_t *pid, const char *p, const posix_spawn_file_actions_t *fa, const posix_spawnattr_t *at,
                char *const a[], char *const e[]) {
	blocked();
	return ENOENT;
}
int posix_spawnp(pid_t *pid, const char *f, const posix_spawn_file_actions_t *fa, const posix_spawnattr_t *at,
                 char *const a[], char *const e[]) {
	blocked();
	return ENOENT;
}
int system(const char *c) { return blocked(); }
FILE *popen(const char *c, const char *m) {
	blocked();
	return NULL;
}
