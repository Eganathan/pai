package main

import (
	"errors"
	"fmt"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

// folderList is one folder as the page's picker shows it.
type folderList struct {
	Path    string   `json:"path"`
	Parent  string   `json:"parent"`  // "" at the root
	Folders []string `json:"folders"` // names only
	Used    []string `json:"used"`    // full paths
}

// browse answers the page's folder picker. A browser does not tell a page a
// folder's full path, so pai lists the folders itself.
func (s Store) browse(w http.ResponseWriter, r *http.Request) (any, error) {
	list, err := listFolders(r.URL.Query().Get("path"), r.URL.Query().Get("hidden") == "1")
	if err != nil {
		return nil, err
	}
	list.Used = s.usedFolders()
	return list, nil
}

// listFolders names the folders in one folder, never its files; with "" it is
// the home folder. A symlink to a folder is one.
func listFolders(path string, hidden bool) (folderList, error) {
	var none folderList
	if path == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return none, err
		}
		path = home
	}
	if !filepath.IsAbs(path) {
		return none, errors.New("write the folder's path in full, starting with /")
	}
	// ".." after a symlink leads out of what it points to, which Clean does not see.
	if slices.Contains(strings.Split(path, "/"), "..") {
		path = realPath(path)
	}
	path = filepath.Clean(path)
	info, err := os.Stat(path)
	if errors.Is(err, fs.ErrPermission) {
		return none, fmt.Errorf("cannot open %s: permission denied", path)
	}
	if err != nil || !info.IsDir() {
		return none, fmt.Errorf("%s is not a folder", path)
	}
	entries, err := os.ReadDir(path)
	if err != nil {
		var cause *fs.PathError
		if errors.As(err, &cause) {
			err = cause.Err
		}
		return none, fmt.Errorf("cannot open %s: %w", path, err)
	}
	list := folderList{Path: path, Folders: []string{}}
	if up := filepath.Dir(path); up != path {
		list.Parent = up
	}
	for _, e := range entries {
		if !hidden && strings.HasPrefix(e.Name(), ".") {
			continue
		}
		isDir := e.IsDir()
		if e.Type()&fs.ModeSymlink != 0 {
			to, err := os.Stat(filepath.Join(path, e.Name()))
			isDir = err == nil && to.IsDir()
		}
		if isDir {
			list.Folders = append(list.Folders, e.Name())
		}
	}
	return list, nil
}

// usedFolders are the folders of variables and actions, and those tied to a
// profile, that are still there, each once. A file that cannot be read adds none: the page says so elsewhere,
// and the picker still works.
func (s Store) usedFolders() []string {
	var dirs []string
	vars, _ := s.All()
	for key := range vars {
		_, dir, _ := splitKey(key)
		dirs = append(dirs, dir)
	}
	commands, _ := s.Commands()
	for _, c := range commands {
		dirs = append(dirs, c.Dir)
	}
	p, _ := s.profiles()
	for _, set := range p.Profiles {
		for _, c := range set {
			dirs = append(dirs, c.Dir)
		}
	}
	for folder := range p.Ties {
		dirs = append(dirs, folder)
	}
	used := []string{} // never nil, so an empty list reaches the page as []
	for _, dir := range dirs {
		if !filepath.IsAbs(dir) {
			continue
		}
		if info, err := os.Stat(dir); err == nil && info.IsDir() {
			used = append(used, realPath(dir))
		}
	}
	slices.Sort(used)
	return slices.Compact(used)
}
