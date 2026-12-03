//go:build linux && amd64

package main

import (
	"context"
	"crypto/tls"
	"errors"
	"flag"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strconv"
	"syscall"
	"time"
)

func run(ctx context.Context, args []string, output io.Writer) error {
	f := flag.NewFlagSet("compliance-profile-builder", flag.ContinueOnError)
	f.SetOutput(output)
	host := f.String("host", "127.0.0.1", "listen address")
	port := f.Int("port", 8443, "listen port")
	cert := f.String("cert", "", "TLS certificate PEM")
	key := f.String("key", "", "TLS private key PEM")
	ver := f.Bool("version", false, "print release version")
	data := f.String("data-dir", fallback(os.Getenv("CPB_DATA_DIR"), "data"), "project and knowledge storage")
	if err := f.Parse(args); err != nil {
		return err
	}
	if *ver {
		fmt.Fprintln(output, version)
		return nil
	}
	if f.NArg() != 0 || *port < 1 || *port > 65535 {
		return errors.New("некорректные аргументы или порт")
	}
	if (*cert == "") != (*key == "") {
		return errors.New("--cert и --key указываются вместе")
	}
	s, err := openStore(filepath.Clean(*data))
	if err != nil {
		return err
	}
	defer s.close()
	srv := &http.Server{Addr: net.JoinHostPort(*host, strconv.Itoa(*port)), Handler: listenerHandler(s, *host, os.Getenv("CPB_ALLOWED_ORIGINS")), ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 90 * time.Second, WriteTimeout: 3 * time.Minute, IdleTimeout: 60 * time.Second, MaxHeaderBytes: 32 << 10, TLSConfig: &tls.Config{MinVersion: tls.VersionTLS12}}
	l, err := net.Listen("tcp", srv.Addr)
	if err != nil {
		return err
	}
	defer l.Close()
	result := make(chan error, 1)
	go func() {
		if *cert != "" {
			result <- srv.ServeTLS(l, *cert, *key)
		} else {
			result <- srv.Serve(l)
		}
	}()
	fmt.Fprintf(output, "Compliance Profile Builder %s (%s)\n", version, l.Addr())
	select {
	case err := <-result:
		return err
	case <-ctx.Done():
		wait, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		if err := srv.Shutdown(wait); err != nil {
			_ = srv.Close()
			return err
		}
		if err := <-result; !errors.Is(err, http.ErrServerClosed) {
			return err
		}
		return nil
	}
}
func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := run(ctx, os.Args[1:], os.Stderr); err != nil && !errors.Is(err, flag.ErrHelp) {
		log.Fatal(err)
	}
}
