package main

import (
	"bufio"
	"bytes"
	"io"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
)

// syncBuffer is a bytes.Buffer safe for concurrent use.
type syncBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

// fake is a modbusd: it records each request line, and answers what answer returns for it, called one request at a
// time, or closes the connection for "".
type fake struct {
	path   string
	answer func(request string) string

	l      *net.UnixListener
	served sync.WaitGroup

	mu       sync.Mutex
	requests []string
}

func (b *syncBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()

	return b.b.Write(p)
}

func (b *syncBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()

	return b.b.String()
}

// newFake returns a fake listening until the test ends.
func newFake(t *testing.T, answer func(request string) string) *fake {
	t.Helper()
	f := &fake{path: socketPath(t), answer: answer}
	l, err := net.ListenUnix("unix", &net.UnixAddr{Name: f.path, Net: "unix"})
	if err != nil {
		t.Fatal(err)
	}
	f.l = l
	f.served.Go(f.serve)
	t.Cleanup(func() {
		_ = l.Close()
		f.served.Wait()
	})

	return f
}

// answerOK answers ok to a write, and to a read the values from its address, one by one, as many as its quantity.
func answerOK(request string) string {
	fields := strings.Fields(request)
	if function, _ := strconv.Atoi(fields[1]); len(fields) != 4 || function > 4 {
		return "ok"
	}
	address, _ := strconv.Atoi(fields[2])
	quantity, _ := strconv.Atoi(fields[3])
	var answer strings.Builder
	answer.WriteString("ok")
	for v := range quantity {
		answer.WriteString(" " + strconv.Itoa(address+v))
	}

	return answer.String()
}

// runWith runs args with stdin, and returns the exit status, stdout and stderr.
func runWith(t *testing.T, stdin io.Reader, args ...string) (int, string, string) {
	t.Helper()
	var stdout, stderr syncBuffer
	code := run(t.Context(), args, env{stdin: stdin, stdout: &stdout, stderr: &stderr})

	return code, stdout.String(), stderr.String()
}

// socketPath returns a path for a unix socket, short enough for sun_path, which t.TempDir's may not be.
func socketPath(t *testing.T) string {
	t.Helper()
	dir, err := os.MkdirTemp("", "modbus") //nolint:usetesting // t.TempDir's, named for the test, may pass 108 bytes
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })

	return filepath.Join(dir, "s")
}

// got returns the request lines received so far.
func (f *fake) got() []string {
	f.mu.Lock()
	defer f.mu.Unlock()

	return append([]string(nil), f.requests...)
}

// serve accepts connections until the listener closes.
func (f *fake) serve() {
	for {
		conn, err := f.l.Accept()
		if err != nil {
			return
		}
		f.served.Go(func() { f.serveConn(conn) })
	}
}

// serveConn answers each request line conn sends.
func (f *fake) serveConn(conn net.Conn) {
	defer func() { _ = conn.Close() }()
	r := bufio.NewReader(conn)
	for {
		line, err := r.ReadString('\n')
		if err != nil {
			return
		}
		request := strings.TrimSuffix(line, "\n")
		f.mu.Lock()
		f.requests = append(f.requests, request)
		answer := f.answer(request)
		f.mu.Unlock()
		if answer == "" {
			return
		}
		if _, err := io.WriteString(conn, answer+"\n"); err != nil {
			return
		}
	}
}
