package main

import (
	"context"
	"errors"
	"io"
	"net"
	"time"

	"github.com/elojah/modbus"
)

// deviceErrors are the errors that leave a port open: the device's, a timeout's, or the caller's. Any other is the
// port's, such as io.EOF from a gateway that dropped the connection, and has it opened again.
var deviceErrors = []error{
	context.DeadlineExceeded, context.Canceled,
	modbus.ErrInvalidRequest, modbus.ErrInvalidResponse, modbus.ErrCRC, modbus.ErrClosed,
}

// reopen is a Transport over RTU, on a port it opens again once the port failed, which RTUTransport does not: a USB
// adapter unplugged then plugged back, or a gateway that dropped the connection. A timeout keeps the port, since a
// unit that does not answer times out on a working line, and RTUTransport drains the line before the next request.
type reopen struct {
	open    func(ctx context.Context) (io.ReadWriteCloser, error)
	baud    int
	timeout time.Duration

	// sem holds a token while the port is opened, replaced or closed. Waiting for it selects on ctx.
	sem chan struct{}
	// transport is nil until the port is opened, and once it failed.
	transport *modbus.RTUTransport
	closed    bool
}

// transport returns the Transport to d. A serial port is opened now, so that a wrong path or setting fails at once,
// and a network device dialed on the first request, since it may come and go.
func (o *options) transport(ctx context.Context, d device) (modbus.Transport, error) { //nolint:ireturn // TCP or RTU, as d is
	if !d.serial && !o.rtu {
		// TCPTransport dials again after any failure itself.
		return modbus.NewTCPTransport(d.address, modbus.WithTimeout(o.timeout)), nil
	}
	if !d.serial {
		return newReopen(func(ctx context.Context) (io.ReadWriteCloser, error) {
			var dialer net.Dialer

			return dialer.DialContext(ctx, "tcp", d.address)
		}, 0, o.timeout), nil
	}

	r := newReopen(func(context.Context) (io.ReadWriteCloser, error) {
		return openSerial(d.address, o.serial)
	}, o.serial.baud, o.timeout)
	if _, err := r.port(ctx); err != nil {
		return nil, err
	}

	return r, nil
}

// newReopen returns a reopen opening its port with open, on a line at baud, 0 for one without timing, and bounding
// each request and each opening with timeout.
func newReopen(open func(ctx context.Context) (io.ReadWriteCloser, error), baud int, timeout time.Duration) *reopen {
	return &reopen{open: open, baud: baud, timeout: timeout, sem: make(chan struct{}, 1)}
}

// Send implements modbus.Transport: it opens the port if it has none, and closes it if it failed.
func (r *reopen) Send(ctx context.Context, unit uint8, request modbus.PDU) (modbus.PDU, error) {
	for retried := false; ; retried = true {
		t, err := r.port(ctx)
		if err != nil {
			return modbus.PDU{}, err
		}
		response, err := t.Send(ctx, unit, request)
		switch {
		case err == nil:
			return response, nil
		case errors.Is(err, modbus.ErrClosed) && !retried:
			// Queued behind a request whose port failed, and so never sent: it goes on the port opened again.
			continue
		case broken(err):
			r.drop(t)
		}

		return modbus.PDU{}, err
	}
}

// Close implements modbus.Transport: it closes the port, if open.
func (r *reopen) Close() error {
	r.sem <- struct{}{}
	defer func() { <-r.sem }()

	if r.closed {
		return modbus.ErrClosed
	}
	r.closed = true
	if r.transport == nil {
		return nil
	}

	return r.transport.Close()
}

// port returns the transport, on the port opened if there is none.
func (r *reopen) port(ctx context.Context) (*modbus.RTUTransport, error) {
	select {
	case r.sem <- struct{}{}:
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	defer func() { <-r.sem }()

	switch {
	case r.closed:
		return nil, modbus.ErrClosed
	case r.transport != nil:
		return r.transport, nil
	}
	if r.timeout > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, r.timeout)
		defer cancel()
	}
	port, err := r.open(ctx)
	if err != nil {
		return nil, err
	}
	r.transport = modbus.NewRTUTransport(port, r.baud, modbus.WithTimeout(r.timeout))

	return r.transport, nil
}

// drop closes t, unless its port was replaced already, so that the next request opens it again.
func (r *reopen) drop(t *modbus.RTUTransport) {
	r.sem <- struct{}{}
	defer func() { <-r.sem }()

	if r.transport == t {
		r.transport = nil
		_ = t.Close()
	}
}

// broken reports whether err is the port's: whether the port is to be opened again.
func broken(err error) bool {
	for _, target := range deviceErrors {
		if errors.Is(err, target) {
			return false
		}
	}

	return true
}
