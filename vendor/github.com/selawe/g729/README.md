<p align="center">
  <img src="docs/favicon.svg" alt="g729 logo" width="96" height="96">
</p>

<h1 align="center">g729</h1>

[![Go Reference](https://pkg.go.dev/badge/github.com/selawe/g729.svg)](https://pkg.go.dev/github.com/selawe/g729)
[![License: MIT](https://img.shields.io/badge/License-MIT-yellow.svg)](LICENSE)

> **Fork notice:** this repository is an internal fork of
> [`github.com/hunydev/g729`](https://github.com/hunydev/g729). All credit for
> the original clean-room design and implementation goes to its original
> author(s). This fork is maintained independently, is not kept in sync with
> upstream, and uses the module path `github.com/selawe/g729`. The MIT license
> and original copyright notice are retained. See
> [THIRD_PARTY_NOTICES.md](THIRD_PARTY_NOTICES.md).

`github.com/selawe/g729` is a clean-room, pure-Go, MIT-licensed
G.729A-compatible codec for `G729/8000 annexb=no` RTP send paths. It needs no
cgo, native codec dependency, or vendored codec source, and targets SIP/RTP,
MRCP, TTS, IVR, and other server-side media applications.

- **Encoder:** independent, quality-gated, and not byte-exact to the ITU
  reference encoder or `bcg729`.
- **Decoder:** the strict path matches private ITU Annex A reference PCM
  sample-for-sample in the current verifier run (`740800/740800`).
- **Scope:** G.729 Annex A, RTP payload type 18, `ptime=10`, and `ptime=20`.
- **Not supported:** Annex B SID/CNG/DTX, G.729.1, G.729D, and G.729E. See
  [docs/annex-b.md](docs/annex-b.md).
- **Certification:** no ITU certification, endorsement, or encoder byte-exact
  conformance claim is made.

G.711 and G.722 are intentionally out of scope and belong in separate codec
packages.

## Installation

```sh
go get github.com/selawe/g729
```

Pure Go, standard library only. Go 1.22 or newer.

## Usage

Frame-at-a-time encode and decode:

```go
enc := g729.NewEncoder()
dec := g729.NewDecoder()

pcmIn := make([]int16, g729.FrameSamples) // 80 samples = 10 ms @ 8 kHz
bits := make([]byte, g729.FrameBytes)     // 10 bytes
pcmOut := make([]int16, g729.FrameSamples)

// Fill pcmIn from your audio source (8 kHz mono int16) ...

if err := enc.EncodeFrame(pcmIn, bits); err != nil {
    return err
}
if err := dec.DecodeFrame(bits, pcmOut); err != nil {
    return err
}
```

- **Streaming:** create one streaming encoder per audio stream with
  `NewStreamingEncoder`. `Write` accepts any chunk length, emits one 10-byte
  frame per 80-sample boundary, and buffers a trailing partial frame until the
  next `Write` or `Flush`. `g729.Write` and `g729.Flush` wrap the methods.
- **Packet loss:** call `DecodeErasureFrame` to conceal a lost or corrupted
  Annex A frame.
- **Errors:** contract violations return exported sentinel errors
  (`ErrShortPCM`, `ErrShortOutput`, `ErrShortBitstream`, `ErrUnsupportedAnnexB`,
  `ErrNoStreamSink`, `ErrNilEncoder`, `ErrNilDecoder`). The package does not
  panic on bad input; a nil `*Encoder` or `*Decoder` returns an error.
- **Concurrency:** each `Encoder` and `Decoder` is single-threaded. Concurrent
  calls on one instance are a data race; use one instance per stream.
- **Allocation:** `EncodeFrame` and `DecodeFrame` are zero-allocation in steady
  state, for every encoder profile.
- **`DecodeFrameEnhanced`:** an opt-in, non-strict listening aid. It is not the
  default decoder and is not a conformance claim.

More programs are listed in [docs/rtp-tools.md](docs/rtp-tools.md) and
[`examples/`](examples/).

### Encoder profiles

`NewEncoder()` and `NewStreamingEncoder()` use `EncoderProfileCore`, the product
default. `EncoderProfileCoreFast` is an explicit opt-in performance trade-off for
high-density deployments. Other profiles are diagnostic (PESQ experiments, A/B
listening, regression analysis). All profiles emit normal 10-byte G.729 frames,
but non-default profiles are not conformance claims and are not recommended as
the default send path. See [docs/encoder-profiles.md](docs/encoder-profiles.md).

### Real-time performance

Single-thread benchmarks report real-time factor (`rtf`, below 1.0 is faster
than real time), a codec-only `streams/core` upper bound, and per-frame jitter.
Apply a safety margin when sizing production. See
[docs/performance.md](docs/performance.md).

## RTP and SDP

This module does not implement RTP framing; the caller owns the RTP header,
sequence number and timestamp. For `ptime=10` the payload is one 10-byte frame;
for `ptime=20` it is two consecutive encoder outputs (20 bytes), decoded by two
consecutive `DecodeFrame` calls.

`annexb=no` **must** be advertised:

```
m=audio 49170 RTP/AVP 18
a=rtpmap:18 G729/8000
a=fmtp:18 annexb=no
a=ptime:20
a=maxptime:20
```

Use `ptime:10` / `maxptime:10` for one frame per packet. RTP Annex B SID/CNG
frames are rejected with `ErrUnsupportedAnnexB` rather than decoded as speech.

Tools for validating payload streams and pcap captures, and notes on MRCP/TTS
integration, are in [docs/rtp-tools.md](docs/rtp-tools.md).

## Validation and limitations

| Area | Evidence | Claim |
|---|---|---|
| Decoder | ITU Annex A `.BIT -> local decoder -> PCM` private oracle | `740800/740800` final PCM samples exact |
| Encoder | FFmpeg black-box quality gate | Product send path is quality-gated |
| Encoder quality | Public sample regression, private PESQ NB matrix, blind listening | Diagnostic quality evidence, not certification |
| Performance | Single-thread RTF, frame-time jitter, load-test smoke | Real-time capacity planning evidence |
| RTP | Payload type 18, `ptime=10/20`, `annexb=no`, SID/CNG rejection | Send-path interoperability confidence |
| IP | Clean-room provenance and audit records | No third-party codec source used |

1. **Decoder final PCM exact gate passes.** Fixed ITU Annex A bitstreams decoded
   by this package match the official reference PCM sample-for-sample in the
   current private verifier run. This is not an ITU certification claim, and no
   endorsement is implied.
2. **The encoder is quality-gated, not byte-exact-gated.** `EncoderProfileCore`
   emits standard 10-byte frames and passes the project FFmpeg black-box
   outbound quality gate, but it is an independent implementation and is not
   expected to match the ITU reference encoder or `bcg729` bit-for-bit.
3. **Verifier data is not redistributed.** Private oracle files and reference
   execution CSVs are not part of the MIT-licensed source distribution and are
   not relicensed as MIT.
4. **Annex B and other variants are out of scope.** SID/CNG/DTX (`annexb=yes`),
   G.729.1, G.729D, and G.729E are not implemented.
5. **`DecodeFrameEnhanced` is diagnostic-only** and is not conformance evidence.

Details: [validation](docs/validation.md),
[encoder validation](docs/encoder-validation.md),
[operational hardening](docs/operational-hardening.md),
[SIP/RTP black-box integration](docs/sip-rtp-blackbox-integration.md), and
[claims and non-claims](docs/claims-and-nonclaims.md).

## Clean-room statement

This project maintains a clean-room constraint. No ITU reference C, bcg729,
FFmpeg, Sipro, or other G.729 implementation source was used. Public
specifications, black-box executable behavior, private numeric oracle outputs,
and independently written tests were used. The current release claims strict
decoder final-PCM sample equality against the current private ITU Annex A oracle
gate; it does not claim ITU certification, ITU endorsement, or encoder
byte-exact conformance.

Some optional tests and tools run other codecs, such as `ffmpeg` and a `bcg729`
encoder binary, **as separate black-box programs** to compare audio and payloads.
They receive audio or payload bytes and their decoded PCM, payloads and numeric
metrics are recorded; their source code is not read, copied or linked, and none
of it is part of this module. The codec runtime never calls them, and these
comparisons are optional. This is the black-box boundary defined in
[CLEANROOM_AUDIT.md](CLEANROOM_AUDIT.md), not an exception to the rule above.

Records: [CLEANROOM_AUDIT.md](CLEANROOM_AUDIT.md),
[IP_PROVENANCE.md](IP_PROVENANCE.md),
[docs/similarity-review.md](docs/similarity-review.md),
[THIRD_PARTY_NOTICES.md](THIRD_PARTY_NOTICES.md), and the permitted and
forbidden source lists in [docs/references.md](docs/references.md).

## License and status

MIT. See [LICENSE](LICENSE). This is the v0.2.x line; the public API
(`Encoder`, `Decoder`, `EncoderProfile`, the `New*` constructors, `EncodeFrame`,
`DecodeFrame`, `Reset`, `Write`, `Flush`, sentinel errors, and frame-shape
constants) is intended to be stable across it. Engineering plans and historical
diagnostics live in [`docs/superpowers/`](docs/superpowers/) for auditability and
are not required reading.
