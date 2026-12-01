# modbus

[![CI](https://github.com/Elojah/modbus/actions/workflows/ci.yml/badge.svg)](https://github.com/Elojah/modbus/actions/workflows/ci.yml)
[![Go Reference](https://pkg.go.dev/badge/github.com/elojah/modbus.svg)](https://pkg.go.dev/github.com/elojah/modbus)

A Modbus client and server in Go, over TCP, RTU on a serial line, and RTU over TCP, with `context` everywhere.

- **Client and server**: the functions devices implement, a request bounded by its `ctx` and a timeout, and a server
  checking requests as the specification orders.
- **Testing without hardware**: `Memory`, a device in memory, `fault`, a device and a link failing as in the field,
  and `record`, a real device recorded, then replayed.
- **TinyGo**: runs on a microcontroller, RTU included.
- **Commands**: `modbusd` holds a device's connection open, and `modbus` reads and writes through it, a line at a time,
  in a pipeline.
- No dependency: the standard library only.

It started as the Modbus stack of [sunspec](https://github.com/elojah/sunspec).

```sh
go get github.com/elojah/modbus
```

## Quick start

```go
client := modbus.NewClient(modbus.NewTCPTransport("192.168.1.10:502", modbus.WithTimeout(2*time.Second)))
defer client.Close()

registers, err := client.ReadRegisters(ctx, 1, modbus.HoldingRegisters, 0, 2) // unit 1, registers 0 and 1
if errors.Is(err, modbus.ErrIllegalDataAddress) { // an exception the device answered
	return fmt.Errorf("no such registers: %w", err)
}
if err != nil {
	return err
}
if err := client.WriteCoil(ctx, 1, 3, true); err != nil {
	return err
}
```

| Package | Holds |
| --- | --- |
| [`modbus`](https://pkg.go.dev/github.com/elojah/modbus) | `Client`, `TCPTransport`, `RTUTransport`, `Loopback`, `Serve`, `ServeRTU`, `Memory`. |
| [`fault`](https://pkg.go.dev/github.com/elojah/modbus/fault) | `Handler` and `Transport`, a device and a link failing as in the field. |
| [`record`](https://pkg.go.dev/github.com/elojah/modbus/record) | `Recorder` and `Replayer`, a real device recorded, then replayed. |

## Client

| Function | Client | Server |
| --- | --- | --- |
| 0x01 Read Coils, 0x02 Read Discrete Inputs | `ReadBits` | `Handler.ReadBits` |
| 0x03 Read Holding Registers, 0x04 Read Input Registers | `ReadRegisters` | `Handler.ReadRegisters` |
| 0x05 Write Single Coil, 0x0F Write Multiple Coils | `WriteCoil`, `WriteCoils` | `Handler.WriteBits` |
| 0x06 Write Single Register, 0x10 Write Multiple Registers | `WriteRegister`, `WriteRegisters` | `Handler.WriteRegisters` |
| 0x17 Read/Write Multiple Registers | `ReadWriteRegisters` | Both, write first |
| Any other | `Send`, over TCP | `IllegalFunction` |

| Transport | For |
| --- | --- |
| `NewTCPTransport(address)` | Modbus TCP. Dials on the first request, and again after any failure. |
| `NewRTUTransport(port, baudRate)` | Modbus RTU on a serial line, through any `io.ReadWriter`: an `os.File` on a tty, a serial library's port, TinyGo's `machine.UART`. |
| `NewRTUTransport(conn, 0)` | RTU over TCP, to a serial-to-Ethernet gateway that forwards frames as they are. |
| `NewLoopback(handler)` | In process, to a `Handler`, such as a `Memory` in a test. It times out as the others do. |

Addresses are what goes on the wire, from 0. Documentation numbering registers from 1 calls address 40000 of the holding
registers "40001": when reads come back shifted by one, that is why.

Each request is bounded by its `ctx`, and by `WithTimeout`, 1 s by default, after which it fails with
`context.DeadlineExceeded`. A transport sends one request at a time and retries none, since a write may not be safe to
repeat. An RTU port's `Read` must take deadlines, or return at once when no byte came, so that a request can time out.

On Linux, a serial port is an `os.File` opened with `O_NONBLOCK`, which puts it in Go's poller so that its reads take
deadlines, then set raw with termios, for its baud rate and parity. `modbusd` does so, in
[`openSerial`](cmd/modbusd/serial_linux.go), with `golang.org/x/sys/unix`. Two traps: `Fd` makes the file blocking
again, so set termios through `SyscallConn`, and `VMIN` must be 1, since with 0 a read with nothing to read returns 0
bytes, which Go takes for the end of the file.

## Server

`Serve(ctx, listener, handler)` and `ServeRTU(ctx, port, baudRate, unit, handler)` serve a `Handler`, which `Memory`
implements with tables in memory:

```go
plc := modbus.NewMemory(modbus.Tables{
	Coils:            make([]bool, 8),
	InputRegisters:   []uint16{215, 232},
	HoldingRegisters: make([]uint16, 2),
})
go modbus.Serve(ctx, listener, plc)
...
plc.Update(func(tables *modbus.Tables) { tables.InputRegisters[0] = 220 })
```

A server checks each request, and answers an exception for one it cannot serve. A `Handler` returning `ErrNoResponse`
answers nothing, as a device that is off: the client times out, over a `Loopback` too. `WithMaxConnections(n, overflow)`
serves at most n TCP connections, as many devices accept only one: past it, `RefuseNew` closes the new connection,
`DropOldest` the oldest.

## Faults

`fault.Handler` wraps a device's `Handler`, and `fault.Transport` a client's `Transport`, so that they fail as in the
field. Each asks a function, for every request, what fault applies: it reads the time, a schedule, a counter, or draws
at random.

```go
device := fault.NewHandler(plc, func(r fault.Request) fault.Device {
	if rebooting.Load() {
		return fault.Device{Silent: true}
	}
	return fault.Device{}
})
client := modbus.NewClient(fault.NewTransport(modbus.NewLoopback(device), func(unit uint8, r modbus.PDU) fault.Link {
	return fault.Link{} // or {Err: modbus.ErrCRC}, or {Err: context.DeadlineExceeded, Sent: true}
}))
```

| Fault | Is |
| --- | --- |
| `Device.Delay` | A response held back, as a busy device or a slow line does. |
| `Device.Silent` | No response: a device off or rebooting. The client times out. |
| `Device.Exception` | An exception rather than the response, such as `ServerDeviceBusy` while a device boots. |
| `Device.Frozen` | Each register as first read since the device froze: it answers, but its measurements stopped. |
| `Device.Ignored` | A write acknowledged, and not applied. |
| `Link.Delay` | A response, or an error, held back. |
| `Link.Err` | An error rather than the response, such as `modbus.ErrCRC`, the request never sent. |
| `Link.Err` with `Link.Sent` | The request served, a write applied, and its response lost: the client cannot tell it was. |

## Record and replay

A `record.Recorder` is a `Handler` forwarding each request to a real device, which `modbus.Serve` puts in front of it:
the code under test talks to it, unchanged, and each request becomes a `record.Entry`, a line of text once
`MarshalText` writes it. A `record.Replayer` answers as the device did, from the entries: its registers at each time,
silent while it did not answer, its exceptions. It replays a timeline rather than requests one by one, so that the code
it serves may poll differently, and `WithFrom` starts it at a time of the log, such as before an incident.

```go
recorder := record.NewRecorder(modbus.NewClient(modbus.NewTCPTransport("192.168.1.10:502")), func(e record.Entry) {
	line, _ := e.MarshalText() // 2026-10-26T12:00:00.5Z 85ms 1 read holding 40000 2 ok 5375 6E53
	_, _ = file.Write(append(line, '\n'))
})
go modbus.Serve(ctx, listener, recorder)
...
client := modbus.NewClient(modbus.NewLoopback(record.NewReplayer(entries)))
```

## Errors

| Error | When |
| --- | --- |
| `*modbus.ExceptionError` | The device answered an exception. Matches `modbus.ErrIllegalDataAddress` and the like with `errors.Is`. |
| `*modbus.RequestError` | A request out of the protocol's limits, refused before sending. Matches `modbus.ErrInvalidRequest`. |
| `modbus.ErrInvalidResponse`, `modbus.ErrCRC` | A response that does not answer the request. |
| `context.DeadlineExceeded` | No response before the timeout. |
| `modbus.ErrNoResponse` | Returned by a `Handler`, to answer nothing. |
| `*record.EntryError` | A line that is not an `Entry`. Matches `record.ErrInvalid`. |

## Commands

`modbusd` holds a device's connection open, and serves it to local clients on a unix socket: many devices take one TCP
connection at a time, and a serial line carries one request at a time. `modbus` reads and writes through it, once, or
with `--lines` once per line of standard input, over one connection, so that it fits in a pipeline with
[alarm](https://github.com/elojah/alarm), which writes a line at each time of a schedule, and
[multicast](https://github.com/elojah/multicast), which fans lines out and sums them up.

```sh
make install                                    # modbusd and modbus, in GOBIN

modbusd 192.168.1.10 &                          # Modbus TCP, on port 502
# modbusd -b 19200 --parity none /dev/ttyUSB0   # RTU on a serial port, on Linux
# modbusd --rtu 192.168.1.20:4001               # RTU over TCP, to a serial-to-Ethernet gateway

modbus read input 30775 2                       # 2 input registers from 30775, once, such as 0 1500
modbus write holding 100 42                     # with function 6, or 16 with -m
echo 42 | modbus write -l holding 100           # the values each line holds
# Every 2 s, each reading after its time, logged, and the median power each minute.
alarm ring --every 2s | modbus read -lp holding 40000 2 | multicast tee -e 'gzip > meter.log.gz'
alarm ring --every 2s | modbus read -l input 30775 | multicast quantile -q 0.5 --interval 1m
```

A client writes one request per line: the unit, the function code, the address, then the quantity to read or the
values to write. `modbusd` answers each with a line, in order: `ok` then the values, registers in decimal and bits as 0
or 1, or `err` then what failed. Anything that writes lines talks to it:

```sh
$ echo '1 3 40000 2' | socat - UNIX-CONNECT:$XDG_RUNTIME_DIR/modbus.sock
ok 4660 22136
```

- `modbusd` listens on `-s PATH`, `$MODBUS_SOCKET`, or `modbus.sock` in `$XDG_RUNTIME_DIR`: one per device, each on
  its own socket. Over TCP it dials again after a failure, and over RTU it opens the port again once the port failed,
  such as a USB adapter unplugged, but not after a timeout, which a unit not on the line gives too. Each request is
  bounded by `--timeout`, 1 s by default, its wait for the others' included.
- `modbus` keeps its connection to `modbusd` from one line to the next, and dials again after one failed, so that
  `modbusd` restarting costs one request, not the pipeline. A request that failed writes nothing to standard output,
  is reported on standard error, and makes the exit status 1. Each answer is written at once, a line at a time.
- Both are modules nested in this one, with their own dependencies, pflag and x/sys, so that the library has none.

## TinyGo

The library builds and runs with TinyGo 0.43.0 or later: `make tinygo` runs the tests and the examples with it, and
builds the examples for a Raspberry Pi Pico: `examples/02-rtu` takes 120 KB of flash and 10 KB of static RAM. An RTU
port on a microcontroller is its UART, whose `Read` returns at once.

## Examples

Each runs with `go run ./examples/NN-name`, against a device simulated in process.

| Example | Shows |
| --- | --- |
| [`01-registers`](examples/01-registers) | A Modbus TCP client and server, and an exception. |
| [`02-rtu`](examples/02-rtu) | RTU on a serial line, a broadcast, and a timeout. |

## License

MIT.
