//go:build unix

// Tests for WriteFiles on unix: the owner and group of the Like file are kept
// (or the write is refused), a file with other hard links is replaced only
// with Force, and a Fresh target never replaces a file that appears between
// the check and the write.
package fix

import (
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
)

func stat(t *testing.T, p string) *syscall.Stat_t {
	t.Helper()
	fi, err := os.Stat(p)
	if err != nil {
		t.Fatal(err)
	}
	return fi.Sys().(*syscall.Stat_t)
}

func put(t *testing.T, p, data string) {
	t.Helper()
	if err := os.WriteFile(p, []byte(data), 0o640); err != nil {
		t.Fatal(err)
	}
}

func read(t *testing.T, p string) string {
	t.Helper()
	b, err := os.ReadFile(p)
	if err != nil {
		return "(" + err.Error() + ")"
	}
	return string(b)
}

func noTemp(t *testing.T, dir string) {
	t.Helper()
	ents, _ := os.ReadDir(dir)
	for _, e := range ents {
		if strings.Contains(e.Name(), ".rashomon-") {
			t.Errorf("temp file left: %s", e.Name())
		}
	}
}

func TestWriteFilesKeepsGroup(t *testing.T) {
	gids, err := os.Getgroups()
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	p := filepath.Join(dir, ".env")
	put(t, p, "old\n")
	other := -1
	for _, g := range gids {
		if uint32(g) != stat(t, p).Gid {
			other = g
			break
		}
	}
	if other < 0 {
		t.Skip("the user is in one group only")
	}
	if err := os.Chown(p, -1, other); err != nil {
		t.Fatal(err)
	}
	err = WriteFiles([]Target{
		{Path: p, Data: []byte("new\n"), Perm: 0o640, Old: []byte("old\n"), Like: p},
		{Path: p + ".bash", Data: []byte("b\n"), Perm: 0o640, Fresh: true, Like: p},
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, q := range []string{p, p + ".bash"} {
		if st := stat(t, q); st.Gid != uint32(other) || st.Uid != uint32(os.Getuid()) {
			t.Errorf("%s: owner %d:%d, want %d:%d (FILE's)", q, st.Uid, st.Gid, os.Getuid(), other)
		}
	}
}

func TestWriteFilesRefusesAnOwnerItCannotKeep(t *testing.T) {
	if os.Getuid() == 0 {
		t.Skip("root may give a file any owner")
	}
	if stat(t, "/").Uid == uint32(os.Getuid()) {
		t.Skip("/ belongs to this user")
	}
	dir := t.TempDir()
	p := filepath.Join(dir, ".env")
	put(t, p, "old\n")
	// Like a root-owned file: this user cannot give the new file that owner.
	err := WriteFiles([]Target{{Path: p, Data: []byte("new\n"), Perm: 0o640, Old: []byte("old\n"), Like: "/"}})
	if err == nil || !strings.Contains(err.Error(), "cannot keep the owner and group") || !strings.Contains(err.Error(), "nothing written") {
		t.Fatalf("err = %v", err)
	}
	if got := read(t, p); got != "old\n" {
		t.Errorf("the file was replaced: %q", got)
	}
	noTemp(t, dir)
}

func TestWriteFilesHardLinks(t *testing.T) {
	dir := t.TempDir()
	p, q := filepath.Join(dir, ".env"), filepath.Join(dir, "same-file")
	put(t, p, "old\n")
	if err := os.Link(p, q); err != nil {
		t.Skip("no hard links on this file system:", err)
	}
	tg := Target{Path: p, Data: []byte("new\n"), Perm: 0o640, Old: []byte("old\n"), Like: p}
	err := WriteFiles([]Target{tg})
	if err == nil || !strings.Contains(err.Error(), "has 2 hard links") {
		t.Fatalf("err = %v", err)
	}
	if read(t, p) != "old\n" || read(t, q) != "old\n" {
		t.Errorf("written without --force: %q %q", read(t, p), read(t, q))
	}
	tg.Force = true
	if err := WriteFiles([]Target{tg}); err != nil {
		t.Fatal(err)
	}
	// With Force the name gets the new content; the other name keeps the old.
	if read(t, p) != "new\n" || read(t, q) != "old\n" {
		t.Errorf("with --force: %q %q", read(t, p), read(t, q))
	}
	noTemp(t, dir)
}

func TestWriteFilesFreshNeverReplaces(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, ".env")
	put(t, p, "old\n")
	first, second := p+".bash", p+".docker-run"
	// second appears after every check passed, just before the files are placed.
	beforePlace = func() { put(t, second, "planted\n") }
	defer func() { beforePlace = func() {} }()
	err := WriteFiles([]Target{
		{Path: p, Data: []byte("new\n"), Perm: 0o640, Old: []byte("old\n"), Like: p},
		{Path: first, Data: []byte("b\n"), Perm: 0o640, Fresh: true, Like: p},
		{Path: second, Data: []byte("d\n"), Perm: 0o640, Fresh: true, Like: p},
	})
	if err == nil || !strings.Contains(err.Error(), "exists; refusing to replace it; nothing written") {
		t.Fatalf("err = %v", err)
	}
	if got := read(t, second); got != "planted\n" {
		t.Errorf("the file that appeared was replaced: %q", got)
	}
	if _, err := os.Lstat(first); err == nil {
		t.Error("a new file placed before the failure was left behind")
	}
	if got := read(t, p); got != "old\n" {
		t.Errorf("FILE was replaced although a new file could not be placed: %q", got)
	}
	noTemp(t, dir)
}
