package main

import (
	"errors"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"syscall"
	"text/tabwriter"
)

func cmdCommand(s Store, args []string) error {
	const help = "usage: pai cmd add NAME [--dir FOLDER] -- COMMAND | pai cmd ls | pai cmd rm NAME"
	switch {
	case len(args) == 1 && args[0] == "ls":
		all, err := s.Commands()
		if err != nil {
			return err
		}
		for _, n := range sortedKeys(all) {
			fmt.Printf("%s\t%s\t(%s)\n", n, all[n].Line, all[n].Dir)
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
		// One argument is a shell line as written; several are quoted word by word.
		line := words[0]
		if len(words) > 1 {
			quoted := make([]string, len(words))
			for i, w := range words {
				quoted[i] = shellQuote(w)
			}
			line = strings.Join(quoted, " ")
		}
		if err := s.SaveCommand(args[1], Command{line, *dir}); err != nil {
			return err
		}
		fmt.Fprintln(os.Stderr, "saved", args[1])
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
	env, err := s.environ()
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
	if len(args) > 1 {
		line += ` "$@"`
	}
	return syscall.Exec(sh, append([]string{"sh", "-c", line, args[0]}, args[1:]...), env)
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
