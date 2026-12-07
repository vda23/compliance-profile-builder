//go:build linux && amd64

package main

import (
	"errors"
	"fmt"
	"net"
	"os"
	"strconv"
)

// systemd keeps the original listening socket open while it restarts the service.
func serviceListener(address string) (net.Listener, error) {
	if os.Getenv("LISTEN_PID") != strconv.Itoa(os.Getpid()) || os.Getenv("LISTEN_FDS") == "" {
		return net.Listen("tcp", address)
	}
	if os.Getenv("LISTEN_FDS") != "1" {
		return nil, errors.New("ожидается один TCP-сокет systemd")
	}
	file := os.NewFile(3, "systemd-listener")
	if file == nil {
		return nil, errors.New("systemd не передал сокет")
	}
	defer file.Close()
	return inheritedTCP(file, address)
}

func inheritedTCP(file *os.File, address string) (net.Listener, error) {
	expected, err := net.ResolveTCPAddr("tcp", address)
	if err != nil {
		return nil, err
	}
	l, err := net.FileListener(file)
	if err != nil {
		return nil, err
	}
	actual, ok := l.Addr().(*net.TCPAddr)
	if !ok || actual.Port != expected.Port || actual.Zone != expected.Zone ||
		!(actual.IP.Equal(expected.IP) || actual.IP.IsUnspecified() && expected.IP.IsUnspecified()) {
		_ = l.Close()
		return nil, fmt.Errorf("адрес сокета systemd %s не совпадает с %s", l.Addr(), address)
	}
	return l, nil
}
