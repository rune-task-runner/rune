package cli

import (
	"bufio"
	"bytes"
	"flag"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/signal"
	"sync/atomic"
	"syscall"
	"time"
)

// serviceTestServerArg runs the test binary as a small HTTP server, the
// body of the services the tests start: /health answers 503 until -delay
// has passed and 200 after it, until /fail makes it answer 500, and /exit
// ends it. Every other request is logged on standard output.
const serviceTestServerArg = "--service-test-server"

func runServiceTestServer(args []string) int {
	fs := flag.NewFlagSet(serviceTestServerArg, flag.ContinueOnError)
	addr := fs.String("addr", "127.0.0.1:0", "listen address")
	delay := fs.Duration("delay", 0, "time before /health answers 200")
	ignoreTerm := fs.Bool("ignore-term", false, "ignore SIGTERM")
	say := fs.String("say", "", "a line to print on standard error at start")
	spew := fs.Int("spew", 0, "bytes to print on standard output at start, in lines of 100")
	long := fs.Int("long", 0, "bytes of one line to print on standard output at start")
	if fs.Parse(args) != nil {
		return 2
	}
	if *ignoreTerm {
		signal.Ignore(syscall.SIGTERM)
	}
	l, err := net.Listen("tcp", *addr)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	if *say != "" {
		fmt.Fprintln(os.Stderr, *say)
	}
	out := bufio.NewWriterSize(os.Stdout, 64<<10)
	line := append(bytes.Repeat([]byte("x"), 99), '\n')
	for n := *spew; n > 0; n -= len(line) {
		_, _ = out.Write(line[:min(n, len(line))])
	}
	if *long > 0 {
		_, _ = out.Write(bytes.Repeat([]byte("y"), *long))
		_ = out.WriteByte('\n')
	}
	_ = out.Flush()
	start := time.Now()
	var failing atomic.Bool
	mux := http.NewServeMux()
	mux.HandleFunc("/health", func(w http.ResponseWriter, r *http.Request) {
		switch {
		case failing.Load():
			w.WriteHeader(http.StatusInternalServerError)
		case time.Since(start) < *delay:
			w.WriteHeader(http.StatusServiceUnavailable)
		}
	})
	mux.HandleFunc("/fail", func(http.ResponseWriter, *http.Request) { failing.Store(true) })
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		fmt.Printf("request %s\n", r.URL.Path)
		fmt.Fprintln(w, "hello")
	})
	srv := &http.Server{Handler: mux, ReadHeaderTimeout: 5 * time.Second}
	mux.HandleFunc("/exit", func(http.ResponseWriter, *http.Request) { go func() { _ = srv.Close() }() })
	_ = srv.Serve(l)
	return 0
}
