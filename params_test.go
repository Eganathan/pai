package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestParams(t *testing.T) {
	got := Command{Line: `x {{a}} {{b=main}} {{a}} {{c=}} --format '{{.Name}}{{json .}}{{end}}'`}.params()
	want := []Param{{"a", "", true}, {"b", "main", false}, {"c", "", false}}
	if !slices.Equal(got, want) {
		t.Fatal(got)
	}
}

// Each command runs in the real sh, as actions do: a value must come out as the same text.
func TestValuesStayText(t *testing.T) {
	lines := []string{
		`printf %s {{v}}`, `printf %s "{{v}}"`, `printf %s '{{v}}'`,
		`printf %s "$(printf %s {{v}})"`, `printf %s "$(printf %s "{{v}}")"`, `(printf %s {{v}})`,
		`printf %s "it's" >/dev/null; printf %s {{v}}`, "# it's {{v}}\nprintf %s {{v}}",
		`printf %s "${NOT_SET:-"{{v}}"}"`, `printf %s "${NOT_SET:-{{v}}}"`, "printf %s \"`printf %s {{v}}`\"",
	}
	values := []string{
		`hello world`, `$(echo RAN)`, "`echo RAN`", `"; echo RAN; "`, `'; echo RAN; '`,
		`a\b`, `$HOME`, `*`, `a|b&c>d`, `it's "quoted"`, `-n`, `{{v}}`, `\`, ``,
	}
	for _, line := range lines {
		for _, v := range values {
			c, env, err := Command{Line: line}.fill(map[string]string{"v": v})
			if err != nil {
				t.Fatal(err)
			}
			run := exec.Command("sh", "-c", c.script())
			run.Env = append(os.Environ(), env...)
			out, err := run.Output()
			if err != nil || string(out) != v {
				t.Errorf("%s with %q gave %q (%v)", line, v, out, err)
			}
		}
	}
}

// Lines that mislead the quote reader may come out odd, but never run a value.
func TestValuesNeverRun(t *testing.T) {
	for _, line := range []string{
		`echo $'it\'s {{v}}'`, `echo a\ #"{{v}}`, `echo '{{v}}`, "echo (# it's\n{{v}})",
		`echo "$(case x in x) echo {{v}};; esac)"`, `echo "${X:-'{{v}}'}"`, `echo \{{v}}`,
	} {
		for _, v := range []string{`$(touch RAN)`, "`touch RAN`", `"; touch RAN; "`, `'; touch RAN; '`, `\'; touch RAN; '`, "x\ntouch RAN"} {
			c, env, err := Command{Line: line}.fill(map[string]string{"v": v})
			if err != nil {
				continue
			}
			run := exec.Command("sh", "-c", c.script())
			run.Dir, run.Env = t.TempDir(), append(os.Environ(), env...)
			run.Run()
			if _, err := os.Stat(filepath.Join(run.Dir, "RAN")); err == nil {
				t.Errorf("%q ran %q", line, v)
			}
		}
	}
}

func TestFillRefusesWhatItCannotQuote(t *testing.T) {
	for _, line := range []string{"cat <<E\n{{v}}\nE", "echo $(( {{v}} ))"} {
		if c, _, err := (Command{Line: line}).fill(map[string]string{"v": "`a b`"}); err == nil {
			t.Errorf("%q", c.Line)
		}
	}
	if _, _, err := (Command{Line: "echo {{v}}"}).fill(nil); err == nil {
		t.Error("a missing value must be refused")
	}
	// A default is the author's own text, so the shell may expand it.
	if c, _, err := (Command{Line: "ls {{d=~/x}} {{d}}"}).fill(nil); err != nil || c.Line != "ls ~/x ~/x" {
		t.Error(c, err)
	}
}

func buildPai(t *testing.T) (dir string) {
	dir = t.TempDir()
	if out, err := exec.Command("go", "build", "-o", filepath.Join(dir, "pai"), ".").CombinedOutput(); err != nil {
		t.Fatal(string(out))
	}
	return dir
}

func TestNamesTypedDirectly(t *testing.T) {
	dir := buildPai(t)
	s := Store{filepath.Join(t.TempDir(), "env")}
	add := map[string]Command{
		"greet":   {Line: "echo hi {{who}} {{mark=!}}"},
		"list-it": {Line: "printf '<%s>'"},
		"where":   {Line: "pwd"},
		"for":     {Line: "echo keyword"},
	}
	if err := s.AddCommands(add); err != nil {
		t.Fatal(err)
	}
	here, _ := filepath.EvalSymlinks(t.TempDir())
	for _, sh := range []string{"bash", "zsh"} {
		if _, err := exec.LookPath(sh); err != nil {
			continue
		}
		flag := map[string]string{"bash": "--norc", "zsh": "-f"}[sh]
		// An older alias of the same name must not win or break the line.
		c := exec.Command(sh, flag, "-c", `alias greet=false
eval "$(pai shell `+sh+`)"
greet "a b; echo RAN"
greet you '?'
list-it 'x y' z; echo
where
for i in 1; do echo loop; done
greet </dev/null || echo refused`)
		c.Dir = here
		c.Env = append(os.Environ(), "PATH="+dir+":"+os.Getenv("PATH"), "PAI_FILE="+s.Path)
		out, err := c.Output()
		want := "hi a b; echo RAN !\nhi you ?\n<x y><z>\n" + here + "\nloop\nrefused\n"
		if err != nil || string(out) != want {
			t.Errorf("%s: %v\n%s", sh, err, out)
		}
	}
}

func TestHides(t *testing.T) {
	for name, want := range map[string]string{"ls": "ls", "cd": "builtin", "for": "pai do", "pai": "pai do", "gs-no-such": ""} {
		if got := hides(name); (want == "") != (got == "") || !strings.Contains(got, want) {
			t.Errorf("%s: %q", name, got)
		}
	}
}
