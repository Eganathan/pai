package main

import (
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestSavedCommandRunsWithVariablesAndStops(t *testing.T) {
	dir := t.TempDir()
	s := Store{filepath.Join(dir, "env")}
	if err := s.Set(map[string]string{"GREETING": "hello"}); err != nil {
		t.Fatal(err)
	}
	if err := s.SaveCommand("say", Command{`echo "$GREETING"; sleep 30 & wait`, dir}); err != nil {
		t.Fatal(err)
	}
	if s.SaveCommand("bad name", Command{"ls", ""}) == nil || s.SaveCommand("x", Command{" ", ""}) == nil {
		t.Fatal("expected refusals")
	}
	js := &jobs{}
	if err := js.start(s, "say"); err != nil {
		t.Fatal(err)
	}
	if js.start(s, "say") == nil {
		t.Fatal("started twice")
	}
	for i := 0; ; i++ {
		if _, _, out := js.get("say").state(); strings.Contains(out, "hello") {
			break
		} else if i > 200 {
			t.Fatal("no output: " + out)
		}
		time.Sleep(10 * time.Millisecond)
	}
	began := time.Now()
	js.stopAll()
	if running, _, _ := js.get("say").state(); running || time.Since(began) > 2*time.Second {
		t.Fatal("did not stop with its child")
	}
}

func TestPortsSeesOurListenerAndWillNotStopUs(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	port := ln.Addr().(*net.TCPAddr).Port
	all, err := listeners()
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, l := range all {
		found = found || (l.Port == port && l.PID == os.Getpid())
	}
	if !found {
		t.Fatalf("port %d not listed", port)
	}
	if _, err := stopPort(port, 0, false); err == nil {
		t.Fatal("stopped ourselves")
	}
}

func TestStepsStopAtTheFirstFailure(t *testing.T) {
	s := Store{filepath.Join(t.TempDir(), "env")}
	if err := s.SaveCommand("steps", Command{"echo one\r\nfalse\necho three\n", ""}); err != nil {
		t.Fatal(err)
	}
	js := &jobs{}
	if err := js.start(s, "steps"); err != nil {
		t.Fatal(err)
	}
	<-js.get("steps").done
	if _, status, out := js.get("steps").state(); out != "one\n" || status != "exit status 1" {
		t.Fatalf("%q %q", status, out)
	}
}
