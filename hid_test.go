package main

import (
	"bytes"
	"net"
	"testing"
	"time"
)

// A headset: report 1 = consumer keys, report 2 = telephony buttons and LEDs.
func testDesc(t *testing.T, hookFlags, muteFlags byte) *hidDesc {
	d, err := parseDescriptor([]byte{
		0x05, 0x0C, 0x09, 0x01, 0xA1, 0x01, 0x85, 0x01, 0x15, 0x00, 0x25, 0x01,
		0x09, 0xE9, 0x09, 0xEA, 0x75, 0x01, 0x95, 0x02, 0x81, 0x02, 0x95, 0x06, 0x81, 0x01, 0xC0,
		0x05, 0x0B, 0x09, 0x05, 0xA1, 0x01, 0x85, 0x02, 0x15, 0x00, 0x25, 0x01, 0x75, 0x01, 0x95, 0x01,
		0x09, 0x20, 0x81, hookFlags, 0x09, 0x2F, 0x81, muteFlags, 0x95, 0x06, 0x81, 0x01,
		0x05, 0x08, 0x09, 0x17, 0x09, 0x09, 0x09, 0x18, 0x09, 0x2A, 0x95, 0x04, 0x91, 0x02,
		0x95, 0x04, 0x91, 0x01, 0xC0,
	})
	if err != nil {
		t.Fatal(err)
	}
	return d
}

func TestDescriptor(t *testing.T) {
	d := testDesc(t, 0x22, 0x06)
	if !d.telephony || !d.numbered || d.relative(usageHook) || !d.relative(usageMute) {
		t.Fatalf("%+v", d)
	}
	v := d.decode([]byte{2, 1})
	if !v[usageHook] || v[usageMute] {
		t.Fatal(v)
	}
	if _, ok := d.decode([]byte{1, 1})[usageHook]; ok {
		t.Fatal("another report must not change the hook switch")
	}
	out := d.encode(map[uint32]bool{usageLEDOffHook: true, usageLEDMute: true})
	if len(out) != 1 || !bytes.Equal(out[0], []byte{2, 3}) {
		t.Fatal(out)
	}
}

func TestTruncatedDescriptor(t *testing.T) {
	if _, err := parseDescriptor([]byte{0x05}); err == nil {
		t.Fatal("expected an error")
	}
}

func setup(t *testing.T, d *hidDesc) {
	c, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { c.Close(); call = nil; muted.Store(false); *hidOn = false })
	conn, srvAddr = c, c.LocalAddr().(*net.UDPAddr)
	contactAddr = srvAddr.String()
	*hidOn, hidWant, call = true, make(chan hidLEDs, 1), nil
	hidState.leds, hidState.ignore = hidLEDs{}, time.Time{}
	hidHandle(hidEvent{desc: d})
}

func incoming() {
	call = &Call{id: "x", local: "<sip:a@b>;tag=1", remote: "<sip:c@d>", target: "sip:c@d",
		invite: &Msg{Start: "INVITE sip:a@b SIP/2.0", H: map[string][]string{}}}
	hidSync()
}

func press(b byte) { hidHandle(hidEvent{report: []byte{2, b}}) }

// answered imitates a successful answer() without starting audio.
func answered() { call.ok, call.up = []byte{}, true; hidSync() }

func TestAbsoluteHook(t *testing.T) {
	setup(t, testDesc(t, 0x22, 0x02))
	incoming()
	if !hidState.leds.ring || hidState.leds.offHook {
		t.Fatal(hidState.leds)
	}
	press(0) // first on-hook report while ringing: not yet a reject
	if call == nil {
		t.Fatal("rejected too early")
	}
	press(0)
	if call != nil {
		t.Fatal("not rejected")
	}

	incoming()
	answered()
	press(1) // handset lifted after answering from the console
	press(2) // on hook, mute on
	if call != nil {
		t.Fatal("not hung up")
	}

	incoming()
	answered()
	press(1)
	press(3)
	if !muted.Load() || !hidState.leds.mute {
		t.Fatal("not muted")
	}
	press(1)
	if muted.Load() {
		t.Fatal("still muted")
	}
	call = nil // the remote side hangs up, then the headset follows
	hidSync()
	incoming()
	press(0)
	if call == nil {
		t.Fatal("late on-hook report must not reject a new call at once")
	}
}

func TestToggleButtons(t *testing.T) {
	setup(t, testDesc(t, 0x06, 0x06))
	incoming()
	answered()
	press(1) // echo of the off-hook LED
	press(0)
	if call == nil {
		t.Fatal("echo not ignored")
	}
	press(2)
	press(0)
	if !muted.Load() {
		t.Fatal("not muted")
	}
	press(2)
	press(0)
	if muted.Load() {
		t.Fatal("still muted")
	}
	hidState.ignore = time.Time{}
	press(1)
	if call != nil {
		t.Fatal("not hung up")
	}
}
