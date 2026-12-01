package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"strings"
	"sync"
	"syscall"
	"testing"

	"github.com/elojah/modbus"
)

func TestRun_TCP(t *testing.T) {
	t.Parallel()
	path := socketPath(t)
	c := start(t, path, serveTCP(t, newMemory()))
	for _, step := range []struct {
		request, want string
	}{
		{"1 3 0 2", "ok 1 2"},
		{"1 16 0 7 8", "ok"},
		{"1 3 0 2", "ok 7 8"},
		{"1 3 9 1", "err modbus: illegal data address, for function 0x03"},
		{"bogus", `err invalid unit "bogus": want 0 to 255`},
		{"1 1 0 2", "ok 1 0"},
	} {
		if got := c.ask(step.request); got != step.want {
			t.Errorf("%q: got %q, want %q", step.request, got, step.want)
		}
	}
}

func TestRun_RTUOverTCP(t *testing.T) {
	t.Parallel()
	// A gateway forwarding RTU frames as they are, which drops its first connection after one request.
	var lc net.ListenConfig
	l, err := lc.Listen(t.Context(), "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	var gateway sync.WaitGroup
	t.Cleanup(func() {
		cancel()
		_ = l.Close()
		gateway.Wait()
	})
	memory := newMemory()
	gateway.Go(func() {
		for first := true; ; first = false {
			conn, err := l.Accept()
			if err != nil {
				return
			}
			port := io.ReadWriter(conn)
			if first {
				port = &dropAfter{Conn: conn, writes: 1}
			}
			_ = modbus.ServeRTU(ctx, port, 0, 1, memory)
			_ = conn.Close()
		}
	})

	path := socketPath(t)
	c := start(t, path, "--rtu", l.Addr().String())
	for _, step := range []struct {
		request, want string
	}{
		{"1 3 0 2", "ok 1 2"},
		{"1 3 0 2", "err "}, // The gateway dropped the connection, EOF or reset: the next request dials again.
		{"1 6 3 9", "ok"},
		{"1 3 2 2", "ok 3 9"},
	} {
		if got := c.ask(step.request); got != step.want && (step.want != "err " || !strings.HasPrefix(got, step.want)) {
			t.Errorf("%q: got %q, want %q", step.request, got, step.want)
		}
	}
}

func TestServe(t *testing.T) {
	t.Parallel()
	path := socketPath(t)
	l, err := listen(t.Context(), path)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	served := make(chan error, 1)
	go func() { served <- serve(ctx, l, modbus.NewClient(modbus.NewLoopback(newMemory()))) }()

	// Clients at once, each writing its own register and reading it back.
	var clients sync.WaitGroup
	for i := range 4 {
		c := dial(t, path)
		clients.Go(func() {
			for n := range 50 {
				if got := c.ask(fmt.Sprintf("1 6 %d %d", i, n)); got != "ok" {
					t.Errorf("client %d, write %d: got %q, want ok", i, n, got)
				}
				if got, want := c.ask(fmt.Sprintf("1 3 %d 1", i)), fmt.Sprintf("ok %d", n); got != want {
					t.Errorf("client %d, read %d: got %q, want %q", i, n, got, want)
				}
			}
		})
	}
	clients.Wait()

	// The last line, without its newline, is answered too.
	c := dial(t, path)
	if _, err := io.WriteString(c, "1 4 0 1"); err != nil {
		t.Fatal(err)
	}
	if uc, ok := c.Conn.(*net.UnixConn); ok {
		_ = uc.CloseWrite()
	}
	if got, err := io.ReadAll(c.r); string(got) != "ok 100\n" || err != nil {
		t.Errorf("got %q, %v, want the last line's answer, then EOF", got, err)
	}

	// A line too long closes the connection, as where the next one starts is unknown.
	c = dial(t, path)
	if _, err := io.WriteString(c, strings.Repeat("1 ", maxLine)); err != nil {
		t.Fatal(err)
	}
	if got, _ := io.ReadAll(c.r); string(got) != "err line too long\n" {
		t.Errorf("got %q, want the line refused, then EOF", got)
	}

	cancel()
	if err := <-served; err != nil {
		t.Errorf("serve returned %v, want nil", err)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Errorf("the socket is left: %v", err)
	}
}

func TestListen(t *testing.T) {
	t.Parallel()
	t.Run("stale", func(t *testing.T) {
		t.Parallel()
		path := socketPath(t)
		dead, err := net.ListenUnix("unix", &net.UnixAddr{Name: path, Net: "unix"})
		if err != nil {
			t.Fatal(err)
		}
		dead.SetUnlinkOnClose(false)
		_ = dead.Close()

		l, err := listen(t.Context(), path)
		if err != nil {
			t.Fatalf("got %v, want the socket of a daemon that died replaced", err)
		}
		_ = l.Close()
	})
	t.Run("live", func(t *testing.T) {
		t.Parallel()
		path := socketPath(t)
		live, err := listen(t.Context(), path)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = live.Close() }()

		if l, err := listen(t.Context(), path); !errors.Is(err, errListening) {
			t.Errorf("got %v, %v, want %v", l, err, errListening)
		}
	})
	t.Run("not a socket", func(t *testing.T) {
		t.Parallel()
		path := socketPath(t)
		if err := os.WriteFile(path, []byte("keep"), 0o600); err != nil {
			t.Fatal(err)
		}

		if l, err := listen(t.Context(), path); !errors.Is(err, syscall.EADDRINUSE) {
			t.Errorf("got %v, %v, want %v", l, err, syscall.EADDRINUSE)
		}
		if b, err := os.ReadFile(path); string(b) != "keep" || err != nil { //nolint:gosec // the test's own file
			t.Errorf("the file holds %q, %v, want it kept", b, err)
		}
	})
}

// dropAfter is a connection the far end drops after its writes.
type dropAfter struct {
	net.Conn

	writes int
}

func (d *dropAfter) Write(p []byte) (int, error) {
	n, err := d.Conn.Write(p)
	if d.writes--; d.writes == 0 {
		_ = d.Close()
	}

	return n, err
}
