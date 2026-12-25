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
	"os"
	"strings"
)

// A backup file is this header, a salt, a nonce, then the content as JSON,
// encrypted and authenticated with AES-256-GCM. The key is made from the
// passphrase with PBKDF2-SHA256. A change to any of this needs a new number.
const (
	backupHeader = "pai backup 1\n"
	backupRounds = 600_000
	saltSize     = 16
	minPhrase    = 12
)

type backup struct {
	Vars     map[string]string  `json:"vars"`
	Commands map[string]Command `json:"commands"`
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
	head := append([]byte(backupHeader), salt...)
	return gcm.Seal(append(head, nonce...), nonce, plain, head), nil
}

func openBackup(data []byte, passphrase string) (backup, error) {
	var b backup
	if !bytes.HasPrefix(data, []byte(backupHeader)) {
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
	vars, err := s.All()
	if err != nil {
		return nil, nil, err
	}
	commands, err := s.Commands()
	if err != nil {
		return nil, nil, err
	}
	for _, n := range sortedKeys(b.Vars) {
		old, ok := vars[n]
		for have, v := range vars {
			if !ok && sameKey(have, n) { // the same folder, written another way
				old, ok = v, true
			}
		}
		if !ok {
			added = append(added, n)
		} else if old != b.Vars[n] {
			changed = append(changed, n)
		}
	}
	for _, n := range sortedKeys(b.Commands) {
		if old, ok := commands[n]; !ok {
			added = append(added, "action "+n)
		} else if old != b.Commands[n] {
			changed = append(changed, "action "+n)
		}
	}
	return added, changed, nil
}

// restore adds and replaces; what is only here stays. A folder's variable is
// restored even when this computer has no such folder yet.
func (b backup) restore(s Store) error {
	for key, v := range b.Vars {
		name, _, ok := splitKey(key)
		if !ok {
			name = key // refused below
		}
		if err := checkPair(name, v); err != nil {
			return err
		}
	}
	for n, c := range b.Commands {
		if err := checkCommand(n, c); err != nil {
			return err
		}
	}
	if err := s.put(b.Vars); err != nil {
		return err
	}
	return s.AddCommands(b.Commands)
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
	vars, err := s.All()
	if err != nil {
		return err
	}
	commands, err := s.Commands()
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
	data, err := backup{vars, commands}.seal(phrase)
	if err != nil {
		return err
	}
	if err := writeNew(files[0], data, force); err != nil {
		return err
	}
	fmt.Fprintf(os.Stderr, "saved %d variables and %d actions to %s, encrypted\n", len(vars), len(commands), files[0])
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
