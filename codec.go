package main

// Audio codecs: one 20 ms packet to and from PCM.

import (
	"log"

	"github.com/gotranspile/g722"
	"github.com/selawe/g729"
)

// newEncoder returns a function that encodes 20 ms of PCM into out and gives
// the payload length.
func newEncoder(c Codec) func(out []byte, pcm []int16) int {
	switch c.PT {
	case 9:
		enc := g722.NewEncoder(64000, 0)
		return func(out []byte, pcm []int16) int {
			return enc.Encode(out, pcm)
		}
	case 18:
		enc := g729.NewEncoder()
		return func(out []byte, pcm []int16) int {
			n := 0
			for i := 0; i+g729.FrameSamples <= len(pcm); i += g729.FrameSamples {
				if err := enc.EncodeFrame(pcm[i:i+g729.FrameSamples], out[n:n+g729.FrameBytes]); err != nil {
					log.Print("g729: ", err)
					return n
				}
				n += g729.FrameBytes
			}
			return n
		}
	}
	law := alawEnc
	if c.PT == 0 {
		law = ulawEnc
	}
	return func(out []byte, pcm []int16) int {
		for i, s := range pcm {
			out[i] = law(s)
		}
		return len(pcm)
	}
}

// newDecoder returns a function that decodes a payload; nil = lost packet.
func newDecoder(c Codec) func(p []byte) []int16 {
	lost := make([]int16, c.Rate/50) // silence
	switch c.PT {
	case 9:
		dec := g722.NewDecoder(64000, 0)
		return func(p []byte) []int16 {
			if p == nil {
				return lost
			}
			pcm := make([]int16, len(p)*2)
			return pcm[:dec.Decode(pcm, p)]
		}
	case 18:
		dec := g729.NewDecoder()
		return func(p []byte) []int16 {
			var pcm []int16
			frame := make([]int16, g729.FrameSamples)
			if p == nil { // conceal the loss
				for range 2 {
					if dec.DecodeErasureFrame(frame) == nil {
						pcm = append(pcm, frame...)
					}
				}
			}
			// A 2-byte tail is an Annex B silence frame: not supported, skipped.
			for ; len(p) >= g729.FrameBytes; p = p[g729.FrameBytes:] {
				if dec.DecodeFrame(p[:g729.FrameBytes], frame) == nil {
					pcm = append(pcm, frame...)
				}
			}
			if len(pcm) == 0 {
				return lost
			}
			return pcm
		}
	}
	law := alawDec
	if c.PT == 0 {
		law = ulawDec
	}
	return func(p []byte) []int16 {
		if p == nil {
			return lost
		}
		pcm := make([]int16, len(p))
		for i, b := range p {
			pcm[i] = law(b)
		}
		return pcm
	}
}
