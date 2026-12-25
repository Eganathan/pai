package main

import (
	"errors"
	"fmt"
	"io"
	"os"
	"slices"
	"strconv"
	"strings"
)

// What helps to find and check an action: the search that `pai` alone opens,
// `pai show` and `pai agent`.

// atTerminal says whether a person is at f. /dev/null is a device too, but
// nobody is at it.
func atTerminal(f *os.File) bool {
	info, err := f.Stat()
	null, nerr := os.Stat(os.DevNull)
	return err == nil && nerr == nil && isTerminal(f) && !os.SameFile(info, null)
}

// search is `pai` alone in a terminal. With no actions there is nothing to
// search: it says it did not, and pai prints its help.
func search() (searched bool, err error) {
	path, err := defaultPath()
	if err != nil {
		return false, nil
	}
	s := Store{path}
	all, _, err := s.CommandsFor(currentDir())
	if err != nil || len(all) == 0 {
		return err != nil, err
	}
	name, err := pick(all, os.Stdin, os.Stdout)
	if err != nil || name == "" {
		return true, err
	}
	return true, cmdDo(s, []string{name})
}

// pick lists the actions and searches them until a number or an empty line is
// typed. It returns the action to run, or "" to quit.
func pick(all map[string]Command, in io.Reader, out io.Writer) (string, error) {
	shown := sortedKeys(all)
	list := func() {
		width := 0
		for _, n := range shown {
			width = max(width, len(n))
		}
		for i, n := range shown {
			fmt.Fprintf(out, "%3d  %-*s  %s\n", i+1, width, n, all[n].summary())
		}
	}
	fmt.Fprintln(out, "Your actions. For everything else pai does: pai help")
	list()
	for {
		fmt.Fprint(out, "Words to search, a number to run, Enter to quit: ")
		line, err := readLine(in)
		line = strings.TrimSpace(line)
		if line == "" {
			if errors.Is(err, io.EOF) {
				fmt.Fprintln(out)
				err = nil
			}
			return "", err
		}
		if n, err := strconv.Atoi(line); err == nil && n >= 1 && n <= len(shown) {
			return shown[n-1], nil
		}
		if found := matching(all, line); len(found) > 0 {
			shown = found
			list()
		} else {
			fmt.Fprintf(out, "Nothing matches %q.\n", line)
		}
	}
}

// readLine takes one line and nothing after it: the rest is left for what the
// action asks, and for the action itself.
func readLine(r io.Reader) (string, error) {
	var line []byte
	b := make([]byte, 1)
	for {
		n, err := r.Read(b)
		if n == 1 {
			if b[0] == '\n' {
				return string(line), nil
			}
			line = append(line, b[0])
		}
		if err != nil {
			return string(line), err
		}
	}
}

// matching names the actions that have every typed word in their name,
// description or command.
func matching(all map[string]Command, typed string) []string {
	words := strings.Fields(strings.ToLower(typed))
	var found []string
	for _, n := range sortedKeys(all) {
		text := strings.ToLower(n + "\n" + all[n].Description + "\n" + all[n].Line)
		if !slices.ContainsFunc(words, func(w string) bool { return !strings.Contains(text, w) }) {
			found = append(found, n)
		}
	}
	return found
}

// summary is what the search shows beside a name: the description, else the
// command itself.
func (c Command) summary() string {
	if c.Description != "" {
		return c.Description
	}
	first, rest, _ := strings.Cut(strings.TrimSpace(c.Line), "\n")
	if rest != "" {
		first += " …"
	}
	return "$ " + first
}

func cmdShow(s Store, args []string) error {
	if len(args) == 0 {
		return errors.New("usage: pai show NAME [ARGS...]")
	}
	c, err := s.CommandFor(currentDir(), args[0])
	if err != nil {
		return err
	}
	text, err := c.preview(args[1:])
	if err != nil {
		return err
	}
	fmt.Print(text)
	return nil
}

// preview is what pai do would give sh for these words: the variables that carry
// values, the words left over, then the script. A required value that is not
// given stays as {{name}}.
func (c Command) preview(words []string) (string, error) {
	values, extra := c.take(words)
	var back []string // pairs for strings.NewReplacer
	for _, p := range c.params() {
		if _, given := values[p.Name]; !given && p.Required {
			// A plain word goes into the line as it is, so it can be found again.
			mark := "pai.missing." + p.Name + "."
			values[p.Name] = mark
			back = append(back, mark, "{{"+p.Name+"}}")
		}
	}
	filled, env, err := c.fill(values)
	if err != nil {
		return "", err
	}
	var lines []string
	for _, e := range env {
		name, value, _ := strings.Cut(e, "=")
		if line := name + "=" + shellQuote(value); !slices.Contains(lines, line) {
			lines = append(lines, line)
		}
	}
	if len(extra) > 0 {
		set := "set --"
		for _, w := range extra {
			set += " " + shellQuote(w)
		}
		lines = append(lines, set)
	}
	lines = append(lines, strings.NewReplacer(back...).Replace(filled.scriptFor(extra)))
	return strings.Join(lines, "\n") + "\n", nil
}

// agentText is what `pai agent` prints.
const agentText = `This computer has saved commands, called actions, kept by the program pai. To use one:

1. Find it:   pai cmd ls --json
   It lists each action's name, description, command, dir (the folder it runs in; "" means the folder
   you are in) and params (the values it takes, in order; a "required" one must be given).
2. Check it:  pai show NAME [ARGS]
   It prints what would run, and runs nothing. A {{name}} left in it is a value still missing.
3. Run it:    pai do NAME [ARGS]
   Give every required value: without a terminal pai cannot ask for one.

Never use pai get or pai export to read values: they print secrets. An action is given the variables
it needs when it runs, so you do not need to see them.
`
