package main

import (
	"crypto/rand"
	"crypto/subtle"
	_ "embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/exec"
	"os/signal"
	"runtime"
	"syscall"
)

//go:embed ui.html
var page []byte

//go:embed icon.svg
var icon []byte

// handler serves the page to anyone on this machine, and the variables only to
// a caller that has the token from the printed link.
func handler(s Store, token string, running *jobs) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /{$}", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Content-Security-Policy",
			"default-src 'none'; script-src 'unsafe-inline'; style-src 'unsafe-inline'; connect-src 'self'; img-src 'self'; frame-ancestors 'none'; base-uri 'none'; form-action 'none'")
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

	api("GET /api/names", func(w http.ResponseWriter, r *http.Request) (any, error) {
		names, err := s.Names()
		return map[string]any{"names": names, "path": s.Path}, err
	})
	api("GET /api/value", func(w http.ResponseWriter, r *http.Request) (any, error) {
		n, err := plainName(r.URL.Query().Get("name"))
		if err != nil {
			return nil, err
		}
		v, err := s.Get(n)
		return map[string]string{"value": v}, err
	})
	api("PUT /api/var", func(w http.ResponseWriter, r *http.Request) (any, error) {
		var in struct {
			Name  string `json:"name"`
			Value string `json:"value"`
		}
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&in); err != nil {
			return nil, err
		}
		n, err := plainName(in.Name)
		if err != nil {
			return nil, err
		}
		return map[string]string{"name": n}, s.Set(map[string]string{n: in.Value})
	})
	api("DELETE /api/var", func(w http.ResponseWriter, r *http.Request) (any, error) {
		n, err := plainName(r.URL.Query().Get("name"))
		if err != nil {
			return nil, err
		}
		return map[string]bool{"ok": true}, s.Delete(n)
	})

	name := func(r *http.Request) string { return r.URL.Query().Get("name") }
	decode := func(w http.ResponseWriter, r *http.Request, v any) error {
		return json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(v)
	}
	ok := map[string]bool{"ok": true}

	api("GET /api/commands", func(w http.ResponseWriter, r *http.Request) (any, error) {
		all, err := s.Commands()
		if err != nil {
			return nil, err
		}
		list := []map[string]any{}
		for _, n := range sortedKeys(all) {
			item := map[string]any{"name": n, "command": all[n].Line, "dir": all[n].Dir, "params": all[n].params(), "running": false, "status": "", "output": ""}
			if j := running.get(n); j != nil {
				item["running"], item["status"], item["output"] = j.state()
			}
			list = append(list, item)
		}
		here, err := os.Getwd() // where an action without a folder runs
		return map[string]any{"commands": list, "here": here}, err
	})
	api("PUT /api/command", func(w http.ResponseWriter, r *http.Request) (any, error) {
		var in struct {
			Name string `json:"name"`
			Command
		}
		if err := decode(w, r, &in); err != nil {
			return nil, err
		}
		return map[string]string{"note": hides(in.Name)}, s.SaveCommand(in.Name, in.Command)
	})
	api("DELETE /api/command", func(w http.ResponseWriter, r *http.Request) (any, error) {
		if j := running.get(name(r)); j != nil {
			if err := running.stop(name(r)); err != nil {
				return nil, err
			}
		}
		return ok, s.DeleteCommand(name(r))
	})
	api("POST /api/command/run", func(w http.ResponseWriter, r *http.Request) (any, error) {
		var values map[string]string
		if err := decode(w, r, &values); err != nil {
			return nil, err
		}
		return ok, running.start(s, name(r), values)
	})
	api("POST /api/command/stop", func(w http.ResponseWriter, r *http.Request) (any, error) {
		return ok, running.stop(name(r))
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
	fmt.Printf("pai ui: %s\nFrom another computer: ssh -L %d:127.0.0.1:%d user@server, then open the same link.\nCtrl+C stops it.\n", url, actual, actual)
	if !*noOpen {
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
