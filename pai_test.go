package main

import (
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
)

const awkward = `p"a's $HOME \n #x = y `

func TestStore(t *testing.T) {
	s := Store{filepath.Join(t.TempDir(), "pai", "env")}
	os.MkdirAll(filepath.Dir(s.Path), 0o700)
	os.WriteFile(s.Path, []byte("# keep me\nA=1\nA=2\n"), 0o600)
	if err := s.Set(map[string]string{"A": "3", "B": awkward}); err != nil {
		t.Fatal(err)
	}
	data, _ := os.ReadFile(s.Path)
	if want := "# keep me\nA=3\nB=" + awkward + "\n"; string(data) != want {
		t.Fatalf("file = %q", data)
	}
	if info, _ := os.Stat(s.Path); info.Mode().Perm() != 0o600 {
		t.Fatalf("mode = %v", info.Mode())
	}
	if err := s.Delete("A"); err != nil {
		t.Fatal(err)
	}
	if s.Delete("A") == nil || s.Set(map[string]string{"1X": "v"}) == nil || s.Set(map[string]string{"X": "a\nB=2"}) == nil {
		t.Fatal("expected refusals")
	}
}

func TestParallelWritesLoseNothing(t *testing.T) {
	s := Store{filepath.Join(t.TempDir(), "env")}
	var wg sync.WaitGroup
	for i := range 40 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if err := s.Set(map[string]string{"V" + strconv.Itoa(i): "x"}); err != nil {
				t.Error(err)
			}
		}()
	}
	wg.Wait()
	if names, _ := s.Names(); len(names) != 40 {
		t.Fatalf("%d names", len(names))
	}
}

func TestShellQuoteRoundTrips(t *testing.T) {
	out, err := exec.Command("sh", "-c", "X="+shellQuote(awkward)+`; printf %s "$X"`).Output()
	if err != nil || string(out) != awkward {
		t.Fatalf("%q %v", out, err)
	}
}

func TestImport(t *testing.T) {
	vars, skipped := parseDotenv("# c\nexport A=\"x y\"\nB='z'\nC=plain\nif true; then\n")
	if vars["A"] != "x y" || vars["B"] != "z" || vars["C"] != "plain" || skipped != 1 {
		t.Fatalf("%v %d", vars, skipped)
	}
}

func TestUIRefusesStrangers(t *testing.T) {
	s := Store{filepath.Join(t.TempDir(), "env")}
	h := handler(s, "tok", &jobs{})
	do := func(method, url, host, token, body string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, url, strings.NewReader(body))
		r.Host = host
		r.Header.Set("X-Pai-Token", token)
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w
	}
	ok := "127.0.0.1:4724"
	if w := do("GET", "/api/names", ok, "tok", ""); !strings.Contains(w.Body.String(), `"names":[]`) {
		t.Fatal("an empty list must be [], got", w.Body)
	}
	if w := do("PUT", "/api/var", ok, "tok", `{"name":"A","value":"secret"}`); w.Code != http.StatusOK {
		t.Fatal(w.Code, w.Body)
	}
	for _, w := range []*httptest.ResponseRecorder{
		do("GET", "/api/value?name=A", ok, "", ""),
		do("GET", "/api/value?name=A", ok, "wrong", ""),
		do("GET", "/api/value?name=A", "evil.example:4724", "tok", ""),
	} {
		if w.Code != http.StatusForbidden || strings.Contains(w.Body.String(), "secret") {
			t.Fatal(w.Code, w.Body)
		}
	}
	if w := do("GET", "/api/names", ok, "tok", ""); strings.Contains(w.Body.String(), "secret") {
		t.Fatal("the list carries a value")
	}
}
