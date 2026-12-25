package main

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// runTyped runs a command line with typed as its input, and gives back what it wrote.
func runTyped(t *testing.T, typed string, args ...string) (stdout, stderr string, err error) {
	t.Helper()
	dir := t.TempDir()
	file := func(name string) *os.File {
		f, err := os.Create(filepath.Join(dir, name))
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { f.Close() })
		return f
	}
	in, out, errs := file("in"), file("out"), file("err")
	if _, err := in.WriteString(typed); err != nil {
		t.Fatal(err)
	}
	if _, err := in.Seek(0, io.SeekStart); err != nil {
		t.Fatal(err)
	}
	oldIn, oldOut, oldErr := os.Stdin, os.Stdout, os.Stderr
	os.Stdin, os.Stdout, os.Stderr = in, out, errs
	defer func() { os.Stdin, os.Stdout, os.Stderr = oldIn, oldOut, oldErr }()
	err = run(args)
	read := func(f *os.File) string {
		data, readErr := os.ReadFile(f.Name())
		if readErr != nil {
			t.Fatal(readErr)
		}
		return string(data)
	}
	return read(out), read(errs), err
}

// runOK runs a command line that has to work.
func runOK(t *testing.T, args ...string) (stdout, stderr string) {
	t.Helper()
	stdout, stderr, err := runTyped(t, "", args...)
	if err != nil {
		t.Fatal(args, err)
	}
	return stdout, stderr
}

// refused runs a command line that has to fail, saying why.
func refused(t *testing.T, why string, args ...string) {
	t.Helper()
	if _, _, err := runTyped(t, "made-up", args...); err == nil || !strings.Contains(err.Error(), why) {
		t.Errorf("%q: %v, want %q", args, err, why)
	}
}

// folder makes a folder under base and returns its path with no symlinks in it.
func folder(t *testing.T, base string, parts ...string) string {
	t.Helper()
	dir := filepath.Join(append([]string{base}, parts...)...)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	return realPath(dir)
}

func value(t *testing.T, s Store, dir, name, want string) {
	t.Helper()
	if v, err := s.GetFor(dir, name); err != nil || v != want {
		t.Errorf("%s in %q: %q %v, want %q", name, dir, v, err, want)
	}
}

// The test binary, run again, is pai: `run` and `do` replace the process.
func TestPaiItself(t *testing.T) {
	args := os.Getenv("PAI_TEST_ARGS")
	if args == "" {
		t.Skip("only for the tests that start it")
	}
	if err := run(strings.Split(args, "\n")); err != nil {
		t.Fatal(err)
	}
}

func replaced(t *testing.T, args ...string) (stdout, stderr string) {
	t.Helper()
	c := exec.Command(os.Args[0], "-test.run=^TestPaiItself$")
	c.Env = append(os.Environ(), "PAI_TEST_ARGS="+strings.Join(args, "\n"))
	var out, errs strings.Builder
	c.Stdout, c.Stderr = &out, &errs
	if err := c.Run(); err != nil {
		t.Fatal(args, err, out.String(), errs.String())
	}
	return out.String(), errs.String()
}

func TestWithoutProfilesJSONEverythingIsAsBefore(t *testing.T) {
	s := testStore(t)
	here := folder(t, t.TempDir())
	t.Chdir(here)
	file := "# keep me\nA=shared\nA@" + here + "=here\nB=two\nA@+work=profiled\nONLY@+work=x\nodd line\n"
	os.WriteFile(s.Path, []byte(file), 0o600)
	os.WriteFile(s.commandsPath(), []byte(`{"web":{"command":"npm run dev","dir":""}}`), 0o600)

	for _, c := range []struct {
		args []string
		want string
	}{
		{[]string{"ls"}, "A\nA\t(" + here + ")\nB\n"},
		{[]string{"get", "A"}, "here\n"},
		{[]string{"export"}, "export A='here'\nexport B='two'\n"},
		{[]string{"cmd", "ls"}, "web\tnpm run dev\t(wherever you are)\n"},
	} {
		out, errs := runOK(t, c.args...)
		if out != c.want || errs != "" {
			t.Errorf("%v: %q %q", c.args, out, errs)
		}
	}
	if out, errs := runOK(t, "cmd", "ls", "--json"); strings.Contains(out, "profile") || errs != "" {
		t.Error(out, errs)
	}
	if out, errs := replaced(t, "run", "--", "sh", "-c", `echo "$A $B"`); out != "here two\n" || errs != "" {
		t.Errorf("%q %q", out, errs)
	}
	b, err := s.content()
	if err != nil || len(b.Vars) != 3 || len(b.Profiles)+len(b.Ties) != 0 {
		t.Fatal(b, err)
	}
	// Writing keeps the lines pai does not use.
	if err := s.Set(map[string]string{"B": "three", "A": "new"}); err != nil {
		t.Fatal(err)
	}
	data, _ := os.ReadFile(s.Path)
	if want := strings.NewReplacer("A=shared", "A=new", "B=two", "B=three").Replace(file); string(data) != want {
		t.Errorf("%q", data)
	}
	if _, err := os.Stat(s.profilesPath()); !os.IsNotExist(err) {
		t.Error("made profiles.json without being asked")
	}
	runOK(t, "use", "default")
	if _, err := os.Stat(s.profilesPath()); !os.IsNotExist(err) {
		t.Error("use default made profiles.json")
	}
}

func TestFolderThenProfileThenShared(t *testing.T) {
	s := testStore(t)
	base := t.TempDir()
	outer, inner := folder(t, base, "shop"), folder(t, base, "shop", "api")
	t.Chdir(base)
	runOK(t, "profile", "add", "work")
	for _, c := range []struct {
		value string
		args  []string
	}{
		{"shared", []string{"set", "A"}},
		{"shared", []string{"set", "B"}},
		{"shared", []string{"set", "C"}},
		{"work", []string{"set", "--profile", "work", "B"}},
		{"work", []string{"set", "--profile", "work", "env:C"}},
		{"outer", []string{"set", "--dir", outer, "C"}},
	} {
		_, errs, err := runTyped(t, c.value, c.args...)
		if err != nil {
			t.Fatal(c.args, err)
		}
		if strings.Contains(errs, "env:") != (len(c.args) == 2) {
			t.Errorf("Keel hint after %v: %q", c.args, errs)
		}
	}
	// Not in use yet.
	value(t, s, inner, "B", "shared")
	runOK(t, "use", "work")
	value(t, s, base, "A", "shared")
	value(t, s, base, "B", "work")
	value(t, s, base, "C", "work")
	value(t, s, outer, "C", "outer")
	value(t, s, inner, "C", "outer")
	value(t, s, inner, "B", "work")
	value(t, s, "", "B", "work") // a shell whose folder was deleted
	if v, err := s.Get("B"); err != nil || v != "shared" {
		t.Error("Get is not the shared one:", v, err)
	}
	if names, err := s.Names(); err != nil || !slices.Equal(names, []string{"A", "B", "C"}) {
		t.Error(names, err)
	}
	out, errs := runOK(t, "ls")
	want := "A\nB\nB\t(profile work)\nC\nC\t(profile work)\nC\t(" + outer + ")\n"
	if out != want || errs != "profile: work\n" {
		t.Errorf("%q %q", out, errs)
	}
	if data, _ := os.ReadFile(s.Path); !strings.Contains(string(data), "\nB@+work=work\n") {
		t.Errorf("%s", data)
	}
	// rm touches only what it names.
	runOK(t, "rm", "--profile", "work", "B")
	value(t, s, base, "B", "shared")
	runOK(t, "rm", "C")
	value(t, s, base, "C", "work")
	refused(t, "not set", "rm", "--profile", "work", "A")
}

func TestAFolderCalledLikeAProfileKeyIsItsOwn(t *testing.T) {
	s := testStore(t)
	base := folder(t, t.TempDir())
	t.Chdir(base)
	dir := folder(t, base, "+work")
	runOK(t, "profile", "add", "work")
	if err := s.SetProfile("work", "A", "profiled"); err != nil {
		t.Fatal(err)
	}
	if err := s.DeleteIn("+work", "A"); err == nil {
		t.Fatal("the profile's variable was taken for the folder's")
	}
	if err := s.SetIn("+work", "A", "folder"); err != nil {
		t.Fatal(err)
	}
	value(t, s, dir, "A", "folder")
	if err := s.DeleteIn("+work", "A"); err != nil {
		t.Fatal(err)
	}
	if data, _ := os.ReadFile(s.Path); string(data) != "A@+work=profiled\n" {
		t.Errorf("%q", data)
	}
	if list, err := s.variables(); err != nil || len(list) != 0 {
		t.Error("the page would show", list, err)
	}
}

func TestTiedFoldersDecide(t *testing.T) {
	s := testStore(t)
	base := folder(t, t.TempDir())
	shop, docs, deep := folder(t, base, "shop"), folder(t, base, "shop", "docs"), folder(t, base, "shop", "docs", "deep")
	other := folder(t, base, "other")
	link := filepath.Join(base, "link")
	if err := os.Symlink(shop, link); err != nil {
		t.Fatal(err)
	}
	t.Chdir(base)
	runOK(t, "profile", "add", "work")
	runOK(t, "profile", "add", "home")
	runOK(t, "use", "home")
	runOK(t, "profile", "tie", "work", link) // a symlink to the folder is the folder
	runOK(t, "profile", "tie", "default", docs)
	is := func(dir, want string) {
		t.Helper()
		if got, err := s.profileFor(dir); err != nil || got != want {
			t.Errorf("%s: %q %v, want %q", dir, got, err, want)
		}
	}
	is(other, "home")
	is(shop, "work")
	is(filepath.Join(link, "docs"), "")
	is(deep, "")
	is(filepath.Join(shop, "gone"), "work")
	is("", "home")

	out, _ := runOK(t, "profile")
	if want := "  default\t(" + docs + ")\n* home\n  work\t(" + shop + ")\n"; out != want {
		t.Errorf("%q", out)
	}
	t.Chdir(shop)
	out, _ = runOK(t, "profile")
	if !strings.Contains(out, "* work") || strings.Contains(out, "* home") {
		t.Error(out)
	}
	_, errs := runOK(t, "use", "home")
	if !strings.Contains(errs, shop+" is tied to work, which still decides here") {
		t.Error(errs)
	}

	// Tying again replaces; with no folder it is the one pai is in.
	runOK(t, "profile", "tie", "home")
	is(shop, "home")
	runOK(t, "profile", "untie")
	is(shop, "home")
	refused(t, "is not tied", "profile", "untie", other)
	refused(t, "is not a folder", "profile", "tie", "work", filepath.Join(base, "nowhere"))
	refused(t, "there is no profile", "profile", "tie", "nobody", other)

	// A deleted folder can still be untied.
	t.Chdir(base)
	if err := os.RemoveAll(docs); err != nil {
		t.Fatal(err)
	}
	runOK(t, "profile", "untie", docs)
	if p, err := s.profiles(); err != nil || len(p.Ties) != 0 {
		t.Error(p.Ties, err)
	}
}

func TestUseAndProfileRefuseWhatIsWrong(t *testing.T) {
	s := testStore(t)
	t.Chdir(t.TempDir())
	refused(t, "pai profile add work", "use", "work")
	for _, name := range []string{"Work", "a b", "a.b", "", "../x"} {
		refused(t, "not a profile name", "profile", "add", name)
	}
	refused(t, "cannot be added", "profile", "add", "default")
	runOK(t, "profile", "add", "a-b_1")
	refused(t, "already", "profile", "add", "a-b_1")
	refused(t, "nothing to remove", "profile", "rm", "default")
	refused(t, "there is no profile", "profile", "rm", "nobody")
	refused(t, "not how it is used", "profile", "nonsense")
	refused(t, "not how it is used", "use")
	for _, args := range [][]string{
		{"set", "--profile", "nobody", "A"},
		{"rm", "--profile", "nobody", "A"},
		{"cmd", "add", "web", "--profile", "nobody", "--", "ls"},
		{"cmd", "rm", "--profile", "nobody", "web"},
	} {
		refused(t, "there is no profile", args...)
	}
	refused(t, "leave --profile out", "set", "--profile", "default", "A")
	refused(t, "leave --profile out", "cmd", "add", "web", "--profile", "default", "--", "ls")
	refused(t, "needs its name", "cmd", "add", "web", "--profile", "--", "ls")
	refused(t, "not both", "set", "--profile", "a-b_1", "--dir", ".", "A")
	refused(t, "not both", "rm", "--dir", ".", "--profile", "a-b_1", "A")
	refused(t, "usage", "set", "A", "--dir", ".")
	refused(t, "not how it is used", "set", "--profile")
	refused(t, "not a variable name", "set", "--profile", "a-b_1", "1A")
	if data, _ := os.ReadFile(s.Path); len(data) != 0 {
		t.Errorf("a refused command wrote %q", data)
	}
	if _, err := os.Stat(s.commandsPath()); !os.IsNotExist(err) {
		t.Error("a refused command saved an action")
	}
	os.WriteFile(s.profilesPath(), []byte("{broken"), 0o600)
	for _, args := range [][]string{{"ls"}, {"export"}, {"cmd", "ls"}, {"profile"}} {
		refused(t, s.profilesPath(), args...)
	}
}

func TestRemovingAProfileAsksFirst(t *testing.T) {
	s := testStore(t)
	base := folder(t, t.TempDir())
	t.Chdir(base)
	runOK(t, "profile", "add", "work")
	runOK(t, "profile", "add", "home")
	s.Set(map[string]string{"A": "shared"})
	s.SetProfile("work", "A", "made-up-secret")
	s.SetProfile("home", "A", "kept")
	runOK(t, "cmd", "add", "web", "--profile", "work", "--anywhere", "--", "echo work")
	runOK(t, "profile", "tie", "work", base)
	runOK(t, "use", "work")
	before := func() string {
		a, _ := os.ReadFile(s.Path)
		b, _ := os.ReadFile(s.profilesPath())
		return string(a) + string(b)
	}
	was := before()
	for _, answer := range []string{"", "n\n", "maybe\n"} {
		_, errs, err := runTyped(t, answer, "profile", "rm", "work")
		if err == nil || before() != was {
			t.Fatalf("removed on %q: %v", answer, err)
		}
		for _, want := range []string{"variables: A\n", "actions: web\n", "tied folders: " + base + "\n"} {
			if !strings.Contains(errs, want) {
				t.Errorf("no %q in %q", want, errs)
			}
		}
		if strings.Contains(errs, "made-up-secret") {
			t.Error("showed a value")
		}
	}
	_, errs, err := runTyped(t, "y\n", "profile", "rm", "work")
	if err != nil || !strings.Contains(errs, "now: default") {
		t.Fatal(errs, err)
	}
	if data, _ := os.ReadFile(s.Path); string(data) != "A=shared\nA@+home=kept\n" {
		t.Errorf("%q", data)
	}
	p, err := s.profiles()
	if err != nil || p.Current != "" || len(p.Ties) != 0 || p.has("work") || !p.has("home") {
		t.Error(p, err)
	}
	// One that is not in use leaves the one that is.
	runOK(t, "profile", "add", "spare")
	runOK(t, "use", "home")
	if _, errs, err := runTyped(t, "yes\n", "profile", "rm", "spare"); err != nil || strings.Contains(errs, "default") {
		t.Fatal(errs, err)
	}
	if p, _ := s.profiles(); p.Current != "home" {
		t.Error(p.Current)
	}
}

func TestAProfilesActionsGoOnTopOfTheSharedOnes(t *testing.T) {
	s := testStore(t)
	base := folder(t, t.TempDir())
	tied, free := folder(t, base, "tied"), folder(t, base, "free")
	t.Chdir(free)
	runOK(t, "profile", "add", "work")
	runOK(t, "profile", "tie", "work", tied)
	runOK(t, "cmd", "add", "web", "--anywhere", "--description", "shared one", "--", "echo shared $A")
	runOK(t, "cmd", "add", "gs", "--anywhere", "--", "git status")
	runOK(t, "cmd", "add", "web", "--anywhere", "--profile", "work", "--description", "work one", "--", "echo work $A")
	runOK(t, "cmd", "add", "only", "--profile", "work", "--anywhere", "--", "true")
	// Saved again, each keeps the description of its own set.
	runOK(t, "cmd", "add", "web", "--anywhere", "--profile", "work", "--", "echo work $A")
	runOK(t, "cmd", "add", "web", "--anywhere", "--", "echo shared $A")
	if p, _ := s.profiles(); p.Profiles["work"]["web"].Description != "work one" {
		t.Error(p.Profiles)
	}
	if c, _ := s.Command("web"); c.Description != "shared one" {
		t.Error(c)
	}
	s.Set(map[string]string{"A": "one"})
	s.SetProfile("work", "A", "two")

	if out, _ := runOK(t, "show", "web"); out != "echo shared $A\n" {
		t.Errorf("%q", out)
	}
	if out, _ := replaced(t, "do", "web"); out != "shared one\n" {
		t.Errorf("%q", out)
	}
	refused(t, "not set", "show", "only")
	all, _, err := s.CommandsFor(free)
	if err != nil || len(all) != 2 || !slices.Equal(matching(all, "work"), nil) {
		t.Error(all, err)
	}

	t.Chdir(tied)
	if out, _ := runOK(t, "show", "web"); out != "echo work $A\n" {
		t.Errorf("%q", out)
	}
	if out, _ := replaced(t, "do", "web"); out != "work two\n" {
		t.Errorf("%q", out)
	}
	if all, _, _ := s.CommandsFor(tied); !slices.Equal(matching(all, "work"), []string{"web"}) {
		t.Error("the search does not see the profile's", all)
	}
	out, errs := runOK(t, "cmd", "ls")
	if errs != "profile: work\n" || !strings.Contains(out, "only\t") || !strings.Contains(out, "web\techo work $A") || !strings.Contains(out, "gs\t") {
		t.Errorf("%q %q", out, errs)
	}
	out, errs = runOK(t, "cmd", "ls", "--json")
	var list []map[string]any
	if err := json.Unmarshal([]byte(out), &list); err != nil || errs != "profile: work\n" {
		t.Fatal(err, errs)
	}
	from := map[any]any{}
	for _, a := range list {
		from[a["name"]] = a["profile"]
	}
	if len(from) != 3 || from["gs"] != nil || from["web"] != "work" || from["only"] != "work" {
		t.Error(from)
	}

	// An action saved with a folder gets that folder's profile.
	t.Chdir(free)
	runOK(t, "cmd", "add", "there", "--dir", tied, "--", "echo $A")
	if out, _ := replaced(t, "do", "there"); out != "two\n" {
		t.Errorf("%q", out)
	}
	// A shell has a name for every action in every set.
	if out, _ := runOK(t, "shell", "zsh"); !strings.Contains(out, "function only ") || !strings.Contains(out, "function gs ") {
		t.Error(out)
	}

	// rm takes --profile on either side, and without it only the shared one goes.
	runOK(t, "cmd", "rm", "web")
	refused(t, "not set", "show", "web")
	runOK(t, "cmd", "rm", "web", "--profile", "work")
	runOK(t, "cmd", "rm", "--profile", "work", "only")
	if p, _ := s.profiles(); len(p.Profiles["work"]) != 0 {
		t.Error(p.Profiles)
	}
}

func TestItSaysWhichProfileOnlyWhenOneIsOn(t *testing.T) {
	testStore(t)
	base := folder(t, t.TempDir())
	plain := folder(t, base, "plain")
	t.Chdir(base)
	runOK(t, "profile", "add", "work")
	runOK(t, "profile", "tie", "default", plain)
	says := func(want string) {
		t.Helper()
		for _, args := range [][]string{{"ls"}, {"cmd", "ls"}} {
			if out, errs := runOK(t, args...); errs != want || strings.Contains(out, "profile:") {
				t.Errorf("%v: %q %q", args, out, errs)
			}
		}
		if out, errs := replaced(t, "run", "--", "echo", "hi"); errs != want || out != "hi\n" {
			t.Errorf("run: %q %q", out, errs)
		}
	}
	says("")
	runOK(t, "use", "work")
	says("profile: work\n")
	t.Chdir(plain)
	says("")
	t.Chdir(base)
	runOK(t, "use", "default")
	says("")
}

// The commands of the README's Profiles section, in its order.
func TestTheReadmeExampleForProfiles(t *testing.T) {
	testStore(t)
	work := folder(t, t.TempDir(), "work")
	t.Chdir(t.TempDir())
	runOK(t, "profile", "add", "work")
	if _, _, err := runTyped(t, "made-up", "set", "--profile", "work", "API_TOKEN"); err != nil {
		t.Fatal(err)
	}
	runOK(t, "cmd", "add", "deploy", "--profile", "work", "--anywhere", "--", "./deploy.sh")
	runOK(t, "use", "work")
	runOK(t, "use", "default")
	runOK(t, "profile", "tie", "work", work)
	if out, _ := runOK(t, "profile"); out != "* default\n  work\t("+work+")\n" {
		t.Errorf("%q", out)
	}
	runOK(t, "profile", "untie", work)
	runOK(t, "rm", "--profile", "work", "API_TOKEN")
	runOK(t, "cmd", "rm", "--profile", "work", "deploy")
	if _, errs, err := runTyped(t, "y\n", "profile", "rm", "work"); err != nil || !strings.Contains(errs, "variables: none") {
		t.Fatal(errs, err)
	}
}

func TestThePageStillShowsTheSharedSet(t *testing.T) {
	s := testStore(t)
	base := folder(t, t.TempDir())
	tied, actionDir := folder(t, base, "tied"), folder(t, base, "runs")
	t.Chdir(base)
	runOK(t, "profile", "add", "work")
	runOK(t, "use", "work")
	runOK(t, "profile", "tie", "work", tied)
	runOK(t, "cmd", "add", "mine", "--profile", "work", "--dir", actionDir, "--", "true")
	s.Set(map[string]string{"A": "shared"})
	s.SetProfile("work", "A", "profiled")
	s.SetProfile("work", "B", "profiled")

	if used := s.usedFolders(); !slices.Contains(used, tied) || !slices.Contains(used, actionDir) {
		t.Error(used)
	}
	server := handler(s, "t", &jobs{})
	get := func(path string) string {
		r := httptest.NewRequest(http.MethodGet, path, nil)
		r.Host = "127.0.0.1"
		r.Header.Set("X-Pai-Token", "t")
		w := httptest.NewRecorder()
		server.ServeHTTP(w, r)
		return w.Body.String()
	}
	if got := get("/api/names"); strings.Count(got, `"name"`) != 1 || strings.Contains(got, "work") {
		t.Error(got)
	}
	if got := get("/api/value?name=A"); !strings.Contains(got, `"shared"`) {
		t.Error(got)
	}
	if got := get("/api/commands"); strings.Contains(got, "mine") {
		t.Error(got)
	}
	if got := get("/api/value?name=A@%2Bwork"); strings.Contains(got, "profiled") {
		t.Error("the page read a profile's value by its key", got)
	}
}

func TestCmdRmWithItsProfileNameLeftOutSaysHowItIsUsed(t *testing.T) {
	testStore(t)
	t.Chdir(t.TempDir())
	for _, args := range [][]string{{"cmd", "rm", "--profile"}, {"cmd", "rm", "--profile", "work"}, {"cmd", "rm", "web", "--profile"}} {
		refused(t, "usage: pai cmd", args...)
	}
}

func TestOddProfileNamesAndValues(t *testing.T) {
	s := testStore(t)
	t.Chdir(t.TempDir())
	runOK(t, "profile", "add", "work")
	for _, name := range []string{"ünï", "a\nb", "a=b", "a@b", "+work"} {
		refused(t, "not a profile name", "profile", "add", name)
	}
	if _, _, err := runTyped(t, "a\nB=2", "set", "--profile", "work", "A"); err == nil {
		t.Error("took a value of two lines")
	}
	long := strings.Repeat("made-up ", 20_000) + "=@+end"
	if _, _, err := runTyped(t, long, "set", "--profile", "work", "A"); err != nil {
		t.Fatal(err)
	}
	runOK(t, "use", "work")
	value(t, s, "", "A", long)
}

func TestProfileLinesComeBackAndAreNotImported(t *testing.T) {
	s := testStore(t)
	base := t.TempDir()
	t.Chdir(base)
	from := filepath.Join(base, "old.env")
	os.WriteFile(from, []byte("A=1\nB@+work=2\nexport C@+work=3\n"), 0o600)
	if _, errs := runOK(t, "import", from); !strings.Contains(errs, "imported 1 (A); skipped 2") {
		t.Error(errs)
	}
	// A line of a profile that is not there is kept, hidden until it is added.
	os.WriteFile(s.Path, []byte("A=1\nA@+work=2\n"), 0o600)
	if out, _ := runOK(t, "ls"); out != "A\n" {
		t.Errorf("%q", out)
	}
	runOK(t, "profile", "add", "work")
	if out, _ := runOK(t, "ls"); out != "A\nA\t(profile work)\n" {
		t.Errorf("%q", out)
	}
}

func TestARemovedProfileComesBackFromABackup(t *testing.T) {
	s, dir := profiled(t)
	b, err := s.content()
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := runTyped(t, "y\n", "profile", "rm", "work"); err != nil {
		t.Fatal(err)
	}
	_, b = sealed(t, b)
	if err := b.restore(s); err != nil {
		t.Fatal(err)
	}
	p, err := s.profiles()
	if err != nil || p.Current != "" || p.Ties[dir] != "work" || p.Profiles["work"]["web"].Description != "d" {
		t.Error(p, err)
	}
	value(t, s, dir, "A", "profiled")
}

// A hand-edited profiles.json with less in it than pai writes does not break.
func TestAThinProfilesFileWorks(t *testing.T) {
	s := testStore(t)
	t.Chdir(t.TempDir())
	for _, text := range []string{"null", "{}", `{"current":"gone"}`} {
		os.WriteFile(s.profilesPath(), []byte(text), 0o600)
		if out, _ := runOK(t, "profile"); out != "* default\n" {
			t.Errorf("%s: %q", text, out)
		}
		if _, errs := runOK(t, "cmd", "ls"); errs != "" {
			t.Errorf("%s: %q", text, errs)
		}
	}
	os.WriteFile(s.profilesPath(), []byte(`{"current":"work","profiles":{"work":null}}`), 0o600)
	runOK(t, "cmd", "add", "n", "--profile", "work", "--anywhere", "--", "true")
	if out, errs := runOK(t, "cmd", "ls"); !strings.HasPrefix(out, "n\t") || errs != "profile: work\n" {
		t.Errorf("%q %q", out, errs)
	}
}

// The steps a person is given to try profiles, with what each should print.
func TestTryingProfilesByHand(t *testing.T) {
	testStore(t)
	t.Chdir(t.TempDir())
	step := func(typed, wantOut, wantErr string, args ...string) {
		t.Helper()
		out, errs, err := runTyped(t, typed, args...)
		if err != nil || out != wantOut || errs != wantErr {
			t.Errorf("%v: %q %q %v", args, out, errs, err)
		}
	}
	step("", "", "added work; switch to it with: pai use work\n", "profile", "add", "work")
	step("shared-made-up\n", "", "saved API_TOKEN; in Keel, name it env:API_TOKEN\n", "set", "API_TOKEN")
	step("work-made-up\n", "", "saved API_TOKEN for profile work\n", "set", "--profile", "work", "API_TOKEN")
	step("", "", "using work\n", "use", "work")
	step("", "work-made-up\n", "", "get", "API_TOKEN")
	step("", "API_TOKEN\nAPI_TOKEN\t(profile work)\n", "profile: work\n", "ls")
	runOK(t, "profile", "tie", "default", ".")
	step("", "shared-made-up\n", "", "get", "API_TOKEN")
	runOK(t, "profile", "untie")
	step("", "work-made-up\n", "", "get", "API_TOKEN")
	_, errs, err := runTyped(t, "n\n", "profile", "rm", "work")
	if err == nil || !strings.Contains(errs, "variables: API_TOKEN\n") {
		t.Error(errs, err)
	}
	step("", "work-made-up\n", "", "get", "API_TOKEN")
}
