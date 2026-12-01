// Command modbus reads and writes a Modbus device through modbusd, which holds the device's connection open: read
// writes the values read on one line, and write writes the values given. Either does so once, or with --lines once per
// line of standard input, over one connection to modbusd, so that it fits in a pipeline:
//
//	alarm ring --every 2s | modbus read -lp holding 40000 2 | multicast tee -e 'gzip > meter.log.gz'
//
// It exits with 0, 1 once a request failed, or 2 for a mistake on the command line. SIGINT, SIGTERM or SIGHUP stops
// it, then the process dies of that signal.
package main

import (
	"context"
	"errors"
	"os"
	"os/signal"
	"syscall"
)

// signalError is ctx's cause once a signal stops the command.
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

	code := run(ctx, os.Args[1:], env{stdin: os.Stdin, stdout: os.Stdout, stderr: os.Stderr})

	if signalled, ok := errors.AsType[*signalError](context.Cause(ctx)); ok {
		// Dying of the signal, as relay left it to its default, tells a calling shell the user interrupted it, so that
		// a loop stops. The exit status is the fallback.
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
