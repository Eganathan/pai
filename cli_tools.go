package main

import (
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
	const help = "usage: pai cmd add NAME [--dir FOLDER | --anywhere] -- COMMAND | pai cmd ls | pai cmd rm NAME"
	switch {
	case len(args) == 1 && args[0] == "ls":
		all, err := s.Commands()
		if err != nil {
			return err
		}
		for _, n := range sortedKeys(all) {
			dir := all[n].Dir
			if dir == "" {
				dir = "wherever you are"
			}
			fmt.Printf("%s\t%s\t(%s)\n", n, all[n].Line, dir)
		}
	case len(args) == 2 && args[0] == "rm":
		return s.DeleteCommand(args[1])
	case len(args) >= 3 && args[0] == "add":
		wd, err := os.Getwd()
		if err != nil {
			return err
		}
		f := flag.NewFlagSet("cmd add", flag.ContinueOnError)
		dir := f.String("dir", wd, "folder to run in")
		anywhere := f.Bool("anywhere", false, "run in the folder you are in at the time")
		if err := f.Parse(args[2:]); err != nil {
			return err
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
		if err := s.SaveCommand(args[1], Command{line, folder}); err != nil {
			return err
		}
		fmt.Fprintln(os.Stderr, "saved", args[1])
		if warning := hides(args[1]); warning != "" {
			fmt.Fprintln(os.Stderr, "note:", warning)
		}
	default:
		return errors.New(help)
	}
	return nil
}

// cmdDo replaces pai with the saved command; extra words are passed to it.
func cmdDo(s Store, args []string) error {
	if len(args) == 0 {
		return errors.New("usage: pai do NAME [ARGS...]")
	}
	c, err := s.Command(args[0])
	if err != nil {
		return err
	}
	// Words fill the parameters in order; the rest are added at the end.
	extra := args[1:]
	values := map[string]string{}
	for _, p := range c.params() {
		if len(extra) > 0 {
			values[p.Name], extra = extra[0], extra[1:]
		} else if p.Required {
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
	line := c.script()
	if len(extra) > 0 {
		line += ` "$@"`
	}
	return syscall.Exec(sh, append([]string{"sh", "-c", line, args[0]}, extra...), append(env, given...))
}

func cmdShell(s Store, args []string) error {
	if len(args) != 1 || (args[0] != "zsh" && args[0] != "bash") {
		return errors.New("usage: eval \"$(pai shell zsh)\" (or bash), as a line in ~/.zshrc or ~/.bashrc")
	}
	all, err := s.Commands()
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
