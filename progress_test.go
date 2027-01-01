package main

import (
	"bytes"
	"testing"
)

func TestTone(t *testing.T) {
	silent := make([]byte, 320)
	if bytes.Equal(toneChunk(toneRing, 0, 8000), silent) || !bytes.Equal(toneChunk(toneRing, 50, 8000), silent) ||
		bytes.Equal(toneChunk(toneRing, 250, 8000), silent) {
		t.Fatal("cadence")
	}
}

func TestRTPPayload(t *testing.T) {
	p := silence(codecs["pcma"])
	if len(rtpPayload(p, 8)) != 160 || len(silence(codecs["g729"])) != 32 || rtpPayload(p, 0) != nil || rtpPayload(p[:5], 8) != nil {
		t.Fatal("payload")
	}
}
