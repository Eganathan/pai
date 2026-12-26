package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"time"
)

// The server side of the page's Tools tab: the list of the tools there are, and
// the favourites kept on this computer. pai goes to the internet only in
// siteTools, which the page asks for after a button that says so is pressed.

// toolsOrigin is the one site the page may frame.
const toolsOrigin = "https://tools.eknath.dev"

// toolsSite is where the lists are fetched from, and toolsTimeout how long both
// may take. Tests change them.
var (
	toolsSite    = toolsOrigin
	toolsTimeout = 10 * time.Second
)

const toolsLimit = 4 << 20 // bytes of one list

// toolID is what a tool's id may be: it goes into the frame's address.
var toolID = regexp.MustCompile(`^[a-z0-9-]+$`)

// favourite is all pai keeps of a tool.
type favourite struct {
	ID    string `json:"id"`
	Title string `json:"title"`
}

type favouriteFile struct {
	Favourites []favourite `json:"favourites"`
}

type siteTool struct {
	ID          string `json:"id"`
	Title       string `json:"title"`
	Description string `json:"description"`
}

// The favourites sit beside the variables.
func (s Store) toolsPath() string { return filepath.Join(filepath.Dir(s.Path), "tools.json") }

// favourites reads tools.json, in the owner's order.
func (s Store) favourites() ([]favourite, error) {
	var file favouriteFile
	data, err := os.ReadFile(s.toolsPath())
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return nil, err
	}
	if err == nil {
		if err := json.Unmarshal(data, &file); err != nil {
			return nil, fmt.Errorf("%s: %w", s.toolsPath(), err)
		}
	}
	return tidyFavourites(file.Favourites), nil
}

// tidyFavourites drops what cannot be framed and repeats, and gives each a title.
func tidyFavourites(list []favourite) []favourite {
	kept, seen := []favourite{}, map[string]bool{} // never nil, so an empty list reaches the page as []
	for _, f := range list {
		if !toolID.MatchString(f.ID) || seen[f.ID] {
			continue
		}
		seen[f.ID] = true
		if f.Title = oneLine(f.Title); f.Title == "" {
			f.Title = f.ID
		}
		kept = append(kept, f)
	}
	return kept
}

// saveFavourites replaces the favourites. A file that cannot be read is left as it is.
func (s Store) saveFavourites(list []favourite) ([]favourite, error) {
	for _, f := range list {
		if !toolID.MatchString(f.ID) {
			return nil, fmt.Errorf("%q is not a tool's id (small letters, digits and -)", f.ID)
		}
	}
	list = tidyFavourites(list)
	return list, locked(s.toolsPath(), func() error {
		if _, err := s.favourites(); err != nil {
			return err
		}
		data, err := json.MarshalIndent(favouriteFile{list}, "", "  ")
		if err != nil {
			return err
		}
		return writeAtomic(s.toolsPath(), append(data, '\n'))
	})
}

// savedTools answers with the favourites, from this computer alone.
func (s Store) savedTools(w http.ResponseWriter, r *http.Request) (any, error) {
	list, err := s.favourites()
	return favouriteFile{list}, err
}

func (s Store) saveTools(w http.ResponseWriter, r *http.Request) (any, error) {
	var in favouriteFile
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&in); err != nil {
		return nil, err
	}
	if in.Favourites == nil { // [] empties the list; nothing at all is a mistake
		return nil, errors.New("no favourites given")
	}
	list, err := s.saveFavourites(in.Favourites)
	return favouriteFile{list}, err
}

// siteTools fetches the tools there are and what each is for.
func siteTools(w http.ResponseWriter, r *http.Request) (any, error) {
	ctx, cancel := context.WithTimeout(r.Context(), toolsTimeout)
	defer cancel()

	var index struct {
		Tools []siteTool `json:"tools"`
	}
	err := fetchJSON(ctx, "/index.json", &index)
	if err == nil && index.Tools == nil {
		err = errors.New("/index.json has no list of tools")
	}
	if err != nil {
		return nil, fmt.Errorf("cannot get the tools from tools.eknath.dev: %w", err)
	}

	// The descriptions are in the site's search list. Without it the tools still work.
	var search []struct {
		URL         string `json:"u"`
		Description string `json:"d"`
	}
	note := ""
	if err := fetchJSON(ctx, "/search.json", &search); err != nil {
		note = "The descriptions could not be fetched, so search goes by title and id."
	}
	about := map[string]string{}
	for _, e := range search {
		about[e.URL] = e.Description
	}

	list, seen := []siteTool{}, map[string]bool{}
	for _, t := range index.Tools {
		if !toolID.MatchString(t.ID) || seen[t.ID] {
			continue
		}
		seen[t.ID] = true
		if t.Title = oneLine(t.Title); t.Title == "" {
			t.Title = t.ID
		}
		t.Description = oneLine(about["/"+t.ID+"/"])
		list = append(list, t)
	}
	return map[string]any{"tools": list, "note": note}, nil
}

// toolsClient stays on the site: the button names it and no other.
var toolsClient = &http.Client{CheckRedirect: func(next *http.Request, via []*http.Request) error {
	if next.URL.Scheme != via[0].URL.Scheme || next.URL.Host != via[0].URL.Host || len(via) > 5 {
		return errors.New("the site sent pai somewhere else")
	}
	return nil
}}

// fetchJSON reads one of the site's lists. It sends nothing of the owner's.
func fetchJSON(ctx context.Context, path string, into any) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, toolsSite+path, nil)
	if err != nil {
		return err
	}
	res, err := toolsClient.Do(req)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return fmt.Errorf("%s answered %s", path, res.Status)
	}
	data, err := io.ReadAll(io.LimitReader(res.Body, toolsLimit+1))
	if err != nil {
		return err
	}
	if len(data) > toolsLimit {
		return fmt.Errorf("%s is too large", path)
	}
	if err := json.Unmarshal(data, into); err != nil {
		return fmt.Errorf("%s is not the list pai expects: %w", path, err)
	}
	return nil
}
