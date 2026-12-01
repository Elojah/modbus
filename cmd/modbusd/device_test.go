package main

import (
	"context"
	"errors"
	"io"
	"net"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/elojah/modbus"
)

// errDial is a port that does not open.
var errDial = errors.New("dial: connection refused")

// pipes opens ports to a device served over net.Pipe, as unit 1, without line timing.
type pipes struct {
	ctx    context.Context //nolint:containedctx // the devices' lifetime
	memory *modbus.Memory

	mu     sync.Mutex
	opens  int
	refuse bool
	device net.Conn // the far end of the last port opened
	served sync.WaitGroup
}

func TestReopen(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		p := &pipes{ctx: ctx, memory: newMemory()}
		r := newReopen(p.open, 0, time.Second)
		c := modbus.NewClient(r)
		read := func(unit uint8) error {
			_, err := c.ReadRegisters(ctx, unit, modbus.HoldingRegisters, 0, 1)

			return err
		}

		if err := read(1); err != nil || p.count() != 1 {
			t.Fatalf("got %v, %d opens, want the port opened once", err, p.count())
		}
		// A unit that does not answer times out on a working line: the port is kept.
		if err := read(2); !errors.Is(err, context.DeadlineExceeded) || p.count() != 1 {
			t.Errorf("got %v, %d opens, want %v and the port kept", err, p.count(), context.DeadlineExceeded)
		}
		if err := read(1); err != nil || p.count() != 1 {
			t.Errorf("got %v, %d opens, want the port kept", err, p.count())
		}

		// A port that failed is opened again, on the next request, until it opens.
		p.unplug(true)
		if err := read(1); err == nil || p.count() != 1 {
			t.Errorf("got %v, %d opens, want the port's error", err, p.count())
		}
		if err := read(1); !errors.Is(err, errDial) || p.count() != 1 {
			t.Errorf("got %v, %d opens, want %v", err, p.count(), errDial)
		}
		p.unplug(false)
		if err := read(1); err != nil || p.count() != 2 {
			t.Errorf("got %v, %d opens, want the port opened again", err, p.count())
		}

		if err := r.Close(); err != nil {
			t.Errorf("Close returned %v", err)
		}
		if err := read(1); !errors.Is(err, modbus.ErrClosed) {
			t.Errorf("got %v, want %v", err, modbus.ErrClosed)
		}
		cancel()
		p.served.Wait()
	})
}

// open implements reopen's open: a new pipe to the device, or errDial while refusing.
func (p *pipes) open(context.Context) (io.ReadWriteCloser, error) {
	p.mu.Lock()
	defer p.mu.Unlock()

	if p.refuse {
		return nil, errDial
	}
	p.opens++
	port, device := net.Pipe()
	p.device = device
	p.served.Go(func() {
		_ = modbus.ServeRTU(p.ctx, device, 0, 1, p.memory)
		_ = device.Close()
	})

	return port, nil
}

// unplug closes the far end of the port, and refuses to open another while refuse.
func (p *pipes) unplug(refuse bool) {
	p.mu.Lock()
	defer p.mu.Unlock()

	p.refuse = refuse
	if refuse {
		_ = p.device.Close()
	}
}

// count returns how many ports were opened.
func (p *pipes) count() int {
	p.mu.Lock()
	defer p.mu.Unlock()

	return p.opens
}
