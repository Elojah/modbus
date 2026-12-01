package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"runtime/debug"
	"slices"
	"strings"
	"time"

	"github.com/elojah/modbus"
	"github.com/spf13/pflag"
)

// Exit statuses, as grep and diff use them. main makes a signal's 128 plus its number.
const (
	exitOK      = 0
	exitFailure = 1
	exitUsage   = 2
)

// env is where the daemon writes.
type env struct {
	stdout io.Writer
	stderr io.Writer
}

// usageError is a mistake on the command line, for which the daemon exits with exitUsage.
type usageError struct {
	msg string
}

// options are the daemon's flags.
type options struct {
	socket  string
	timeout time.Duration
	rtu     bool
	serial  serialConfig
}

// serialConfig is a serial port's settings. Data bits are always 8, as RTU requires.
type serialConfig struct {
	baud     int
	parity   string
	stopBits int
}

// device is what DEVICE names: a serial port's path, or a host and port.
type device struct {
	address string
	serial  bool
}

func (e *usageError) Error() string {
	return e.msg
}

// run parses args, serves the device they name until ctx is done, and returns the exit status.
func run(ctx context.Context, args []string, e env) int {
	fs := pflag.NewFlagSet("modbusd", pflag.ContinueOnError)
	fs.SortFlags = false
	fs.Usage = func() {} // run writes the help itself, to stdout, or the error to stderr.
	var o options
	o.define(fs)
	help := fs.BoolP("help", "h", false, "write this help and exit")
	version := fs.Bool("version", false, "write the version and exit")
	err := fs.Parse(args)
	switch {
	case err != nil:
		return usage(e, err)
	case *help:
		writeUsage(e.stdout, fs)

		return exitOK
	case *version:
		_, _ = fmt.Fprintln(e.stdout, "modbusd", buildVersion())

		return exitOK
	}

	err = o.run(ctx, fs, fs.Args())
	if _, ok := errors.AsType[*usageError](err); ok {
		return usage(e, err)
	}
	if err != nil {
		_, _ = fmt.Fprintf(e.stderr, "modbusd: %v\n", err)

		return exitFailure
	}

	return exitOK
}

// writeUsage writes modbusd --help to w.
func writeUsage(w io.Writer, fs *pflag.FlagSet) {
	_, _ = fmt.Fprintf(w, `Usage: modbusd [OPTION]... DEVICE
Hold a Modbus device's connection open, and serve it to local clients, such as modbus, on a unix socket.

DEVICE is a serial port, such as /dev/ttyUSB0, spoken to in RTU, or else HOST[:PORT], spoken to in Modbus TCP,
on port 502 by default, or in RTU over TCP with --rtu. A client writes one request per line: the unit, the
function code, the address, then the quantity to read or the values to write, such as 1 3 40000 2. It reads
one answer per line: ok then the values, or err then what failed. Exit status is 1 once something failed, 2
for a mistake on the command line.

Options:
%s`, fs.FlagUsages())
}

// buildVersion returns the module's version, "(devel)" when built from a working tree.
func buildVersion() string {
	info, ok := debug.ReadBuildInfo()
	if !ok {
		return "(unknown)"
	}

	return info.Main.Version
}

// usagef returns a *usageError.
func usagef(format string, args ...any) error {
	return &usageError{msg: fmt.Sprintf(format, args...)}
}

// usage writes err to stderr with a pointer to --help, and returns exitUsage.
func usage(e env, err error) int {
	_, _ = fmt.Fprintf(e.stderr, "modbusd: %v\nTry 'modbusd --help' for more information.\n", err)

	return exitUsage
}

// define defines the flags on fs.
func (o *options) define(fs *pflag.FlagSet) {
	fs.StringVarP(&o.socket, "socket", "s", defaultSocket(), "listen on the unix socket `PATH`, which $MODBUS_SOCKET sets the default of")
	fs.DurationVarP(&o.timeout, "timeout", "t", time.Second, "fail a request the device has not answered within `D`, waiting for the others included;\n0 for never")
	fs.BoolVar(&o.rtu, "rtu", false, "speak RTU over TCP to HOST[:PORT], as to a serial-to-Ethernet gateway, rather than Modbus TCP")
	fs.IntVarP(&o.serial.baud, "baud", "b", 9600, "the serial port's baud rate `N`")
	fs.StringVar(&o.serial.parity, "parity", "even", "the serial port's parity `P`: none, even or odd")
	fs.IntVar(&o.serial.stopBits, "stop-bits", 1, "the serial port's stop bits `N`: 1 or 2")
}

// run opens the device operands name, then serves it on the socket until ctx is done.
func (o *options) run(ctx context.Context, fs *pflag.FlagSet, operands []string) error {
	d, err := o.check(fs, operands)
	if err != nil {
		return err
	}
	transport, err := o.transport(ctx, d)
	if err != nil {
		return err
	}
	defer func() { _ = transport.Close() }()

	l, err := listen(ctx, o.socket)
	if err != nil {
		return err
	}
	defer func() { _ = l.Close() }()

	return serve(ctx, l, modbus.NewClient(transport))
}

// check checks the flags and the operands, and returns the device they name.
func (o *options) check(fs *pflag.FlagSet, operands []string) (device, error) {
	switch {
	case len(operands) == 0:
		return device{}, usagef("missing DEVICE: a serial port, such as /dev/ttyUSB0, or HOST[:PORT]")
	case len(operands) > 1:
		return device{}, usagef("unexpected operand %q", operands[1])
	case operands[0] == "":
		return device{}, usagef("empty DEVICE")
	case o.timeout < 0:
		return device{}, usagef("invalid timeout %s: want 0, never, or more", o.timeout)
	}
	if err := checkSocket(o.socket); err != nil {
		return device{}, err
	}

	name := operands[0]
	if strings.Contains(name, "/") {
		if o.rtu {
			return device{}, usagef("--rtu is for HOST[:PORT]: a serial port speaks RTU already")
		}

		return device{address: name, serial: true}, o.serial.check()
	}
	if slices.ContainsFunc([]string{"baud", "parity", "stop-bits"}, fs.Changed) {
		return device{}, usagef("--baud, --parity and --stop-bits are for a serial port, not %s", name)
	}
	if _, _, err := net.SplitHostPort(name); err != nil {
		name = net.JoinHostPort(strings.Trim(name, "[]"), "502")
	}

	return device{address: name}, nil
}

// check returns a *usageError for a setting the port cannot take.
func (c serialConfig) check() error {
	switch {
	case !validBaud(c.baud):
		return usagef("invalid baud rate %d: want a standard one, such as 9600 or 19200", c.baud)
	case c.parity != "none" && c.parity != "even" && c.parity != "odd":
		return usagef("invalid parity %q: want none, even or odd", c.parity)
	case c.stopBits != 1 && c.stopBits != 2:
		return usagef("invalid stop bits %d: want 1 or 2", c.stopBits)
	default:
		return nil
	}
}
