# CLAUDE.md

Commands, fragile invariants and settled decisions. Behaviour is in godoc and the README, plans in TODO.md.

## Overview

`github.com/elojah/modbus`, a Modbus client and server. Go 1.26.1, no dependency. Split out of
`github.com/elojah/sunspec`, whose Modbus stack it was.

Packages: `modbus`, the root (`Client`, `Transport`s, `Serve`/`ServeRTU`, `Handler`, `Memory`, errors), `fault` (a
`Handler` and a `Transport` failing on demand), `record` (`Entry` and its text, `Recorder`, `Replayer`) and
`examples/`. `fault` and `record` import `modbus`, which imports nothing from the module.

Commands: `cmd/modbusd` (holds a device's connection, serves it on a unix socket) and `cmd/modbus` (its client, for
pipelines with `../alarm` and `../multicast`), each a module nested in this one, with pflag and x/sys, and a `replace`
to the working tree, so that the library's go.mod lists no dependency. Their `cli.go` and `main.go` follow
`../alarm/cmd/alarm`'s. `modbus` does not import the library: it speaks the wire only.

## Commands

```sh
go test -race ./...                 # always -race
go test -race -run TestName ./...
make check                          # golangci-lint + tests (-shuffle=on -cpu 1,4) + each benchmark once
make fuzz                           # each fuzz target for FUZZ_TIME (30s)
make bench                          # BENCH=regexp
make benchcmp                       # main (BENCH_BASE) vs the working tree, with benchstat
make tinygo                         # tinygo-test, tinygo-run (examples, output checked), tinygo-build (Pico)
make install                        # modbusd and modbus, in GOBIN
```

`tidy`, `lint` and `test` loop over the command modules (`CMDS`) too; `go test ./...` from the root skips them.

Lint (`.golangci.yml`) is `default: all` minus a disable list, tests included. Mind `nlreturn`, `paralleltest`
(`t.Parallel()` first), `err113`, `godot`, `funcorder` (exported methods first), `exhaustive` (a switch on an enum
lists every constant, even with a default) against `staticcheck`'s QF1002 (use a tagged switch), and `gosec`'s G115
on integer conversions: bound them, or use a helper that holds the one `nolint` (`byteCount`). CI runs `make check`
with a pinned golangci-lint in `./bin`.

## Conventions

- Comments are short: invariants, non-obvious whys, the public contract. Protocol details that are easy to get wrong
  (framing, byte order, timing) get a fuller explanation where they are handled.
- Addresses are wire addresses, from 0, everywhere. "40001" only ever appears to explain that.
- Errors are typed structs matching one sentinel with `Is` (`ExceptionError` matches its code's, `record.EntryError`
  `record.ErrInvalid`), so `errors.Is` works. `modbus` errors start with `modbus: `, `record`'s with `record: `.
- Options have no prefix: `modbus.WithTimeout`, `record.WithFrom`.
- The unit goes on each `Client` call, never on the client.

## Invariants

- **One request in flight per transport.** `sem`, a 1-token channel taken by `acquire`, so that waiting for it selects
  on ctx.
- **A TCP connection that failed or timed out is closed, never reused** (`TestTCPTransport_Timeout`): a late or
  half response must not answer the next request. The transaction ID check is for misbehaving devices only.
- **An RTU request that failed drains the line before the next** (`dirty`, `TestRTUTransport_LateResponse`), until it
  is quiet for t3.5 (`rtuOverTCPQuiet` without line timing).
- **The RTU port contract**: `Read` takes deadlines (`readDeadliner`), or returns at once with 0 bytes, which `line`
  polls. A `Read` that blocks without deadlines holds a request past its ctx. Documented on `RTUTransport`.
- **`watch`'s stop waits for its AfterFunc**, so a late expired deadline never lands on the next request.
- **RTU frames are delimited by length** (`responseLength`, `requestLength`), silence only before sending and to drain.
  Adding a function means adding its lengths, or RTU refuses it (`checkRTURequest`).
- **`line.idleAt` only moves forward** (`busyUntil`): a buffered response read at once must not make the line idle
  before the request has left (`TestRTUTransport_Silence`).
- **A server checks in the specification's order**: function, then length and quantity (IllegalDataValue), then range
  (IllegalDataAddress), then the handler (`TestServe_Checks`).
- **`ErrNoResponse` is never answered**: `serve` reports it, and `serveConn`, `ServeRTU` write nothing, `Loopback`
  waits until its timeout (`wait`), measured from the request's start (`newBoundFrom`), and drops a response later
  than it. It reads the clock twice per request, only with a timeout, and takes a timer only when silent: no
  allocation, ~100ns, which `BenchmarkClientReadRegisters` covers, through a Loopback.
- **The wire between `modbus` and `modbusd` is a line each way**: `UNIT FUNCTION ADDRESS QUANTITY|VALUE...`, answered
  `ok VALUE...` or `err TEXT`, every line answered, malformed ones too, in order, so that both stay in step. modbusd's
  package doc is its spec. Functions 5 and 6 stay apart from 15 and 16, as in `Client`.
- **A serial port is opened `O_NONBLOCK`, set through `SyscallConn`, with `VMIN` 1** (`openSerial`): `Fd` makes it
  blocking, and `VMIN` 0 makes a read with nothing to read return 0 bytes, which Go takes for EOF. `TestOpenSerial`
  runs RTU over a pty, which clears `PARENB` whatever is set.
- **`reopen` opens the port again on the port's errors only** (`deviceErrors`): not on a timeout, which a unit not on
  the line gives, nor on an exception or a bad frame, so that a gateway's connection does not churn. A request queued
  behind the failed one gets `ErrClosed`, unsent, and goes once more on the new port.
- **`modbus` writes each answer in one `Write`, at once**, so that the next command in the pipe gets it as it comes. A
  failed request writes nothing to stdout.
- **A `Replayer`'s log time never goes back** (`advance`), and its state before an entry is the first one's (`apply`ed
  backwards in `NewReplayer`). Only answered entries set values, only reads' exceptions set codes.

## Decisions not to revert

- **No dependency**: simonvetter/modbus has a stateful unit, no ctx, and logs to stdout.
- **No retry, no pipelining** in transports: a write may not be safe to repeat, and many devices mix up concurrent
  requests. Retries are the caller's.
- **A request's timeout is a deadline, not a derived ctx** (`bound`): the port's deadline enforces it, and `acquire`'s
  and `sleep`'s timers start only once they block. `context.WithTimeout` per request cost a timer and ~200 B, and
  `watch` skips its AfterFunc for a ctx that is never canceled. `bound.deadline` always includes ctx's own.
- **FC6 and FC16 are separate calls**: devices disagree on which a single register needs.

## Tests

- External test packages only (`_test`); `export_test.go` exports the CRC. The commands' tests are package `main`, as
  `../alarm`'s, through `run` with injected IO, over real unix sockets in `os.MkdirTemp` directories: `t.TempDir`'s
  paths, named for the test, may pass sun_path's 108 bytes.
- RTU and timing tests run in `synctest` bubbles, over a `net.Pipe` (deadlines) and a `uart` (polling): `ports()`
  runs a test over both. TCP tests use real sockets on 127.0.0.1:0 and are `//go:build !tinygo`: TinyGo's net has no
  `ListenConfig.Listen`, and its listeners report port 0.
- `fault` and `record` tests talk through `modbus.Loopback`, so they run under TinyGo, and time in `synctest` bubbles:
  a `Loopback`'s timeout, a fault's delay, a replay.
- Each example has an `Example()` with `// Output:`, and `tinygo-run` diffs `tinygo run`'s output with it, but
  01-registers, which serves TCP.
