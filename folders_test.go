package main

import (
	"errors"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// folders makes a fresh pai file and some folders beside it, and returns the
// real path of the place they are in.
func folders(t *testing.T, names ...string) (Store, string) {
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	for _, n := range names {
		if err := os.MkdirAll(filepath.Join(root, n), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	return Store{filepath.Join(root, "env")}, root
}

func must(t *testing.T, errs ...error) {
	t.Helper()
	for _, err := range errs {
		if err != nil {
			t.Fatal(err)
		}
	}
}

func fileIs(t *testing.T, s Store, want string) {
	t.Helper()
	if data, _ := os.ReadFile(s.Path); string(data) != want {
		t.Fatalf("file = %q, want %q", data, want)
	}
}

func TestNearestFolderWins(t *testing.T) {
	s, root := folders(t, "a/b/c", "a/bc", "a/b@x y")
	a, b := filepath.Join(root, "a"), filepath.Join(root, "a/b")
	// The order of the lines must not matter: the nearest comes before its parent.
	must(t,
		s.SetIn(b, "X", "from-b"),
		s.SetIn(a, "X", "from-a"),
		s.Set(map[string]string{"X": "shared", "ALL": "all"}),
		s.SetIn(a, "A", "1"),
		s.SetIn(b, "B", "2"),
		s.SetIn(filepath.Join(root, "a/b@x y"), "ODD", awkward),
	)
	for dir, want := range map[string]string{
		"":        "ALL=all X=shared",
		root:      "ALL=all X=shared",
		"a":       "A=1 ALL=all X=from-a",
		"a/b":     "A=1 ALL=all B=2 X=from-b",
		"a/b/c":   "A=1 ALL=all B=2 X=from-b",
		"a/bc":    "A=1 ALL=all X=from-a", // not inside a/b
		"a/b@x y": "A=1 ALL=all ODD=" + awkward + " X=from-a",
		"a/gone":  "A=1 ALL=all X=from-a",
	} {
		if dir != "" && !filepath.IsAbs(dir) {
			dir = filepath.Join(root, dir)
		}
		vars, err := s.For(dir)
		must(t, err)
		var got []string
		for _, n := range sortedKeys(vars) {
			got = append(got, n+"="+vars[n])
		}
		if strings.Join(got, " ") != want {
			t.Errorf("%s: %q, want %q", dir, got, want)
		}
	}
}

func TestSymlinkedFoldersMatch(t *testing.T) {
	s, root := folders(t, "real/sub", "other")
	real, link := filepath.Join(root, "real"), filepath.Join(root, "other/link")
	must(t, os.Symlink(real, link), s.SetIn(link, "A", "1"))
	fileIs(t, s, "A@"+real+"=1\n")
	for _, dir := range []string{real, link, link + "/sub"} {
		if v, err := s.GetFor(dir, "A"); v != "1" {
			t.Errorf("%s: %q %v", dir, v, err)
		}
	}
	// A folder follows the symlink to where it is, so the link's parent does not count.
	must(t, s.SetIn(filepath.Join(root, "other"), "O", "o"))
	if _, err := s.GetFor(link, "O"); err == nil {
		t.Error("took the variable of the folder the link sits in")
	}
	// A line written by hand with the link in it matches too, and is edited in place.
	must(t, os.WriteFile(s.Path, []byte("H@"+link+"=hand\n"), 0o600))
	if v, _ := s.GetFor(real+"/sub", "H"); v != "hand" {
		t.Error("hand-written link:", v)
	}
	must(t, s.SetIn(real, "H", "new"))
	fileIs(t, s, "H@"+real+"=new\n")
	must(t, s.DeleteIn(link, "H"))
	fileIs(t, s, "")
}

func TestEditingKeepsToOneLine(t *testing.T) {
	s, root := folders(t, "a/b", "x=y")
	a, b := filepath.Join(root, "a"), filepath.Join(root, "a/b")
	must(t, os.WriteFile(s.Path, []byte("# keep\nV=shared\nV@"+a+"=a\nV@"+a+"=again\nV@"+b+"=b\n"), 0o600))

	must(t, s.Set(map[string]string{"V": "2"}))
	fileIs(t, s, "# keep\nV=2\nV@"+a+"=a\nV@"+a+"=again\nV@"+b+"=b\n")
	must(t, s.SetIn(a, "V", "A"))
	fileIs(t, s, "# keep\nV=2\nV@"+a+"=A\nV@"+b+"=b\n")
	must(t, s.Delete("V"))
	fileIs(t, s, "# keep\nV@"+a+"=A\nV@"+b+"=b\n")
	if err := s.Delete("V"); !errors.Is(err, errNotFound) {
		t.Fatal("rm without --dir found a folder's line", err)
	}
	if s.Delete("V@"+a) == nil || s.Set(map[string]string{"V@" + a: "x"}) == nil {
		t.Fatal("a key is not a name")
	}
	must(t, s.Set(map[string]string{"V": "3"}), s.DeleteIn(a, "V"))
	fileIs(t, s, "# keep\nV@"+b+"=b\nV=3\n")
	if err := s.DeleteIn(a, "V"); !errors.Is(err, errNotFound) {
		t.Fatal(err)
	}

	for _, bad := range []string{"", filepath.Join(root, "nowhere"), s.Path, filepath.Join(root, "x=y")} {
		if s.SetIn(bad, "V", "1") == nil {
			t.Errorf("set took the folder %q", bad)
		}
	}
	if s.DeleteIn("", "V") == nil {
		t.Fatal("rm took an empty folder")
	}
	fileIs(t, s, "# keep\nV@"+b+"=b\nV=3\n")

	// A folder that has since been deleted, also reached through a symlinked parent.
	link := filepath.Join(root, "link")
	must(t, os.Symlink(a, link), os.Remove(b), s.DeleteIn(filepath.Join(link, "b"), "V"))
	fileIs(t, s, "# keep\nV=3\n")
}

// pai runs the built binary in a folder, the way a person does.
func pai(t *testing.T, bin string, s Store, dir, stdin string, env []string, args ...string) (string, error) {
	t.Helper()
	c := exec.Command(filepath.Join(bin, "pai"), args...)
	c.Dir, c.Stdin = dir, strings.NewReader(stdin)
	c.Env = append(append(os.Environ(), "PAI_FILE="+s.Path, "PWD="+dir), env...)
	out, err := c.CombinedOutput()
	return string(out), err
}

func TestTheCurrentFolderCounts(t *testing.T) {
	bin := buildPai(t)
	s, root := folders(t, "a/b", "other", "x=y")
	a, b, other := filepath.Join(root, "a"), filepath.Join(root, "a/b"), filepath.Join(root, "other")
	link := filepath.Join(other, "link")
	must(t, os.Symlink(b, link))
	ok := func(dir, stdin string, env []string, args ...string) string {
		t.Helper()
		out, err := pai(t, bin, s, dir, stdin, env, args...)
		if err != nil {
			t.Fatal(args, out, err)
		}
		return out
	}
	// Relative folders count from where pai is, and ".." from where a link leads.
	ok(root, "shared\n", nil, "set", "PAI_T_V")
	ok(a, "in-a\n", nil, "set", "--dir", ".", "PAI_T_V")
	ok(link, "parent\n", nil, "set", "--dir", "..", "env:PAI_T_P")
	ok(root, "in-other\n", nil, "set", "--dir", "other", "PAI_T_O")
	fileIs(t, s, "PAI_T_V=shared\nPAI_T_V@"+a+"=in-a\nPAI_T_P@"+a+"=parent\nPAI_T_O@"+other+"=in-other\n")

	if out := ok(root, "", nil, "get", "PAI_T_V"); out != "shared\n" {
		t.Error("get outside:", out)
	}
	for _, dir := range []string{a, b, link} {
		if out := ok(dir, "", nil, "get", "PAI_T_V"); out != "in-a\n" {
			t.Error("get in", dir, out)
		}
	}
	if out, err := pai(t, bin, s, root, "", nil, "get", "PAI_T_O"); err == nil {
		t.Error("another folder's value:", out)
	}

	// run: what applies here replaces an inherited value; another folder's is
	// left exactly as the shell had it, even when it is that folder's pai value.
	show := []string{"run", "--", "sh", "-c", `echo "$PAI_T_V,$PAI_T_P,${PAI_T_O-unset}"`}
	for _, c := range []struct {
		dir  string
		env  []string
		want string
	}{
		{root, nil, "shared,,unset\n"},
		{b, nil, "in-a,parent,unset\n"},
		{b, []string{"PAI_T_V=mine", "PAI_T_O=in-other"}, "in-a,parent,in-other\n"},
		{root, []string{"PAI_T_V=mine", "PAI_T_P=parent", "PAI_T_O=in-other"}, "shared,parent,in-other\n"},
	} {
		if out := ok(c.dir, "", c.env, show...); out != c.want {
			t.Errorf("run in %s with %v: %q, want %q", c.dir, c.env, out, c.want)
		}
	}

	if out := ok(root, "", nil, "export"); out != "export PAI_T_V='shared'\n" {
		t.Error("export outside:", out)
	}
	if out := ok(b, "", nil, "export"); out != "export PAI_T_P='parent'\nexport PAI_T_V='in-a'\n" {
		t.Error("export inside:", out)
	}

	// ls is the whole file, wherever it is asked.
	want := "PAI_T_O\t(" + other + ")\nPAI_T_P\t(" + a + ")\nPAI_T_V\nPAI_T_V\t(" + a + ")\n"
	for _, dir := range []string{root, b} {
		if out := ok(dir, "", nil, "ls"); out != want {
			t.Errorf("ls: %q, want %q", out, want)
		}
	}

	for _, args := range [][]string{
		{"set", "--dir", filepath.Join(root, "nowhere"), "PAI_T_V"},
		{"set", "--dir", filepath.Join(root, "x=y"), "PAI_T_V"},
		{"set", "--dir", "", "PAI_T_V"},
		{"rm", "--dir", "", "PAI_T_V"},
		{"rm", "PAI_T_O"},
		{"rm", "PAI_T_V@" + a},
		{"set", "PAI_T_V@" + a},
	} {
		if out, err := pai(t, bin, s, a, "x\n", nil, args...); err == nil {
			t.Error("took", args, out)
		}
	}
	ok(root, "", nil, "rm", "--dir", a, "PAI_T_V")
	ok(root, "", nil, "rm", "PAI_T_V")
	must(t, os.Remove(other+"/link"), os.Remove(other))
	ok(root, "", nil, "rm", "--dir", "other", "PAI_T_O")
	fileIs(t, s, "PAI_T_P@"+a+"=parent\n")
}

func TestActionsUseTheirFolder(t *testing.T) {
	bin := buildPai(t)
	s, root := folders(t, "a/b", "c")
	a, b, c := filepath.Join(root, "a"), filepath.Join(root, "a/b"), filepath.Join(root, "c")
	line := `echo "${PAI_T_F-unset},${PAI_T_O-unset}"`
	must(t,
		s.SetIn(a, "PAI_T_F", "a"),
		s.SetIn(c, "PAI_T_F", "c"),
		s.AddCommands(map[string]Command{"saved": {Line: line, Dir: b}, "loose": {Line: line}}),
	)
	// pai do, from a folder that is not the action's.
	for _, run := range []struct{ name, from, want string }{
		{"saved", c, "a,unset\n"},
		{"loose", c, "c,unset\n"},
		{"loose", b, "a,unset\n"},
		{"loose", root, "unset,unset\n"},
	} {
		if out, err := pai(t, bin, s, run.from, "", nil, "do", run.name); out != run.want {
			t.Errorf("do %s from %s: %q %v", run.name, run.from, out, err)
		}
	}
	// The page: pai ui was started in c, with a variable of its shell's own.
	t.Chdir(c)
	t.Setenv("PAI_T_O", "a")
	js := &jobs{}
	for name, want := range map[string]string{"saved": "a,a\n", "loose": "c,a\n"} {
		r := httptest.NewRequest("POST", "http://127.0.0.1/api/command/run?name="+name, strings.NewReader("{}"))
		r.Header.Set("X-Pai-Token", "tok")
		w := httptest.NewRecorder()
		handler(s, "tok", js).ServeHTTP(w, r)
		if w.Code != 200 {
			t.Fatal(w.Code, w.Body)
		}
		<-js.get(name).done
		if _, _, out := js.get(name).state(); out != want {
			t.Errorf("page runs %s: %q, want %q", name, out, want)
		}
	}
}

// The page has no folders yet: it shows and edits the shared variables only.
func TestThePageKeepsToSharedVariables(t *testing.T) {
	s, root := folders(t, "a")
	a := filepath.Join(root, "a")
	must(t, s.SetIn(a, "ONLY", "secret"), s.Set(map[string]string{"S": "1"}))
	if names, _ := s.Names(); !slices.Equal(names, []string{"S"}) {
		t.Fatal(names)
	}
	if _, err := s.Get("ONLY"); !errors.Is(err, errNotFound) {
		t.Fatal(err)
	}
	if s.Delete("ONLY") == nil {
		t.Fatal("deleted a folder's variable")
	}
}

func TestBackupCarriesFolderVariables(t *testing.T) {
	s, root := folders(t, "a")
	a, link := filepath.Join(root, "a"), filepath.Join(root, "link")
	must(t, os.Symlink(a, link), s.Set(map[string]string{"V": "shared"}), s.SetIn(a, "V", "a"))
	vars, err := s.All()
	must(t, err)
	sealed, err := backup{Vars: vars}.seal("a long passphrase")
	must(t, err)
	got, err := openBackup(sealed, "a long passphrase")
	must(t, err)
	if len(got.Vars) != 2 || got.Vars["V"] != "shared" || got.Vars["V@"+a] != "a" {
		t.Fatal(got.Vars)
	}

	// Onto a computer without that folder.
	fresh, _ := folders(t)
	must(t, got.restore(fresh))
	fileIs(t, fresh, "V=shared\nV@"+a+"=a\n")

	// The same folder written through a link is a change, not an addition.
	other := backup{Vars: map[string]string{"V@" + link: "new"}}
	added, changed, err := other.compare(s)
	must(t, err)
	if len(added) != 0 || len(changed) != 1 {
		t.Fatal(added, changed)
	}
	must(t, other.restore(s))
	fileIs(t, s, "V=shared\nV@"+link+"=new\n")

	// A backup from before folders, and one that must be refused whole.
	must(t, backup{Vars: map[string]string{"OLD": "o"}}.restore(fresh))
	for _, key := range []string{"V@relative", "V@", "1@/a", "V@/a\nB"} {
		if (backup{Vars: map[string]string{"OLD": "lost", key: "x"}}).restore(fresh) == nil {
			t.Errorf("took %q", key)
		}
	}
	fileIs(t, fresh, "V=shared\nV@"+a+"=a\nOLD=o\n")
}

func TestImportTakesNoFolderLines(t *testing.T) {
	vars, skipped := parseDotenv("A=1\nB@/tmp=2\n")
	if len(vars) != 1 || vars["A"] != "1" || skipped != 1 {
		t.Fatal(vars, skipped)
	}
}

func TestHelpExplainsDir(t *testing.T) {
	readme, err := os.ReadFile("README.md")
	must(t, err)
	for what, text := range map[string]string{"usage": usage, "set": helps["set"], "rm": helps["rm"], "README": string(readme)} {
		if !strings.Contains(text, "--dir FOLDER") && !strings.Contains(text, "--dir ~/") {
			t.Error(what, "does not explain --dir")
		}
	}
	const kept = "keeps what it exported until it is closed"
	for what, text := range map[string]string{"export": helps["export"], "README": string(readme)} {
		if !strings.Contains(text, kept) {
			t.Error(what, "does not say a shell keeps what it exported")
		}
	}
}
