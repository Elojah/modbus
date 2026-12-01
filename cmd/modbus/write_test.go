package main

import (
	"slices"
	"strings"
	"testing"
)

func TestWrite(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		args     []string
		stdin    string
		requests []string
	}{
		{[]string{"holding", "100", "42"}, "", []string{"1 6 100 42"}},
		{[]string{"-m", "holding", "100", "42"}, "", []string{"1 16 100 42"}},
		{[]string{"holding", "100", "1", "65535"}, "", []string{"1 16 100 1 65535"}},
		{[]string{"-u", "3", "coils", "7", "1"}, "", []string{"3 5 7 1"}},
		{[]string{"coils", "7", "1", "0"}, "", []string{"1 15 7 1 0"}},
		{[]string{"--multiple", "coils", "7", "0"}, "", []string{"1 15 7 0"}},
		// Once per line, the same values, or else the line's, as they are: blank lines hold none.
		{[]string{"-l", "holding", "0", "5"}, "a\nb\n", []string{"1 6 0 5", "1 6 0 5"}},
		{[]string{"-l", "holding", "0"}, "1\n\n 2  3\n", []string{"1 6 0 1", "1 16 0  2  3"}},
		{[]string{"-lm", "coils", "0"}, "1\n", []string{"1 15 0 1"}},
	} {
		t.Run(strings.Join(tc.args, " "), func(t *testing.T) {
			t.Parallel()
			f := newFake(t, answerOK)
			code, stdout, stderr := runWith(t, strings.NewReader(tc.stdin), append([]string{"write", "-s", f.path}, tc.args...)...)
			if code != exitOK || stdout != "" || stderr != "" {
				t.Errorf("got %d, stdout %q, stderr %q, want %d and nothing written", code, stdout, stderr, exitOK)
			}
			if got := f.got(); !slices.Equal(got, tc.requests) {
				t.Errorf("modbusd got %q, want %q", got, tc.requests)
			}
		})
	}
}

func TestWrite_Failure(t *testing.T) {
	t.Parallel()
	f := newFake(t, func(request string) string {
		if strings.HasSuffix(request, "x") {
			return `err invalid value "x": want 0 to 65535`
		}

		return "ok"
	})
	code, stdout, stderr := runWith(t, strings.NewReader("1\nx\n2\n"), "write", "-l", "-s", f.path, "holding", "0")
	if want := `modbus write: invalid value "x": want 0 to 65535` + "\n"; code != exitFailure || stdout != "" || stderr != want {
		t.Errorf("got %d, stdout %q, stderr %q, want %d and %q", code, stdout, stderr, exitFailure, want)
	}
	if got, want := f.got(), []string{"1 6 0 1", "1 6 0 x", "1 6 0 2"}; !slices.Equal(got, want) {
		t.Errorf("modbusd got %q, want %q", got, want)
	}
}
