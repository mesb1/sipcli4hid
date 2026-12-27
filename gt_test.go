package main

import (
	"bytes"
	"encoding/binary"
	"testing"
)

func gtSetup(t *testing.T) {
	setup(t, testDesc(t, 0x22, 0x02))
	*hidOn, *gtOn = false, true
	gtOut = make(chan [][]byte, 64)
	gtContacts, gtLogs, gtCurrent.call = nil, [3][]gtEntry{}, nil
	t.Cleanup(func() { *gtOn, gt.online = false, false })
	gtHandle(gtEvent{connected: true})
	sent()
}

// sent reassembles everything queued for the handset.
func sent() (ops []uint16, payloads [][]byte) {
	for len(gtOut) > 0 {
		var m []byte
		for _, r := range <-gtOut {
			m = append(m, r[1:]...)
		}
		ops = append(ops, binary.LittleEndian.Uint16(m))
		payloads = append(payloads, m[4:binary.LittleEndian.Uint16(m[2:])])
	}
	return ops, payloads
}

func fromHandset(op uint16, p ...byte) {
	for _, r := range gtReports(op, p) {
		gtHandle(gtEvent{report: r[1:]})
	}
}

func expect(t *testing.T, want ...uint16) [][]byte {
	t.Helper()
	ops, p := sent()
	var got []uint16
	for _, o := range ops {
		if o != pcStatus && o != pcTime {
			got = append(got, o)
		}
	}
	if len(got) != len(want) {
		t.Fatalf("sent %04X, want %04X", got, want)
	}
	for i := range got {
		if got[i] != want[i] {
			t.Fatalf("sent %04X, want %04X", got, want)
		}
	}
	return p
}

func TestIncomingEndedRemotely(t *testing.T) {
	gtSetup(t)
	incoming()
	gtSync()
	expect(t, pcCallerInfo, pcConnectedOut)
	call = nil
	gtSync()
	expect(t, pcCallEnd)
	fromHandset(devHangup, gt.id)
	expect(t, pcRelease)
	if len(gtLogs[logMissed]) != 1 {
		t.Fatal("missed call not logged")
	}
}

func TestRejectOnHandset(t *testing.T) {
	gtSetup(t)
	incoming()
	gtSync()
	sent()
	fromHandset(devHangup, 0xF0)
	if call != nil {
		t.Fatal("call not rejected")
	}
	expect(t, pcRelease)
}

func TestDialFromHandset(t *testing.T) {
	gtSetup(t)
	user0, domain0, ports0 := *user, *domain, [2]int{rtpLo, rtpHi}
	*user, *domain, rtpLo, rtpHi = "1", "127.0.0.1", 20000, 20100
	enabled = []Codec{codecs["pcma"]}
	t.Cleanup(func() { *user, *domain, rtpLo, rtpHi = user0, domain0, ports0[0], ports0[1] })
	fromHandset(devDial, 7, 0, 3, '1', '0', '2')
	if call == nil || call.target != "sip:102@127.0.0.1" {
		t.Fatal("not dialled")
	}
	expect(t, pcAccepted, pcProceeding, pcCallerInfo)
	fromHandset(devC5, 7)
	call.up = true
	gtSync()
	expect(t, pcConnectedOut)
	fromHandset(devHangup, 7)
	if call != nil {
		t.Fatal("not hung up")
	}
	expect(t, pcRelease)
	gtSync()
	if gtLastDialed() != "102" {
		t.Fatal("redial number: ", gtLastDialed())
	}
}

func TestContactsPage(t *testing.T) {
	gtSetup(t)
	for _, n := range []string{"a", "b", "c", "d", "Иван"} {
		gtContacts = append(gtContacts, gtContact{"100", n})
	}
	fromHandset(devMenu, 0x20, 5, 0, 0, 3, 0, 10)
	p := expect(t, pcMenuReply)[0]
	// [0x20][len][sub+1][0][filter][total LE16][n][records]
	if int(p[1]) != len(p)-2 || p[2] != 1 || p[5] != 5 || p[7] != 2 || len(p) != 8+2*51 {
		t.Fatalf("% x", p)
	}
	if !bytes.HasPrefix(p[8+51+33:], []byte("Ivan\x00")) {
		t.Fatalf("% x", p)
	}
}

func TestNames(t *testing.T) {
	old := *gtNames
	defer func() { *gtNames = old }()
	*gtNames = "cp1251"
	if got := gtDisplay("Ая"); !bytes.Equal(got, []byte{0xC0, 0xFF}) {
		t.Fatalf("% x", got)
	}
	*gtNames = "ascii"
	if got := string(gtDisplay("Łódź Жанна")); got != "Lodz Zhanna" {
		t.Fatal(got)
	}
	if len(gtDisplay("Щщщщщщщщ")) > 17 {
		t.Fatal("too long")
	}
}

func TestTarget(t *testing.T) {
	if gtTarget("12#") != "12%23" || gtTarget("1\r\nVia: x") != "" {
		t.Fatal("bad target check")
	}
}

func TestDTMF(t *testing.T) {
	if dtmfType("m=audio 1 RTP/AVP 8 96\r\na=rtpmap:96 telephone-event/8000\r\n") != 96 {
		t.Fatal("payload type")
	}
	var g dtmfGen
	q := make(chan byte, 1)
	q <- 5
	var last []byte
	for i := 0; i < 8; i++ {
		last = g.apply(make([]byte, 172), q, 101, uint32(1000+160*i))
		if len(last) != 16 || binary.BigEndian.Uint32(last[4:]) != 1000 || last[12] != 5 {
			t.Fatalf("packet %d: % x", i, last)
		}
	}
	if last[13]&0x80 == 0 || binary.BigEndian.Uint16(last[14:]) != 960 {
		t.Fatalf("% x", last)
	}
	if len(g.apply(make([]byte, 172), q, 101, 0)) != 172 {
		t.Fatal("audio must resume")
	}
}

func TestDTMFTypeWithChannels(t *testing.T) {
	if dtmfType("a=rtpmap:101 telephone-event/8000/1\r\n") != 101 || dtmfType("a=rtpmap:101 telephone-event/16000\r\n") != 0 {
		t.Fatal("payload type")
	}
}
