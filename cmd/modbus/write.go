package main

import (
	"bytes"
	"context"
	"fmt"
	"strings"

	"github.com/spf13/pflag"
)

var writeCommand = command{
	name:     "write",
	operands: "TABLE ADDRESS [VALUE]...",
	summary:  "write registers or coils",
	about: `Write the VALUEs to TABLE from ADDRESS, through modbusd: TABLE is holding, whose registers take 0 to
65535, or coils, which take 0 or 1. One value goes with function 6, or 5 for a coil, and several with
16, or 15, as one does with --multiple: devices disagree on which a single one needs. With --lines,
write once per line of standard input: the VALUEs, or else the values the line holds. It writes
nothing to standard output.`,
	define: defineWrite,
}

// writeFunctions are the function codes writing one value of each table, and several, by its name.
var writeFunctions = map[string][2]int{"coils": {5, 15}, "holding": {6, 16}}

// writeOptions are write's own flags.
type writeOptions struct {
	multiple bool

	// functions are the table's in writeFunctions, and address the operand's.
	functions [2]int
	address   uint16
}

func defineWrite(fs *pflag.FlagSet, s *session) func(context.Context, []string) error {
	var o writeOptions
	fs.BoolVarP(&o.multiple, "multiple", "m", false, "write a single value with function 16, or 15, as several, rather than 6, or 5")

	return func(ctx context.Context, operands []string) error { return o.run(ctx, s, operands) }
}

// run writes once, or once per line of standard input, until its end or ctx is done.
func (o *writeOptions) run(ctx context.Context, s *session, operands []string) error {
	values, err := o.check(s, operands)
	if err != nil {
		return err
	}
	d := &daemon{path: s.socket}
	defer d.close()

	if len(values) > 0 {
		request := o.request(nil, s.unit, len(values), []byte(strings.Join(values, " ")))
		if !s.lines {
			s.ask(ctx, d, request)

			return nil
		}
		for range s.input(ctx) {
			s.ask(ctx, d, request)
		}

		return nil
	}

	// The values of each line go as they are: modbusd checks them.
	var request []byte
	for line := range s.input(ctx) {
		if n := len(bytes.Fields(line)); n > 0 {
			request = o.request(request[:0], s.unit, n, line)
			s.ask(ctx, d, request)
		}
	}

	return nil
}

// check checks the operands, and returns the values among them.
func (o *writeOptions) check(s *session, operands []string) ([]string, error) {
	if len(operands) < 2 {
		return nil, usagef("missing operand: want TABLE ADDRESS [VALUE]...")
	}
	table := operands[0]
	functions, ok := writeFunctions[table]
	if !ok {
		return nil, usagef("invalid table %q: want holding or coils, which can be written", table)
	}
	address, err := parseUint16("address", operands[1])
	if err != nil {
		return nil, err
	}
	o.functions, o.address = functions, address

	values := operands[2:]
	if len(values) == 0 && !s.lines {
		return nil, usagef("missing VALUE, without --lines")
	}
	for _, v := range values {
		if table == "coils" && v != "0" && v != "1" {
			return nil, usagef("invalid coil %q: want 0 or 1", v)
		}
		if _, err := parseUint16("value", v); err != nil {
			return nil, err
		}
	}

	return values, nil
}

// request appends to b the request line writing values, n of them, to the address.
func (o *writeOptions) request(b []byte, unit uint8, n int, values []byte) []byte {
	function := o.functions[0]
	if n > 1 || o.multiple {
		function = o.functions[1]
	}

	b = append(fmt.Appendf(b, "%d %d %d ", unit, function, o.address), values...)

	return append(b, '\n')
}
