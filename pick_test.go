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

func testStore(t *testing.T) Store {
	t.Helper()
	path := filepath.Join(t.TempDir(), "env")
	t.Setenv("PAI_FILE", path)
	return Store{path}
}

// printed runs pai and gives back what it wrote to stdout.
func printed(t *testing.T, args ...string) string {
	t.Helper()
	f, err := os.CreateTemp(t.TempDir(), "out")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	old := os.Stdout
	os.Stdout = f
	err = run(args)
	os.Stdout = old
	if err != nil {
		t.Fatal(args, err)
	}
	data, err := os.ReadFile(f.Name())
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func TestDescriptionIsSetKeptAndListed(t *testing.T) {
	s := testStore(t)
	add := func(more ...string) {
		t.Helper()
		args := append([]string{"cmd", "add", "web", "--anywhere"}, more...)
		if err := run(append(args, "--", "npm run dev")); err != nil {
			t.Fatal(err)
		}
	}
	is := func(want string) {
		t.Helper()
		if c, err := s.Command("web"); err != nil || c.Description != want {
			t.Fatalf("%q %v, want %q", c.Description, err, want)
		}
	}
	add("--description", " Start the\nshop ")
	is("Start the shop")
	add() // saved again without one
	is("Start the shop")
	if got := printed(t, "cmd", "ls"); got != "web\tnpm run dev\t(wherever you are)\tStart the shop\n" {
		t.Errorf("%q", got)
	}
	add("--description", "")
	is("")
	if got := printed(t, "cmd", "ls"); got != "web\tnpm run dev\t(wherever you are)\n" {
		t.Errorf("%q", got)
	}
	if data, _ := os.ReadFile(s.commandsPath()); strings.Contains(string(data), "description") {
		t.Errorf("an empty description is written: %s", data)
	}
}

func TestTodaysCommandsFileOpens(t *testing.T) {
	s := testStore(t)
	os.WriteFile(s.commandsPath(), []byte(`{"web":{"command":"npm run dev","dir":"/w"}}`), 0o600)
	c, err := s.Command("web")
	if err != nil || c != (Command{Line: "npm run dev", Dir: "/w"}) {
		t.Fatal(c, err)
	}
}

func TestListAsJSON(t *testing.T) {
	s := testStore(t)
	if got := printed(t, "cmd", "ls", "--json"); got != "[]\n" {
		t.Errorf("%q", got)
	}
	if err := s.AddCommands(map[string]Command{
		"up": {Line: "a && b {{port=80}} {{host}}", Dir: "/w", Description: "Up"},
		"ls": {Line: "ls"},
	}); err != nil {
		t.Fatal(err)
	}
	got := printed(t, "cmd", "ls", "--json")
	var list []map[string]any
	if err := json.Unmarshal([]byte(got), &list); err != nil {
		t.Fatal(err, got)
	}
	back, _ := json.Marshal(list)
	want := `[{"command":"ls","description":"","dir":"","name":"ls","params":[]},` +
		`{"command":"a \u0026\u0026 b {{port=80}} {{host}}","description":"Up","dir":"/w","name":"up",` +
		`"params":[{"default":"80","name":"port","required":false},{"default":"","name":"host","required":true}]}]`
	if string(back) != want || !strings.Contains(got, "a && b") {
		t.Errorf("%s\n%s", back, got)
	}
}

func TestSearch(t *testing.T) {
	all := map[string]Command{
		"gs":   {Line: "git status"},
		"ship": {Line: "go test ./...\ngo build", Description: "Build the Shop"},
		"web":  {Line: "npm run dev", Description: "Start the shop"},
	}
	for typed, want := range map[string]string{
		"1\n":                "gs",
		"3\n":                "web",
		"shop\n2\n":          "web",  // by description, any case
		"npm\n1\n":           "web",  // by command
		"shi\n1\n":           "ship", // by name
		"shop build\n1\n":    "ship", // every word
		"shop\nzzz\n2\n":     "web",  // nothing found leaves the list
		"web\ngit\n1\n":      "gs",   // each search is of them all
		"9\n0\n-1\n2\n":      "ship",
		"\n":                 "",
		"shop\n\n":           "",
		"":                   "",
		"2":                  "ship",
		"  web  \r\n 1 \r\n": "web",
	} {
		if got, err := pick(all, strings.NewReader(typed), io.Discard); err != nil || got != want {
			t.Errorf("%q: %q %v, want %q", typed, got, err, want)
		}
	}
	var out strings.Builder
	in := strings.NewReader("1\nfor the action\n")
	pick(all, in, &out)
	for _, want := range []string{"1  gs    $ git status\n", "2  ship  Build the Shop\n", "3  web   Start the shop\n"} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("no %q in %q", want, out.String())
		}
	}
	if rest, _ := io.ReadAll(in); string(rest) != "for the action\n" {
		t.Errorf("took more than its line: %q left", rest)
	}
	if got := (Command{Line: "a\nb"}).summary(); got != "$ a …" {
		t.Errorf("%q", got)
	}
}

// Outside a terminal pai alone is the help, actions or not.
func TestPaiAloneOutsideATerminalIsTheHelp(t *testing.T) {
	s := testStore(t)
	s.AddCommands(map[string]Command{"gs": {Line: "git status"}})
	if got := printed(t); got != usage {
		t.Errorf("%q", got)
	}
	null, err := os.Open(os.DevNull)
	if err != nil {
		t.Fatal(err)
	}
	defer null.Close()
	if atTerminal(null) {
		t.Error("/dev/null is taken for a terminal")
	}
}

// atATerminal gives the built pai a terminal and types into it.
const atATerminal = `
set timeout 20
proc await {text} {
  expect {
    -ex $text {}
    timeout { puts "\nno $text"; exit 1 }
    eof { puts "\nended before $text"; exit 1 }
  }
}
spawn $env(PAI_BIN)
await "the developer's bag"
exec $env(PAI_BIN) cmd add hello --anywhere --description "Greet someone" -- {echo hello {{who}}} 2>@1
spawn $env(PAI_BIN)
await "1  hello  Greet someone"
await "Enter to quit: "
send "\r"
expect eof
spawn $env(PAI_BIN)
await "Enter to quit: "
send "greet\r"
await "Enter to quit: "
send "1\r"
await "who: "
send "there\r"
await "hello there"
expect eof
`

func TestPaiAloneInATerminalSearchesAndRuns(t *testing.T) {
	expect, err := exec.LookPath("expect")
	if err != nil {
		t.Skip("expect is not installed, so pai is not tried in a terminal")
	}
	testStore(t)
	bin := filepath.Join(t.TempDir(), "pai")
	if out, err := exec.Command("go", "build", "-o", bin, ".").CombinedOutput(); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	t.Setenv("PAI_BIN", bin)
	run := exec.Command(expect, "-")
	run.Stdin = strings.NewReader(atATerminal)
	if out, err := run.CombinedOutput(); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
}

func TestShowPrintsAndRunsNothing(t *testing.T) {
	s := testStore(t)
	made := filepath.Join(t.TempDir(), "made")
	s.AddCommands(map[string]Command{
		"make":  {Line: "touch " + made},
		"say":   {Line: `printf '%s|' {{a}} "{{b=two}}" {{a}}`},
		"steps": {Line: "echo {{x}}\necho {{y}}"},
		"note":  {Line: "echo hi # {{z}}"},
	})
	for _, c := range []struct {
		args []string
		want string
	}{
		{[]string{"make"}, "touch " + made + "\n"},
		{[]string{"say"}, `printf '%s|' {{a}} "two" {{a}}` + "\n"},
		{[]string{"say", "one"}, `printf '%s|' one "two" one` + "\n"},
		{[]string{"say", "it's; rm x", "b c"}, `PAI_ARG_a='it'\''s; rm x'` + "\n" + `PAI_ARG_b='b c'` + "\n" +
			`printf '%s|' "${PAI_ARG_a}" "${PAI_ARG_b}" "${PAI_ARG_a}"` + "\n"},
		{[]string{"say", "1", "2", "--help", "x y"}, `set -- '--help' 'x y'` + "\n" + `printf '%s|' 1 "2" 1 "$@"` + "\n"},
		{[]string{"steps", "a b"}, "PAI_ARG_x='a b'\nset -e\necho \"${PAI_ARG_x}\"\necho {{y}}\n"},
		{[]string{"note"}, "echo hi # {{z}}\n"},
	} {
		if got := printed(t, append([]string{"show"}, c.args...)...); got != c.want {
			t.Errorf("%q: %q, want %q", c.args, got, c.want)
		}
	}
	if _, err := os.Stat(made); err == nil {
		t.Error("show ran the action")
	}
	// What it prints is what sh would be given.
	text := printed(t, "show", "say", "it's $HOME", "b c", "d e")
	if out, err := exec.Command("sh", "-c", text).Output(); err != nil || string(out) != "it's $HOME|b c|it's $HOME|d e|" {
		t.Errorf("%q %v from %q", out, err, text)
	}
	if run([]string{"show"}) == nil || run([]string{"show", "nothing"}) == nil {
		t.Error("showed what is not there")
	}
}

func TestAgentText(t *testing.T) {
	testStore(t)
	text := printed(t, "agent")
	for _, want := range []string{"pai cmd ls --json", "pai show NAME", "pai do NAME", "Never use pai get or pai export"} {
		if !strings.Contains(text, want) {
			t.Error("no", want)
		}
	}
	if run([]string{"agent", "x"}) == nil {
		t.Error("took a word")
	}
}

func TestPageKeepsTheDescription(t *testing.T) {
	s := testStore(t)
	h := handler(s, "tok", &jobs{})
	call := func(method, path, body string) string {
		t.Helper()
		r := httptest.NewRequest(method, "http://127.0.0.1"+path, strings.NewReader(body))
		r.Header.Set("X-Pai-Token", "tok")
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != http.StatusOK {
			t.Fatal(w.Code, w.Body)
		}
		return w.Body.String()
	}
	call("PUT", "/api/command", `{"name":"web","command":"npm run dev","dir":"","description":"Start it"}`)
	if c, err := s.Command("web"); err != nil || c.Description != "Start it" {
		t.Fatal(c, err)
	}
	if got := call("GET", "/api/commands", ""); !strings.Contains(got, `"description":"Start it"`) {
		t.Error(got)
	}
}

func TestImportKeepsDescriptions(t *testing.T) {
	s := testStore(t)
	dir := t.TempDir()
	file := filepath.Join(dir, "config.yaml")
	os.WriteFile(file, []byte(`aliases:
  - name: new
    command: ls
    description: "List"
  - name: bare
    command: git status
    description: The status
  - name: own
    command: pwd
    description: Theirs
  - name: clash
    command: other
    description: Theirs
`), 0o600)
	s.AddCommands(map[string]Command{
		"bare":  {Line: "git status"},
		"own":   {Line: "pwd", Description: "Mine"},
		"clash": {Line: "mine"},
	})
	// answer imports with this typed, and returns what was said.
	answer := func(text string) string {
		t.Helper()
		in := filepath.Join(dir, "answer")
		os.WriteFile(in, []byte(text), 0o600)
		f, err := os.Open(in)
		if err != nil {
			t.Fatal(err)
		}
		defer f.Close()
		said, err := os.Create(filepath.Join(dir, "said"))
		if err != nil {
			t.Fatal(err)
		}
		defer said.Close()
		oldIn, oldErr := os.Stdin, os.Stderr
		os.Stdin, os.Stderr = f, said
		defer func() { os.Stdin, os.Stderr = oldIn, oldErr }()
		run([]string{"import", "--aliasly", file})
		data, _ := os.ReadFile(said.Name())
		return string(data)
	}
	actions := func() []string {
		all, err := s.Commands()
		if err != nil {
			t.Fatal(err)
		}
		var list []string
		for _, n := range sortedKeys(all) {
			list = append(list, n+"="+all[n].Line+"/"+all[n].Description)
		}
		return list
	}
	before := actions()
	said := answer("n\n")
	if !slices.Equal(actions(), before) {
		t.Fatal("no was not heeded", actions())
	}
	for _, want := range []string{"new  ls  # List", "Will give a description to:\n  bare  The status\n",
		"2 already here", "so yours stays:\n  clash\n", "Add these 1 and describe these 1?"} {
		if !strings.Contains(said, want) {
			t.Errorf("no %q in %q", want, said)
		}
	}
	answer("y\n")
	want := []string{"bare=git status/The status", "clash=mine/", "new=ls/List", "own=pwd/Mine"}
	if got := actions(); !slices.Equal(got, want) {
		t.Errorf("%q", got)
	}
	if said := answer(""); !strings.Contains(said, "3 already here") || !strings.Contains(said, "nothing to add") {
		t.Error(said)
	}
}

func TestShowWithAnAwkwardValue(t *testing.T) {
	s := testStore(t)
	s.AddCommands(map[string]Command{"hello": {Line: "echo hello {{who}}"}})
	if got, want := printed(t, "show", "hello", "a b"), "PAI_ARG_who='a b'\necho hello \"${PAI_ARG_who}\"\n"; got != want {
		t.Errorf("%q, want %q", got, want)
	}
	// An empty value is a value, and a line break stays inside it.
	for _, value := range []string{"", "l1\nl2", strings.Repeat("long ", 20000)} {
		text := printed(t, "show", "hello", value)
		out, err := exec.Command("sh", "-c", text).Output()
		if err != nil || string(out) != "hello "+value+"\n" || strings.Contains(text, "{{who}}") {
			t.Errorf("%.40q: %.40q %v from %.80q", value, out, err, text)
		}
	}
}

func TestCommandListRefusals(t *testing.T) {
	s := testStore(t)
	for _, args := range [][]string{
		{"cmd", "ls", "--jsn"},
		{"cmd", "ls", "--json", "extra"},
		// With its text forgotten, --description would take the "--" as the text.
		{"cmd", "add", "web", "--anywhere", "--description", "--", "npm", "run"},
		{"cmd", "add", "web", "--anywhere", "--description"},
		{"cmd", "add", "--description", "x", "web", "--", "ls"},
	} {
		if run(args) == nil {
			t.Errorf("took %q", args)
		}
	}
	if all, err := s.Commands(); err != nil || len(all) != 0 {
		t.Error("saved", all, err)
	}
	// A file that cannot be read is an error, not an empty list.
	os.WriteFile(s.commandsPath(), []byte("not json"), 0o600)
	for _, args := range [][]string{{"cmd", "ls", "--json"}, {"show", "web"}} {
		if err := run(args); err == nil || !strings.Contains(err.Error(), "commands.json") {
			t.Error(args, err)
		}
	}
}
