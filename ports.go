package main

import (
	"bufio"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"
)

// Listener is one process listening on one TCP port. PID is 0 when the
// process belongs to someone else and cannot be seen.
type Listener struct {
	Port    int    `json:"port"`
	PID     int    `json:"pid"`
	Name    string `json:"name"`
	Command string `json:"command"`
	Dir     string `json:"dir"`
	Age     string `json:"age"`
	System  bool   `json:"system"`
}

// Part of the operating system; pai lists these but never stops them.
func isSystem(command string) bool {
	for _, p := range []string{"/System/", "/usr/libexec/", "/usr/sbin/", "/lib/systemd/", "/usr/lib/systemd/", "sshd:"} {
		if strings.HasPrefix(command, p) {
			return true
		}
	}
	return false
}

func listeners() ([]Listener, error) {
	var found []Listener
	var err error
	if runtime.GOOS == "linux" {
		found, err = procListeners()
	} else {
		found, err = lsofListeners()
	}
	if err != nil {
		return nil, err
	}
	describe(found)
	slices.SortFunc(found, func(a, b Listener) int {
		if a.Port != b.Port {
			return a.Port - b.Port
		}
		return a.PID - b.PID
	})
	// The same process on IPv4 and IPv6 is one entry.
	return slices.CompactFunc(found, func(a, b Listener) bool { return a.Port == b.Port && a.PID == b.PID }), nil
}

// lsofFields reads `lsof -F` output, calling f for every field of every line.
func lsofFields(args []string, f func(key byte, value string)) error {
	out, err := exec.Command("lsof", args...).Output()
	var exit *exec.ExitError
	if err != nil && !errors.As(err, &exit) { // lsof exits 1 when it finds nothing
		return fmt.Errorf("lsof: %w", err)
	}
	for _, l := range strings.Split(string(out), "\n") {
		if l != "" {
			f(l[0], l[1:])
		}
	}
	return nil
}

func lsofListeners() ([]Listener, error) {
	var found []Listener
	var cur Listener
	err := lsofFields([]string{"-nP", "-iTCP", "-sTCP:LISTEN", "-Fpcn"}, func(k byte, v string) {
		switch k {
		case 'p':
			pid, _ := strconv.Atoi(v)
			cur = Listener{PID: pid}
		case 'c':
			cur.Name = v
		case 'n':
			if port, err := strconv.Atoi(v[strings.LastIndex(v, ":")+1:]); err == nil {
				l := cur
				l.Port = port
				found = append(found, l)
			}
		}
	})
	if err != nil || len(found) == 0 {
		return found, err
	}
	dirs := map[int]string{}
	pid := 0
	err = lsofFields([]string{"-a", "-d", "cwd", "-p", pidList(found), "-Fpn"}, func(k byte, v string) {
		if k == 'p' {
			pid, _ = strconv.Atoi(v)
		} else if k == 'n' {
			dirs[pid] = v
		}
	})
	for i := range found {
		found[i].Dir = dirs[found[i].PID]
	}
	return found, err
}

// procListeners reads Linux's /proc, so a bare server needs no extra tools.
func procListeners() ([]Listener, error) {
	ports := map[string]int{} // socket inode -> port
	for _, table := range []string{"/proc/net/tcp", "/proc/net/tcp6"} {
		f, err := os.Open(table)
		if err != nil {
			continue
		}
		sc := bufio.NewScanner(f)
		for sc.Scan() {
			c := strings.Fields(sc.Text())
			if len(c) < 10 || c[3] != "0A" { // 0A is LISTEN
				continue
			}
			port, err := strconv.ParseInt(c[1][strings.LastIndex(c[1], ":")+1:], 16, 32)
			if err == nil {
				ports[c[9]] = int(port)
			}
		}
		f.Close()
	}
	var found []Listener
	seen := map[string]bool{}
	fds, _ := filepath.Glob("/proc/[0-9]*/fd/*")
	for _, fd := range fds {
		link, err := os.Readlink(fd)
		if err != nil || !strings.HasPrefix(link, "socket:[") {
			continue
		}
		inode := strings.TrimSuffix(strings.TrimPrefix(link, "socket:["), "]")
		port, ok := ports[inode]
		if !ok {
			continue
		}
		proc := filepath.Dir(filepath.Dir(fd))
		pid, _ := strconv.Atoi(filepath.Base(proc))
		name, _ := os.ReadFile(proc + "/comm")
		dir, _ := os.Readlink(proc + "/cwd")
		found = append(found, Listener{Port: port, PID: pid, Name: strings.TrimSpace(string(name)), Dir: dir})
		seen[inode] = true
	}
	for inode, port := range ports {
		if !seen[inode] {
			found = append(found, Listener{Port: port})
		}
	}
	return found, nil
}

func pidList(ls []Listener) string {
	var ids []string
	for _, l := range ls {
		if l.PID > 0 {
			ids = append(ids, strconv.Itoa(l.PID))
		}
	}
	slices.Sort(ids)
	return strings.Join(slices.Compact(ids), ",")
}

// age turns ps's [[days-]hours:]minutes:seconds into words.
func age(etime string) string {
	days, clock, ok := strings.Cut(etime, "-")
	if !ok {
		days, clock = "0", etime
	}
	parts := strings.Split(clock, ":")
	if len(parts) == 2 {
		parts = append([]string{"0"}, parts...)
	}
	if len(parts) != 3 {
		return etime
	}
	for i, unit := range []string{"day", "hour", "minute"} {
		n, err := strconv.Atoi([]string{days, parts[0], parts[1]}[i])
		if err != nil {
			return etime
		}
		if n == 1 {
			return "1 " + unit
		} else if n > 1 {
			return fmt.Sprintf("%d %ss", n, unit)
		}
	}
	return "under a minute"
}

// describe adds each process's command line and how long it has run.
func describe(found []Listener) {
	ids := pidList(found)
	if ids == "" {
		return
	}
	out, _ := exec.Command("ps", "-o", "pid=,etime=,command=", "-p", ids).Output()
	for _, line := range strings.Split(string(out), "\n") {
		c := strings.Fields(line)
		if len(c) < 3 {
			continue
		}
		pid, _ := strconv.Atoi(c[0])
		for i := range found {
			if found[i].PID == pid {
				found[i].Age, found[i].Command = age(c[1]), strings.Join(c[2:], " ")
				found[i].System = isSystem(found[i].Command)
			}
		}
	}
}

var errStillRunning = errors.New("still running")

// stopPort signals what is listening on port, then waits to see it go. A pid
// other than 0 limits it to that process, so a stale list cannot stop a newcomer.
func stopPort(port, pid int, force bool) ([]Listener, error) {
	all, err := listeners()
	if err != nil {
		return nil, err
	}
	sig := syscall.SIGTERM
	if force {
		sig = syscall.SIGKILL
	}
	var stopped []Listener
	for _, l := range all {
		if l.Port != port || (pid != 0 && l.PID != pid) {
			continue
		}
		if l.PID <= 1 || l.PID == os.Getpid() || l.System {
			return stopped, fmt.Errorf("port %d: pai will not stop that process", port)
		}
		if err := syscall.Kill(l.PID, sig); err != nil {
			return stopped, fmt.Errorf("cannot stop %s (%d): %w", l.Name, l.PID, err)
		}
		stopped = append(stopped, l)
	}
	if len(stopped) == 0 {
		return nil, fmt.Errorf("nothing of yours to stop on port %d: %w", port, errNotFound)
	}
	for range 10 {
		time.Sleep(200 * time.Millisecond)
		if all, err = listeners(); err != nil {
			return nil, err
		}
		left := slices.ContainsFunc(all, func(l Listener) bool {
			return l.Port == port && slices.ContainsFunc(stopped, func(s Listener) bool { return s.PID == l.PID })
		})
		if !left {
			return stopped, nil
		}
	}
	return nil, fmt.Errorf("asked %s (%d) to stop, but it is %w on port %d", stopped[0].Name, stopped[0].PID, errStillRunning, port)
}
