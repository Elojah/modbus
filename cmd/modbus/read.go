package main

import (
	"context"
	"fmt"

	"github.com/spf13/pflag"
)

var readCommand = command{
	name:     "read",
	operands: "TABLE ADDRESS [QUANTITY]",
	summary:  "read registers or bits, and write them on one line",
	about: `Read QUANTITY, 1 by default, of TABLE's registers or bits from ADDRESS, through modbusd, and write them
on one line, separated by a space: registers in decimal, from 0 to 65535, and bits as 0 or 1. TABLE is
holding, input, coils or discrete. With --lines, read once per line of standard input, such as each
time alarm ring writes: a failed read writes nothing, and the next line reads again.`,
	define: defineRead,
}

// readFunctions are the function codes reading each table, by its name.
var readFunctions = map[string]int{"coils": 1, "discrete": 2, "holding": 3, "input": 4}

// readOptions are read's own flags.
type readOptions struct {
	prefix bool
}

func defineRead(fs *pflag.FlagSet, s *session) func(context.Context, []string) error {
	var o readOptions
	fs.BoolVarP(&o.prefix, "prefix", "p", false, "with --lines, write each line read, then a space, before the values, such as the time\nalarm ring wrote")

	return func(ctx context.Context, operands []string) error { return o.run(ctx, s, operands) }
}

// run reads once, or once per line of standard input, until its end or ctx is done.
func (o *readOptions) run(ctx context.Context, s *session, operands []string) error {
	request, err := o.request(s, operands)
	if err != nil {
		return err
	}
	d := &daemon{path: s.socket}
	defer d.close()

	var out []byte
	// read reads, and writes the values after prefix. It returns false once stdout failed.
	read := func(prefix []byte) bool {
		values, ok := s.ask(ctx, d, request)
		if !ok {
			return true
		}
		out = out[:0]
		if o.prefix {
			out = append(append(out, prefix...), ' ')
		}

		return s.write(append(append(out, values...), '\n'))
	}

	if !s.lines {
		read(nil)

		return nil
	}
	for line := range s.input(ctx) {
		if !read(line) {
			break
		}
	}

	return nil
}

// request checks the operands, and returns the request line they make.
func (o *readOptions) request(s *session, operands []string) ([]byte, error) {
	switch {
	case len(operands) < 2:
		return nil, usagef("missing operand: want TABLE ADDRESS [QUANTITY]")
	case len(operands) > 3:
		return nil, usagef("unexpected operand %q", operands[3])
	case o.prefix && !s.lines:
		return nil, usagef("--prefix needs --lines")
	}
	function, ok := readFunctions[operands[0]]
	if !ok {
		return nil, usagef("invalid table %q: want holding, input, coils or discrete", operands[0])
	}
	address, err := parseUint16("address", operands[1])
	if err != nil {
		return nil, err
	}
	quantity := uint16(1)
	if len(operands) == 3 {
		if quantity, err = parseUint16("quantity", operands[2]); err != nil {
			return nil, err
		}
	}

	return fmt.Appendf(nil, "%d %d %d %d\n", s.unit, function, address, quantity), nil
}
