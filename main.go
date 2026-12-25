package main

import (
	"bufio"
	"cmp"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"slices"
	"strings"
	"syscall"
)

// version is set by scripts/build.sh.
var version = "dev"

const usage = `pai: the developer's bag.

Variables, kept in one file:

  pai set NAME          add or update; asks for the value (hidden)
  pai ls                list names (never values)
  pai get NAME          print one value
  pai rm NAME           delete one
  pai run -- COMMAND    run a command with the variables set
  eval "$(pai export)"  load them into this shell
  pai import FILE       copy variables in from a .env file
  pai backup FILE       save variables and actions in one encrypted file
  pai restore FILE      bring them back; shows the names and asks first
A variable can belong to one folder: pai set --dir FOLDER NAME, and pai rm --dir FOLDER NAME.
Only programs run for that folder, or inside it, get it.

Actions, which are commands saved under a name (buttons in pai ui):
  pai                           in a terminal: search them and run one
  pai cmd add NAME -- COMMAND   save one (runs in this folder, --dir FOLDER or --anywhere)
                                --description TEXT says what it is for
  pai cmd ls | rm NAME          list them (ls --json for programs), or delete one
  pai import --aliasly [FILE]   copy aliases in from aliasly; shows them and asks
  pai do NAME [ARGS]            run it; {{name}} and {{name=default}} take the ARGS
  pai show NAME [ARGS]          print what it would run, without running it
  pai agent                     how an AI agent finds and runs them
  eval "$(pai shell zsh)"       then type the names on their own (or bash)

Profiles, each with variables and actions of its own on top of the shared ones:
  pai profile add NAME          make one; fill it with --profile NAME on set and cmd add
  pai use NAME                  switch to it; pai use default goes back
  pai profile tie NAME [FOLDER] always use it in a folder (untie [FOLDER] ends that)
  pai profile                   list them; pai profile rm NAME deletes one, after asking

Ports:
  pai ports                     what is listening, and from which folder
  pai ports stop PORT [--force]

  pai ui                all of it in the browser
  pai version           which build this is
  pai path              where the file is (PAI_FILE overrides it)

More about one, with examples:  pai help NAME   (on a server: pai help ui)
`

func main() {
	if err := run(os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, "pai:", err)
		os.Exit(1)
	}
}

func run(args []string) error {
	if len(args) == 0 && atTerminal(os.Stdin) && atTerminal(os.Stdout) {
		if searched, err := search(); searched {
			return err
		}
	}
	if text, asked := helpFor(args); asked {
		fmt.Print(text)
		return nil
	}
	path, err := defaultPath()
	if err != nil {
		return err
	}
	s := Store{path}
	cmd, rest := args[0], args[1:]
	// `set` and `rm` take --dir FOLDER to work on that folder's variable, or
	// --profile NAME to work on that profile's.
	dir, inFolder := "", false
	profile, inProfile := "", false
	for (cmd == "set" || cmd == "rm") && len(rest) >= 3 {
		if rest[0] == "--dir" && !inFolder {
			dir, inFolder = rest[1], true
		} else if rest[0] == "--profile" && !inProfile {
			profile, inProfile = rest[1], true
		} else {
			break
		}
		rest = rest[2:]
	}
	if inFolder && inProfile {
		return errors.New("a variable belongs to a folder or to a profile: give --dir or --profile, not both")
	}
	if inProfile { // refused before a value is asked for
		p, err := s.profiles()
		if err != nil {
			return err
		}
		if err := p.check(profile); err != nil {
			return err
		}
	}
	if (cmd == "set" || cmd == "get" || cmd == "rm") && len(rest) == 1 {
		name, err := plainName(rest[0])
		if err != nil {
			return err
		}
		rest = []string{name}
	}
	switch {
	case (cmd == "set" || cmd == "rm") && len(rest) == 1 && (rest[0] == "--dir" || rest[0] == "--profile"):
		return fmt.Errorf("that is not how it is used:\n\n%s", helps[cmd])
	case cmd == "set" && len(rest) == 1:
		if !nameRe.MatchString(rest[0]) {
			return checkPair(rest[0], "")
		}
		after := "; in Keel, name it env:" + rest[0] // Keel reads shared ones only
		if inFolder {                                // refuse a folder before asking for the value
			if _, err := folderKey(dir, rest[0]); err != nil {
				return err
			}
			after = " for " + realPath(dir)
		}
		if inProfile {
			after = " for profile " + profile
		}
		value, err := readValue(rest[0])
		if err != nil {
			return err
		}
		switch {
		case inFolder:
			err = s.SetIn(dir, rest[0], value)
		case inProfile:
			err = s.SetProfile(profile, rest[0], value)
		default:
			err = s.Set(map[string]string{rest[0]: value})
		}
		if err != nil {
			return err
		}
		fmt.Fprintf(os.Stderr, "saved %s%s\n", rest[0], after)
	case cmd == "set":
		return fmt.Errorf("usage: pai set [--dir FOLDER | --profile NAME] NAME (the value is asked for, so it stays out of your shell history)")
	case cmd == "ls" && len(rest) == 0:
		return listNames(s)
	case cmd == "get" && len(rest) == 1:
		v, err := s.GetFor(currentDir(), rest[0])
		if err != nil {
			return err
		}
		fmt.Println(v)
	case cmd == "rm" && len(rest) == 1:
		if inFolder {
			if err := s.DeleteIn(dir, rest[0]); err != nil {
				return err
			}
			fmt.Fprintln(os.Stderr, "deleted", rest[0], "from", realPath(dir))
			break
		}
		if inProfile {
			if err := s.DeleteProfile(profile, rest[0]); err != nil {
				return err
			}
			fmt.Fprintln(os.Stderr, "deleted", rest[0], "from profile", profile)
			break
		}
		if err := s.Delete(rest[0]); err != nil {
			return err
		}
		fmt.Fprintln(os.Stderr, "deleted", rest[0])
	case cmd == "run":
		if len(rest) > 0 && rest[0] == "--" {
			rest = rest[1:]
		}
		if len(rest) == 0 {
			return fmt.Errorf("usage: pai run -- COMMAND")
		}
		return runWith(s, rest)
	case cmd == "export" && len(rest) == 0:
		vars, err := s.For(currentDir())
		if err != nil {
			return err
		}
		for _, n := range sortedKeys(vars) {
			fmt.Printf("export %s=%s\n", n, shellQuote(vars[n]))
		}
	case cmd == "import" && len(rest) > 0 && rest[0] == "--aliasly":
		return importAliasly(s, rest[1:])
	case cmd == "import" && len(rest) == 1:
		data, err := os.ReadFile(rest[0])
		if err != nil {
			return err
		}
		vars, skipped := parseDotenv(string(data))
		if err := s.Set(vars); err != nil {
			return err
		}
		fmt.Fprintf(os.Stderr, "imported %d (%s); skipped %d other lines\n",
			len(vars), strings.Join(sortedKeys(vars), ", "), skipped)
	case cmd == "backup":
		return cmdBackup(s, rest)
	case cmd == "restore":
		return cmdRestore(s, rest)
	case cmd == "use":
		return cmdUse(s, rest)
	case cmd == "profile":
		return cmdProfile(s, rest)
	case cmd == "cmd":
		return cmdCommand(s, rest)
	case cmd == "shell":
		return cmdShell(s, rest)
	case cmd == "do":
		return cmdDo(s, rest)
	case cmd == "show":
		return cmdShow(s, rest)
	case cmd == "agent" && len(rest) == 0:
		fmt.Print(agentText)
	case cmd == "ports":
		return cmdPorts(rest)
	case cmd == "ui":
		return serveUI(s, rest)
	case cmd == "version" || cmd == "--version":
		fmt.Println("pai", version)
	case cmd == "path" && len(rest) == 0:
		fmt.Println(s.Path)
	case helps[cmd] != "":
		return fmt.Errorf("that is not how it is used:\n\n%s", helps[cmd])
	default:
		return fmt.Errorf("there is no command %q; see pai help", cmd)
	}
	return nil
}

func shellQuote(v string) string {
	return "'" + strings.ReplaceAll(v, "'", `'\''`) + "'"
}

// listNames prints every variable in the file: a shared one by its name, a
// folder's or a profile's with that beside it.
func listNames(s Store) error {
	vars, err := s.everyVar()
	if err != nil {
		return err
	}
	// apart gives a key's name, folder and profile.
	apart := func(key string) (name, dir, profile string) {
		if name, profile, ok := splitProfileKey(key); ok {
			return name, "", profile
		}
		name, dir, _ = splitKey(key)
		return name, dir, ""
	}
	keys := sortedKeys(vars)
	slices.SortFunc(keys, func(a, b string) int {
		an, ad, ap := apart(a)
		bn, bd, bp := apart(b)
		return cmp.Or(strings.Compare(an, bn), strings.Compare(ad, bd), strings.Compare(ap, bp))
	})
	if err := s.sayProfile(); err != nil {
		return err
	}
	for _, k := range keys {
		switch name, dir, profile := apart(k); {
		case profile != "":
			fmt.Printf("%s\t(profile %s)\n", name, profile)
		case dir != "":
			fmt.Printf("%s\t(%s)\n", name, dir)
		default:
			fmt.Println(name)
		}
	}
	return nil
}

// runWith replaces this process with the command; pai's values win.
func runWith(s Store, argv []string) error {
	env, err := s.environ(currentDir())
	if err != nil {
		return err
	}
	bin, err := exec.LookPath(argv[0])
	if err != nil {
		return err
	}
	if err := s.sayProfile(); err != nil {
		return err
	}
	return syscall.Exec(bin, argv, env)
}

func stty(arg string) error {
	c := exec.Command("stty", arg)
	c.Stdin = os.Stdin
	return c.Run()
}

func isTerminal(f *os.File) bool {
	info, err := f.Stat()
	return err == nil && info.Mode()&os.ModeCharDevice != 0
}

// readValue asks on a terminal without echo, or takes one line from a pipe.
func readValue(name string) (string, error) {
	if !isTerminal(os.Stdin) {
		data, err := io.ReadAll(os.Stdin)
		return strings.TrimRight(string(data), "\r\n"), err
	}
	v, err := readHidden(fmt.Sprintf("Value for %s (hidden): ", name))
	// A terminal cuts a typed line at about 1024 bytes on macOS.
	if len(v) >= 1023 {
		return "", fmt.Errorf("too long to paste here; use: pbpaste | pai set %s, or pai ui", name)
	}
	return v, err
}

// readHidden asks on a terminal without showing what is typed.
func readHidden(prompt string) (string, error) {
	if !isTerminal(os.Stdin) {
		return "", errors.New("this asks for something hidden, so run it in a terminal")
	}
	fmt.Fprint(os.Stderr, prompt)
	if err := stty("-echo"); err != nil {
		return "", fmt.Errorf("cannot hide typing: %w", err)
	}
	stop := make(chan os.Signal, 1)
	signal.Notify(stop, os.Interrupt, syscall.SIGTERM)
	go func() {
		if _, ok := <-stop; ok {
			stty("echo")
			os.Exit(130)
		}
	}()
	line, err := bufio.NewReader(os.Stdin).ReadString('\n')
	stty("echo")
	signal.Stop(stop)
	close(stop)
	fmt.Fprintln(os.Stderr)
	if err != nil {
		return "", err
	}
	v := strings.TrimRight(line, "\r\n")
	if v == "" {
		return "", errors.New("nothing typed, so nothing done")
	}
	return v, nil
}

// ask takes one line on a terminal, shown as it is typed.
func ask(prompt string) (string, error) {
	if !isTerminal(os.Stdin) {
		return "", errors.New("not a terminal")
	}
	fmt.Fprint(os.Stderr, prompt)
	line, err := bufio.NewReader(os.Stdin).ReadString('\n')
	if line = strings.TrimRight(line, "\r\n"); line == "" && err == nil {
		err = errors.New("nothing typed")
	}
	return line, err
}

// confirm asks a yes or no question; anything but y or yes is no.
func confirm(question string) bool {
	fmt.Fprint(os.Stderr, question, " [y/N] ")
	line, _ := bufio.NewReader(os.Stdin).ReadString('\n')
	line = strings.ToLower(strings.TrimSpace(line))
	return line == "y" || line == "yes"
}
