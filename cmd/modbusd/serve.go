package main

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"sync"
	"syscall"

	"github.com/elojah/modbus"
)

// maxLine is the longest request line: function 15 with its 1968 bits, each 2 bytes with its space, fits.
const maxLine = 8 << 10

// errListening is returned for a socket another daemon still listens on.
var errListening = errors.New("another daemon listens on the socket")

// listen listens on the unix socket at path. A socket left by a daemon that died is removed first, but not one a
// daemon still listens on, nor a file that is not a socket.
func listen(ctx context.Context, path string) (*net.UnixListener, error) {
	addr := &net.UnixAddr{Name: path, Net: "unix"}
	l, err := net.ListenUnix("unix", addr)
	if err == nil || !errors.Is(err, syscall.EADDRINUSE) {
		return l, err
	}
	if info, statErr := os.Lstat(path); statErr != nil || info.Mode()&os.ModeSocket == 0 {
		return nil, err
	}
	var dialer net.Dialer
	conn, dialErr := dialer.DialContext(ctx, "unix", path)
	if dialErr == nil {
		_ = conn.Close()

		return nil, fmt.Errorf("%w: %s", errListening, path)
	}
	if !errors.Is(dialErr, syscall.ECONNREFUSED) {
		return nil, err
	}
	if err := os.Remove(path); err != nil {
		return nil, err
	}

	return net.ListenUnix("unix", addr)
}

// serve answers the requests of each connection l accepts, with a goroutine per connection, until ctx is done or
// Accept fails. Then it closes l and the connections, and returns once their goroutines have.
func serve(ctx context.Context, l net.Listener, c *modbus.Client) error {
	// The deferred calls run in reverse: cancel, which closes the connections, then wait.
	var conns sync.WaitGroup
	defer conns.Wait()
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	context.AfterFunc(ctx, func() { _ = l.Close() })

	for {
		conn, err := l.Accept()
		if err != nil {
			if ctx.Err() != nil {
				return nil
			}

			return err
		}
		conns.Go(func() { serveConn(ctx, conn, c) })
	}
}

// serveConn answers each request line conn sends, in order, until it closes or ctx is done. A line past maxLine
// closes it, since where the next one starts is unknown.
func serveConn(ctx context.Context, conn net.Conn, c *modbus.Client) {
	stop := context.AfterFunc(ctx, func() { _ = conn.Close() })
	defer stop()
	defer func() { _ = conn.Close() }()

	r := bufio.NewReaderSize(conn, maxLine)
	a := answerer{client: c}
	for {
		line, err := r.ReadSlice('\n')
		if err != nil && (!errors.Is(err, io.EOF) || len(line) == 0) {
			if errors.Is(err, bufio.ErrBufferFull) {
				_, _ = conn.Write([]byte("err line too long\n"))
			}

			return
		}
		if _, err := conn.Write(a.answer(ctx, line)); err != nil {
			return
		}
		if err != nil { // The last line, without its newline.
			return
		}
	}
}
