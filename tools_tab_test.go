package main

import (
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// fakeSite stands in for tools.eknath.dev and counts what it is asked for.
func fakeSite(t *testing.T, serve http.HandlerFunc) *atomic.Int32 {
	t.Helper()
	hits := &atomic.Int32{}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		serve(w, r)
	}))
	before := toolsSite
	toolsSite = server.URL
	t.Cleanup(func() {
		toolsSite = before
		server.Close()
	})
	return hits
}

func lists(index, search string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/index.json":
			io.WriteString(w, index)
		case "/search.json":
			io.WriteString(w, search)
		default:
			http.NotFound(w, r)
		}
	}
}

func TestTheToolsComeWithTheirDescriptions(t *testing.T) {
	s, _ := folders(t)
	fakeSite(t, lists(
		`{"tools":[{"id":"qr-code","title":"QR code","page":"/qr-code/"},{"id":"json","title":""},
			{"id":"../up","title":"x"},{"id":"A","title":"x"},{"id":"a/b","title":"x"},{"id":"a b","title":"x"},
			{"id":"","title":"x"},{"id":"end\n","title":"x"},{"id":"q?x","title":"x"},{"id":"a#b","title":"x"},
			{"id":"qr-code","title":"again"}]}`,
		`[{"t":"QR code","u":"/qr-code/","d":"Make a code"},{"t":"An article","u":"/blog/json/","d":"not a tool"}]`))
	code, out := asPage(s)("GET", "/api/tools/list", "")
	want := `{"note":"","tools":[{"id":"qr-code","title":"QR code","description":"Make a code"},{"id":"json","title":"json","description":""}]}`
	if code != http.StatusOK || strings.TrimSpace(out) != want {
		t.Fatal(code, out)
	}
}

func TestToolsWithoutTheirDescriptionsAreStillListed(t *testing.T) {
	s, _ := folders(t)
	fakeSite(t, lists(`{"tools":[{"id":"qr","title":"QR"}]}`, `not json`))
	code, out := asPage(s)("GET", "/api/tools/list", "")
	if code != http.StatusOK || !strings.Contains(out, `"id":"qr"`) || !strings.Contains(out, "descriptions could not be fetched") {
		t.Fatal(code, out)
	}
}

func TestASiteThatCannotBeReachedLeavesTheRestWorking(t *testing.T) {
	s, _ := folders(t)
	must(t, s.Set(map[string]string{"A": "made-up"}))
	do := asPage(s)
	if code, out := do("PUT", "/api/tools", `{"favourites":[{"id":"qr","title":"QR"}]}`); code != http.StatusOK {
		t.Fatal(code, out)
	}
	gone := httptest.NewServer(http.NotFoundHandler())
	gone.Close()
	before := toolsSite
	toolsSite = gone.URL
	t.Cleanup(func() { toolsSite = before })

	if code, out := do("GET", "/api/tools/list", ""); code != http.StatusBadRequest || !strings.Contains(out, "cannot get the tools from tools.eknath.dev") {
		t.Fatal(code, out)
	}
	if code, out := do("GET", "/api/tools", ""); code != http.StatusOK || !strings.Contains(out, `"id":"qr"`) {
		t.Fatal(code, out)
	}
	if code, out := do("GET", "/api/names", ""); code != http.StatusOK || !strings.Contains(out, `"A"`) {
		t.Fatal(code, out)
	}
}

func TestAnAnswerThatIsNotTheListIsRefused(t *testing.T) {
	s, _ := folders(t)
	elsewhere := httptest.NewServer(lists(`{"tools":[{"id":"other"}]}`, `[]`))
	defer elsewhere.Close()
	before := toolsTimeout
	toolsTimeout = 200 * time.Millisecond
	t.Cleanup(func() { toolsTimeout = before })

	for name, c := range map[string]struct {
		serve http.HandlerFunc
		says  string
	}{
		"an error page":  {http.NotFound, "404"},
		"not JSON":       {lists("<html>", "[]"), "not the list"},
		"no tools in it": {lists("{}", "[]"), "no list of tools"},
		"too large":      {lists(`{"tools":[]}`+strings.Repeat(" ", toolsLimit), "[]"), "too large"},
		"sent elsewhere": {func(w http.ResponseWriter, r *http.Request) {
			http.Redirect(w, r, elsewhere.URL+r.URL.Path, http.StatusFound)
		}, "somewhere else"},
		"too slow": {func(w http.ResponseWriter, r *http.Request) {
			select {
			case <-r.Context().Done():
			case <-time.After(5 * time.Second):
			}
		}, "deadline"},
	} {
		t.Run(name, func(t *testing.T) {
			fakeSite(t, c.serve)
			if code, out := asPage(s)("GET", "/api/tools/list", ""); code != http.StatusBadRequest || !strings.Contains(out, c.says) {
				t.Fatal(code, out)
			}
		})
	}
}

func TestTheToolsNeedTheToken(t *testing.T) {
	s, _ := folders(t)
	hits := fakeSite(t, lists(`{"tools":[]}`, `[]`))
	for _, call := range [][2]string{{"GET", "/api/tools"}, {"PUT", "/api/tools"}, {"GET", "/api/tools/list"}} {
		for _, token := range []string{"", "wrong"} {
			r := httptest.NewRequest(call[0], "http://127.0.0.1"+call[1], strings.NewReader(`{"favourites":[{"id":"qr"}]}`))
			r.Header.Set("X-Pai-Token", token)
			w := httptest.NewRecorder()
			handler(s, "tok", &jobs{}).ServeHTTP(w, r)
			if w.Code != http.StatusForbidden {
				t.Errorf("%v with token %q: %d %s", call, token, w.Code, w.Body)
			}
		}
	}
	if _, err := os.Stat(s.toolsPath()); hits.Load() != 0 || err == nil {
		t.Fatal("a caller without the token got through", hits.Load(), err)
	}
}

func TestOnlyAskingForTheListGoesToTheSite(t *testing.T) {
	s, _ := folders(t)
	hits := fakeSite(t, lists(`{"tools":[]}`, `[]`))
	do := asPage(s)
	do("GET", "/", "")
	do("GET", "/api/names", "")
	do("GET", "/api/tools", "")
	do("PUT", "/api/tools", `{"favourites":[{"id":"qr","title":"QR"}]}`)
	if hits.Load() != 0 {
		t.Fatal("the site was contacted unasked")
	}
	do("GET", "/api/tools/list", "")
	if hits.Load() != 2 {
		t.Fatal(hits.Load())
	}
}

func TestFavouritesAreKeptInOrderBesideTheFile(t *testing.T) {
	s, _ := folders(t)
	do := asPage(s)
	if code, out := do("GET", "/api/tools", ""); code != http.StatusOK || strings.TrimSpace(out) != `{"favourites":[]}` {
		t.Fatal(code, out)
	}
	code, out := do("PUT", "/api/tools", `{"favourites":[{"id":"z","title":"Z","description":"not kept"},{"id":"a","title":""},{"id":"z","title":"again"}]}`)
	want := `{"favourites":[{"id":"z","title":"Z"},{"id":"a","title":"a"}]}`
	if code != http.StatusOK || strings.TrimSpace(out) != want {
		t.Fatal(code, out)
	}
	if _, out := do("GET", "/api/tools", ""); strings.TrimSpace(out) != want {
		t.Fatal(out)
	}
	if s.toolsPath() != filepath.Join(filepath.Dir(s.Path), "tools.json") {
		t.Fatal(s.toolsPath())
	}
	info, err := os.Stat(s.toolsPath())
	data, readErr := os.ReadFile(s.toolsPath())
	if err != nil || readErr != nil || info.Mode().Perm() != 0o600 || strings.Contains(string(data), "not kept") {
		t.Fatal(err, readErr, string(data))
	}

	for _, bad := range []string{
		`{"favourites":[{"id":"../up"}]}`, `{"favourites":[{"id":"ok"},{"id":"Big"}]}`, `{"favourites":[{"id":""}]}`,
		`{"favourites":[{"id":"a\n"}]}`, `{"favourites":[{"id":"x/play"}]}`, `{"favourites":null}`, `{}`, `[`,
	} {
		if code, out := do("PUT", "/api/tools", bad); code != http.StatusBadRequest {
			t.Error(bad, code, out)
		}
	}
	if _, out := do("GET", "/api/tools", ""); strings.TrimSpace(out) != want {
		t.Fatal("a refused save changed the list", out)
	}
	if _, out := do("PUT", "/api/tools", `{"favourites":[]}`); strings.TrimSpace(out) != `{"favourites":[]}` {
		t.Fatal(out)
	}

	// A file written by hand: a bad id never reaches the page.
	must(t, os.WriteFile(s.toolsPath(), []byte(`{"favourites":[{"id":"//evil.example","title":"x"},{"id":"ok","title":"OK"}]}`), 0o600))
	if _, out := do("GET", "/api/tools", ""); strings.TrimSpace(out) != `{"favourites":[{"id":"ok","title":"OK"}]}` {
		t.Fatal(out)
	}
	// One that cannot be read is said, and not written over.
	must(t, os.WriteFile(s.toolsPath(), []byte(`{broken`), 0o600))
	for _, method := range []string{"GET", "PUT"} {
		if code, out := do(method, "/api/tools", `{"favourites":[]}`); code != http.StatusBadRequest || !strings.Contains(out, "tools.json") {
			t.Fatal(method, code, out)
		}
	}
	if data, _ := os.ReadFile(s.toolsPath()); string(data) != `{broken` {
		t.Fatal(string(data))
	}
}

func TestFavouritesOnANewComputerAndOnesTooLarge(t *testing.T) {
	// Nothing has been saved yet, so not even the folder of the env file is there.
	s := Store{filepath.Join(t.TempDir(), "not", "made", "env")}
	do := asPage(s)
	want := `{"favourites":[{"id":"qr","title":"Two lines"}]}`
	if code, out := do("PUT", "/api/tools", `{"favourites":[{"id":"qr","title":" Two\n lines "}]}`); code != http.StatusOK || strings.TrimSpace(out) != want {
		t.Fatal(code, out)
	}
	huge := `{"favourites":[{"id":"big","title":"` + strings.Repeat("x", 2<<20) + `"}]}`
	if code, out := do("PUT", "/api/tools", huge); code != http.StatusBadRequest || !strings.Contains(out, "too large") {
		t.Fatal(code, out)
	}
	if _, out := do("GET", "/api/tools", ""); strings.TrimSpace(out) != want {
		t.Fatal("a refused save changed the list", out)
	}
}

func TestASiteWithNoToolsGivesAnEmptyList(t *testing.T) {
	s, _ := folders(t)
	fakeSite(t, lists(`{"tools":[]}`, `[]`))
	if code, out := asPage(s)("GET", "/api/tools/list", ""); code != http.StatusOK || strings.TrimSpace(out) != `{"note":"","tools":[]}` {
		t.Fatal(code, out)
	}
}

func TestThePageMayFrameOnlyTheToolsSite(t *testing.T) {
	s, _ := folders(t)
	fakeSite(t, http.NotFound) // moving where the lists come from does not move what may be framed
	w := httptest.NewRecorder()
	handler(s, "tok", &jobs{}).ServeHTTP(w, httptest.NewRequest("GET", "http://127.0.0.1/", nil))
	want := "default-src 'none'; script-src 'unsafe-inline'; style-src 'unsafe-inline'; connect-src 'self'; img-src 'self'; " +
		"frame-src https://tools.eknath.dev; frame-ancestors 'none'; base-uri 'none'; form-action 'none'"
	if got := w.Header().Get("Content-Security-Policy"); got != want {
		t.Fatal(got)
	}
}
