package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"syscall"
	"time"
)

// Command is a shell line saved under a name, run in Dir with the variables that apply there.
type Command struct {
	Line        string `json:"command"`
	Dir         string `json:"dir"`
	Description string `json:"description,omitempty"` // one line saying what it is for
}

var commandRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.:-]*$`)

// The saved commands sit beside the variables.
func (s Store) commandsPath() string { return filepath.Join(filepath.Dir(s.Path), "commands.json") }

func (s Store) Commands() (map[string]Command, error) {
	all := map[string]Command{}
	data, err := os.ReadFile(s.commandsPath())
	if errors.Is(err, fs.ErrNotExist) {
		return all, nil
	}
	if err != nil {
		return nil, err
	}
	if err := json.Unmarshal(data, &all); err != nil {
		return nil, fmt.Errorf("%s: %w", s.commandsPath(), err)
	}
	return all, nil
}

func (s Store) editCommands(change func(map[string]Command) error) error {
	return locked(s.commandsPath(), func() error {
		all, err := s.Commands()
		if err != nil {
			return err
		}
		if err := change(all); err != nil {
			return err
		}
		data, err := json.MarshalIndent(all, "", "  ")
		if err != nil {
			return err
		}
		return writeAtomic(s.commandsPath(), append(data, '\n'))
	})
}

func checkCommand(name string, c Command) error {
	if !commandRe.MatchString(name) {
		return fmt.Errorf("%q is not a command name (letters, digits, - _ . :)", name)
	}
	if strings.TrimSpace(c.Line) == "" {
		return fmt.Errorf("%s: the command is empty", name)
	}
	return nil
}

// oneLine is a description as it is kept: lists give each action one line.
func oneLine(text string) string { return strings.Join(strings.Fields(text), " ") }

// AddCommands adds or replaces commands in one write.
func (s Store) AddCommands(add map[string]Command) error {
	for n, c := range add {
		if err := checkCommand(n, c); err != nil {
			return err
		}
		c.Description = oneLine(c.Description)
		add[n] = c
	}
	return s.editCommands(func(all map[string]Command) error {
		maps.Copy(all, add)
		return nil
	})
}

// SaveCommand adds or replaces a shared command.
func (s Store) SaveCommand(name string, c Command) error { return s.saveCommand("", name, c) }

// saveCommand saves into a profile's commands, or with "" into the shared ones.
func (s Store) saveCommand(profile, name string, c Command) error {
	if c.Dir != "" {
		if info, err := os.Stat(c.Dir); err != nil || !info.IsDir() {
			return fmt.Errorf("%s is not a folder", c.Dir)
		}
	}
	if profile == "" {
		return s.AddCommands(map[string]Command{name: c})
	}
	if err := checkCommand(name, c); err != nil {
		return err
	}
	c.Description = oneLine(c.Description)
	return s.editProfileCommands(profile, func(all map[string]Command) error {
		all[name] = c
		return nil
	})
}

// DeleteCommand removes a shared command.
func (s Store) DeleteCommand(name string) error { return s.deleteCommand("", name) }

func (s Store) deleteCommand(profile, name string) error {
	change := func(all map[string]Command) error {
		if _, ok := all[name]; !ok {
			return fmt.Errorf("%s: %w", name, errNotFound)
		}
		delete(all, name)
		return nil
	}
	if profile == "" {
		return s.editCommands(change)
	}
	return s.editProfileCommands(profile, change)
}

// editProfileCommands changes one profile's commands.
func (s Store) editProfileCommands(profile string, change func(map[string]Command) error) error {
	return s.editProfiles(func(p *profiles) error {
		if err := p.check(profile); err != nil {
			return err
		}
		if p.Profiles[profile] == nil {
			p.Profiles[profile] = map[string]Command{}
		}
		return change(p.Profiles[profile])
	})
}

func (s Store) Command(name string) (Command, error) {
	all, err := s.Commands()
	if err != nil {
		return Command{}, err
	}
	c, ok := all[name]
	if !ok {
		return c, fmt.Errorf("%s: %w", name, errNotFound)
	}
	return c, nil
}

// script is what the shell runs: with several lines, each is a step and the
// first one that fails ends the run.
func (c Command) script() string {
	line := strings.TrimRight(strings.ReplaceAll(c.Line, "\r\n", "\n"), "\n")
	if strings.Contains(line, "\n") {
		return "set -e\n" + line
	}
	return line
}

// scriptFor is the script with the words that filled no parameter added at its end.
func (c Command) scriptFor(extra []string) string {
	if len(extra) > 0 {
		return c.script() + ` "$@"`
	}
	return c.script()
}

// folder is where an action runs: its saved folder, or the one pai is in.
func (c Command) folder() string {
	if c.Dir != "" {
		return c.Dir
	}
	return currentDir()
}

// environ is the current environment with the variables that apply in dir on
// top. What the shell passed down stays, unless one of those has its name.
func (s Store) environ(dir string) ([]string, error) {
	vars, err := s.For(dir)
	if err != nil {
		return nil, err
	}
	var env []string
	for _, e := range os.Environ() {
		n, _, _ := strings.Cut(e, "=")
		if _, ours := vars[n]; !ours {
			env = append(env, e)
		}
	}
	for n, v := range vars {
		env = append(env, n+"="+v)
	}
	return env, nil
}

const keepOutput = 64 << 10

// job is one run started from the page; it keeps the end of its output.
type job struct {
	mu      sync.Mutex
	out     []byte
	running bool
	status  string
	proc    *exec.Cmd
	done    chan struct{}
	saved   Command // as it was when started
}

func (j *job) Write(p []byte) (int, error) {
	j.mu.Lock()
	defer j.mu.Unlock()
	j.out = append(j.out, p...)
	if len(j.out) > keepOutput {
		j.out = append([]byte(nil), j.out[len(j.out)-keepOutput:]...)
	}
	return len(p), nil
}

func (j *job) state() (running bool, status, output string) {
	j.mu.Lock()
	defer j.mu.Unlock()
	return j.running, j.status, string(j.out)
}

type jobs struct {
	mu sync.Mutex
	m  map[string]*job
}

func (js *jobs) get(name string) *job {
	js.mu.Lock()
	defer js.mu.Unlock()
	return js.m[name]
}

// active gives what is still running, by job key.
func (js *jobs) active() map[string]Command {
	js.mu.Lock()
	defer js.mu.Unlock()
	found := map[string]Command{}
	for key, j := range js.m {
		if running, _, _ := j.state(); running {
			found[key] = j.saved
		}
	}
	return found
}

// start runs the action a job key means; a shared one's key is its name.
func (js *jobs) start(s Store, name string, values map[string]string) error {
	saved, err := s.commandByKey(name)
	if err != nil {
		return err
	}
	c, given, err := saved.fill(values)
	if err != nil {
		return err
	}
	env, err := s.environ(c.folder())
	if err != nil {
		return err
	}
	js.mu.Lock()
	defer js.mu.Unlock()
	if old := js.m[name]; old != nil {
		if running, _, _ := old.state(); running {
			return fmt.Errorf("%s is already running", keyName(name))
		}
	}
	j := &job{running: true, done: make(chan struct{}), saved: saved}
	j.proc = exec.Command("sh", "-c", c.script())
	j.proc.Dir, j.proc.Env, j.proc.Stdout, j.proc.Stderr = c.Dir, append(env, given...), j, j
	j.proc.SysProcAttr = &syscall.SysProcAttr{Setpgid: true} // so Stop reaches its children
	j.proc.WaitDelay = 2 * time.Second
	if err := j.proc.Start(); err != nil {
		return err
	}
	if js.m == nil {
		js.m = map[string]*job{}
	}
	js.m[name] = j
	go func() {
		err := j.proc.Wait()
		j.mu.Lock()
		j.running, j.status = false, "finished"
		if err != nil {
			j.status = err.Error()
		}
		j.mu.Unlock()
		close(j.done)
	}()
	return nil
}

// stop asks the whole process group to end, and ends it after 3 seconds.
func (js *jobs) stop(name string) error {
	j := js.get(name)
	if j == nil {
		return fmt.Errorf("%s has not been run: %w", keyName(name), errNotFound)
	}
	if running, _, _ := j.state(); !running {
		return nil
	}
	syscall.Kill(-j.proc.Process.Pid, syscall.SIGTERM)
	select {
	case <-j.done:
	case <-time.After(3 * time.Second):
		syscall.Kill(-j.proc.Process.Pid, syscall.SIGKILL)
		<-j.done
	}
	return nil
}

func (js *jobs) stopAll() {
	js.mu.Lock()
	var names []string
	for n := range js.m {
		names = append(names, n)
	}
	js.mu.Unlock()
	for _, n := range names {
		js.stop(n)
	}
}
