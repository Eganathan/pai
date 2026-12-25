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

// browsed asks for a folder as the page's picker does.
func browsed(t *testing.T, s Store, path string, more ...string) folderList {
	t.Helper()
	code, out := asPage(s)("GET", "/api/folders?path="+url.QueryEscape(path)+strings.Join(more, ""), "")
	var got folderList
	if err := json.Unmarshal([]byte(out), &got); code != http.StatusOK || err != nil {
		t.Fatal(path, code, out, err)
	}
	return got
}

func TestListingFoldersNeedsTheToken(t *testing.T) {
	s, root := folders(t, "private-name")
	for _, token := range []string{"", "wrong"} {
		r := httptest.NewRequest("GET", "http://127.0.0.1/api/folders?path="+url.QueryEscape(root), nil)
		r.Header.Set("X-Pai-Token", token)
		w := httptest.NewRecorder()
		handler(s, "tok", &jobs{}).ServeHTTP(w, r)
		if w.Code != http.StatusForbidden || strings.Contains(w.Body.String(), "private-name") {
			t.Errorf("token %q: %d %s", token, w.Code, w.Body)
		}
	}
}

func TestListingFoldersLeavesFilesOut(t *testing.T) {
	s, root := folders(t, "b", "a/inside", ".hidden")
	must(t,
		os.WriteFile(filepath.Join(root, "file"), []byte("x"), 0o600),
		os.WriteFile(filepath.Join(root, ".dotfile"), []byte("x"), 0o600),
		os.Symlink(filepath.Join(root, "a"), filepath.Join(root, "to-folder")),
		os.Symlink(filepath.Join(root, "file"), filepath.Join(root, "to-file")),
		os.Symlink(filepath.Join(root, "gone"), filepath.Join(root, "to-nothing")),
		os.Symlink(filepath.Join(root, "a"), filepath.Join(root, ".to-hidden")),
	)
	got := browsed(t, s, root)
	if want := []string{"a", "b", "to-folder"}; got.Path != root || got.Parent != filepath.Dir(root) || !slices.Equal(got.Folders, want) {
		t.Fatal(got)
	}
	for _, more := range []string{"&hidden=0", "&hidden=", "&hidden=true"} {
		if got := browsed(t, s, root, more); len(got.Folders) != 3 {
			t.Error(more, got.Folders)
		}
	}
	if got := browsed(t, s, root, "&hidden=1"); !slices.Equal(got.Folders, []string{".hidden", ".to-hidden", "a", "b", "to-folder"}) {
		t.Fatal(got.Folders)
	}

	// A link to a folder opens, and keeps its own path so that Up goes back.
	link := filepath.Join(root, "to-folder")
	if got := browsed(t, s, link+"/"); got.Path != link || got.Parent != root || !slices.Equal(got.Folders, []string{"inside"}) {
		t.Fatal(got)
	}
	// ".." after a link leads out of the folder it points to.
	must(t, os.Symlink(filepath.Join(root, "a/inside"), filepath.Join(root, "b/deep")))
	if got := browsed(t, s, filepath.Join(root, "b")+"/deep/.."); got.Path != filepath.Join(root, "a") {
		t.Fatal(got)
	}
	// An empty folder is an empty list, not null, and the root has nothing above it.
	if _, out := asPage(s)("GET", "/api/folders?path="+url.QueryEscape(filepath.Join(root, "b", "deep")), ""); !strings.Contains(out, `"folders":[]`) || !strings.Contains(out, `"used":[]`) {
		t.Fatal(out)
	}
	if got := browsed(t, s, "/"); got.Path != "/" || got.Parent != "" {
		t.Fatal(got)
	}
}

func TestListingFoldersStartsAtHomeWithTheUsedOnesOnTop(t *testing.T) {
	s, root := folders(t, "home/in-home", "shop", "web", "gone")
	home, shop, web, gone := filepath.Join(root, "home"), filepath.Join(root, "shop"), filepath.Join(root, "web"), filepath.Join(root, "gone")
	t.Setenv("HOME", home)
	link := filepath.Join(root, "link")
	must(t,
		os.Symlink(shop, link),
		s.Set(map[string]string{"SHARED": "secret-shared"}),
		s.SetIn(shop, "A", "secret-a"),
		s.SetIn(shop, "B", "secret-b"),
		s.SetIn(gone, "A", "secret-gone"),
		s.AddCommands(map[string]Command{
			"same":     {Line: "true", Dir: link},
			"web":      {Line: "true", Dir: web},
			"anywhere": {Line: "true"},
			"short":    {Line: "true", Dir: "."},
			"file":     {Line: "true", Dir: s.Path},
		}),
		os.Remove(gone),
	)
	got := browsed(t, s, "")
	if got.Path != home || !slices.Equal(got.Folders, []string{"in-home"}) || !slices.Equal(got.Used, []string{shop, web}) {
		t.Fatal(got)
	}
	if _, out := asPage(s)("GET", "/api/folders?path=", ""); strings.Contains(out, "secret") {
		t.Fatal("the list carries a value", out)
	}
}

func TestListingFoldersRefusesWhatItCannotList(t *testing.T) {
	s, root := folders(t, "a", "locked/in")
	file, locked := filepath.Join(root, "file"), filepath.Join(root, "locked")
	must(t, os.WriteFile(file, []byte("x"), 0o600))
	t.Chdir(root) // where "a" would be found, if a short path were taken
	do := asPage(s)
	refused := func(path, says string) {
		t.Helper()
		code, out := do("GET", "/api/folders?path="+url.QueryEscape(path), "")
		if code != http.StatusBadRequest || !strings.Contains(out, says) || strings.Contains(out, `"folders"`) {
			t.Errorf("%q: %d %s", path, code, out)
		}
	}
	for _, path := range []string{"a", ".", "..", "~", "~/a"} {
		refused(path, "starting with /")
	}
	refused(file, file+" is not a folder")
	refused(filepath.Join(root, "none"), "is not a folder")

	if os.Geteuid() == 0 {
		t.Skip("root can read any folder")
	}
	must(t, os.Chmod(locked, 0))
	t.Cleanup(func() { os.Chmod(locked, 0o700) })
	refused(locked, `"cannot open `+locked+`: permission denied"`)
	refused(locked+"/in", `"cannot open `+locked+`/in: permission denied"`)
}

// A folder found in the list must open by the path the page makes of its name.
func TestListingFoldersTakesOddAndWrongPaths(t *testing.T) {
	names := []string{"with space", "a&b=c", "100%", "#1", "q?x+y", "<b>", "தமிழ்", "..dots", "end ", strings.Repeat("long", 60)}
	s, root := folders(t, names...)
	got := browsed(t, s, root, "&hidden=1")
	if len(got.Folders) != len(names) {
		t.Fatal(got.Folders)
	}
	for _, n := range got.Folders {
		if in := browsed(t, s, root+"/"+n); in.Path != root+"/"+n || in.Parent != root {
			t.Errorf("%q: %+v", n, in)
		}
	}
	for _, path := range []string{root + "/" + strings.Repeat("x", 5000), strings.Repeat("/x", 3000), root + "/a\x00b", " " + root} {
		code, out := asPage(s)("GET", "/api/folders?path="+url.QueryEscape(path), "")
		if code != http.StatusBadRequest || !strings.Contains(out, `"error"`) || strings.Contains(out, `"folders"`) {
			t.Errorf("%.40q: %d %.200s", path, code, out)
		}
	}
	if code, out := asPage(s)("POST", "/api/folders", ""); code != http.StatusMethodNotAllowed {
		t.Error("POST:", code, out)
	}
}

func TestTheKeelHintIsForSharedVariablesOnly(t *testing.T) {
	bin := buildPai(t)
	s, root := folders(t, "a")
	for _, c := range []struct {
		args []string
		says string
	}{
		{[]string{"set", "PAI_T_V"}, "saved PAI_T_V; in Keel, name it env:PAI_T_V\n"},
		{[]string{"set", "--dir", "a", "PAI_T_V"}, "saved PAI_T_V for " + filepath.Join(root, "a") + "\n"},
	} {
		if out, err := pai(t, bin, s, root, "made-up\n", nil, c.args...); err != nil || out != c.says {
			t.Errorf("%v: %q %v, want %q", c.args, out, err, c.says)
		}
	}
}

func TestHelpDescribesThePicker(t *testing.T) {
	readme, err := os.ReadFile("README.md")
	must(t, err)
	for what, text := range map[string]string{"pai help ui": helps["ui"], "README": string(readme)} {
		for _, says := range []string{"Choose…", "Use this folder", "home folder", "never files", "hidden folders", "Typing a path still works"} {
			if !strings.Contains(text, says) {
				t.Error(what, "does not say", says)
			}
		}
	}
}
