package main

import (
	"bytes"
	"context"
	"fmt"
	"strconv"

	"github.com/elojah/modbus"
)

// answerer answers a connection's requests, reusing its buffers from one to the next: a request allocates nothing but
// what the Client does.
type answerer struct {
	client *modbus.Client

	out       []byte
	registers []uint16
	bits      []bool
}

// fields splits a request line at its spaces, without allocating.
type fields struct {
	rest []byte
}

// answer sends the request line holds, and returns the answer's line: ok then the values read, or err then what
// failed. The answer is valid until the next call.
func (a *answerer) answer(ctx context.Context, line []byte) []byte {
	a.out = append(a.out[:0], "ok"...)
	if err := a.do(ctx, line); err != nil {
		a.out = append(a.out[:0], "err "...)
		// An error's text is one line, but for a device's that is not.
		a.out = append(a.out, bytes.ReplaceAll([]byte(err.Error()), []byte("\n"), []byte(" "))...)
	}

	return append(a.out, '\n')
}

// do sends the request line holds, and appends the values read to a.out.
func (a *answerer) do(ctx context.Context, line []byte) error {
	f := fields{rest: line}
	unit, err := f.uint8("unit")
	if err != nil {
		return err
	}
	function, err := f.uint8("function")
	if err != nil {
		return err
	}
	address, err := f.uint16("address")
	if err != nil {
		return err
	}

	switch modbus.FunctionCode(function) {
	case modbus.ReadCoils:
		return a.readBits(ctx, &f, unit, modbus.Coils, address)
	case modbus.ReadDiscreteInputs:
		return a.readBits(ctx, &f, unit, modbus.DiscreteInputs, address)
	case modbus.ReadHoldingRegisters:
		return a.readRegisters(ctx, &f, unit, modbus.HoldingRegisters, address)
	case modbus.ReadInputRegisters:
		return a.readRegisters(ctx, &f, unit, modbus.InputRegisters, address)
	case modbus.WriteSingleCoil:
		if err := a.parseBits(&f, 1); err != nil {
			return err
		}

		return a.client.WriteCoil(ctx, unit, address, a.bits[0])
	case modbus.WriteSingleRegister:
		if err := a.parseRegisters(&f, 1); err != nil {
			return err
		}

		return a.client.WriteRegister(ctx, unit, address, a.registers[0])
	case modbus.WriteMultipleCoils:
		if err := a.parseBits(&f, 0); err != nil {
			return err
		}

		return a.client.WriteCoils(ctx, unit, address, a.bits)
	case modbus.WriteMultipleRegisters:
		if err := a.parseRegisters(&f, 0); err != nil {
			return err
		}

		return a.client.WriteRegisters(ctx, unit, address, a.registers)
	case modbus.ReadWriteMultipleRegisters:
	}

	return wireErrorf("unsupported function %d: want 1, 2, 3, 4, 5, 6, 15 or 16", function)
}

// readBits reads the quantity the rest of f holds of table's bits, and appends them to a.out as 0 or 1.
func (a *answerer) readBits(ctx context.Context, f *fields, unit uint8, table modbus.Table, address uint16) error {
	quantity, err := f.quantity()
	if err != nil {
		return err
	}
	bits, err := a.client.ReadBits(ctx, unit, table, address, quantity)
	if err != nil {
		return err
	}
	for _, b := range bits {
		if b {
			a.out = append(a.out, " 1"...)
		} else {
			a.out = append(a.out, " 0"...)
		}
	}

	return nil
}

// readRegisters reads the quantity the rest of f holds of table's registers, and appends them to a.out in decimal.
func (a *answerer) readRegisters(ctx context.Context, f *fields, unit uint8, table modbus.Table, address uint16) error {
	quantity, err := f.quantity()
	if err != nil {
		return err
	}
	registers, err := a.client.ReadRegisters(ctx, unit, table, address, quantity)
	if err != nil {
		return err
	}
	for _, r := range registers {
		a.out = strconv.AppendUint(append(a.out, ' '), uint64(r), 10)
	}

	return nil
}

// parseRegisters parses the rest of f into a.registers: n values, or at least one for n 0.
func (a *answerer) parseRegisters(f *fields, n int) error {
	a.registers = a.registers[:0]
	for {
		v, ok := f.next()
		if !ok {
			break
		}
		r, ok := parseUint(v, 1<<16-1)
		if !ok {
			return wireErrorf("invalid value %q: want 0 to 65535", v)
		}
		a.registers = append(a.registers, uint16(r)) //nolint:gosec // parseUint bounds it
	}

	return checkCount(len(a.registers), n, "values")
}

// parseBits parses the rest of f into a.bits: n bits, 0 or 1, or at least one for n 0.
func (a *answerer) parseBits(f *fields, n int) error {
	a.bits = a.bits[:0]
	for {
		v, ok := f.next()
		if !ok {
			break
		}
		if len(v) != 1 || (v[0] != '0' && v[0] != '1') {
			return wireErrorf("invalid bit %q: want 0 or 1", v)
		}
		a.bits = append(a.bits, v[0] == '1')
	}

	return checkCount(len(a.bits), n, "bits")
}

// next returns the next field, or false at the end of the line.
func (f *fields) next() ([]byte, bool) {
	f.rest = bytes.TrimLeft(f.rest, " \t\r\n")
	if len(f.rest) == 0 {
		return nil, false
	}
	i := bytes.IndexAny(f.rest, " \t\r\n")
	if i < 0 {
		i = len(f.rest)
	}
	field := f.rest[:i]
	f.rest = f.rest[i:]

	return field, true
}

// uint8 parses the next field, which name is, as a uint8.
func (f *fields) uint8(name string) (uint8, error) {
	v, err := f.uint(name, 1<<8-1)

	return uint8(v), err //nolint:gosec // f.uint bounds it
}

// uint16 parses the next field, which name is, as a uint16.
func (f *fields) uint16(name string) (uint16, error) {
	v, err := f.uint(name, 1<<16-1)

	return uint16(v), err //nolint:gosec // f.uint bounds it
}

// uint parses the next field, which name is, as a decimal of at most limit.
func (f *fields) uint(name string, limit uint64) (uint64, error) {
	v, ok := f.next()
	if !ok {
		return 0, wireErrorf("missing %s", name)
	}
	n, ok := parseUint(v, limit)
	if !ok {
		return 0, wireErrorf("invalid %s %q: want 0 to %d", name, v, limit)
	}

	return n, nil
}

// quantity parses the rest of f: a read's quantity, alone.
func (f *fields) quantity() (uint16, error) {
	quantity, err := f.uint16("quantity")
	if err != nil {
		return 0, err
	}

	return quantity, f.end()
}

// end returns an error for a field left.
func (f *fields) end() error {
	if v, ok := f.next(); ok {
		return wireErrorf("unexpected field %q", v)
	}

	return nil
}

// parseUint parses b, decimal digits only, as a number of at most limit.
func parseUint(b []byte, limit uint64) (uint64, bool) {
	if len(b) == 0 {
		return 0, false
	}
	var n uint64
	for _, c := range b {
		if c < '0' || c > '9' {
			return 0, false
		}
		n = n*10 + uint64(c-'0')
		if n > limit {
			return 0, false
		}
	}

	return n, true
}

// checkCount returns an error unless there are n of what, or at least one for n 0.
func checkCount(count, n int, what string) error {
	switch {
	case count == 0:
		return wireErrorf("missing %s", what)
	case n > 0 && count != n:
		return wireErrorf("%d %s: want %d", count, what, n)
	default:
		return nil
	}
}

// wireError is a request line modbusd cannot read.
type wireError struct {
	msg string
}

func (e *wireError) Error() string {
	return e.msg
}

// wireErrorf returns a *wireError.
func wireErrorf(format string, args ...any) error {
	return &wireError{msg: fmt.Sprintf(format, args...)}
}
