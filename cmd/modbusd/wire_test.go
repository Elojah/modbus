package main

import (
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/elojah/modbus"
	"github.com/elojah/modbus/fault"
)

// recorder records the function code of each request reaching the device.
type recorder struct {
	mu        sync.Mutex
	functions []modbus.FunctionCode
}

// newAnswerer returns an answerer to a new Memory, through r.
func newAnswerer(r *recorder) *answerer {
	device := fault.NewTransport(modbus.NewLoopback(newMemory()), func(_ uint8, request modbus.PDU) fault.Link {
		r.mu.Lock()
		defer r.mu.Unlock()
		r.functions = append(r.functions, request.Function)

		return fault.Link{}
	})

	return &answerer{client: modbus.NewClient(device)}
}

func TestAnswer(t *testing.T) {
	t.Parallel()
	var r recorder
	a := newAnswerer(&r)
	// In order, on one device: the writes are read back.
	for _, step := range []struct {
		request, want string
	}{
		{"1 3 0 2\n", "ok 1 2"},
		{"1 4 1 2", "ok 200 300"},
		{"1 1 0 4\n", "ok 1 0 1 0"},
		{"1 2 0 2\n", "ok 0 1"},
		{"  1   3 3  1 \r\n", "ok 4"},
		{"1 6 1 42\n", "ok"},
		{"1 16 2 65535 0\n", "ok"},
		{"1 3 0 4\n", "ok 1 42 65535 0"},
		{"1 5 1 1\n", "ok"},
		{"1 15 2 1 1\n", "ok"},
		{"1 1 0 4\n", "ok 1 1 1 1"},
		{"1 3 10 1\n", "err modbus: illegal data address, for function 0x03"},
	} {
		if got := string(a.answer(t.Context(), []byte(step.request))); got != step.want+"\n" {
			t.Errorf("%q: got %q, want %q", step.request, got, step.want+"\n")
		}
	}
	want := []modbus.FunctionCode{
		modbus.ReadHoldingRegisters, modbus.ReadInputRegisters, modbus.ReadCoils, modbus.ReadDiscreteInputs,
		modbus.ReadHoldingRegisters, modbus.WriteSingleRegister, modbus.WriteMultipleRegisters, modbus.ReadHoldingRegisters,
		modbus.WriteSingleCoil, modbus.WriteMultipleCoils, modbus.ReadCoils, modbus.ReadHoldingRegisters,
	}
	if !slices.Equal(r.functions, want) {
		t.Errorf("the device got functions %v, want %v", r.functions, want)
	}
}

func TestAnswer_Invalid(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		request, want string
	}{
		{"\n", "err missing unit"},
		{"x 3 0 1\n", `err invalid unit "x": want 0 to 255`},
		{"256 3 0 1\n", `err invalid unit "256": want 0 to 255`},
		{"+1 3 0 1\n", `err invalid unit "+1": want 0 to 255`},
		{"1\n", "err missing function"},
		{"1 7 0 1\n", "err unsupported function 7: want 1, 2, 3, 4, 5, 6, 15 or 16"},
		{"1 23 0 1 0 1 1\n", "err unsupported function 23: want 1, 2, 3, 4, 5, 6, 15 or 16"},
		{"1 3\n", "err missing address"},
		{"1 3 65536 1\n", `err invalid address "65536": want 0 to 65535`},
		{"1 3 0\n", "err missing quantity"},
		{"1 3 0 -1\n", `err invalid quantity "-1": want 0 to 65535`},
		{"1 3 0 1 9\n", `err unexpected field "9"`},
		{"1 6 0\n", "err missing values"},
		{"1 6 0 1 2\n", "err 2 values: want 1"},
		{"1 16 0 70000\n", `err invalid value "70000": want 0 to 65535`},
		{"1 5 0 2\n", `err invalid bit "2": want 0 or 1`},
		{"1 5 0 1 0\n", "err 2 bits: want 1"},
		{"1 15 0\n", "err missing bits"},
		{"1 3 0 200\n", "err modbus: invalid request for function 0x03: "},
		{"1 4 0 0\n", "err modbus: invalid request for function 0x04: "},
	} {
		t.Run(strings.TrimSpace(tc.request), func(t *testing.T) {
			t.Parallel()
			var r recorder
			got := string(newAnswerer(&r).answer(t.Context(), []byte(tc.request)))
			if !strings.HasPrefix(got, tc.want) || !strings.HasSuffix(got, "\n") || strings.Count(got, "\n") != 1 {
				t.Errorf("got %q, want %q on one line", got, tc.want)
			}
			if len(r.functions) != 0 {
				t.Errorf("the device got functions %v, want none", r.functions)
			}
		})
	}
}

func BenchmarkAnswer(b *testing.B) {
	a := &answerer{client: modbus.NewClient(modbus.NewLoopback(newMemory()))}
	request := []byte("1 3 0 4\n")
	b.ReportAllocs()
	for b.Loop() {
		a.answer(b.Context(), request)
	}
}
