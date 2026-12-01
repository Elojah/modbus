package main

import (
	"context"
	"fmt"
	"os"
	"slices"
	"testing"
	"time"

	"github.com/elojah/modbus"
	"golang.org/x/sys/unix"
)

// TestOpenSerial speaks RTU through a pseudo-terminal: a device served on its master, and the port openSerial opens
// on its slave, as on a USB adapter, whose line discipline would garble frames unless raw.
func TestOpenSerial(t *testing.T) {
	t.Parallel()
	master, path := openPTY(t)
	port, err := openSerial(path, serialConfig{baud: 19200, parity: "odd", stopBits: 2})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = port.Close() }()
	checkTermios(t, port)

	ctx, cancel := context.WithCancel(t.Context())
	served := make(chan error, 1)
	go func() { served <- modbus.ServeRTU(ctx, master, 19200, 1, newMemory()) }()
	defer func() {
		cancel()
		if err := <-served; err != nil {
			t.Errorf("ServeRTU returned %v, want nil", err)
		}
	}()

	c := modbus.NewClient(modbus.NewRTUTransport(port, 19200, modbus.WithTimeout(time.Second)))
	// 10 and 13 are \n and \r, which a cooked tty would translate, and 17 and 19 XON and XOFF.
	values := []uint16{10<<8 | 13, 17<<8 | 19, 0xFFFF, 0}
	if err := c.WriteRegisters(t.Context(), 1, 0, values); err != nil {
		t.Fatal(err)
	}
	got, err := c.ReadRegisters(t.Context(), 1, modbus.HoldingRegisters, 0, 4)
	if err != nil || !slices.Equal(got, values) {
		t.Errorf("got %v, %v, want %v", got, err, values)
	}
	// A unit not on the line times out: the port's reads take their deadline.
	if _, err := c.ReadRegisters(t.Context(), 2, modbus.HoldingRegisters, 0, 1); err == nil {
		t.Error("unit 2 answered, want a timeout")
	}
}

// openPTY opens a pseudo-terminal, and returns its master and its slave's path. It skips the test without one.
func openPTY(t *testing.T) (*os.File, string) {
	t.Helper()
	master, err := os.OpenFile("/dev/ptmx", os.O_RDWR|unix.O_NOCTTY, 0)
	if err != nil {
		t.Skipf("no pseudo-terminal: %v", err)
	}
	t.Cleanup(func() { _ = master.Close() })

	raw, err := master.SyscallConn()
	if err != nil {
		t.Fatal(err)
	}
	var n int
	ctlErr := raw.Control(func(fd uintptr) {
		if err = unix.IoctlSetPointerInt(int(fd), unix.TIOCSPTLCK, 0); err == nil { //nolint:gosec // a file descriptor fits an int
			n, err = unix.IoctlGetInt(int(fd), unix.TIOCGPTN) //nolint:gosec // a file descriptor fits an int
		}
	})
	if ctlErr != nil || err != nil {
		t.Fatal(ctlErr, err)
	}

	return master, fmt.Sprintf("/dev/pts/%d", n)
}

// checkTermios checks port is raw, at 19200 baud, 8 data bits, odd parity and 2 stop bits, with VMIN 1, so that a read
// with nothing to read fails with EAGAIN rather than returning 0 bytes, which Go would take for EOF.
func checkTermios(t *testing.T, port *os.File) {
	t.Helper()
	raw, err := port.SyscallConn()
	if err != nil {
		t.Fatal(err)
	}
	var tio *unix.Termios
	ctlErr := raw.Control(func(fd uintptr) { tio, err = unix.IoctlGetTermios(int(fd), unix.TCGETS) }) //nolint:gosec // a file descriptor fits an int
	if ctlErr != nil || err != nil {
		t.Fatal(ctlErr, err)
	}

	for _, check := range []struct {
		name      string
		flag      uint32
		mask, set uint32
	}{
		{"lflag", tio.Lflag, unix.ICANON | unix.ECHO | unix.ISIG | unix.IEXTEN, 0},
		{"iflag", tio.Iflag, unix.ICRNL | unix.IXON | unix.IXOFF | unix.ISTRIP, 0},
		{"oflag", tio.Oflag, unix.OPOST, 0},
		{"vmin", uint32(tio.Cc[unix.VMIN]), 0xFF, 1},
		{"vtime", uint32(tio.Cc[unix.VTIME]), 0xFF, 0},
		// A pseudo-terminal clears PARENB, as it has no parity to check: PARODD shows the parity was set.
		{"cflag", tio.Cflag, unix.CSIZE | unix.PARODD | unix.CSTOPB | unix.CBAUD, unix.CS8 | unix.PARODD | unix.CSTOPB | unix.B19200},
	} {
		if got := check.flag & check.mask; got != check.set {
			t.Errorf("%s: got %#x, want %#x", check.name, got, check.set)
		}
	}
}
