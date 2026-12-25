package main

import (
	"bytes"
	"crypto/aes"
	"crypto/cipher"
	"crypto/pbkdf2"
	"crypto/rand"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"strings"
)

// A backup file is this header, a salt, a nonce, then the content as JSON,
// encrypted and authenticated with AES-256-GCM. The key is made from the
// passphrase with PBKDF2-SHA256. A change to any of this needs a new number.
//
// Number 2 is a backup with profiles or tied folders: an older pai would drop
// them without saying, so it says instead that a newer pai made the file.
const (
	backupHeader  = "pai backup 1\n"
	profileHeader = "pai backup 2\n" // as long as the first
	backupRounds  = 600_000
	saltSize      = 16
	minPhrase     = 12
)

type backup struct {
	Vars     map[string]string             `json:"vars"`
	Commands map[string]Command            `json:"commands"`
	Profiles map[string]map[string]Command `json:"profiles,omitempty"` // each one's actions
	Ties     map[string]string             `json:"ties,omitempty"`
}

// content is what a backup of s holds. Which profile is in use stays behind.
func (s Store) content() (backup, error) {
	var b backup
	vars, err := s.everyVar()
	if err != nil {
		return b, err
	}
	commands, err := s.Commands()
	if err != nil {
		return b, err
	}
	p, err := s.profiles()
	if err != nil {
		return b, err
	}
	// Only what a restore accepts, whatever was written into the file by hand.
	maps.DeleteFunc(p.Profiles, func(name string, _ map[string]Command) bool { return !isProfileName(name) })
	maps.DeleteFunc(p.Ties, func(folder, name string) bool {
		return !filepath.IsAbs(folder) || name != noProfile && !p.has(name)
	})
	return backup{Vars: vars, Commands: commands, Profiles: p.Profiles, Ties: p.Ties}, nil
}

func backupCipher(passphrase string, salt []byte) (cipher.AEAD, error) {
	key, err := pbkdf2.Key(sha256.New, passphrase, salt, backupRounds, 32)
	if err != nil {
		return nil, err
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	return cipher.NewGCM(block)
}

func (b backup) seal(passphrase string) ([]byte, error) {
	plain, err := json.Marshal(b)
	if err != nil {
		return nil, err
	}
	salt := make([]byte, saltSize)
	if _, err := rand.Read(salt); err != nil {
		return nil, err
	}
	gcm, err := backupCipher(passphrase, salt)
	if err != nil {
		return nil, err
	}
	nonce := make([]byte, gcm.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		return nil, err
	}
	version := backupHeader
	if len(b.Profiles)+len(b.Ties) > 0 {
		version = profileHeader
	}
	head := append([]byte(version), salt...)
	return gcm.Seal(append(head, nonce...), nonce, plain, head), nil
}

func openBackup(data []byte, passphrase string) (backup, error) {
	var b backup
	if !bytes.HasPrefix(data, []byte(backupHeader)) && !bytes.HasPrefix(data, []byte(profileHeader)) {
		if bytes.HasPrefix(data, []byte("pai backup ")) {
			return b, errors.New("this backup was made by a newer pai")
		}
		return b, errors.New("this is not a pai backup")
	}
	errOpen := errors.New("wrong passphrase, or the file was changed")
	headSize := len(backupHeader) + saltSize
	if len(data) < headSize {
		return b, errOpen
	}
	head, rest := data[:headSize], data[headSize:]
	gcm, err := backupCipher(passphrase, head[len(backupHeader):])
	if err != nil {
		return b, err
	}
	if len(rest) < gcm.NonceSize() {
		return b, errOpen
	}
	plain, err := gcm.Open(nil, rest[:gcm.NonceSize()], rest[gcm.NonceSize():], head)
	if err != nil {
		return b, errOpen
	}
	return b, json.Unmarshal(plain, &b)
}

// compare lists what a restore would add and change, by name only.
func (b backup) compare(s Store) (added, changed []string, err error) {
	vars, err := s.keys() // every line, so a value that is replaced is never called new
	if err != nil {
		return nil, nil, err
	}
	commands, err := s.Commands()
	if err != nil {
		return nil, nil, err
	}
	p, err := s.profiles()
	if err != nil {
		return nil, nil, err
	}
	note := func(what string, there, same bool) {
		if !there {
			added = append(added, what)
		} else if !same {
			changed = append(changed, what)
		}
	}
	for _, key := range sortedKeys(b.Vars) {
		old, ok := vars[key]
		for have, v := range vars {
			if !ok && sameKey(have, key) { // the same folder, written another way
				old, ok = v, true
			}
		}
		what := key
		if name, profile, profiled := splitProfileKey(key); profiled {
			what = name + " (profile " + profile + ")"
		}
		note(what, ok, old == b.Vars[key])
	}
	for _, n := range sortedKeys(b.Commands) {
		old, ok := commands[n]
		note("action "+n, ok, old == b.Commands[n])
	}
	for _, profile := range sortedKeys(b.Profiles) {
		note("profile "+profile, p.has(profile), true)
		for _, n := range sortedKeys(b.Profiles[profile]) {
			old, ok := p.Profiles[profile][n]
			note("action "+n+" (profile "+profile+")", ok, old == b.Profiles[profile][n])
		}
	}
	for _, folder := range sortedKeys(b.Ties) {
		old, ok := "", false
		for have, name := range p.Ties {
			if sameFolder(have, folder) {
				old, ok = name, true
			}
		}
		note("tie of "+folder+" to "+b.Ties[folder], ok, old == b.Ties[folder])
	}
	return added, changed, nil
}

// check refuses a backup with anything in it that pai would not have saved.
func (b backup) check() error {
	sets := []map[string]Command{b.Commands}
	for profile, set := range b.Profiles {
		if !isProfileName(profile) {
			return fmt.Errorf("%q is not a profile name", profile)
		}
		sets = append(sets, set)
	}
	for key, v := range b.Vars {
		name, profile, profiled := splitProfileKey(key)
		if profiled {
			if _, there := b.Profiles[profile]; !there {
				return fmt.Errorf("%s belongs to a profile that is not in the backup", name)
			}
		} else if n, _, ok := splitKey(key); ok {
			name = n
		} else {
			name = key // refused below
		}
		if err := checkPair(name, v); err != nil {
			return err
		}
	}
	for _, set := range sets {
		for n, c := range set {
			if err := checkCommand(n, c); err != nil {
				return err
			}
		}
	}
	for folder, name := range b.Ties {
		if _, there := b.Profiles[name]; !filepath.IsAbs(folder) || name != noProfile && !there {
			return fmt.Errorf("the tie of %q to %q is not one pai can make", folder, name)
		}
	}
	return nil
}

// restore adds and replaces; what is only here stays, and so does the profile in
// use. A folder's variable is restored even when this computer has no such folder
// yet. All of it is checked before anything is written.
func (b backup) restore(s Store) error {
	if err := b.check(); err != nil {
		return err
	}
	if err := s.put(b.Vars); err != nil {
		return err
	}
	if err := s.AddCommands(b.Commands); err != nil {
		return err
	}
	if len(b.Profiles)+len(b.Ties) == 0 {
		return nil
	}
	return s.editProfiles(func(p *profiles) error {
		for profile, set := range b.Profiles {
			if p.Profiles[profile] == nil {
				p.Profiles[profile] = map[string]Command{}
			}
			for n, c := range set {
				c.Description = oneLine(c.Description)
				p.Profiles[profile][n] = c
			}
		}
		for folder, name := range b.Ties {
			p.tie(folder, name)
		}
		return nil
	})
}

// writeNew writes a file only its owner can read, and replaces one only by force.
func writeNew(path string, data []byte, force bool) error {
	if force {
		return writeAtomic(path, data)
	}
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if errors.Is(err, os.ErrExist) {
		return fmt.Errorf("%s is already there; add --force to replace it", path)
	}
	if err != nil {
		return err
	}
	if _, err = f.Write(data); err == nil {
		err = f.Sync()
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		os.Remove(path)
	}
	return err
}

func cmdBackup(s Store, args []string) error {
	force := false
	var files []string
	for _, a := range args {
		if a == "--force" {
			force = true
		} else {
			files = append(files, a)
		}
	}
	if len(files) != 1 || strings.HasPrefix(files[0], "-") {
		return errors.New("usage: pai backup FILE [--force]")
	}
	if _, err := os.Lstat(files[0]); err == nil && !force {
		return fmt.Errorf("%s is already there; add --force to replace it", files[0])
	}
	b, err := s.content()
	if err != nil {
		return err
	}
	fmt.Fprintln(os.Stderr, "Choose a passphrase. If you lose it, this backup cannot be opened by anyone.")
	phrase, err := readHidden("Passphrase (hidden): ")
	if err != nil {
		return err
	}
	if len([]rune(phrase)) < minPhrase {
		return fmt.Errorf("use at least %d characters; a few unrelated words are good", minPhrase)
	}
	again, err := readHidden("The same again: ")
	if err != nil {
		return err
	}
	if phrase != again {
		return errors.New("the two do not match, nothing written")
	}
	data, err := b.seal(phrase)
	if err != nil {
		return err
	}
	if err := writeNew(files[0], data, force); err != nil {
		return err
	}
	actions, with := len(b.Commands), ""
	for _, set := range b.Profiles {
		actions += len(set)
	}
	if len(b.Profiles) > 0 {
		with = " and the profiles " + strings.Join(sortedKeys(b.Profiles), ", ")
	}
	fmt.Fprintf(os.Stderr, "saved %d variables and %d actions%s to %s, encrypted\n", len(b.Vars), actions, with, files[0])
	return nil
}

func cmdRestore(s Store, args []string) error {
	if len(args) != 1 {
		return errors.New("usage: pai restore FILE")
	}
	data, err := os.ReadFile(args[0])
	if err != nil {
		return err
	}
	phrase, err := readHidden("Passphrase (hidden): ")
	if err != nil {
		return err
	}
	b, err := openBackup(data, phrase)
	if err != nil {
		return err
	}
	added, changed, err := b.compare(s)
	if err != nil {
		return err
	}
	if len(added)+len(changed) == 0 {
		fmt.Fprintln(os.Stderr, "everything in this backup is already here")
		return nil
	}
	if len(added) > 0 {
		fmt.Fprintln(os.Stderr, "Will add:", strings.Join(added, ", "))
	}
	if len(changed) > 0 {
		fmt.Fprintln(os.Stderr, "Will replace what you have now:", strings.Join(changed, ", "))
	}
	if !confirm("Restore these?") {
		return errors.New("nothing restored")
	}
	if err := b.restore(s); err != nil {
		return err
	}
	fmt.Fprintln(os.Stderr, "restored")
	return nil
}
