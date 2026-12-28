package main

// Call progress sounds for outgoing calls (-ringback): early media sent by the
// server, a local ringback tone, and busy / failure tones.

import (
	"encoding/binary"
	"flag"
	"io"
	"log"
	"math"
	"net"
	"os/exec"
	"strconv"
	"time"

	"github.com/gotranspile/g722"
)

var ringback = flag.Bool("ringback", false, "hear ringback, early media and busy tones on outgoing calls")

type cadence struct{ on, off, total time.Duration } // total 0 = until stopped

var (
	toneRing = cadence{on: time.Second, off: 4 * time.Second}
	toneBusy = cadence{on: 480 * time.Millisecond, off: 480 * time.Millisecond, total: 3 * time.Second}
	toneFail = cadence{on: 240 * time.Millisecond, off: 240 * time.Millisecond, total: 3 * time.Second}
)

// toneChunk returns 20 ms of a 425 Hz tone (or silence) as s16le at this rate.
func toneChunk(c cadence, n, rate int) []byte {
	samples := rate / 50
	out := make([]byte, samples*2)
	at := time.Duration(n) * 20 * time.Millisecond
	if at%(c.on+c.off) >= c.on {
		return out
	}
	for i := 0; i < samples; i++ {
		v := int16(6000 * math.Sin(2*math.Pi*425*float64(n*samples+i)/float64(rate)))
		binary.LittleEndian.PutUint16(out[2*i:], uint16(v))
	}
	return out
}

var progress struct {
	stop, done chan struct{}
	media      *Media // early media is being received on its socket
	ringing    bool
}

func stopProgress() {
	if progress.stop == nil {
		return
	}
	close(progress.stop)
	<-progress.done
	progress.stop, progress.media, progress.ringing = nil, nil, false
}

// playProgress starts the sound: RTP from m if set (codec c), and the tone
// while no RTP arrives.
func playProgress(m *Media, c Codec, tone *cadence) {
	stopProgress()
	rate := 8000
	if m != nil {
		rate = c.Rate
	}
	a := []string{"--raw", "--format=s16le", "--channels=1", "--latency-msec=20", "--rate=" + strconv.Itoa(rate)}
	if *speaker != "" {
		a = append(a, "--device="+*speaker)
	}
	cmd := exec.Command("pacat", a...)
	spk, err := cmd.StdinPipe()
	if err == nil {
		err = cmd.Start()
	}
	if err != nil {
		log.Print("ringback: ", err)
		return
	}
	progress.stop, progress.done, progress.media = make(chan struct{}), make(chan struct{}), m
	progress.ringing = tone != nil && *tone == toneRing
	go func(stop, done chan struct{}) {
		defer close(done)
		defer func() { cmd.Process.Kill(); cmd.Wait() }()
		play(m, c, rate, tone, spk, stop)
	}(progress.stop, progress.done)
}

func play(m *Media, c Codec, rate int, tone *cadence, spk io.Writer, stop chan struct{}) {
	audio := make(chan []byte, 8)
	if m != nil {
		read := make(chan struct{})
		go readEarly(m.conn, c, audio, read)
		defer func() { // give the socket back to the call
			m.conn.SetReadDeadline(time.Now())
			for {
				select {
				case <-audio:
				case <-read:
					m.conn.SetReadDeadline(time.Time{})
					return
				}
			}
		}()
	}
	tick := time.NewTicker(20 * time.Millisecond)
	defer tick.Stop()
	var last time.Time // last early media packet
	for n := 0; ; {
		var out []byte
		select {
		case <-stop:
			return
		case out = <-audio:
			last = time.Now()
		case <-tick.C:
			if tone == nil || time.Since(last) < time.Second {
				continue
			}
			if tone.total > 0 && time.Duration(n)*20*time.Millisecond >= tone.total {
				return
			}
			out = toneChunk(*tone, n, rate)
			n++
		}
		if _, err := spk.Write(out); err != nil {
			return
		}
	}
}

// readEarly decodes incoming RTP until the socket read deadline expires.
func readEarly(conn *net.UDPConn, c Codec, audio chan<- []byte, done chan<- struct{}) {
	defer close(done)
	dec := g722.NewDecoder(64000, 0)
	buf := make([]byte, 2000)
	for {
		n, _, err := conn.ReadFromUDP(buf)
		if err != nil {
			return
		}
		p := rtpPayload(buf[:n], c.PT)
		if p == nil {
			continue
		}
		var pcm []int16
		if c.PT == 9 {
			pcm = make([]int16, len(p)*2)
			pcm = pcm[:dec.Decode(pcm, p)]
		} else {
			for _, b := range p {
				if c.PT == 0 {
					pcm = append(pcm, ulawDec(b))
				} else {
					pcm = append(pcm, alawDec(b))
				}
			}
		}
		out := make([]byte, len(pcm)*2)
		for i, s := range pcm {
			binary.LittleEndian.PutUint16(out[2*i:], uint16(s))
		}
		audio <- out
	}
}

// provisional handles 18x answers to our INVITE.
func provisional(c *Call, r *Msg) {
	code := r.Status()
	if !*ringback || *radio != "" || call != c || c.cancelled || code < 180 {
		return
	}
	var tone *cadence
	if code == 180 || progress.ringing {
		tone = &toneRing
	}
	if a, codec, err := readSDP(r.Body); err == nil {
		if progress.media == nil {
			playProgress(c.media, codec, tone)
			c.media.conn.WriteToUDP(silence(codec), a) // opens NAT for the early media
		}
	} else if code == 180 && progress.stop == nil {
		playProgress(nil, Codec{}, tone)
	}
}

// silence is one RTP packet of silence.
func silence(c Codec) []byte {
	p := make([]byte, 12+160)
	p[0], p[1] = 0x80, c.PT
	fill := map[byte]byte{0: 0xFF, 8: 0xD5, 9: 0xFA}[c.PT]
	for i := 12; i < len(p); i++ {
		p[i] = fill
	}
	return p
}

// failed plays the tone for a rejected outgoing call.
func failed(code int) {
	if !*ringback || *radio != "" || code == 487 || code == 401 || code == 407 {
		return
	}
	if code == 486 || code == 600 {
		playProgress(nil, Codec{}, &toneBusy)
	} else {
		playProgress(nil, Codec{}, &toneFail)
	}
}
