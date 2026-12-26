package main

import (
	"cmp"
	"crypto/rand"
	"crypto/subtle"
	_ "embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"maps"
	"net"
	"net/http"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"syscall"
)

//go:embed ui.html
var page []byte

//go:embed icon.svg
var icon []byte

// variable is one variable as the page names it. Dir and Profile are "" for a
// shared one, and no variable has both.
type variable struct {
	Name    string `json:"name"`
	Dir     string `json:"dir"`
	Profile string `json:"profile,omitempty"`
}

// variables lists every variable in the file by name, the shared one first.
func (s Store) variables() ([]variable, error) {
	all, err := s.everyVar()
	if err != nil {
		return nil, err
	}
	list := []variable{} // never nil, so an empty list reaches the page as []
	for key := range all {
		if name, profile, ok := splitProfileKey(key); ok {
			list = append(list, variable{Name: name, Profile: profile})
			continue
		}
		name, dir, _ := splitKey(key)
		list = append(list, variable{Name: name, Dir: dir})
	}
	slices.SortFunc(list, func(a, b variable) int {
		return cmp.Or(strings.Compare(a.Name, b.Name), strings.Compare(a.Dir, b.Dir), strings.Compare(a.Profile, b.Profile))
	})
	return list, nil
}

// pageVariable reads which variable the page means. A folder must be written in
// full: on the page nothing shows what a shorter path would start from.
func (s Store) pageVariable(name, dir, profile string) (variable, error) {
	n, err := plainName(name)
	switch {
	case err != nil:
	case dir != "" && profile != "":
		err = errors.New("a variable belongs to a folder or to a profile, not both")
	case dir != "" && !filepath.IsAbs(dir):
		err = errors.New("write the folder's path in full, starting with /")
	case profile != "":
		var p profiles
		if p, err = s.profiles(); err == nil {
			err = p.check(profile)
		}
	}
	return variable{n, dir, profile}, err
}

// handler serves the page to anyone on this machine, and the variables only to
// a caller that has the token from the printed link.
func handler(s Store, token string, running *jobs) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /{$}", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Content-Security-Policy",
			"default-src 'none'; script-src 'unsafe-inline'; style-src 'unsafe-inline'; connect-src 'self'; img-src 'self'; frame-src "+toolsOrigin+"; frame-ancestors 'none'; base-uri 'none'; form-action 'none'")
		w.Write(page)
	})
	mux.HandleFunc("GET /icon.svg", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "image/svg+xml")
		w.Write(icon)
	})

	api := func(pattern string, f func(w http.ResponseWriter, r *http.Request) (any, error)) {
		mux.HandleFunc(pattern, func(w http.ResponseWriter, r *http.Request) {
			if subtle.ConstantTimeCompare([]byte(r.Header.Get("X-Pai-Token")), []byte(token)) != 1 {
				reply(w, http.StatusForbidden, map[string]string{"error": "Open the link that pai ui printed."})
				return
			}
			out, err := f(w, r)
			if errors.Is(err, errNotFound) {
				reply(w, http.StatusNotFound, map[string]string{"error": err.Error()})
			} else if err != nil {
				reply(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
			} else {
				reply(w, http.StatusOK, out)
			}
		})
	}
	decode := func(w http.ResponseWriter, r *http.Request, v any) error {
		return json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(v)
	}
	ok := map[string]bool{"ok": true}

	api("GET /api/folders", s.browse)
	api("GET /api/tools", s.savedTools)
	api("PUT /api/tools", s.saveTools)
	api("GET /api/tools/list", siteTools) // the one call that goes to the internet
	api("GET /api/names", func(w http.ResponseWriter, r *http.Request) (any, error) {
		list, err := s.variables()
		if err != nil {
			return nil, err
		}
		state, err := s.profileState()
		return map[string]any{"vars": list, "path": s.Path, "profiles": state}, err
	})
	asked := func(r *http.Request) (variable, error) {
		q := r.URL.Query()
		return s.pageVariable(q.Get("name"), q.Get("dir"), q.Get("profile"))
	}
	api("GET /api/value", func(w http.ResponseWriter, r *http.Request) (any, error) {
		at, err := asked(r)
		if err != nil {
			return nil, err
		}
		if at.Dir == "" && at.Profile == "" {
			v, err := s.Get(at.Name)
			return map[string]string{"value": v}, err
		}
		// The folder's or profile's own line, not what a program there gets: a
		// folder that has been deleted keeps its variables, and the page lists them.
		all, err := s.everyVar()
		if err != nil {
			return nil, err
		}
		key, where := at.Name+"@"+at.Dir, at.Dir
		if at.Profile != "" {
			key, where = at.Name+"@+"+at.Profile, "profile "+at.Profile
		}
		v, found := all[key]
		if !found {
			return nil, fmt.Errorf("%s in %s: %w", at.Name, where, errNotFound)
		}
		return map[string]string{"value": v}, nil
	})
	api("PUT /api/var", func(w http.ResponseWriter, r *http.Request) (any, error) {
		var in struct {
			variable
			Value string `json:"value"`
		}
		if err := decode(w, r, &in); err != nil {
			return nil, err
		}
		at, err := s.pageVariable(in.Name, in.Dir, in.Profile)
		if err != nil {
			return nil, err
		}
		switch {
		case at.Profile != "":
			return at, s.SetProfile(at.Profile, at.Name, in.Value)
		case at.Dir != "":
			if err := s.SetIn(at.Dir, at.Name, in.Value); err != nil {
				return nil, err
			}
			at.Dir = realPath(at.Dir)
			return at, nil
		}
		return at, s.Set(map[string]string{at.Name: in.Value})
	})
	api("DELETE /api/var", func(w http.ResponseWriter, r *http.Request) (any, error) {
		at, err := asked(r)
		if err != nil {
			return nil, err
		}
		switch {
		case at.Profile != "":
			return ok, s.DeleteProfile(at.Profile, at.Name)
		case at.Dir != "":
			return ok, s.DeleteIn(at.Dir, at.Name)
		}
		return ok, s.Delete(at.Name)
	})
	api("PUT /api/profile", func(w http.ResponseWriter, r *http.Request) (any, error) {
		var in struct {
			Name string `json:"name"`
		}
		if err := decode(w, r, &in); err != nil {
			return nil, err
		}
		_, err := s.use(in.Name)
		return ok, err
	})

	// An action is named by ?name= and, for a profile's one, &profile=.
	which := func(r *http.Request) string {
		return jobKey(r.URL.Query().Get("profile"), r.URL.Query().Get("name"))
	}

	api("GET /api/commands", func(w http.ResponseWriter, r *http.Request) (any, error) {
		// The shared actions with those of the profile in effect on top, as `pai do`
		// has them, and whatever else is still running, so it can be stopped.
		all, from, err := s.CommandsFor(currentDir())
		if err != nil {
			return nil, err
		}
		shown := map[string]Command{}
		for n, c := range all {
			shown[jobKey(from[n], n)] = c
		}
		for key, c := range running.active() {
			if _, there := shown[key]; there {
				continue
			}
			if now, err := s.commandByKey(key); err == nil {
				c = now
			}
			shown[key] = c
		}
		list := []map[string]any{}
		// By name, then profile; the keys as text would put "web-2" between the two "web"s.
		keys := slices.SortedFunc(maps.Keys(shown), func(a, b string) int {
			an, ap, _ := strings.Cut(a, "@+")
			bn, bp, _ := strings.Cut(b, "@+")
			return cmp.Or(strings.Compare(an, bn), strings.Compare(ap, bp))
		})
		for _, key := range keys {
			n, profile, _ := strings.Cut(key, "@+")
			c := shown[key]
			item := map[string]any{"name": n, "profile": profile, "description": c.Description, "command": c.Line, "dir": c.Dir, "params": c.params(), "running": false, "status": "", "output": ""}
			if j := running.get(key); j != nil {
				item["running"], item["status"], item["output"] = j.state()
			}
			list = append(list, item)
		}
		state, err := s.profileState()
		if err != nil {
			return nil, err
		}
		here, err := os.Getwd() // where an action without a folder runs
		return map[string]any{"commands": list, "here": here, "profiles": state}, err
	})
	api("PUT /api/command", func(w http.ResponseWriter, r *http.Request) (any, error) {
		var in struct {
			Name    string `json:"name"`
			Profile string `json:"profile"` // "" saves a shared action
			Command
		}
		if err := decode(w, r, &in); err != nil {
			return nil, err
		}
		return map[string]string{"note": hides(in.Name)}, s.saveCommand(in.Profile, in.Name, in.Command)
	})
	api("DELETE /api/command", func(w http.ResponseWriter, r *http.Request) (any, error) {
		if running.get(which(r)) != nil {
			if err := running.stop(which(r)); err != nil {
				return nil, err
			}
		}
		q := r.URL.Query()
		return ok, s.deleteCommand(q.Get("profile"), q.Get("name"))
	})
	api("POST /api/command/run", func(w http.ResponseWriter, r *http.Request) (any, error) {
		var values map[string]string
		if err := decode(w, r, &values); err != nil {
			return nil, err
		}
		return ok, running.start(s, which(r), values)
	})
	api("POST /api/command/stop", func(w http.ResponseWriter, r *http.Request) (any, error) {
		return ok, running.stop(which(r))
	})
	api("GET /api/ports", func(w http.ResponseWriter, r *http.Request) (any, error) {
		found, err := listeners()
		return map[string]any{"ports": append([]Listener{}, found...), "self": os.Getpid()}, err
	})
	api("POST /api/ports/stop", func(w http.ResponseWriter, r *http.Request) (any, error) {
		var in struct {
			Port  int  `json:"port"`
			PID   int  `json:"pid"`
			Force bool `json:"force"`
		}
		if err := decode(w, r, &in); err != nil {
			return nil, err
		}
		if in.PID <= 0 {
			return nil, errors.New("no process given")
		}
		_, err := stopPort(in.Port, in.PID, in.Force)
		if errors.Is(err, errStillRunning) {
			return map[string]any{"still": true, "message": err.Error()}, nil
		}
		return ok, err
	})

	// A page elsewhere could point its own host name at 127.0.0.1; refuse it.
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		host, _, err := net.SplitHostPort(r.Host)
		if err != nil {
			host = r.Host
		}
		if host != "127.0.0.1" && host != "localhost" {
			http.Error(w, "forbidden", http.StatusForbidden)
			return
		}
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Referrer-Policy", "no-referrer")
		mux.ServeHTTP(w, r)
	})
}

func reply(w http.ResponseWriter, status int, body any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(body)
}

func serveUI(s Store, args []string) error {
	f := flag.NewFlagSet("ui", flag.ContinueOnError)
	port := f.Int("port", 4724, "port on 127.0.0.1")
	noOpen := f.Bool("no-open", false, "do not open a browser")
	if err := f.Parse(args); err != nil {
		return err
	}
	raw := make([]byte, 16)
	if _, err := rand.Read(raw); err != nil {
		return err
	}
	token := hex.EncodeToString(raw)
	ln, err := net.Listen("tcp", fmt.Sprintf("127.0.0.1:%d", *port))
	if err != nil {
		return fmt.Errorf("%w (try --port 0 for any free port)", err)
	}
	actual := ln.Addr().(*net.TCPAddr).Port
	// The token sits after "#", which a browser never sends in a request.
	url := fmt.Sprintf("http://127.0.0.1:%d/#%s", actual, token)
	remote := overSSH(actual)
	fmt.Printf("pai ui: %s\n\n%sCtrl+C stops it.\n", url, remote)
	if !*noOpen && remote == "" {
		opener := "xdg-open"
		if runtime.GOOS == "darwin" {
			opener = "open"
		}
		_ = exec.Command(opener, url).Start()
	}
	running := &jobs{}
	quit := make(chan os.Signal, 1)
	signal.Notify(quit, os.Interrupt, syscall.SIGTERM, syscall.SIGHUP)
	go func() {
		<-quit
		running.stopAll() // nothing started from the page outlives it
		os.Exit(0)
	}()
	return http.Serve(ln, handler(s, token, running))
}
