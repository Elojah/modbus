package main

import (
	"bufio"
	"bytes"
	"context"
	"io"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/elojah/modbus"
)

// syncBuffer is a bytes.Buffer safe for concurrent use.
type syncBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

// conn is a client's connection to the daemon.
type conn struct {
	net.Conn

	t *testing.T
	r *bufio.Reader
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

// runWith runs args until ctx is done, and returns the exit status, stdout and stderr.
func runWith(ctx context.Context, args ...string) (int, string, string) {
	var stdout, stderr syncBuffer
	code := run(ctx, args, env{stdout: &stdout, stderr: &stderr})

	return code, stdout.String(), stderr.String()
}

// socketPath returns a path for a unix socket, short enough for sun_path, which t.TempDir's may not be.
func socketPath(t *testing.T) string {
	t.Helper()
	dir, err := os.MkdirTemp("", "modbusd") //nolint:usetesting // t.TempDir's, named for the test, may pass 108 bytes
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })

	return filepath.Join(dir, "s")
}

// newMemory returns a device with a few values in each table.
func newMemory() *modbus.Memory {
	return modbus.NewMemory(modbus.Tables{
		Coils:            []bool{true, false, true, false},
		DiscreteInputs:   []bool{false, true},
		InputRegisters:   []uint16{100, 200, 300},
		HoldingRegisters: []uint16{1, 2, 3, 4},
	})
}

// serveTCP serves h over Modbus TCP on 127.0.0.1 until the test ends, and returns its address.
func serveTCP(t *testing.T, h modbus.Handler) string {
	t.Helper()
	var lc net.ListenConfig
	l, err := lc.Listen(t.Context(), "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	served := make(chan error, 1)
	go func() { served <- modbus.Serve(ctx, l, h) }()
	t.Cleanup(func() {
		cancel()
		if err := <-served; err != nil {
			t.Errorf("Serve returned %v, want nil", err)
		}
	})

	return l.Addr().String()
}

// start runs the daemon with args until the test ends, and returns a connection to it once it listens on path.
func start(t *testing.T, path string, args ...string) *conn {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	type result struct {
		code           int
		stdout, stderr string
	}
	ran := make(chan result, 1)
	go func() {
		code, stdout, stderr := runWith(ctx, append([]string{"-s", path}, args...)...)
		ran <- result{code, stdout, stderr}
	}()
	t.Cleanup(func() {
		cancel()
		if r := <-ran; r.code != exitOK || r.stdout != "" || r.stderr != "" {
			t.Errorf("got %d, stdout %q, stderr %q, want %d and nothing written", r.code, r.stdout, r.stderr, exitOK)
		}
		if _, err := os.Stat(path); !os.IsNotExist(err) {
			t.Errorf("the socket is left: %v", err)
		}
	})

	return dial(t, path)
}

// dial connects to the daemon listening on path, waiting for it to listen.
func dial(t *testing.T, path string) *conn {
	t.Helper()
	var dialer net.Dialer
	for deadline := time.Now().Add(5 * time.Second); ; {
		c, err := dialer.DialContext(t.Context(), "unix", path)
		if err == nil {
			t.Cleanup(func() { _ = c.Close() })

			return &conn{t: t, Conn: c, r: bufio.NewReader(c)}
		}
		if time.Now().After(deadline) {
			t.Fatalf("the daemon does not listen: %v", err)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// ask sends request, and returns the answer's line, without its newline.
func (c *conn) ask(request string) string {
	c.t.Helper()
	if _, err := io.WriteString(c, request+"\n"); err != nil {
		c.t.Fatal(err)
	}
	answer, err := c.r.ReadString('\n')
	if err != nil {
		c.t.Fatalf("%q: %v", request, err)
	}

	return strings.TrimSuffix(answer, "\n")
}
