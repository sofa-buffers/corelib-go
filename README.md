<p align="center"><img src="assets/sofabuffers_logo.png" alt="SofaBuffers" height="140"></p>

# SofaBuffers

<b>Structured Objects For Anyone</b><br>
<i>... so optimized, feels amazing.</i>

[Would you like to know more?](https://github.com/sofa-buffers)

## SofaBuffers Go library

[![CI](https://github.com/sofa-buffers/corelib-go/actions/workflows/ci.yml/badge.svg)](https://github.com/sofa-buffers/corelib-go/actions/workflows/ci.yml)
[![Coverage](https://img.shields.io/endpoint?url=https%3A%2F%2Fraw.githubusercontent.com%2Fsofa-buffers%2Fcorelib-go%2Fbadges%2Fcoverage.json)](https://github.com/sofa-buffers/corelib-go/actions/workflows/ci.yml)
[![Docs](https://img.shields.io/badge/docs-godoc-blue)](https://sofa-buffers.github.io/corelib-go/)

[GitHub repository](https://github.com/sofa-buffers/corelib-go)

A **streaming**, **dependency-free** Go implementation of the SofaBuffers (*Sofab*)
serialization format. Messages of any size are written and read through small buffers, and
the bytes are identical to every other SofaBuffers library.

It is the runtime for the code that [`sofabgen`](https://github.com/sofa-buffers/generator) generates from a schema.
The wire format is specified in the [SofaBuffers documentation](https://github.com/sofa-buffers/documentation).

### Requirements

Go **1.21+**; CI builds on 1.21 and the current stable release.

```bash
go get github.com/sofa-buffers/corelib-go
```

```go
import sofab "github.com/sofa-buffers/corelib-go"
```

### Dependencies

**None**: the standard library only, no `cgo`.

### Feature flags

The full wire format is always included. Only the UTF-8 check can be switched off:

| Option | Default | Effect |
|--------|---------|--------|
| `WithStrictUTF8(bool)` | on | Checks every `string`: `ErrArgument` on encode, `ErrInvalidMsg` on decode. Pass it to `NewEncoder`, `NewDecoder` or `AcceptBytes`. |
| `-tags sofab_no_strict_utf8` | not set | Compiles the check out and wins over `WithStrictUTF8`. |

With the check off, the library is **not strict**: it reads and writes strings that other
SofaBuffers libraries reject.

On decode, the check is made where the string is stored. Embed `sofab.StringCheck` in the
visitor to get the option's setting:

```go
type Msg struct {
	sofab.VisitorBase
	sofab.StringCheck  // adds SetStringCheck + UTF8Valid
	pay  sofab.PayloadAcc
	Name string
}

func (m *Msg) String(id sofab.ID, total, offset int, chunk []byte) error {
	if id != 1 {
		return nil
	}
	b, done := m.pay.Take(total, offset, chunk) // sofab.PayloadAcc
	if !done {
		return nil // more pieces to come
	}
	if !m.UTF8Valid(b) { // this decode's policy, not the build's
		return sofab.ErrInvalidMsg
	}
	m.Name = string(b)
	return nil
}
```

The package-level `UTF8Valid` always checks, whatever the option says.

## Why this design

| Goal | How |
|------|-----|
| Streaming **out** | `Encoder` writes into an output buffer that is drained as it fills. |
| Streaming **in** | `Decoder.Feed` takes chunks of any size; a message may split at any byte. |
| No unnecessary copies | Fields are written straight into the output buffer; string and blob payloads are passed on as a range of the input chunk. |
| No allocation on the hot path | Encoder and decoder allocate in their constructors only. |
| Small footprint | Standard library only, no `cgo`. |
| Type safety | One `Visitor` method per field kind; generic array writers accept every integer width. |
| Errors checked once | The encoder keeps its first error and ignores later writes; check it at `Flush`. |
| Canonical output in one pass | `WriteSequenceBeginLazy` holds a sequence header back until the sequence has content. |
| Cross-language compatibility | The shared conformance vectors run in the test suite. |

## Usage

### Serialize

```go
var buf bytes.Buffer
e := sofab.NewEncoder(&buf)
e.WriteUnsigned(1, 42)
e.WriteSigned(2, -7)
e.WriteString(3, "hi")
if err := e.Flush(); err != nil { /* ... */ }
msg := buf.Bytes()
```

`Flush` returns the first error of all writes. A write that fails writes nothing:

| Error | Cause |
|---|---|
| `ErrArgument` | id, length, count or nesting above the format's limits, a closer without an open sequence, or invalid UTF-8 |
| `ErrBufferFull` | the message does not fit a buffer without a sink |

`e.RejectArgument()` records `ErrArgument` for a limit that only the caller knows, such as
the schema's `maxlen`.

### Serialize stream

`NewEncoder` takes any `io.Writer` and writes to it whenever its internal window is full:

```go
conn, _ := net.Dial("tcp", "collector:9000")
e := sofab.NewEncoder(conn)
for i := uint32(0); i < 1_000_000; i++ {
    e.WriteUnsigned(sofab.ID(i%128), uint64(i))
}
e.Flush() // push the tail, and surface a late write error
```

#### Serialize into a buffer you own

Both constructors take a start offset that reserves room for a header:

```go
// (a) no sink: the buffer holds the message, or the encode reports ErrBufferFull.
buf := make([]byte, 4+maxSize)
e, _ := sofab.NewEncoderBuffer(buf, 4)  // 4 bytes reserved for a length header
e.WriteUnsigned(1, 42)
if err := e.Flush(); err != nil { /* ErrBufferFull if it did not fit */ }
binary.BigEndian.PutUint32(buf[:4], uint32(len(e.Bytes())))

// (b) with a flush sink: the buffer may be arbitrarily smaller than the message.
scratch := make([]byte, 512)            // >= sofab.MinOutputBuffer
e, _ = sofab.NewEncoderSink(scratch, 0, func(_ *sofab.Encoder, b []byte) error {
    _, err := conn.Write(b)             // this sink copies, so it just returns
    return err
})
```

A sink may also *take* the buffer. It then installs a replacement with `SetBuffer` before it
returns:

```go
e, _ := sofab.NewEncoderSink(pool.Get(), 4, func(enc *sofab.Encoder, b []byte) error {
    queue <- b                          // the transport owns b now ...
    return enc.SetBuffer(pool.Get(), 4) // ... so hand the encoder another
})
```

#### Nested sequences

Open a nested message with `WriteSequenceBeginLazy`. The closer depends on the position in
the schema, not on the value:

| Position | Closer | A sequence without content |
|---|---|---|
| struct / union field, array field | `WriteSequenceEnd` | is not written |
| struct, union or array **inside** an array | `WriteSequenceEndKeep` | is written as an empty frame |

### Deserialize

Implement `sofab.Visitor` on the type the fields land in. Embed `sofab.VisitorBase` for
no-op defaults; a field without a matching case is skipped.

```go
type Point struct {
    sofab.VisitorBase // no-op defaults for the callbacks this message does not use
    X, Y int32
}

func (m *Point) Signed(id sofab.ID, v int64) error {
    switch id {
    case 1:
        m.X = int32(v)
    case 2:
        m.Y = int32(v)
    }
    return nil // an id this schema does not declare is simply not bound
}

m := &Point{}
if err := sofab.AcceptBytes(msg, m); err != nil {
    /* ErrInvalidMsg / ErrIncomplete / ErrLimitExceeded */
}
```

| Field | Callbacks, in order |
|---|---|
| integer, float | one call with the value |
| `string` / `blob` | `FixlenBegin(id, subtype, total)`, then `String` / `Bytes(id, total, offset, chunk)` once per piece |
| array | `ArrayBegin(id, kind, count)`, one call per element, `ArrayEnd(id)` |
| float array, in blocks | with `Float32ArrayVisitor` / `Float64ArrayVisitor`: asked once for a slice, which the decoder then appends to; much faster than one call per element |
| nested message | `BeginSequence(id)`, its fields, `EndSequence` |

Integer array elements arrive as 64-bit values. Check them against the declared width before
narrowing them. `BeginSequence` returns the visitor for the nested message, or `nil` to skip
it:

```go
func (m *Point) BeginSequence(id sofab.ID) (sofab.Visitor, error) {
    if id == 7 {
        return &m.Meta, nil // descend into the nested object
    }
    return nil, nil // decline: walk it, build nothing
}
```

#### Receiver-side limits

The library has no built-in limits. For a single field or a numeric array, compare in your
callback:

```go
func (m *Msg) ArrayBegin(id sofab.ID, kind sofab.ArrayKind, count int) error {
    switch id {
    case 4: // schema: count: 10000
        if count > 10000 { return sofab.ErrInvalidMsg }
    case 5: // schema declares no count
        if count > maxDynArrayCount { return sofab.ErrLimitExceeded }
    }
    return nil
}
```

For an array of strings, blobs, structs or arrays, pass the limits to the collector.
`Bounds` holds the schema's limits, `Caps` the configured ones for fields without a limit in
the schema:

```go
caps := sofab.Caps{
    ArrayCount: maxDynArrayCount,
    StringLen:  maxDynStringLen,
    BlobLen:    maxDynBlobLen,
}

sofab.NewStringSeq(&m.Tags, sofab.Bounds{}, caps)               // schema declares neither
sofab.NewStringSeq(&m.Names, sofab.Bounds{Count: 4, ElemLen: 8}, caps) // both declared: caps inert
```

| Error | Meaning |
|---|---|
| `ErrInvalidMsg` | a limit from the schema was exceeded |
| `ErrLimitExceeded` | a configured limit was exceeded |
| `ErrArgument` | a limit is needed, but the one passed is not positive |

### Deserialize stream

```go
d := sofab.NewDecoder(m) // m is the *Point above; construct once, Reset per message
for {
    n, err := conn.Read(buf)
    if n > 0 {
        switch out, derr := d.Feed(buf[:n]); out {
        case sofab.Invalid:
            return derr // ErrInvalidMsg / ErrLimitExceeded / your own visitor error
        case sofab.Complete:
            // a valid message may end here; more valid fields could extend it
        case sofab.Incomplete:
            // the bytes end inside a field — feed the next chunk
        }
    }
    if err != nil {
        break
    }
}
```

| Outcome | Meaning |
|---|---|
| `Complete` | the bytes end at a field boundary |
| `Incomplete` | the bytes end inside a field or an open sequence; feed more, or treat it as truncation at the end of input |
| `Invalid` | the error says why; the decoder stays in this state until `Reset` |

There is no finish step. `Decoder.FeedFrom(r, scratch)` is the same loop for an `io.Reader`.
`Reset(v)` starts the next message without allocating; `AcceptBytes` takes its decoder from
a pool.

### Code generator

`sofabgen --lang go` emits one type per message:

| Member | Purpose |
|---|---|
| `Encode()`, `Decode<Name>(data)` | one-shot |
| `EncodeTo(io.Writer)`, `Decode<Name>From(io.Reader)` | streaming |
| `Serialize(*sofab.Encoder)` and the `sofab.Visitor` methods | what the others are built on |

A hand-written stand-in:

```go
// generated by: sofabgen --lang go
type Point struct {
	_visitorBase       // default no-op Visitor methods
	X            int32 `json:"x"`
	Y            int32 `json:"y"`
}

func (m *Point) Serialize(e *sofab.Encoder) {
	e.WriteSigned(1, int64(m.X))
	e.WriteSigned(2, int64(m.Y))
}

func (m *Point) Signed(id sofab.ID, v int64) error {
	switch id {
	case 1:
		m.X = int32(v)
	case 2:
		m.Y = int32(v)
	}
	return nil
}

func (m *Point) Encode() ([]byte, error) {
	var buf bytes.Buffer
	e := sofab.NewEncoder(&buf)
	m.Serialize(e)
	if err := e.Flush(); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

func DecodePoint(data []byte) (*Point, error) {
	m := &Point{}
	if err := sofab.AcceptBytes(data, m); err != nil {
		return nil, err
	}
	return m, nil
}
// use:
wire, _ := (&Point{X: 3, Y: 4}).Encode()
got, _ := DecodePoint(wire) // got.X == 3, got.Y == 4
```

Helpers that generated code uses, and that you can use too:

| Symbol | Purpose |
|---|---|
| `VisitorBase` | no-op `Visitor` methods |
| `NewStringSeq`, `NewBlobSeq` | collect an array of strings or blobs |
| `NewMessageSeq`, `NewMessageSeqInit`, `NestedSeq` | collect an array of structs (`Init`: with non-zero defaults) or of arrays |
| matrix collectors, `PlaceRow` | collect an array of numeric arrays |
| `PayloadAcc` | join a string or blob that arrives in pieces |

## Memory handling

| Constructor | Output buffer | When it is full |
|---|---|---|
| `NewEncoder(w)` | 512 bytes, allocated once by the encoder | written to `w`, then reused |
| `NewEncoderBuffer(buf, offset)` | yours | the encode stops with `ErrBufferFull` |
| `NewEncoderSink(buf, offset, sink)` | yours | handed to `sink`, then reused or replaced by `SetBuffer` |

| Buffer | Owner | Must stay valid |
|---|---|---|
| Values passed to a write | caller | until the write returns |
| Bytes handed to a sink | owner of the output buffer | until the sink returns; copy them, or take the buffer |
| Input chunk | caller | during the `Feed` call |
| `chunk` in a callback | caller (a range of the input chunk) | until the callback returns; copy what you keep |

- **Your output buffer** is never grown or reallocated, and the encoder writes only from
  `offset` to its end. A sink only ever receives memory inside the installed buffer.
- **`MIN_OUTPUT_BUFFER` is `20`** (`sofab.MinOutputBuffer`). It applies to
  `len(buf)-offset` of a buffer installed with a sink; a smaller one is refused with
  `ErrArgument` at `NewEncoderSink` or `SetBuffer`. Without a sink there is no minimum.
- **No wire value decides an allocation in the codec.** It allocates in the constructors
  only, and there is no library-owned buffer for a field cut by a chunk boundary. Decoded
  values land in the fields of your visitor.
- **The helpers allocate** on behalf of generated code: the collectors and `PayloadAcc`.
- **NaN** is always written as `0x7FC00000` (fp32) or `0x7FF8000000000000` (fp64). Its sign
  and payload are lost.

## Build & test

```bash
go build ./...
go vet ./...
go test ./...                                # all tests
go test ./... -race                          # with the race detector
go test ./... -cover                         # with coverage
go test -tags sofab_no_strict_utf8 ./...     # the build without the UTF-8 check
go test ./tests/                             # shared vectors; prints how many ran
```

The shared conformance vectors are in `assets/`, copied from `corelib-c-cpp`; a daily job
checks that the copy is current. CI also runs the tests on a big-endian machine (s390x, emulated).

## Benchmarks

```bash
go run ./cmd/perfbench bench           # throughput in MB/s
go run ./cmd/perfbench perf            # time per operation
bash bench/run_callgrind.sh            # instructions per operation (needs valgrind)
bash bench/profile.sh decode_typical   # the same for one workload, per function
go test -run '^$' -bench . -benchmem -count=8 -cpu=1 -benchtime=300ms   # with allocations
```

Workloads and output format are the same for every SofaBuffers library ([BENCH_SPEC](https://github.com/sofa-buffers/documentation/blob/main/BENCH_SPEC.md)). The
instruction counts do not depend on the machine's speed; the others do.
The `blob 1MB` rows mostly measure memory bandwidth. Compare them with each other only.

Results for all languages are in the [arena](https://github.com/sofa-buffers/arena).
