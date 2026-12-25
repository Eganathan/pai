package main

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"text/tabwriter"
)

func cmdCommand(s Store, args []string) error {
	const help = "usage: pai cmd add NAME [--dir FOLDER | --anywhere] [--description TEXT] [--profile NAME] -- COMMAND" +
		" | pai cmd ls [--json] | pai cmd rm [--profile NAME] NAME"
	switch {
	case len(args) == 2 && args[0] == "ls" && args[1] == "--json":
		return listJSON(s)
	case len(args) == 1 && args[0] == "ls":
		all, _, err := s.CommandsFor(currentDir())
		if err != nil {
			return err
		}
		if err := s.sayProfile(); err != nil {
			return err
		}
		for _, n := range sortedKeys(all) {
			dir := all[n].Dir
			if dir == "" {
				dir = "wherever you are"
			}
			fmt.Printf("%s\t%s\t(%s)", n, all[n].Line, dir)
			if all[n].Description != "" {
				fmt.Printf("\t%s", all[n].Description)
			}
			fmt.Println()
		}
	case len(args) == 2 && args[0] == "rm" && args[1] != "--profile":
		return s.DeleteCommand(args[1])
	case len(args) == 4 && args[0] == "rm" && (args[1] == "--profile" || args[2] == "--profile"):
		name, profile := args[1], args[3]
		if args[1] == "--profile" {
			profile, name = args[2], args[3]
		}
		p, err := s.profiles()
		if err != nil {
			return err
		}
		if err := p.check(profile); err != nil {
			return err
		}
		return s.deleteCommand(profile, name)
	case len(args) >= 3 && args[0] == "add":
		wd, err := os.Getwd()
		if err != nil {
			return err
		}
		f := flag.NewFlagSet("cmd add", flag.ContinueOnError)
		dir := f.String("dir", wd, "folder to run in")
		anywhere := f.Bool("anywhere", false, "run in the folder you are in at the time")
		description := f.String("description", "", "what it is for")
		profile := f.String("profile", "", "the profile to save it in")
		if err := f.Parse(args[2:]); err != nil {
			return err
		}
		if *description == "--" {
			return errors.New("--description needs its text before the --")
		}
		if *profile == "--" {
			return errors.New("--profile needs its name before the --")
		}
		words := f.Args()
		if len(words) > 0 && words[0] == "--" {
			words = words[1:]
		}
		if len(words) == 0 {
			return errors.New(help)
		}
		folder := ""
		if !*anywhere {
			if folder, err = filepath.Abs(*dir); err != nil {
				return err
			}
		}
		// One argument is a shell line as written; several are quoted word by word.
		line := words[0]
		if len(words) > 1 {
			quoted := make([]string, len(words))
			for i, w := range words {
				quoted[i] = shellQuote(w)
			}
			line = strings.Join(quoted, " ")
		}
		// Saving an action again keeps its description unless a new one is given.
		given := map[string]bool{}
		f.Visit(func(set *flag.Flag) { given[set.Name] = true })
		set, err := s.Commands()
		if err != nil {
			return err
		}
		saved := args[1]
		if given["profile"] {
			p, err := s.profiles()
			if err != nil {
				return err
			}
			if err := p.check(*profile); err != nil {
				return err
			}
			set, saved = p.Profiles[*profile], saved+" in profile "+*profile
		}
		if !given["description"] {
			*description = set[args[1]].Description
		}
		if err := s.saveCommand(*profile, args[1], Command{Line: line, Dir: folder, Description: *description}); err != nil {
			return err
		}
		fmt.Fprintln(os.Stderr, "saved", saved)
		if warning := hides(args[1]); warning != "" {
			fmt.Fprintln(os.Stderr, "note:", warning)
		}
	default:
		return errors.New(help)
	}
	return nil
}

// listJSON prints the actions for a program to read.
func listJSON(s Store) error {
	all, from, err := s.CommandsFor(currentDir())
	if err != nil {
		return err
	}
	if err := s.sayProfile(); err != nil {
		return err
	}
	type action struct {
		Name        string  `json:"name"`
		Description string  `json:"description"`
		Command     string  `json:"command"`
		Dir         string  `json:"dir"`
		Params      []Param `json:"params"`
		Profile     string  `json:"profile,omitempty"` // left out for a shared one
	}
	list := []action{} // never nil, so no actions is [] and not null
	for _, n := range sortedKeys(all) {
		c := all[n]
		list = append(list, action{n, c.Description, c.Line, c.Dir, c.params(), from[n]})
	}
	out := json.NewEncoder(os.Stdout)
	out.SetEscapeHTML(false) // && and > stay as they are typed
	out.SetIndent("", "  ")
	return out.Encode(list)
}

// take fills an action's parameters with words, in order; the words left over are extra.
func (c Command) take(words []string) (values map[string]string, extra []string) {
	values = map[string]string{}
	for _, p := range c.params() {
		if len(words) > 0 {
			values[p.Name], words = words[0], words[1:]
		}
	}
	return values, words
}

// cmdDo replaces pai with the saved command; extra words are passed to it.
func cmdDo(s Store, args []string) error {
	if len(args) == 0 {
		return errors.New("usage: pai do NAME [ARGS...]")
	}
	c, err := s.CommandFor(currentDir(), args[0])
	if err != nil {
		return err
	}
	values, extra := c.take(args[1:])
	for _, p := range c.params() {
		if _, given := values[p.Name]; !given && p.Required {
			if values[p.Name], err = ask(p.Name + ": "); err != nil {
				return fmt.Errorf("%s needs a value for %s", args[0], p.Name)
			}
		}
	}
	c, given, err := c.fill(values)
	if err != nil {
		return err
	}
	env, err := s.environ(c.folder())
	if err != nil {
		return err
	}
	if c.Dir != "" {
		if err := os.Chdir(c.Dir); err != nil {
			return err
		}
	}
	sh, err := exec.LookPath("sh")
	if err != nil {
		return err
	}
	return syscall.Exec(sh, append([]string{"sh", "-c", c.scriptFor(extra), args[0]}, extra...), append(env, given...))
}

func cmdShell(s Store, args []string) error {
	if len(args) != 1 || (args[0] != "zsh" && args[0] != "bash") {
		return errors.New("usage: eval \"$(pai shell zsh)\" (or bash), as a line in ~/.zshrc or ~/.bashrc")
	}
	all, err := s.anyCommands()
	if err != nil {
		return err
	}
	fmt.Print(shellFunctions(all))
	return nil
}

func cmdPorts(args []string) error {
	if len(args) == 0 {
		all, err := listeners()
		if err != nil {
			return err
		}
		w := tabwriter.NewWriter(os.Stdout, 0, 0, 2, ' ', 0)
		fmt.Fprintln(w, "PORT\tPID\tPROGRAM\tRUNNING FOR\tFOLDER")
		for _, l := range all {
			if l.PID == 0 {
				fmt.Fprintf(w, "%d\t-\tanother user's program\t\t\n", l.Port)
				continue
			}
			fmt.Fprintf(w, "%d\t%d\t%s\t%s\t%s\n", l.Port, l.PID, l.Name, l.Age, l.Dir)
		}
		return w.Flush()
	}
	const help = "usage: pai ports | pai ports stop PORT [--force]"
	force := len(args) == 3 && args[2] == "--force"
	if args[0] != "stop" || !(len(args) == 2 || force) {
		return errors.New(help)
	}
	port, err := strconv.Atoi(args[1])
	if err != nil {
		return errors.New(help)
	}
	stopped, err := stopPort(port, 0, force)
	for _, l := range stopped {
		fmt.Fprintf(os.Stderr, "stopped %s (%d) on port %d\n", l.Name, l.PID, l.Port)
	}
	if errors.Is(err, errStillRunning) {
		return fmt.Errorf("%w; try: pai ports stop %d --force", err, port)
	}
	return err
}
