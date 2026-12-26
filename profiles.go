package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
)

// A profile is a named set of variables and actions that goes on top of the
// shared ones. Its variables are NAME@+profile=value lines in the env file; the
// rest is in profiles.json beside it. The shared actions stay in commands.json.

// noProfile is what a person writes for "no profile".
const noProfile = "default"

var profileRe = regexp.MustCompile(`^[a-z0-9_-]+$`)

// profiles is the content of profiles.json.
type profiles struct {
	Current  string                        `json:"current"`  // what `pai use` chose; "" for none
	Profiles map[string]map[string]Command `json:"profiles"` // each profile's actions
	Ties     map[string]string             `json:"ties"`     // folder to profile, or to "default"
}

func isProfileName(name string) bool { return name != noProfile && profileRe.MatchString(name) }

// splitProfileKey takes NAME@+profile apart. No folder starts with "+", so this
// is never also a folder's key.
func splitProfileKey(key string) (name, profile string, ok bool) {
	name, profile, ok = strings.Cut(key, "@+")
	ok = ok && nameRe.MatchString(name) && profileRe.MatchString(profile)
	return name, profile, ok
}

// has says whether there is a profile of this name.
func (p profiles) has(name string) bool {
	_, there := p.Profiles[name]
	return there && isProfileName(name)
}

// check refuses a --profile that is not there.
func (p profiles) check(name string) error {
	switch {
	case name == noProfile:
		return errors.New("default means no profile, so leave --profile out")
	case !profileRe.MatchString(name):
		return fmt.Errorf("%q is not a profile name (small letters, digits, - and _)", name)
	case !p.has(name):
		return fmt.Errorf("there is no profile %q; add it with: pai profile add %s", name, name)
	}
	return nil
}

// decides gives the profile that applies in dir, or "" for none, and the tied
// folder that says so, or "" when `pai use` does. The nearest tied folder wins.
// Folders are compared as the files they are, so a symlink to one is that one.
func (p profiles) decides(dir string) (name, tie string) {
	name = p.Current
	tied := map[string]os.FileInfo{}
	for folder := range p.Ties {
		if info, err := os.Stat(folder); err == nil {
			tied[folder] = info
		}
	}
search:
	for _, at := range foldersUp(dir) {
		for _, folder := range sortedKeys(tied) {
			if at != nil && os.SameFile(at, tied[folder]) {
				name, tie = p.Ties[folder], folder
				break search
			}
		}
	}
	if !p.has(name) {
		name = ""
	}
	return name, tie
}

func (s Store) profilesPath() string { return filepath.Join(filepath.Dir(s.Path), "profiles.json") }

// profiles reads profiles.json. With no file there are no profiles.
func (s Store) profiles() (profiles, error) {
	var p profiles
	data, err := os.ReadFile(s.profilesPath())
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return p, err
	}
	if err == nil {
		if err := json.Unmarshal(data, &p); err != nil {
			return p, fmt.Errorf("%s: %w", s.profilesPath(), err)
		}
	}
	if p.Profiles == nil {
		p.Profiles = map[string]map[string]Command{}
	}
	if p.Ties == nil {
		p.Ties = map[string]string{}
	}
	return p, nil
}

func (s Store) editProfiles(change func(*profiles) error) error {
	return locked(s.profilesPath(), func() error {
		p, err := s.profiles()
		if err != nil {
			return err
		}
		if err := change(&p); err != nil {
			return err
		}
		data, err := json.MarshalIndent(p, "", "  ")
		if err != nil {
			return err
		}
		return writeAtomic(s.profilesPath(), append(data, '\n'))
	})
}

// profileFor is the profile that applies in a folder, or "" for none.
func (s Store) profileFor(dir string) (string, error) {
	p, err := s.profiles()
	if err != nil {
		return "", err
	}
	name, _ := p.decides(dir)
	return name, nil
}

// profileState is what the page needs to know about profiles.
type profileState struct {
	Names []string `json:"names"`
	Here  string   `json:"here"` // in effect in the folder pai was started in
	Tie   string   `json:"tie"`  // the tied folder that decides it; "" when `pai use` does
}

func (s Store) profileState() (profileState, error) {
	p, err := s.profiles()
	if err != nil {
		return profileState{}, err
	}
	here, tie := p.decides(currentDir())
	if here == "" {
		here = noProfile
	}
	return profileState{p.names(), here, tie}, nil
}

// names lists the profiles there are, in order.
func (p profiles) names() []string {
	return slices.DeleteFunc(sortedKeys(p.Profiles), func(n string) bool { return !p.has(n) })
}

// jobKey is what a run started from the page goes by: the action's name, and for
// a profile's one the profile too, so it is kept apart from a shared action of
// that name. No action's name has "@" in it.
func jobKey(profile, name string) string {
	if profile == "" {
		return name
	}
	return name + "@+" + profile
}

// keyName is a job key as a person reads it.
func keyName(key string) string {
	name, profile, profiled := strings.Cut(key, "@+")
	if profiled {
		return name + " of profile " + profile
	}
	return name
}

// commandByKey is the action a job key means, whichever profile is in use.
func (s Store) commandByKey(key string) (Command, error) {
	name, profile, profiled := strings.Cut(key, "@+")
	if !profiled {
		return s.Command(key)
	}
	p, err := s.profiles()
	if err != nil {
		return Command{}, err
	}
	c, ok := p.Profiles[profile][name]
	if !ok || !p.has(profile) {
		return c, fmt.Errorf("%s in profile %s: %w", name, profile, errNotFound)
	}
	return c, nil
}

// sayProfile writes which profile applies here, when one does. It goes to
// stderr, so what a program reads stays as it was.
func (s Store) sayProfile() error {
	name, err := s.profileFor(currentDir())
	if name != "" {
		fmt.Fprintln(os.Stderr, "profile:", name)
	}
	return err
}

// everyVar is every variable in the file by its key: the shared ones, the
// folders' and those of the profiles there are.
func (s Store) everyVar() (map[string]string, error) {
	all, err := s.keys()
	if err != nil {
		return nil, err
	}
	p, err := s.profiles()
	if err != nil {
		return nil, err
	}
	maps.DeleteFunc(all, func(key, _ string) bool {
		_, profile, ok := splitProfileKey(key)
		return ok && !p.has(profile)
	})
	return all, nil
}

// CommandsFor gives the actions there are in a folder: the shared ones with its
// profile's on top. from names the profile of each one that comes from it.
func (s Store) CommandsFor(dir string) (all map[string]Command, from map[string]string, err error) {
	if all, err = s.Commands(); err != nil {
		return nil, nil, err
	}
	p, err := s.profiles()
	if err != nil {
		return nil, nil, err
	}
	from = map[string]string{}
	name, _ := p.decides(dir)
	for n, c := range p.Profiles[name] {
		all[n], from[n] = c, name
	}
	return all, from, nil
}

// CommandFor is the action a name means in a folder.
func (s Store) CommandFor(dir, name string) (Command, error) {
	all, _, err := s.CommandsFor(dir)
	if err != nil {
		return Command{}, err
	}
	c, ok := all[name]
	if !ok {
		return c, fmt.Errorf("%s: %w", name, errNotFound)
	}
	return c, nil
}

// anyCommands has a command for every name in every set, which is what a shell
// needs: which one a name means is decided when it runs.
func (s Store) anyCommands() (map[string]Command, error) {
	all, err := s.Commands()
	if err != nil {
		return nil, err
	}
	p, err := s.profiles()
	if err != nil {
		return nil, err
	}
	for profile, set := range p.Profiles {
		if p.has(profile) {
			maps.Copy(all, set)
		}
	}
	return all, nil
}

// SetProfile adds or replaces a profile's variable.
func (s Store) SetProfile(profile, name, value string) error {
	if err := checkPair(name, value); err != nil {
		return err
	}
	return s.put(map[string]string{name + "@+" + profile: value})
}

// DeleteProfile removes a profile's variable.
func (s Store) DeleteProfile(profile, name string) error {
	return s.remove(name+" in profile "+profile, func(key string) bool { return key == name+"@+"+profile })
}

// tie makes a folder, written in full, use a profile, however the folder was
// tied before.
func (p *profiles) tie(folder, name string) {
	p.untie(folder)
	p.Ties[folder] = name
}

// untie says whether the folder was tied.
func (p *profiles) untie(folder string) bool {
	before := len(p.Ties)
	maps.DeleteFunc(p.Ties, func(have, _ string) bool { return sameFolder(have, folder) })
	return len(p.Ties) < before
}

func cmdUse(s Store, args []string) error {
	if len(args) != 1 {
		return fmt.Errorf("that is not how it is used:\n\n%s", helps["use"])
	}
	name := args[0]
	p, err := s.use(name)
	if err != nil {
		return err
	}
	fmt.Fprintln(os.Stderr, "using", name)
	if here, tie := p.decides(currentDir()); tie != "" {
		if here == "" {
			here = noProfile
		}
		fmt.Fprintf(os.Stderr, "but %s is tied to %s, which still decides here\n", tie, here)
	}
	return nil
}

// use switches to a profile, or with "default" to none. It gives back the
// profiles as they were read, for the ties.
func (s Store) use(name string) (profiles, error) {
	p, err := s.profiles()
	if err != nil {
		return p, err
	}
	current := ""
	if name != noProfile {
		if err := p.check(name); err != nil {
			return p, err
		}
		current = name
	}
	if p.Current == current {
		return p, nil
	}
	return p, s.editProfiles(func(now *profiles) error {
		if current != "" {
			if err := now.check(current); err != nil {
				return err
			}
		}
		now.Current = current
		return nil
	})
}

func cmdProfile(s Store, args []string) error {
	switch {
	case len(args) == 0:
		return listProfiles(s)
	case len(args) == 2 && args[0] == "add":
		return addProfile(s, args[1])
	case len(args) == 2 && args[0] == "rm":
		return removeProfile(s, args[1])
	case (len(args) == 2 || len(args) == 3) && args[0] == "tie":
		folder := currentDir()
		if len(args) == 3 {
			folder = args[2]
		}
		return tieFolder(s, args[1], folder)
	case len(args) == 1 && args[0] == "untie":
		return untieFolder(s, currentDir())
	case len(args) == 2 && args[0] == "untie":
		return untieFolder(s, args[1])
	}
	return fmt.Errorf("that is not how it is used:\n\n%s", helps["profile"])
}

// listProfiles marks the one that applies here and shows each one's folders.
func listProfiles(s Store) error {
	p, err := s.profiles()
	if err != nil {
		return err
	}
	here, _ := p.decides(currentDir())
	if here == "" {
		here = noProfile
	}
	for _, n := range append([]string{noProfile}, p.names()...) {
		mark := " "
		if n == here {
			mark = "*"
		}
		fmt.Print(mark, " ", n)
		var folders []string
		for _, folder := range sortedKeys(p.Ties) {
			if p.Ties[folder] == n {
				folders = append(folders, folder)
			}
		}
		if len(folders) > 0 {
			fmt.Printf("\t(%s)", strings.Join(folders, ", "))
		}
		fmt.Println()
	}
	return nil
}

func addProfile(s Store, name string) error {
	if name == noProfile {
		return errors.New("default means no profile, so it cannot be added")
	}
	if !profileRe.MatchString(name) {
		return fmt.Errorf("%q is not a profile name (small letters, digits, - and _)", name)
	}
	err := s.editProfiles(func(p *profiles) error {
		if p.has(name) {
			return fmt.Errorf("there is a profile %q already", name)
		}
		p.Profiles[name] = map[string]Command{}
		return nil
	})
	if err != nil {
		return err
	}
	fmt.Fprintf(os.Stderr, "added %s; switch to it with: pai use %s\n", name, name)
	return nil
}

// removeProfile names what will be lost, asks, and only then deletes.
func removeProfile(s Store, name string) error {
	p, err := s.profiles()
	if err != nil {
		return err
	}
	if name == noProfile {
		return errors.New("default means no profile, so there is nothing to remove")
	}
	if !p.has(name) {
		return fmt.Errorf("there is no profile %q; see pai profile", name)
	}
	all, err := s.keys()
	if err != nil {
		return err
	}
	var vars, ties []string
	for _, key := range sortedKeys(all) {
		if n, profile, ok := splitProfileKey(key); ok && profile == name {
			vars = append(vars, n)
		}
	}
	for _, folder := range sortedKeys(p.Ties) {
		if p.Ties[folder] == name {
			ties = append(ties, folder)
		}
	}
	lost := func(what string, names []string) {
		if len(names) == 0 {
			names = []string{"none"}
		}
		fmt.Fprintf(os.Stderr, "  %s: %s\n", what, strings.Join(names, ", "))
	}
	fmt.Fprintf(os.Stderr, "Removing the profile %s loses:\n", name)
	lost("variables", vars)
	lost("actions", sortedKeys(p.Profiles[name]))
	lost("tied folders", ties)
	if !confirm("Remove it?") {
		return errors.New("nothing removed")
	}
	// The variables go first: stopped in between, an empty profile is left to
	// remove again, not values that nothing shows.
	err = s.edit(func(lines []string) ([]string, error) {
		return slices.DeleteFunc(lines, func(l string) bool {
			key, _, ok := parseLine(l)
			_, profile, mine := splitProfileKey(key)
			return ok && mine && profile == name
		}), nil
	})
	if err != nil {
		return err
	}
	used := false
	err = s.editProfiles(func(p *profiles) error {
		delete(p.Profiles, name)
		maps.DeleteFunc(p.Ties, func(_, tied string) bool { return tied == name })
		if used = p.Current == name; used {
			p.Current = ""
		}
		return nil
	})
	if err != nil {
		return err
	}
	fmt.Fprintln(os.Stderr, "removed", name)
	if used {
		fmt.Fprintln(os.Stderr, "it was in use, so now: default")
	}
	return nil
}

func tieFolder(s Store, name, folder string) error {
	if info, err := os.Stat(folder); err != nil || !info.IsDir() {
		return fmt.Errorf("%q is not a folder", folder)
	}
	folder = realPath(folder)
	err := s.editProfiles(func(p *profiles) error {
		if name != noProfile {
			if err := p.check(name); err != nil {
				return err
			}
		}
		p.tie(folder, name)
		return nil
	})
	if err == nil {
		fmt.Fprintf(os.Stderr, "tied %s to %s\n", folder, name)
	}
	return err
}

// untieFolder also works on a folder that has been deleted.
func untieFolder(s Store, folder string) error {
	if folder == "" {
		return errors.New("name the folder to untie")
	}
	folder = realPath(folder)
	p, err := s.profiles()
	if err != nil {
		return err
	}
	notTied := fmt.Errorf("%s is not tied; pai profile shows the folders that are", folder)
	if !p.untie(folder) {
		return notTied
	}
	err = s.editProfiles(func(p *profiles) error {
		if !p.untie(folder) {
			return notTied
		}
		return nil
	})
	if err == nil {
		fmt.Fprintln(os.Stderr, "untied", folder)
	}
	return err
}
