package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const aliaslySample = `# made up
version: 1
settings:
    shell: /bin/zsh
    verbose: false
aliases:
    - name: gs
      command: git status   # short
      description: 'It''s: the status'
    - name: gc
      command: git commit -am "{{message}}"
      params:
        - name: message
          description: "Say \"what\""
          required: true
    - name: gp
      command: 'git push origin {{branch}}'
      params:
      - name: branch
        required: false
        default: main
    - name: steps
      command: |-
        echo one # kept

        echo {{x}}
      params:
        - name: x
          required: false
    - name: serve
      command: "echo \"a\\tb\" {{port}}"
      params:
        - {name: port}
`

func TestReadAliasly(t *testing.T) {
	if _, err := readAliasly(aliaslySample); err == nil || !strings.Contains(err.Error(), "line 33") {
		t.Fatal("a form it does not know must be refused with its line:", err)
	}
	sample := strings.Replace(aliaslySample, "{name: port}", "name: port\n          default: \"8000\"", 1)
	list, err := readAliasly(sample)
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]string{
		"gs": "git status", "gc": `git commit -am "{{message}}"`, "gp": "git push origin {{branch=main}}",
		"steps": "echo one # kept\n\necho {{x=}}", "serve": `echo "a\tb" {{port=8000}}`,
	}
	if len(list) != len(want) {
		t.Fatal(list)
	}
	for _, a := range list {
		c, err := a.action()
		if err != nil || c.Line != want[a.name] || c.Dir != "" {
			t.Errorf("%s: %q %v", a.name, c.Line, err)
		}
	}
	for _, bad := range []string{"aliases:\n  - name: a\n    command: >\n      x\n", "aliases:\n\t- name: a\n", "aliases:\n  - name: a\n    command: one\n      two\n", "hello\n", "aliases:\n  - name: 'open\n"} {
		if _, err := readAliasly(bad); err == nil {
			t.Errorf("took %q", bad)
		}
	}
}

func TestAliasesThatDoNotFit(t *testing.T) {
	for _, a := range []aliaslyAlias{
		{name: "raw", command: "ls {{f}}", params: []aliaslyParam{{name: "f", raw: true}}},
		{name: "order", command: "cp {{b}} {{a}}", params: []aliaslyParam{{name: "a"}, {name: "b"}}},
		{name: "unused", command: "ls", params: []aliaslyParam{{name: "a"}}},
		{name: "loose", command: "echo {{undefined}}"},
		{name: "_x", command: "ls"},
		{name: "brace", command: "echo {{a}}", params: []aliaslyParam{{name: "a", def: "x}}y"}}},
	} {
		if c, err := a.action(); err == nil {
			t.Errorf("%s: %q", a.name, c.Line)
		}
	}
}

func TestImportAliaslyAsksAndKeepsBothSides(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("PAI_FILE", filepath.Join(dir, "env"))
	t.Setenv("ALIASLY_CONFIG_DIR", dir)
	file := filepath.Join(dir, "config.yaml")
	text := "aliases:\n  - name: gs\n    command: git status\n  - name: web\n    command: other\n"
	os.WriteFile(file, []byte(text), 0o600)
	s := Store{filepath.Join(dir, "env")}
	if err := s.AddCommands(map[string]Command{"web": {Line: "mine"}}); err != nil {
		t.Fatal(err)
	}
	answer := func(text string) error {
		in := filepath.Join(dir, "answer")
		os.WriteFile(in, []byte(text), 0o600)
		f, err := os.Open(in)
		if err != nil {
			t.Fatal(err)
		}
		defer f.Close()
		old := os.Stdin
		os.Stdin = f
		defer func() { os.Stdin = old }()
		return run([]string{"import", "--aliasly"})
	}
	if answer("n\n") == nil {
		t.Fatal("no is an answer")
	}
	if all, _ := s.Commands(); len(all) != 1 {
		t.Fatal(all)
	}
	if err := answer("y\n"); err != nil {
		t.Fatal(err)
	}
	all, _ := s.Commands()
	if len(all) != 2 || all["gs"].Line != "git status" || all["web"].Line != "mine" {
		t.Fatal(all)
	}
	if data, _ := os.ReadFile(file); string(data) != text {
		t.Fatal("aliasly's file changed")
	}
}
