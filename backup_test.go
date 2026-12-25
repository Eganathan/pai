package main

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"
)

func TestBackupRoundTrip(t *testing.T) {
	in := backup{map[string]string{"A": awkward}, map[string]Command{"web": {Line: "echo hi"}}}
	sealed, err := in.seal("a long passphrase")
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(sealed, []byte("echo hi")) || bytes.Contains(sealed, []byte(awkward)) {
		t.Fatal("readable")
	}
	out, err := openBackup(sealed, "a long passphrase")
	if err != nil || out.Vars["A"] != awkward || out.Commands["web"].Line != "echo hi" {
		t.Fatal(out, err)
	}
	again, _ := in.seal("a long passphrase")
	if bytes.Equal(sealed, again) {
		t.Fatal("salt and nonce must differ each time")
	}
	if _, err := openBackup(sealed, "a wrong passphrase"); err == nil {
		t.Fatal("opened with the wrong passphrase")
	}
	head := len(backupHeader)
	for _, i := range []int{head, head + saltSize, head + saltSize + 12, len(sealed) - 1} {
		changed := bytes.Clone(sealed)
		changed[i] ^= 1
		if _, err := openBackup(changed, "a long passphrase"); err == nil {
			t.Fatal("opened a changed file, byte", i)
		}
	}
	for _, bad := range [][]byte{nil, []byte("A=1\n"), sealed[:head+5], []byte("pai backup 2\nxxxxxxxxxxxx")} {
		if _, err := openBackup(bad, "a long passphrase"); err == nil {
			t.Fatalf("opened %q", bad)
		}
	}
}

func TestBackupFileIsPrivateAndNotOverwritten(t *testing.T) {
	path := filepath.Join(t.TempDir(), "b")
	if err := writeNew(path, []byte("one"), false); err != nil {
		t.Fatal(err)
	}
	if info, _ := os.Stat(path); info.Mode().Perm() != 0o600 {
		t.Fatal(info.Mode())
	}
	if writeNew(path, []byte("two"), false) == nil {
		t.Fatal("overwrote it")
	}
	if err := writeNew(path, []byte("two"), true); err != nil {
		t.Fatal(err)
	}
	if data, _ := os.ReadFile(path); string(data) != "two" {
		t.Fatalf("%q", data)
	}
}

func TestRestoreAddsAndChangesButRemovesNothing(t *testing.T) {
	s := Store{filepath.Join(t.TempDir(), "env")}
	if err := s.Set(map[string]string{"KEEP": "k", "SAME": "s", "OLD": "o"}); err != nil {
		t.Fatal(err)
	}
	b := backup{map[string]string{"SAME": "s", "OLD": "n", "NEW": "n"}, map[string]Command{"far": {Line: "ls", Dir: "/not/here"}}}
	added, changed, err := b.compare(s)
	if err != nil || len(added) != 2 || len(changed) != 1 {
		t.Fatal(added, changed, err)
	}
	if err := b.restore(s); err != nil {
		t.Fatal(err)
	}
	vars, _ := s.All()
	if len(vars) != 4 || vars["OLD"] != "n" || vars["KEEP"] != "k" {
		t.Fatal(vars)
	}
	if c, err := s.Command("far"); err != nil || c.Dir != "/not/here" {
		t.Fatal(c, err)
	}
	b.Commands = map[string]Command{"bad name": {Line: "ls"}}
	b.Vars = map[string]string{"KEEP": "lost"}
	if b.restore(s) == nil {
		t.Fatal("took a bad name")
	}
	if v, _ := s.Get("KEEP"); v != "k" {
		t.Fatal("a refused restore changed something")
	}
}
