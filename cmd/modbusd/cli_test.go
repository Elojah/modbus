package main

import (
	"strings"
	"testing"
)

func TestRun_Help(t *testing.T) {
	t.Parallel()
	for _, args := range [][]string{{"--help"}, {"-h"}, {"--help", "-t", "-1s"}} {
		t.Run(strings.Join(args, " "), func(t *testing.T) {
			t.Parallel()
			code, stdout, stderr := runWith(t.Context(), args...)
			if code != exitOK || !strings.HasPrefix(stdout, "Usage: modbusd ") || stderr != "" {
				t.Errorf("got %d, stdout %q, stderr %q, want %d and the help on stdout", code, stdout, stderr, exitOK)
			}
		})
	}
}

func TestRun_Version(t *testing.T) {
	t.Parallel()
	code, stdout, _ := runWith(t.Context(), "--version")
	if code != exitOK || !strings.HasPrefix(stdout, "modbusd ") {
		t.Errorf("got %d, %q, want %d and the version", code, stdout, exitOK)
	}
}

func TestRun_Usage(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		args []string
		want string
	}{
		{nil, "modbusd: missing DEVICE: a serial port, such as /dev/ttyUSB0, or HOST[:PORT]\n"},
		{[]string{"--bogus"}, "modbusd: unknown flag: --bogus\n"},
		{[]string{"a", "b"}, `modbusd: unexpected operand "b"` + "\n"},
		{[]string{""}, "modbusd: empty DEVICE\n"},
		{[]string{"-s", "", "host"}, "modbusd: empty socket path\n"},
		{[]string{"-s", "/" + strings.Repeat("s", 107), "host"}, "modbusd: socket path too long, 108 bytes: want 107 at most\n"},
		{[]string{"-t", "-1s", "host"}, "modbusd: invalid timeout -1s: want 0, never, or more\n"},
		{[]string{"--rtu", "/dev/ttyUSB0"}, "modbusd: --rtu is for HOST[:PORT]: a serial port speaks RTU already\n"},
		{[]string{"-b", "19200", "host"}, "modbusd: --baud, --parity and --stop-bits are for a serial port, not host\n"},
		{[]string{"--parity", "none", "--rtu", "host:4001"}, "modbusd: --baud, --parity and --stop-bits are for a serial port"},
		{[]string{"-b", "1234", "/dev/ttyUSB0"}, "modbusd: invalid baud rate 1234: want a standard one, such as 9600 or 19200\n"},
		{[]string{"--parity", "mark", "/dev/ttyUSB0"}, `modbusd: invalid parity "mark": want none, even or odd` + "\n"},
		{[]string{"--stop-bits", "3", "/dev/ttyUSB0"}, "modbusd: invalid stop bits 3: want 1 or 2\n"},
	} {
		t.Run(strings.Join(tc.args, " "), func(t *testing.T) {
			t.Parallel()
			code, stdout, stderr := runWith(t.Context(), tc.args...)
			if code != exitUsage || stdout != "" || !strings.HasPrefix(stderr, tc.want) ||
				!strings.HasSuffix(stderr, "Try 'modbusd --help' for more information.\n") {
				t.Errorf("got %d, stdout %q, stderr %q, want %d and %q", code, stdout, stderr, exitUsage, tc.want)
			}
		})
	}
}

func TestRun_NoPort(t *testing.T) {
	t.Parallel()
	code, stdout, stderr := runWith(t.Context(), "-s", socketPath(t), "/nonexistent/ttyUSB0")
	if code != exitFailure || stdout != "" || !strings.HasPrefix(stderr, "modbusd: open /nonexistent/ttyUSB0: ") {
		t.Errorf("got %d, stdout %q, stderr %q, want %d and the open's error", code, stdout, stderr, exitFailure)
	}
}
