package main

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"testing"
)

func TestBackupRoundTrip(t *testing.T) {
	in := backup{Vars: map[string]string{"A": awkward}, Commands: map[string]Command{"web": {Line: "echo hi"}}}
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
	for _, bad := range [][]byte{nil, []byte("A=1\n"), sealed[:head+5], []byte("pai backup 2\nxxxxxxxxxxxx"), []byte("pai backup 3\nxxxxxxxxxxxx")} {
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
	b := backup{Vars: map[string]string{"SAME": "s", "OLD": "n", "NEW": "n"}, Commands: map[string]Command{"far": {Line: "ls", Dir: "/not/here"}}}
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

// profiled is a store with a shared set, two profiles and a tie, one in use.
func profiled(t *testing.T) (Store, string) {
	t.Helper()
	s := testStore(t)
	dir := folder(t, t.TempDir(), "shop")
	t.Chdir(dir)
	runOK(t, "profile", "add", "work")
	runOK(t, "profile", "add", "empty")
	s.Set(map[string]string{"A": "shared"})
	s.SetProfile("work", "A", "profiled")
	runOK(t, "cmd", "add", "web", "--anywhere", "--", "echo shared")
	runOK(t, "cmd", "add", "web", "--profile", "work", "--anywhere", "--description", "d", "--", "echo work")
	runOK(t, "profile", "tie", "work", dir)
	runOK(t, "use", "work")
	return s, dir
}

// sealed seals a backup and opens it again.
func sealed(t *testing.T, b backup) (header string, opened backup) {
	t.Helper()
	data, err := b.seal("a long passphrase")
	if err != nil {
		t.Fatal(err)
	}
	opened, err = openBackup(data, "a long passphrase")
	if err != nil {
		t.Fatal(err)
	}
	return string(data[:len(backupHeader)]), opened
}

func TestBackupKeepsProfiles(t *testing.T) {
	s, dir := profiled(t)
	b, err := s.content()
	if err != nil {
		t.Fatal(err)
	}
	header, b := sealed(t, b)
	if header != "pai backup 2\n" {
		t.Fatalf("%q", header)
	}

	other := Store{filepath.Join(t.TempDir(), "env")}
	ok := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	ok(other.editProfiles(func(p *profiles) error {
		p.Profiles["mine"] = map[string]Command{}
		p.Profiles["work"] = map[string]Command{"kept": {Line: "true"}}
		p.Current = "mine"
		return nil
	}))
	ok(other.SetProfile("work", "A", "old"))
	added, changed, err := b.compare(other)
	ok(err)
	if want := []string{"A", "action web", "profile empty", "action web (profile work)", "tie of " + dir + " to work"}; !slices.Equal(added, want) {
		t.Errorf("added %q", added)
	}
	if !slices.Equal(changed, []string{"A (profile work)"}) {
		t.Errorf("changed %q", changed)
	}
	ok(b.restore(other))
	p, err := other.profiles()
	ok(err)
	if p.Current != "mine" || !p.has("empty") || p.Profiles["work"]["web"].Line != "echo work" ||
		p.Profiles["work"]["kept"].Line != "true" || p.Ties[dir] != "work" {
		t.Error(p)
	}
	vars, err := other.everyVar()
	ok(err)
	if vars["A"] != "shared" || vars["A@+work"] != "profiled" {
		t.Error("variables differ")
	}
	if added, changed, err := b.compare(other); err != nil || len(added)+len(changed) != 0 {
		t.Error(added, changed, err)
	}
}

func TestABackupWithoutProfilesIsAsBefore(t *testing.T) {
	s := testStore(t)
	// A line of a profile that is not there is not in the backup.
	os.WriteFile(s.Path, []byte("A=x\nA@+gone=y\n"), 0o600)
	b, err := s.content()
	if err != nil {
		t.Fatal(err)
	}
	// What today's pai writes, and so what it reads.
	if plain, _ := json.Marshal(b); string(plain) != `{"vars":{"A":"x"},"commands":{}}` {
		t.Errorf("%s", plain)
	}
	header, b := sealed(t, b)
	if header != "pai backup 1\n" {
		t.Fatalf("%q", header)
	}
	other, _ := profiled(t)
	if err := b.restore(other); err != nil {
		t.Fatal(err)
	}
	if p, _ := other.profiles(); p.Current != "work" || len(p.Ties) != 1 {
		t.Error(p)
	}
	value(t, other, "", "A", "profiled")
	if v, _ := other.Get("A"); v != "x" {
		t.Error("the shared one was not restored")
	}
}

func TestABackupWithOnlyATieIsNumberTwo(t *testing.T) {
	s := testStore(t)
	runOK(t, "profile", "tie", "default", t.TempDir())
	b, err := s.content()
	if err != nil {
		t.Fatal(err)
	}
	if header, _ := sealed(t, b); header != "pai backup 2\n" {
		t.Errorf("%q", header)
	}
}

func TestABadBackupChangesNothing(t *testing.T) {
	s, _ := profiled(t)
	read := func() string {
		var all []byte
		for _, path := range []string{s.Path, s.commandsPath(), s.profilesPath()} {
			data, _ := os.ReadFile(path)
			all = append(all, data...)
		}
		return string(all)
	}
	was := read()
	work := map[string]map[string]Command{"work": {}}
	for name, bad := range map[string]backup{
		"a reserved name":       {Profiles: map[string]map[string]Command{"default": {}}},
		"a bad name":            {Profiles: map[string]map[string]Command{"Work": {}}},
		"a profile not in it":   {Vars: map[string]string{"A@+gone": "v"}, Profiles: work},
		"a tie to one not here": {Ties: map[string]string{"/x": "gone"}, Profiles: work},
		"a short tie":           {Ties: map[string]string{"x": "work"}, Profiles: work},
		"a bad action":          {Profiles: map[string]map[string]Command{"work": {"bad name": {Line: "ls"}}}},
		"a bad value":           {Vars: map[string]string{"A@+work": "a\nB=2"}, Profiles: work},
	} {
		if bad.Vars == nil {
			bad.Vars = map[string]string{}
		}
		bad.Vars["NEW"] = "v"
		bad.Commands = map[string]Command{"new": {Line: "ls"}}
		if bad.restore(s) == nil {
			t.Error("took", name)
		}
		if read() != was {
			t.Fatal("changed something for", name)
		}
	}
}
