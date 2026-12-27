package main

// Telephone behaviour of a HID headset: a Go port of the logic in
// tSIP-plugin-HidPhone (HidReportHandler.cpp, ControlQueue.cpp),
// Copyright (C) Tomasz Ostrowski, https://github.com/tomek-o/tSIP-plugin-HidPhone
// See NOTICE.

import (
	"log"
	"time"
)

// Some headsets (Jabra Evolve 65) echo "off hook" back when the host sets the
// off-hook LED; toggle presses are ignored for this long after that.
const hidEchoGuard = 1500 * time.Millisecond

var hidState struct {
	desc       *hidDesc
	hook, mute bool // last values reported by the device
	reject     bool // one "on hook while ringing" report has been seen
	ignore     time.Time
	leds       hidLEDs // last state sent to the device
}

func ringing() bool { return call != nil && !call.out && call.ok == nil }

// hidSync mirrors the phone state on the LEDs.
func hidSync() {
	if !*hidOn {
		return
	}
	l := hidLEDs{
		online:  *reg && registered,
		ring:    ringing(),
		offHook: call != nil && !ringing(),
		mute:    muted.Load(),
	}
	if l == hidState.leds {
		return
	}
	if l.offHook && !hidState.leds.offHook {
		hidState.ignore = time.Now().Add(hidEchoGuard)
	}
	hidState.leds = l
	hidSet(l)
}

func setMute(on bool) {
	if call == nil {
		log.Print("no call to mute")
		return
	}
	if muted.Swap(on) != on {
		log.Print("microphone muted: ", on)
	}
}

func hidHandle(e hidEvent) {
	s := &hidState
	if e.desc != nil {
		s.desc, s.hook, s.mute, s.reject = e.desc, false, false, false
		return
	}
	if s.desc == nil {
		return
	}
	if *hidLog {
		log.Printf("hid: read % x", e.report)
	}
	hidSync() // compare with the up-to-date host state
	v := s.desc.decode(e.report)
	if hook, ok := v[usageHook]; ok {
		hidHook(hook)
	}
	if mute, ok := v[usageMute]; ok {
		if mute != s.mute && call != nil {
			if !s.desc.relative(usageMute) {
				setMute(mute)
			} else if mute {
				setMute(!muted.Load())
			}
		}
		s.mute = mute
	}
	hidSync()
}

func hidHook(hook bool) {
	s := &hidState
	relative := s.desc.relative(usageHook)
	if hook != s.hook {
		// For an absolute switch, act only if it agreed with the phone state:
		// otherwise it is just catching up with a change made by the host.
		inSync := s.hook == s.leds.offHook
		s.hook, s.reject = hook, false
		switch {
		case relative && hook && time.Now().After(s.ignore): // toggle button
			if ringing() {
				answer()
			} else if call != nil {
				hangup()
			}
		case !relative && hook && inSync:
			if ringing() {
				answer()
			}
		case !relative && !hook && inSync:
			if call != nil {
				hangup()
			}
		}
		return
	}
	// Rejecting an incoming call: "on hook" while ringing. Two reports are
	// required because of the Gigaset ION, whose first one on answering is empty.
	if !hook && ringing() {
		if s.reject {
			s.reject = false
			hangup()
		} else {
			s.reject = true
		}
	} else {
		s.reject = false
	}
}
