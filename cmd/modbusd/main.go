// Command modbusd holds a Modbus device's connection open, and serves it to local clients on a unix socket: the
// modbus command, or anything that writes lines, such as socat. Many devices take one TCP connection at a time, and a
// serial line carries one request at a time: modbusd lets several pipelines share either.
//
// DEVICE is a serial port, a path such as /dev/ttyUSB0, spoken to in RTU, or else HOST[:PORT], spoken to in Modbus
// TCP, on port 502 by default, or in RTU over TCP with --rtu, as to a serial-to-Ethernet gateway.
//
// A client writes one request per line, and reads one answer per line, in order. A request is decimal fields
// separated by spaces: the unit, the function code, the address, then the quantity to read or the values to write.
//
//	1 3 40000 2      read 2 registers from 40000: 3 holding registers, 4 input registers, 1 coils, 2 discrete inputs
//	1 6 100 42       write 42 to holding register 100, with function 6, as 5 writes a coil, 0 or 1
//	1 16 100 42 43   write holding registers from 100, with function 16, as 15 writes coils
//
// The answer is ok, then the values read, registers in decimal and bits as 0 or 1, or err, then what failed:
//
//	ok 4660 22136
//	err modbus: illegal data address, for function 0x03
//
// It exits with 1 once something failed, such as the serial port, or 2 for a mistake on the command line. SIGINT,
// SIGTERM or SIGHUP stops it, then the process dies of that signal.
package main

import (
	"context"
	"errors"
	"os"
	"os/signal"
	"syscall"
)

// signalError is ctx's cause once a signal stops the daemon.
type signalError struct {
	sig syscall.Signal
}

func (e *signalError) Error() string {
	return e.sig.String()
}

func main() {
	ctx, cancel := context.WithCancelCause(context.Background())
	signals := make(chan os.Signal, 1)
	signal.Notify(signals, syscall.SIGINT, syscall.SIGTERM, syscall.SIGHUP)
	go relay(signals, cancel)

	code := run(ctx, os.Args[1:], env{stdout: os.Stdout, stderr: os.Stderr})

	if signalled, ok := errors.AsType[*signalError](context.Cause(ctx)); ok {
		// Dying of the signal, as relay left it to its default, tells a calling shell or a supervisor it was stopped.
		// The exit status is the fallback.
		_ = syscall.Kill(syscall.Getpid(), signalled.sig)
		code = 128 + int(signalled.sig)
	}
	os.Exit(code)
}

// relay cancels with the first signal, after which the next one kills, in case stopping hangs.
func relay(signals <-chan os.Signal, cancel context.CancelCauseFunc) {
	for sig := range signals {
		if s, ok := sig.(syscall.Signal); ok {
			signal.Reset(syscall.SIGINT, syscall.SIGTERM, syscall.SIGHUP)
			cancel(&signalError{sig: s})

			return
		}
	}
}
