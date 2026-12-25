package main

import (
	"strings"
	"testing"
)

func TestEveryCommandHasHelp(t *testing.T) {
	for _, name := range []string{"set", "ls", "get", "rm", "run", "export", "import", "backup", "restore", "use", "profile", "cmd", "do", "show", "agent", "shell", "ports", "ui", "path", "version"} {
		for _, args := range [][]string{{name, "--help"}, {name, "-h"}, {"help", name}} {
			text, ok := helpFor(args)
			if !ok || !strings.Contains(text, "pai "+name) {
				t.Errorf("%v: %v %q", args, ok, text)
			}
		}
		if !strings.Contains(usage, "pai "+name) {
			t.Errorf("pai help does not name %s", name)
		}
	}
	if text, ok := helpFor([]string{"cmd", "add", "--help"}); !ok || !strings.Contains(text, "--anywhere") {
		t.Error("help inside a command")
	}
}

func TestHelpOfTheCommandBeingRunIsItsOwn(t *testing.T) {
	for _, args := range [][]string{{"run", "--", "ls", "--help"}, {"run", "ls", "--help"}, {"do", "gc", "--help"}, {"show", "gc", "--help"}, {"show", "gc", "x", "-h"}, {"cmd", "add", "x", "--", "ls", "-h"}, {"nothing", "--help"}} {
		if _, ok := helpFor(args); ok {
			t.Errorf("%v was taken as a question to pai", args)
		}
	}
}

func TestOnAServerItSaysHowToOpenThePage(t *testing.T) {
	t.Setenv("USER", "dev")
	t.Setenv("SSH_CONNECTION", "")
	if overSSH(4724) != "" {
		t.Error("said on the person's own computer")
	}
	t.Setenv("SSH_CONNECTION", "192.0.2.1 50000 192.0.2.7 22")
	if text := overSSH(4724); !strings.Contains(text, "ssh -L 4724:127.0.0.1:4724 dev@192.0.2.7") {
		t.Error(text)
	}
	t.Setenv("SSH_CONNECTION", "192.0.2.1 50000 192.0.2.7 2222")
	if text := overSSH(9); !strings.Contains(text, "ssh -p 2222 -L 9:127.0.0.1:9 dev@") {
		t.Error(text)
	}
}
