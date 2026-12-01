package main

import (
	"slices"
	"strings"
	"testing"
)

func TestRun_Help(t *testing.T) {
	t.Parallel()
	for _, args := range [][]string{
		{"--help"}, {"-h"}, {"help"}, {"help", "read"}, {"read", "--help"}, {"write", "-h"}, {"read", "--help", "bogus"},
	} {
		t.Run(strings.Join(args, " "), func(t *testing.T) {
			t.Parallel()
			code, stdout, stderr := runWith(t, strings.NewReader(""), args...)
			if code != exitOK || !strings.HasPrefix(stdout, "Usage: modbus ") || stderr != "" {
				t.Errorf("got %d, stdout %q, stderr %q, want %d and the help on stdout", code, stdout, stderr, exitOK)
			}
		})
	}
}

func TestRun_Version(t *testing.T) {
	t.Parallel()
	code, stdout, _ := runWith(t, strings.NewReader(""), "--version")
	if code != exitOK || !strings.HasPrefix(stdout, "modbus ") {
		t.Errorf("got %d, %q, want %d and the version", code, stdout, exitOK)
	}
}

func TestRun_Usage(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		args []string
		want string
	}{
		{nil, "modbus: missing command\n"},
		{[]string{"bogus"}, `modbus: unknown command "bogus"` + "\n"},
		{[]string{"help", "bogus"}, `modbus: unknown command "bogus"` + "\n"},
		{[]string{"read", "--bogus"}, "modbus read: unknown flag: --bogus\n"},
		{[]string{"read", "-u", "256", "holding", "0"}, `modbus read: invalid argument "256" for "-u, --unit" flag`},
		{[]string{"read"}, "modbus read: missing operand: want TABLE ADDRESS [QUANTITY]\n"},
		{[]string{"read", "holding"}, "modbus read: missing operand: want TABLE ADDRESS [QUANTITY]\n"},
		{[]string{"read", "holding", "0", "1", "2"}, `modbus read: unexpected operand "2"` + "\n"},
		{[]string{"read", "registers", "0"}, `modbus read: invalid table "registers": want holding, input, coils or discrete` + "\n"},
		{[]string{"read", "holding", "40001x"}, `modbus read: invalid address "40001x": want 0 to 65535` + "\n"},
		{[]string{"read", "holding", "65536"}, `modbus read: invalid address "65536": want 0 to 65535` + "\n"},
		{[]string{"read", "holding", "0", "1e3"}, `modbus read: invalid quantity "1e3": want 0 to 65535` + "\n"},
		{[]string{"read", "-p", "holding", "0"}, "modbus read: --prefix needs --lines\n"},
		{[]string{"read", "holding", "0", "-s", ""}, "modbus read: empty socket path\n"},
		{[]string{"write", "holding", "0", "1", "-s", "/" + strings.Repeat("s", 107)}, "modbus write: socket path too long, 108 bytes: want 107 at most\n"},
		{[]string{"write"}, "modbus write: missing operand: want TABLE ADDRESS [VALUE]...\n"},
		{[]string{"write", "input", "0", "1"}, `modbus write: invalid table "input": want holding or coils, which can be written` + "\n"},
		{[]string{"write", "holding", "x", "1"}, `modbus write: invalid address "x": want 0 to 65535` + "\n"},
		{[]string{"write", "holding", "0"}, "modbus write: missing VALUE, without --lines\n"},
		{[]string{"write", "holding", "0", "1", "70000"}, `modbus write: invalid value "70000": want 0 to 65535` + "\n"},
		{[]string{"write", "coils", "0", "2"}, `modbus write: invalid coil "2": want 0 or 1` + "\n"},
		{[]string{"write", "-p", "holding", "0", "1"}, "modbus write: unknown shorthand flag: 'p' in -p\n"},
	} {
		t.Run(strings.Join(tc.args, " "), func(t *testing.T) {
			t.Parallel()
			args := tc.args
			if len(args) > 0 && (args[0] == "read" || args[0] == "write") && !slices.Contains(args, "-s") {
				// Never modbusd's: the mistake is found before connecting.
				args = append(slices.Clip(args), "-s", socketPath(t))
			}
			code, stdout, stderr := runWith(t, strings.NewReader(""), args...)
			if code != exitUsage || stdout != "" || !strings.HasPrefix(stderr, tc.want) || !strings.HasSuffix(stderr, "--help' for more information.\n") {
				t.Errorf("got %d, stdout %q, stderr %q, want %d and %q", code, stdout, stderr, exitUsage, tc.want)
			}
		})
	}
}
