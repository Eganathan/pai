package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// asPage calls the API as the page does.
func asPage(s Store) func(method, path, body string) (int, string) {
	h := handler(s, "tok", &jobs{})
	return func(method, path, body string) (int, string) {
		r := httptest.NewRequest(method, "http://127.0.0.1"+path, strings.NewReader(body))
		r.Header.Set("X-Pai-Token", "tok")
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w.Code, w.Body.String()
	}
}

func query(name, dir string) string {
	return "?" + url.Values{"name": {name}, "dir": {dir}}.Encode()
}

func body(name, dir, value string) string {
	b, _ := json.Marshal(map[string]string{"name": name, "dir": dir, "value": value})
	return string(b)
}

func listed(t *testing.T, do func(string, string, string) (int, string)) []variable {
	t.Helper()
	code, out := do("GET", "/api/names", "")
	var got struct{ Vars []variable }
	if err := json.Unmarshal([]byte(out), &got); code != http.StatusOK || err != nil {
		t.Fatal(code, out, err)
	}
	return got.Vars
}

func TestThePageListsEachVariableWithItsFolder(t *testing.T) {
	s, root := folders(t, "a", "b")
	a, b := filepath.Join(root, "a"), filepath.Join(root, "b")
	do := asPage(s)
	// "A1" sorts between "A" and "A@/..." as plain text; the list goes by name.
	must(t, s.SetIn(b, "A", "secret-b"), s.Set(map[string]string{"A1": "secret-1", "A": "secret"}), s.SetIn(a, "A", "secret-a"))
	want := []variable{{Name: "A"}, {Name: "A", Dir: a}, {Name: "A", Dir: b}, {Name: "A1"}}
	if got := listed(t, do); !slices.Equal(got, want) {
		t.Fatal(got)
	}
	if _, out := do("GET", "/api/names", ""); strings.Contains(out, "secret") {
		t.Fatal("the list carries a value", out)
	}
}

func TestThePageKeepsOneNameApartByFolder(t *testing.T) {
	s, root := folders(t, "a", "b", "a/sub")
	a, b := filepath.Join(root, "a"), filepath.Join(root, "b")
	do := asPage(s)
	save := func(dir, value string) {
		t.Helper()
		if code, out := do("PUT", "/api/var", body("env:V", dir, value)); code != http.StatusOK {
			t.Fatal(code, out)
		}
	}
	reads := func(dir, want string) {
		t.Helper()
		if code, out := do("GET", "/api/value"+query("V", dir), ""); code != http.StatusOK || out != `{"value":"`+want+`"}`+"\n" {
			t.Errorf("%q: %d %s, want %s", dir, code, out, want)
		}
	}
	save("", "shared")
	save(a, "in-a")
	save(b, "in-b")
	fileIs(t, s, "V=shared\nV@"+a+"=in-a\nV@"+b+"=in-b\n")
	reads("", "shared")
	reads(a, "in-a")
	reads(b, "in-b")

	// What a folder only gets from its parent is not its own.
	if code, out := do("GET", "/api/value"+query("V", a+"/sub"), ""); code != http.StatusNotFound || strings.Contains(out, "in-a") {
		t.Fatal(code, out)
	}

	save(a, "new-a")
	fileIs(t, s, "V=shared\nV@"+a+"=new-a\nV@"+b+"=in-b\n")
	save("", "new-shared")
	fileIs(t, s, "V=new-shared\nV@"+a+"=new-a\nV@"+b+"=in-b\n")

	remove := func(dir string, status int) {
		t.Helper()
		if code, out := do("DELETE", "/api/var"+query("V", dir), ""); code != status {
			t.Fatal(code, out)
		}
	}
	remove(a, http.StatusOK)
	fileIs(t, s, "V=new-shared\nV@"+b+"=in-b\n")
	remove(a, http.StatusNotFound)
	remove("", http.StatusOK)
	fileIs(t, s, "V@"+b+"=in-b\n")
	remove("", http.StatusNotFound)
	if code, out := do("GET", "/api/value"+query("V", ""), ""); code != http.StatusNotFound {
		t.Fatal(code, out)
	}

	// A deleted folder's variable is still listed, read and removed.
	must(t, os.Remove(b))
	if got := listed(t, do); !slices.Equal(got, []variable{{Name: "V", Dir: b}}) {
		t.Fatal(got)
	}
	reads(b, "in-b")
	remove(b, http.StatusOK)
	fileIs(t, s, "")
}

func TestThePageRefusesAFolderItCannotUse(t *testing.T) {
	s, root := folders(t, "a")
	a, link := filepath.Join(root, "a"), filepath.Join(root, "link")
	must(t, os.Symlink(a, link), s.Set(map[string]string{"V": "shared"}))
	t.Chdir(root) // where "a" would be found, if a short path were taken
	do := asPage(s)
	for _, dir := range []string{"a", ".", "~/a", filepath.Join(root, "none")} {
		if code, out := do("PUT", "/api/var", body("V", dir, "x")); code != http.StatusBadRequest {
			t.Error(dir, code, out)
		}
	}
	if code, out := do("GET", "/api/value"+query("V", "a"), ""); code != http.StatusBadRequest {
		t.Error(code, out)
	}
	if code, out := do("DELETE", "/api/var"+query("V", "a"), ""); code != http.StatusBadRequest {
		t.Error(code, out)
	}
	fileIs(t, s, "V=shared\n")

	// The reply names the folder the variable was saved for, which the page shows.
	if code, out := do("PUT", "/api/var", body("V", link, "x")); code != http.StatusOK || out != `{"name":"V","dir":"`+a+`"}`+"\n" {
		t.Fatal(code, out)
	}
}

// A folder's name reaches the server as it is, whatever is in it.
func TestThePageHandlesAwkwardFolderNames(t *testing.T) {
	names := []string{"with space", "a&dir;b?c#d", "50% + 1", "me@host", "café ☕", `"quoted" <b>`, "ends in space ", strings.Repeat("long", 50)}
	s, root := folders(t, names...)
	do := asPage(s)
	for _, n := range names {
		dir := filepath.Join(root, "x") + "/../" + n // the reply and the list give the plain path
		want := filepath.Join(root, n)
		must(t, os.MkdirAll(filepath.Join(root, "x"), 0o700))
		if code, out := do("PUT", "/api/var", body("V", dir, "value of "+n)); code != http.StatusOK {
			t.Fatal(n, code, out)
		}
		if got := listed(t, do); !slices.Equal(got, []variable{{Name: "V", Dir: want}}) {
			t.Fatal(n, got)
		}
		code, out := do("GET", "/api/value"+query("V", want), "")
		var got struct{ Value string }
		if err := json.Unmarshal([]byte(out), &got); code != http.StatusOK || err != nil || got.Value != "value of "+n {
			t.Fatal(n, code, out, err)
		}
		if code, out := do("DELETE", "/api/var"+query("V", want), ""); code != http.StatusOK {
			t.Fatal(n, code, out)
		}
		fileIs(t, s, "")
	}
}

// Wrong input is refused with words, and nothing is written.
func TestThePageRefusesWrongInputForAFolder(t *testing.T) {
	s, root := folders(t, "a", "has=equals")
	a := filepath.Join(root, "a")
	must(t, s.SetIn(a, "V", "kept"))
	do := asPage(s)
	for _, c := range []struct{ what, body, says string }{
		{"no name", body("", a, "x"), "not a variable name"},
		{"a name with @", body("V@"+a, "", "x"), "not a variable name"},
		{"a name with a space", body("A B", a, "x"), "not a variable name"},
		{"a keychain name", body("keychain:V", a, "x"), "keychain"},
		{"two lines", body("V", a, "x\ny"), "single line"},
		{"a file for a folder", body("V", s.Path, "x"), "is not a folder"},
		{"= in the path", body("V", filepath.Join(root, "has=equals"), "x"), "cannot have variables"},
		{"a very long folder", body("V", "/"+strings.Repeat("y", 100_000), "x"), "is not a folder"},
		{"a very long value", body("V", a, strings.Repeat("y", 2<<20)), "too large"},
		{"not JSON", "V=x", "invalid character"},
	} {
		if code, out := do("PUT", "/api/var", c.body); code != http.StatusBadRequest || !strings.Contains(out, c.says) {
			t.Errorf("%s: %d %.200s", c.what, code, out)
		}
	}
	fileIs(t, s, "V@"+a+"=kept\n")

	// An empty value and a long one are values like any other.
	for _, value := range []string{"", strings.Repeat("z", 500_000)} {
		if code, out := do("PUT", "/api/var", body("V", a, value)); code != http.StatusOK {
			t.Fatal(code, out)
		}
		fileIs(t, s, "V@"+a+"="+value+"\n")
	}
}
