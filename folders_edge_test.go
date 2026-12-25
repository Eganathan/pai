package main

import (
	"encoding/base64"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestFolderWrongInput(t *testing.T) {
	bin := buildPai(t)
	s, root := folders(t, "a", "x=y")
	a := filepath.Join(root, "a")
	must(t, s.SetIn(a, "V", "a"), os.WriteFile(filepath.Join(root, "file"), nil, 0o600))
	before := "V@" + a + "=a\n"

	for _, c := range []struct {
		stdin string
		says  string
		args  []string
	}{
		{"x", "pai set --dir FOLDER NAME", []string{"set", "--dir"}},
		{"x", "usage", []string{"set", "--dir", a}},
		{"x", "usage", []string{"set", "V", "--dir", a}},
		{"x", "usage", []string{"set", "--dir=" + a, "V"}},
		{"x", "usage", []string{"set", "--dir", a, "V", "value"}},
		{"", "pai rm --dir FOLDER NAME", []string{"rm", "--dir"}},
		{"", "pai rm --dir FOLDER NAME", []string{"rm", "--dir", a}},
		{"", "pai rm --dir FOLDER NAME", []string{"rm", "V", "--dir", a}},
		{"", "pai get NAME", []string{"get", "--dir", a, "V"}},
		{"", "pai ls", []string{"ls", "--dir", a}},
		{"", "pai export", []string{"export", "--dir", a}},
		{"x", "not a variable name", []string{"set", "--dir", a, ""}},
		{"x", "not a variable name", []string{"set", "--dir", a, "1V"}},
		{"x", "not a variable name", []string{"set", "--dir", a, "V@/tmp"}},
		{"one\ntwo", "single line", []string{"set", "--dir", a, "V"}},
		{"x", "is not a folder", []string{"set", "--dir", filepath.Join(root, "file"), "V"}},
		{"x", "is not a folder", []string{"set", "--dir", filepath.Join(root, strings.Repeat("n", 5000)), "V"}},
		{"x", "has =", []string{"set", "--dir", filepath.Join(root, "x=y"), "V"}},
		{"", "not set", []string{"rm", "--dir", root, "V"}},
		{"", "not set", []string{"rm", "--dir", a, "NOPE"}},
	} {
		out, err := pai(t, bin, s, root, c.stdin, nil, c.args...)
		if err == nil || !strings.Contains(out, c.says) {
			t.Errorf("%.80q: %v, said %.300q; want a refusal saying %q", c.args, err, out, c.says)
		}
		fileIs(t, s, before)
	}
}

func TestOddFoldersAndLongValues(t *testing.T) {
	bin := buildPai(t)
	s, root := folders(t)
	long := strings.Repeat("d", 200)
	odd := []string{"with space", "ends in space ", "ünïcode 日本", "a@b", `q"uo'te`, "$HOME", "#hash", "(paren)", "-dash",
		filepath.Join(long, long, long)}
	value := strings.Repeat("v", 100_000) + ` = @ $(nothing) "`
	for _, name := range odd {
		dir := filepath.Join(root, name)
		must(t, os.MkdirAll(dir, 0o700))
		run := func(stdin string, args ...string) string {
			t.Helper()
			out, err := pai(t, bin, s, dir, stdin, nil, args...)
			if err != nil {
				t.Fatalf("%.40q %v: %.200q %v", name, args, out, err)
			}
			return out
		}
		run(value+"\n", "set", "--dir", dir, "LONG")
		if out := run("", "get", "LONG"); out != value+"\n" {
			t.Errorf("%.40q: get gave %d bytes", name, len(out))
		}
		if out := run("", "run", "--", "sh", "-c", `printf %s "$LONG"`); out != value {
			t.Errorf("%.40q: run gave %d bytes", name, len(out))
		}
		if out := run("", "ls"); out != "LONG\t("+dir+")\n" {
			t.Errorf("%.40q: ls %q", name, out)
		}
		run("", "rm", "--dir", dir, "LONG")
		if out := run("", "ls"); out != "" {
			t.Errorf("%.40q: ls after rm %.200q", name, out)
		}
	}
}

// A folder that is gone from under the shell has no variables of its own.
func TestDeletedCurrentFolder(t *testing.T) {
	bin := buildPai(t)
	s, root := folders(t, "a/gone")
	a := filepath.Join(root, "a")
	must(t, s.Set(map[string]string{"V": "shared"}), s.SetIn(filepath.Join(a, "gone"), "V", "gone"))
	c := exec.Command("sh", "-c", `rmdir "$PWD" && "$0" get V`, filepath.Join(bin, "pai"))
	c.Dir = filepath.Join(a, "gone")
	c.Env = append(os.Environ(), "PAI_FILE="+s.Path, "PWD="+c.Dir)
	if out, err := c.CombinedOutput(); string(out) != "shared\n" {
		t.Fatalf("%q %v", out, err)
	}
}

// ".." after a symlink leads from where the link points, also once the folder is deleted.
func TestRemoveDeletedFolderThroughLinkAndDotDot(t *testing.T) {
	s, root := folders(t, "a/b", "a/gone", "gone")
	there, beside := filepath.Join(root, "a/gone"), filepath.Join(root, "gone")
	link := filepath.Join(root, "link")
	must(t, os.Symlink(filepath.Join(root, "a/b"), link),
		s.SetIn(there, "V", "there"), s.SetIn(beside, "V", "beside"),
		os.Remove(there), os.Remove(beside))
	must(t, s.DeleteIn(link+"/../gone", "V"))
	fileIs(t, s, "V@"+beside+"=beside\n")
	if err := s.DeleteIn(link+"/../gone", "V"); !errors.Is(err, errNotFound) {
		t.Fatal(err)
	}
}

// Sealed with the passphrase below in the format pai has used since before folders.
const oldBackup = "cGFpIGJhY2t1cCAxCkRSTF7iu07xVt2+EK4K2tMV3sw66d+ddnujPnY3sElMU822gliAblWwerXmoM01OPfUU+fWAWAxXbkpPLOzdIcT1hm0lj7rjoWZB7dP1044gpTANPjH9lwNctgBnESNTW560TZ+7IDLr7h1iSlAN0C2hQj8MhruUvxE3wMGUtByA5i3H61LoAuXyKYAF1KtTC21U30="

func TestBackupMadeBeforeFoldersStillRestores(t *testing.T) {
	sealed, err := base64.StdEncoding.DecodeString(oldBackup)
	must(t, err)
	b, err := openBackup(sealed, "an old passphrase")
	must(t, err)
	s, root := folders(t, "a")
	must(t, s.SetIn(filepath.Join(root, "a"), "OLD_A", "mine"), b.restore(s))
	fileIs(t, s, "OLD_A@"+root+"/a=mine\nOLD_A=from before folders\nOLD_B=x=y@/z\n")
	if c, err := s.Command("old"); err != nil || c.Line != "true" {
		t.Fatal(c, err)
	}
}
