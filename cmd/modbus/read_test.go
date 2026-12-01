package main

import (
	"context"
	"io"
	"slices"
	"strings"
	"syscall"
	"testing"
)

// failing is a stdout whose reader stopped, as head does.
type failing struct {
	writes int
}

func (f *failing) Write([]byte) (int, error) {
	f.writes++

	return 0, syscall.EPIPE
}

func TestRead(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		args    []string
		request string
		stdout  string
	}{
		{[]string{"holding", "40000", "2"}, "1 3 40000 2", "40000 40001\n"},
		{[]string{"input", "5"}, "1 4 5 1", "5\n"},
		{[]string{"-u", "247", "coils", "0", "3"}, "247 1 0 3", "0 1 2\n"},
		{[]string{"discrete", "--unit", "0", "65535"}, "0 2 65535 1", "65535\n"},
	} {
		t.Run(strings.Join(tc.args, " "), func(t *testing.T) {
			t.Parallel()
			f := newFake(t, answerOK)
			code, stdout, stderr := runWith(t, strings.NewReader("ignored\n"), append([]string{"read", "-s", f.path}, tc.args...)...)
			if code != exitOK || stdout != tc.stdout || stderr != "" {
				t.Errorf("got %d, stdout %q, stderr %q, want %d and %q", code, stdout, stderr, exitOK, tc.stdout)
			}
			if got := f.got(); !slices.Equal(got, []string{tc.request}) {
				t.Errorf("modbusd got %q, want %q", got, tc.request)
			}
		})
	}
}

func TestRead_Lines(t *testing.T) {
	t.Parallel()
	f := newFake(t, answerOK)
	ticks := "2026-12-01T09:00:00+01:00\n2026-12-01T09:00:02+01:00\n\n2026-12-01T09:00:04+01:00"
	code, stdout, stderr := runWith(t, strings.NewReader(ticks), "read", "-lp", "-s", f.path, "holding", "7", "2")
	want := "2026-12-01T09:00:00+01:00 7 8\n2026-12-01T09:00:02+01:00 7 8\n 7 8\n2026-12-01T09:00:04+01:00 7 8\n"
	if code != exitOK || stdout != want || stderr != "" {
		t.Errorf("got %d, stdout %q, stderr %q, want %d and %q", code, stdout, stderr, exitOK, want)
	}
	if got := f.got(); len(got) != 4 {
		t.Errorf("modbusd got %q, want one request per line", got)
	}

	// Without --prefix, a line read writes the values only.
	code, stdout, _ = runWith(t, strings.NewReader("a\nb\n"), "read", "--lines", "-s", f.path, "input", "1")
	if code != exitOK || stdout != "1\n1\n" {
		t.Errorf("got %d, stdout %q, want %d and %q", code, stdout, exitOK, "1\n1\n")
	}
}

func TestRead_Failure(t *testing.T) {
	t.Parallel()
	// The second request fails, the third finds modbusd gone, the fourth dials it again, the fifth gets nonsense.
	answers := []string{"ok 1", "err modbus: illegal data address, for function 0x03", "", "ok 4", "bogus", "ok 6"}
	f := newFake(t, func(string) string {
		answer := answers[0]
		answers = answers[1:]

		return answer
	})
	code, stdout, stderr := runWith(t, strings.NewReader("1\n2\n3\n4\n5\n6\n"), "read", "-lp", "-s", f.path, "holding", "0")
	if want := "1 1\n4 4\n6 6\n"; code != exitFailure || stdout != want {
		t.Errorf("got %d, stdout %q, want %d and %q", code, stdout, exitFailure, want)
	}
	want := "modbus read: modbus: illegal data address, for function 0x03\n" +
		"modbus read: modbusd closed the connection\n" +
		`modbus read: unexpected answer from modbusd: "bogus"` + "\n"
	if stderr != want {
		t.Errorf("got stderr %q, want %q", stderr, want)
	}
}

func TestRead_NoDaemon(t *testing.T) {
	t.Parallel()
	path := socketPath(t)
	code, stdout, stderr := runWith(t, strings.NewReader(""), "read", "-s", path, "holding", "0")
	if want := "modbus read: dial unix " + path + ": "; code != exitFailure || stdout != "" || !strings.HasPrefix(stderr, want) {
		t.Errorf("got %d, stdout %q, stderr %q, want %d and %q", code, stdout, stderr, exitFailure, want)
	}
}

func TestRead_BrokenPipe(t *testing.T) {
	t.Parallel()
	f := newFake(t, answerOK)
	var stdout failing
	var stderr syncBuffer
	code := run(t.Context(), []string{"read", "-l", "-s", f.path, "holding", "0"},
		env{stdin: strings.NewReader("1\n2\n3\n"), stdout: &stdout, stderr: &stderr})
	if code != exitOK || stdout.writes != 1 || stderr.String() != "" {
		t.Errorf("got %d, %d writes, stderr %q, want %d, and a stop at the first write, quietly", code, stdout.writes, stderr.String(), exitOK)
	}
}

func TestRead_Stopped(t *testing.T) {
	t.Parallel()
	f := newFake(t, answerOK)
	stdin, input := io.Pipe()
	defer func() { _ = input.Close() }()
	ctx, cancel := context.WithCancel(t.Context())
	var stdout, stderr syncBuffer
	done := make(chan int, 1)
	go func() {
		done <- run(ctx, []string{"read", "-l", "-s", f.path, "holding", "0"}, env{stdin: stdin, stdout: &stdout, stderr: &stderr})
	}()
	if _, err := io.WriteString(input, "tick\n"); err != nil {
		t.Fatal(err)
	}
	// Waiting for the next line, which never comes: a signal stops it.
	cancel()
	if code := <-done; code != exitOK || stderr.String() != "" {
		t.Errorf("got %d, stderr %q, want %d and nothing reported", code, stderr.String(), exitOK)
	}
}
