package main

import (
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"syscall"
)

var nameRe = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)

var errNotFound = errors.New("not set")

// Store is one file of NAME=value lines. A value is everything after the first
// "=", taken literally: no quoting, no escapes, no expansion.
type Store struct{ Path string }

func defaultPath() (string, error) {
	if p := os.Getenv("PAI_FILE"); p != "" {
		return p, nil
	}
	base := os.Getenv("XDG_CONFIG_HOME")
	if base == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return "", err
		}
		base = filepath.Join(home, ".config")
	}
	return filepath.Join(base, "pai", "env"), nil
}

func (s Store) lines() ([]string, error) {
	data, err := os.ReadFile(s.Path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	text := strings.TrimSuffix(string(data), "\n")
	if text == "" {
		return nil, nil
	}
	return strings.Split(text, "\n"), nil
}

func parseLine(line string) (name, value string, ok bool) {
	name, value, ok = strings.Cut(strings.TrimSuffix(line, "\r"), "=")
	if !ok || !nameRe.MatchString(name) {
		return "", "", false
	}
	return name, value, true
}

// All returns every variable. A later line wins over an earlier one.
func (s Store) All() (map[string]string, error) {
	lines, err := s.lines()
	if err != nil {
		return nil, err
	}
	vars := map[string]string{}
	for _, l := range lines {
		if n, v, ok := parseLine(l); ok {
			vars[n] = v
		}
	}
	return vars, nil
}

func (s Store) Names() ([]string, error) {
	vars, err := s.All()
	if err != nil {
		return nil, err
	}
	return sortedKeys(vars), nil
}

func (s Store) Get(name string) (string, error) {
	vars, err := s.All()
	if err != nil {
		return "", err
	}
	v, ok := vars[name]
	if !ok {
		return "", fmt.Errorf("%s: %w", name, errNotFound)
	}
	return v, nil
}

// plainName takes a name as Keel writes it: env:NAME is NAME here.
func plainName(name string) (string, error) {
	name = strings.TrimSpace(name)
	if strings.HasPrefix(name, "keychain:") {
		return "", fmt.Errorf("%s is kept in the system's keychain, not in pai", name)
	}
	return strings.TrimPrefix(name, "env:"), nil
}

func checkPair(name, value string) error {
	if !nameRe.MatchString(name) {
		return fmt.Errorf("%q is not a variable name (letters, digits and _, not starting with a digit)", name)
	}
	if strings.ContainsAny(value, "\n\r\x00") {
		return errors.New("a value must be a single line")
	}
	return nil
}

// Set adds or replaces variables in one write.
func (s Store) Set(pairs map[string]string) error {
	for n, v := range pairs {
		if err := checkPair(n, v); err != nil {
			return err
		}
	}
	return s.edit(func(lines []string) ([]string, error) {
		done := map[string]bool{}
		var out []string
		for _, l := range lines {
			n, _, ok := parseLine(l)
			v, changing := pairs[n]
			if !ok || !changing {
				out = append(out, l)
			} else if !done[n] {
				out = append(out, n+"="+v)
				done[n] = true
			}
		}
		for _, n := range sortedKeys(pairs) {
			if !done[n] {
				out = append(out, n+"="+pairs[n])
			}
		}
		return out, nil
	})
}

func (s Store) Delete(name string) error {
	return s.edit(func(lines []string) ([]string, error) {
		var out []string
		found := false
		for _, l := range lines {
			if n, _, ok := parseLine(l); ok && n == name {
				found = true
				continue
			}
			out = append(out, l)
		}
		if !found {
			return nil, fmt.Errorf("%s: %w", name, errNotFound)
		}
		return out, nil
	})
}

// locked runs f while holding the lock for path, so the CLI and the web page
// cannot overwrite each other.
func locked(path string, f func() error) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	lock, err := os.OpenFile(path+".lock", os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return err
	}
	defer lock.Close()
	if err := syscall.Flock(int(lock.Fd()), syscall.LOCK_EX); err != nil {
		return err
	}
	return f()
}

// writeAtomic replaces a file in one step, readable only by its owner.
func writeAtomic(path string, data []byte) error {
	if real, err := filepath.EvalSymlinks(path); err == nil {
		path = real
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".pai-*") // created 0600
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if _, err = tmp.Write(data); err == nil {
		err = tmp.Sync()
	}
	if cerr := tmp.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return err
	}
	return os.Rename(tmp.Name(), path)
}

func (s Store) edit(change func([]string) ([]string, error)) error {
	return locked(s.Path, func() error {
		lines, err := s.lines()
		if err != nil {
			return err
		}
		if lines, err = change(lines); err != nil {
			return err
		}
		body := strings.Join(lines, "\n")
		if body != "" {
			body += "\n"
		}
		return writeAtomic(s.Path, []byte(body))
	})
}

func sortedKeys[V any](m map[string]V) []string {
	// Never nil, so an empty list reaches the page as [] and not null.
	return slices.AppendSeq(make([]string, 0, len(m)), slices.Values(slices.Sorted(maps.Keys(m))))
}

// parseDotenv reads an ordinary .env or shell file for import: "export " and
// one pair of surrounding quotes are removed. Nothing is expanded.
func parseDotenv(text string) (vars map[string]string, skipped int) {
	vars = map[string]string{}
	for _, l := range strings.Split(text, "\n") {
		l = strings.TrimSpace(l)
		if l == "" || strings.HasPrefix(l, "#") {
			continue
		}
		n, v, ok := parseLine(strings.TrimSpace(strings.TrimPrefix(l, "export ")))
		if !ok {
			skipped++
			continue
		}
		if len(v) >= 2 && (v[0] == '"' || v[0] == '\'') && v[len(v)-1] == v[0] {
			v = v[1 : len(v)-1]
		}
		vars[n] = v
	}
	return vars, skipped
}
