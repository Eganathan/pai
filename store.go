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
//
// A line NAME@/folder=value belongs to that folder, and NAME@+work=value to the
// profile work. What is before the "=" is the variable's key: NAME for a shared
// one, else NAME@/folder or NAME@+work.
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

func parseLine(line string) (key, value string, ok bool) {
	key, value, ok = strings.Cut(strings.TrimSuffix(line, "\r"), "=")
	_, _, plain := splitKey(key)
	_, _, profiled := splitProfileKey(key)
	if !ok || !plain && !profiled {
		return "", "", false
	}
	return key, value, true
}

// splitKey takes NAME or NAME@/folder apart; dir is "" for a shared variable.
func splitKey(key string) (name, dir string, ok bool) {
	name, dir, scoped := strings.Cut(key, "@")
	ok = nameRe.MatchString(name) && (!scoped || filepath.IsAbs(dir) && !strings.ContainsAny(dir, "=\n\r\x00"))
	return name, dir, ok
}

// All returns the shared variables and the folders' by their keys. Profiles'
// ones are left out; everyVar has them too.
func (s Store) All() (map[string]string, error) {
	vars, err := s.keys()
	maps.DeleteFunc(vars, func(key, _ string) bool {
		_, _, ok := splitKey(key)
		return !ok
	})
	return vars, err
}

// keys returns every line pai reads, by its key, whether or not its profile is
// still there. A later line wins over an earlier one.
func (s Store) keys() (map[string]string, error) {
	lines, err := s.lines()
	if err != nil {
		return nil, err
	}
	vars := map[string]string{}
	for _, l := range lines {
		if k, v, ok := parseLine(l); ok {
			vars[k] = v
		}
	}
	return vars, nil
}

// For returns the variables that apply in a folder, by name: the shared ones,
// then those of its profile, then those of the folder and of its parents, where
// the nearest folder wins. With "" no folder's apply. Folders are compared as the
// files they are, so a symlink to a folder is that folder.
func (s Store) For(dir string) (map[string]string, error) {
	lines, err := s.lines()
	if err != nil {
		return nil, err
	}
	active, err := s.profileFor(dir)
	if err != nil {
		return nil, err
	}
	above := foldersUp(dir)
	vars, from := map[string]string{}, map[string]int{}
	for _, l := range lines {
		key, v, ok := parseLine(l)
		if !ok {
			continue
		}
		name, profile, profiled := splitProfileKey(key)
		far := len(above) + 1 // shared is the farthest, and a profile next to it
		if profiled {
			if profile != active {
				continue
			}
			far = len(above)
		} else {
			var folder string
			if name, folder, _ = splitKey(key); folder != "" {
				info, err := os.Stat(folder)
				if err != nil {
					continue
				}
				far = slices.IndexFunc(above, func(a os.FileInfo) bool { return a != nil && os.SameFile(a, info) })
				if far < 0 {
					continue
				}
			}
		}
		if best, seen := from[name]; !seen || far <= best {
			vars[name], from[name] = v, far
		}
	}
	return vars, nil
}

// foldersUp is a folder, then each parent up to the root, as the files they are,
// with nil for one that is gone. There are none for "".
func foldersUp(dir string) (above []os.FileInfo) {
	if dir == "" {
		return nil
	}
	for at := realPath(dir); ; at = filepath.Dir(at) {
		info, _ := os.Stat(at)
		above = append(above, info)
		if at == filepath.Dir(at) {
			return above
		}
	}
}

// currentDir is the folder pai was called in, or "" when there is none left.
func currentDir() string {
	dir, err := os.Getwd()
	if err != nil {
		return ""
	}
	return dir
}

// realPath is a path in full with its symlinks followed, as far as it exists.
// What has been deleted is kept as written.
func realPath(path string) string {
	if !filepath.IsAbs(path) {
		here := currentDir()
		if here == "" {
			return path
		}
		// Not filepath.Join: ".." must be read after the symlink before it.
		path = realPath(here) + string(filepath.Separator) + path
	}
	if real, err := filepath.EvalSymlinks(path); err == nil {
		return real
	}
	// Not filepath.Dir: it would read ".." before the symlink in front of it.
	trimmed := strings.TrimRight(path, string(filepath.Separator))
	if trimmed == "" {
		return filepath.Clean(path)
	}
	parent, last := filepath.Split(trimmed)
	return filepath.Join(realPath(parent), last)
}

// folderKey is the key to save a folder's variable under. The folder must be there.
func folderKey(dir, name string) (string, error) {
	if dir == "" {
		return "", errors.New("--dir needs a folder")
	}
	if info, err := os.Stat(dir); err != nil || !info.IsDir() {
		return "", fmt.Errorf("%s is not a folder", dir)
	}
	key := name + "@" + realPath(dir)
	if _, _, ok := splitKey(key); !ok {
		return "", fmt.Errorf("%q cannot have variables of its own: its path has = or a line break in it", realPath(dir))
	}
	return key, nil
}

// sameFolder says whether two paths are one folder, which may have been deleted.
func sameFolder(a, b string) bool {
	if realPath(a) == realPath(b) {
		return true
	}
	ai, aerr := os.Stat(a)
	bi, berr := os.Stat(b)
	return aerr == nil && berr == nil && os.SameFile(ai, bi)
}

// sameKey says whether two keys are one variable: equal, or one name in one
// folder whose path is written two ways.
func sameKey(a, b string) bool {
	if a == b {
		return true
	}
	an, ad, aok := splitKey(a)
	bn, bd, bok := splitKey(b)
	return aok && bok && an == bn && ad != "" && bd != "" && sameFolder(ad, bd)
}

// Names lists the shared variables.
func (s Store) Names() ([]string, error) {
	vars, err := s.All()
	if err != nil {
		return nil, err
	}
	maps.DeleteFunc(vars, func(key, _ string) bool { return !nameRe.MatchString(key) })
	return sortedKeys(vars), nil
}

// Get is the value of a shared variable.
func (s Store) Get(name string) (string, error) {
	vars, err := s.All()
	if err != nil {
		return "", err
	}
	v, ok := vars[name]
	if !ok || !nameRe.MatchString(name) {
		return "", fmt.Errorf("%s: %w", name, errNotFound)
	}
	return v, nil
}

// GetFor is the value a variable has in a folder.
func (s Store) GetFor(dir, name string) (string, error) {
	vars, err := s.For(dir)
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

// Set adds or replaces shared variables in one write.
func (s Store) Set(pairs map[string]string) error {
	for n, v := range pairs {
		if err := checkPair(n, v); err != nil {
			return err
		}
	}
	return s.put(pairs)
}

// SetIn adds or replaces a folder's variable.
func (s Store) SetIn(dir, name, value string) error {
	if err := checkPair(name, value); err != nil {
		return err
	}
	key, err := folderKey(dir, name)
	if err != nil {
		return err
	}
	return s.put(map[string]string{key: value})
}

// put writes checked keys, each in place of the lines of that variable.
func (s Store) put(pairs map[string]string) error {
	return s.edit(func(lines []string) ([]string, error) {
		keys := sortedKeys(pairs)
		done := map[string]bool{}
		var out []string
		for _, l := range lines {
			k, _, ok := parseLine(l)
			i := -1
			if ok {
				i = slices.IndexFunc(keys, func(want string) bool { return sameKey(k, want) })
			}
			if i < 0 {
				out = append(out, l)
			} else if k = keys[i]; !done[k] {
				out = append(out, k+"="+pairs[k])
				done[k] = true
			}
		}
		for _, k := range keys {
			if !done[k] {
				out = append(out, k+"="+pairs[k])
			}
		}
		return out, nil
	})
}

// Delete removes a shared variable.
func (s Store) Delete(name string) error {
	return s.remove(name, func(key string) bool { return key == name && nameRe.MatchString(key) })
}

// DeleteIn removes a folder's variable, whether or not the folder is still there.
func (s Store) DeleteIn(dir, name string) error {
	if dir == "" {
		return errors.New("--dir needs a folder")
	}
	return s.remove(name+" in "+realPath(dir), func(key string) bool {
		n, folder, ok := splitKey(key)
		return ok && n == name && folder != "" && sameFolder(folder, dir)
	})
}

func (s Store) remove(what string, goes func(key string) bool) error {
	return s.edit(func(lines []string) ([]string, error) {
		var out []string
		found := false
		for _, l := range lines {
			if k, _, ok := parseLine(l); ok && goes(k) {
				found = true
				continue
			}
			out = append(out, l)
		}
		if !found {
			return nil, fmt.Errorf("%s: %w", what, errNotFound)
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
		if !ok || !nameRe.MatchString(n) {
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
