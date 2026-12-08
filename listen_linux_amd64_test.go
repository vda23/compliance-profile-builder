//go:build linux && amd64

package main

import (
	"net"
	"os"
	"path/filepath"
	"strconv"
	"testing"
)

func TestInheritedListeningSocket(t *testing.T) {
	l, err := net.ListenTCP("tcp4", &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	file, err := l.File()
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	port := l.Addr().(*net.TCPAddr).Port
	for _, addr := range []string{"bad::port", net.JoinHostPort("0.0.0.0", strconv.Itoa(port)), "127.0.0.1:0"} {
		if dup, err := inheritedTCP(file, addr); err == nil {
			dup.Close()
			t.Fatalf("accepted %s", addr)
		}
	}
	dup, err := inheritedTCP(file, l.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	dup.Close()
	// A connection queued during a service restart is accepted by the successor.
	conn, err := net.Dial("tcp", l.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	l.Close()
	next, err := inheritedTCP(file, net.JoinHostPort("127.0.0.1", strconv.Itoa(port)))
	if err != nil {
		t.Fatal(err)
	}
	defer next.Close()
	accepted, err := next.Accept()
	if err != nil {
		t.Fatal(err)
	}
	accepted.Close()
	f, err := os.Create(filepath.Join(t.TempDir(), "regular"))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if dup, err := inheritedTCP(f, "127.0.0.1:1"); err == nil {
		dup.Close()
		t.Fatal("accepted ordinary file")
	}
}

func TestActivationEnvironment(t *testing.T) {
	t.Setenv("LISTEN_PID", strconv.Itoa(os.Getpid()))
	t.Setenv("LISTEN_FDS", "2")
	if l, err := serviceListener("127.0.0.1:0"); err == nil {
		l.Close()
		t.Fatal("accepted multiple descriptors")
	}
	t.Setenv("LISTEN_PID", "0")
	l, err := serviceListener("127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	l.Close()
}
