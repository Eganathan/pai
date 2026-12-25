package main

import (
	"errors"
	"fmt"
	"net"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

func TestSavedCommandRunsWithVariablesAndStops(t *testing.T) {
	dir := t.TempDir()
	s := Store{filepath.Join(dir, "env")}
	if err := s.Set(map[string]string{"GREETING": "hello"}); err != nil {
		t.Fatal(err)
	}
	// The child starts before the output that says it is time to stop.
	if err := s.SaveCommand("say", Command{Line: `sleep 30 & echo "$GREETING"; wait`, Dir: dir}); err != nil {
		t.Fatal(err)
	}
	if s.SaveCommand("bad name", Command{Line: "ls"}) == nil || s.SaveCommand("x", Command{Line: " "}) == nil {
		t.Fatal("expected refusals")
	}
	js := &jobs{}
	if err := js.start(s, "say", nil); err != nil {
		t.Fatal(err)
	}
	if js.start(s, "say", nil) == nil {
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

func TestAge(t *testing.T) {
	for in, want := range map[string]string{
		"00:09": "under a minute", "01:30": "1 minute", "50:31": "50 minutes",
		"01:40:01": "1 hour", "12-16:45:26": "12 days", "odd": "odd",
	} {
		if got := age(in); got != want {
			t.Errorf("%s: %q, want %q", in, got, want)
		}
	}
}

// The test binary, run again, is the server to stop.
func TestMain(m *testing.M) {
	if how := os.Getenv("PAI_TEST_SERVER"); how != "" {
		if how == "stubborn" {
			signal.Ignore(syscall.SIGTERM)
		}
		ln, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			os.Exit(1)
		}
		fmt.Println(ln.Addr().(*net.TCPAddr).Port)
		time.Sleep(time.Minute)
		os.Exit(0)
	}
	os.Exit(m.Run())
}

func startServer(t *testing.T, how string) (port, pid int) {
	c := exec.Command(os.Args[0])
	c.Env = append(os.Environ(), "PAI_TEST_SERVER="+how)
	out, err := c.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := c.Start(); err != nil {
		t.Fatal(err)
	}
	if _, err := fmt.Fscan(out, &port); err != nil {
		t.Fatal(err)
	}
	done := make(chan struct{})
	go func() { c.Wait(); close(done) }()
	t.Cleanup(func() { c.Process.Kill(); <-done })
	return port, c.Process.Pid
}

func TestStopPortSaysWhetherItStopped(t *testing.T) {
	port, pid := startServer(t, "polite")
	if _, err := stopPort(port, pid+1, false); !errors.Is(err, errNotFound) {
		t.Fatal("stopped a process that was not the one shown", err)
	}
	if done, err := stopPort(port, pid, false); err != nil || len(done) != 1 {
		t.Fatal(done, err)
	}
	port, pid = startServer(t, "stubborn")
	if _, err := stopPort(port, pid, false); !errors.Is(err, errStillRunning) {
		t.Fatal("claimed to stop it", err)
	}
	if done, err := stopPort(port, pid, true); err != nil || len(done) != 1 {
		t.Fatal(done, err)
	}
}

func TestStepsStopAtTheFirstFailure(t *testing.T) {
	s := Store{filepath.Join(t.TempDir(), "env")}
	if err := s.SaveCommand("steps", Command{Line: "echo one\r\nfalse\necho three\n"}); err != nil {
		t.Fatal(err)
	}
	js := &jobs{}
	if err := js.start(s, "steps", nil); err != nil {
		t.Fatal(err)
	}
	<-js.get("steps").done
	if _, status, out := js.get("steps").state(); out != "one\n" || status != "exit status 1" {
		t.Fatalf("%q %q", status, out)
	}
}
