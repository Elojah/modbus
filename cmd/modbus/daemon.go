package main

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
)

// maxAnswer is the longest answer line: 2000 bits, each 2 bytes with its space, fit.
const maxAnswer = 8 << 10

var (
	// errHungUp is returned once modbusd closed the connection before answering.
	errHungUp = errors.New("modbusd closed the connection")
	// errAnswer is wrapped by the error for an answer that is neither ok nor err.
	errAnswer = errors.New("unexpected answer from modbusd")
)

// daemon is the connection to modbusd: dialed on the first request, kept for the next ones, and dialed again after one
// failed, so that modbusd restarting costs a request, not the pipeline.
type daemon struct {
	path string

	conn net.Conn
	r    *bufio.Reader
	// stop unregisters what closes conn once ctx is done.
	stop func() bool
}

// failure is an err answer: what failed, as modbusd wrote it, such as the device's exception.
type failure struct {
	msg string
}

func (f *failure) Error() string {
	return f.msg
}

// ask sends request, a line, and returns the values of its ok answer, valid until the next call, or its err answer as
// a *failure.
func (d *daemon) ask(ctx context.Context, request []byte) ([]byte, error) {
	if d.conn == nil {
		if err := d.dial(ctx); err != nil {
			return nil, err
		}
	}
	if _, err := d.conn.Write(request); err != nil {
		d.close()

		return nil, err
	}
	answer, err := d.r.ReadSlice('\n')
	if err != nil {
		d.close()
		if errors.Is(err, io.EOF) {
			err = errHungUp
		}

		return nil, err
	}

	answer = answer[:len(answer)-1]
	switch {
	case string(answer) == "ok":
		return nil, nil
	case bytes.HasPrefix(answer, []byte("ok ")):
		return answer[len("ok "):], nil
	case bytes.HasPrefix(answer, []byte("err ")):
		return nil, &failure{msg: string(answer[len("err "):])}
	default:
		// Out of step with modbusd: the next request starts afresh.
		d.close()

		return nil, fmt.Errorf("%w: %q", errAnswer, answer)
	}
}

// close closes the connection, if any, which the next request dials again.
func (d *daemon) close() {
	if d.conn == nil {
		return
	}
	d.stop()
	_ = d.conn.Close()
	d.conn = nil
}

// dial connects to modbusd. The connection is closed once ctx is done, which ends a request waiting for its answer.
func (d *daemon) dial(ctx context.Context) error {
	var dialer net.Dialer
	conn, err := dialer.DialContext(ctx, "unix", d.path)
	if err != nil {
		return err
	}
	d.conn = conn
	if d.r == nil {
		d.r = bufio.NewReaderSize(conn, maxAnswer)
	} else {
		d.r.Reset(conn)
	}
	d.stop = context.AfterFunc(ctx, func() { _ = conn.Close() })

	return nil
}
