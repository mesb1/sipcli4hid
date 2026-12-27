package main

// DTMF as RTP telephone events (RFC 4733).

import (
	"encoding/binary"
	"log"
	"strconv"
	"strings"
)

const (
	dtmfOffer  = 101 // payload type in our offers
	dtmfDigits = "0123456789*#ABCD"
)

// dtmfType returns the peer's telephone-event payload type, 0 if not offered.
func dtmfType(sdp string) int {
	for _, l := range strings.Split(sdp, "\n") {
		if s, ok := strings.CutPrefix(strings.TrimSpace(l), "a=rtpmap:"); ok {
			pt, name, _ := strings.Cut(s, " ")
			enc, rate, _ := strings.Cut(strings.TrimSpace(name), "/")
			rate, _, _ = strings.Cut(rate, "/") // optional channel count
			if strings.EqualFold(enc, "telephone-event") && rate == "8000" {
				if n, err := strconv.Atoi(pt); err == nil && n >= 96 && n <= 127 {
					return n
				}
			}
		}
	}
	return 0
}

func sendDTMF(digits string) {
	if call == nil || !call.up {
		log.Print("no active call for DTMF")
		return
	}
	if call.media.dtmfPT.Load() == 0 {
		log.Print("the peer does not accept DTMF (telephone-event)")
		return
	}
	for _, r := range strings.ToUpper(digits) {
		if i := strings.IndexRune(dtmfDigits, r); i >= 0 {
			select {
			case call.media.dtmf <- byte(i):
			default:
				log.Print("DTMF queue is full")
				return
			}
		}
	}
}

// dtmfGen turns queued digits into RTP packets, one per 20 ms tick.
type dtmfGen struct {
	code   byte
	n, gap int // packet number within the event; ticks of pause after it
	start  uint32
}

// apply overwrites the audio packet with an event packet if a digit is due,
// and returns the packet to send.
func (g *dtmfGen) apply(pkt []byte, queue <-chan byte, pt byte, ts uint32) []byte {
	if g.n == 0 {
		if g.gap > 0 {
			g.gap--
			return pkt
		}
		select {
		case g.code = <-queue:
			g.n, g.start = 1, ts
		default:
			return pkt
		}
	}
	const tone, ends = 5, 3 // 100 ms of tone, then the end packet three times
	p := pkt[:16]
	p[1] = pt
	if g.n == 1 {
		p[1] |= 0x80 // marker
	}
	binary.BigEndian.PutUint32(p[4:], g.start)
	p[12], p[13] = g.code, 10 // volume -10 dBm0
	if g.n > tone {
		p[13] |= 0x80 // end of event
	}
	binary.BigEndian.PutUint16(p[14:], uint16(min(g.n, tone+1)*160))
	if g.n++; g.n > tone+ends {
		g.n, g.gap = 0, 3
	}
	return p
}
