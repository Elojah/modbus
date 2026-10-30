# TODO

The library talks Modbus from gateways and microcontrollers: a Linux box polling devices over TCP, or a Pico on an
RS-485 line. The next steps widen what devices it talks to, without a dependency, and keep it building with TinyGo.
Every change keeps the invariants in CLAUDE.md, a protocol change comes with the frames of the specification in its
test, and a performance change with `benchstat` against `main` (`make benchcmp`).

## Short-term: small, no new invariant

- [ ] Document a Linux serial port in the README: `os.OpenFile` on `/dev/ttyUSB0`, whose reads take deadlines, and
  termios for the baud rate and parity, or a library such as go.bug.st/serial with a short read timeout.
- [ ] An example each for `fault` and `record` against a `Memory`: their examples stayed in sunspec, with its
  simulator.

## Mid-term: more devices

- [ ] Function 0x2B/0x0E, Read Device Identification: `Client.ReadDeviceIdentification`, and its frame lengths in
  `responseLength`, so that RTU carries it.
- [ ] Modbus ASCII: a third framing, `NewASCIITransport`, with its LRC. Common on old meters.

## Long-term: operations

- [ ] TCP pipelining, behind an option: several requests in flight on one connection, paired by transaction ID, for
  gateways that poll many units behind one Modbus TCP gateway. Many devices mix up concurrent requests, hence opt-in.
