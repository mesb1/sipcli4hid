package main

// Telephone behaviour of the "2-in-1" handset: a Go port of CommThread.cpp from
// https://github.com/tomek-o/tSIP-plugin-PhoneGiantTelecomV2 with its default
// settings. See NOTICE.

import (
	"log"
	"strings"
	"time"
)

const ( // from the handset
	devDial     = 0xF8C3
	devAnswer   = 0xF8C4
	devC5       = 0xF8C5
	devHangup   = 0xF8C6
	devDTMF     = 0xF8C8
	devSelected = 0xF8E3
	devMenu     = 0xF8E6
)

const ( // to the handset
	pcCallerInfo   = 0xF8D1
	pcProceeding   = 0xF8D2
	pcConnected    = 0xF8D3
	pcCallEnd      = 0xF8D4
	pcRelease      = 0xF8D5
	pcStatus       = 0xF8D7
	pcAccepted     = 0xF8E1
	pcMenuReply    = 0xF8E7
	pcVersion      = 0xF8E8
	pcTime         = 0xF8EA
	pcConnectedOut = 0xF8EC // also makes the handset ring
)

type gtCallState int

const (
	gtIdle gtCallState = iota
	gtDialing
	gtRinging
	gtTalking
)

var gt struct {
	online           bool
	rx               gtRx
	state            gtCallState
	call             *Call // the call the handset follows
	id, nextID       byte
	pendingRelease   byte // ended with F8D4 only: F8D5 follows the handset's F8C6
	selected         string
	gotC5            bool
	since            time.Time
	statusAt, timeAt time.Time
}

func gtSend(op uint16, payload ...byte) {
	if !gt.online {
		return
	}
	if *gtLog {
		log.Printf("skype2in1: TX %04X % x", op, payload)
	}
	select {
	case gtOut <- gtReports(op, payload):
	default:
		log.Print("skype2in1: output queue is full")
	}
}

func gtSendStatus() {
	gt.statusAt = time.Now()
	gtSend(pcStatus, 0x10) // "PC available, online"
}

func gtSendTime() {
	t := time.Now()
	gt.timeAt = t
	gtSend(pcTime, byte(t.Year()-1900), byte(t.Month()), byte(t.Day()), byte(t.Hour()), byte(t.Minute()), byte(t.Second()))
}

func gtCallerInfo(id byte, kind byte, number, name string) {
	if name == "" {
		name = number
	}
	n := gtDisplay(name)
	if len(n) == 0 {
		n = []byte("Unknown Number")
	}
	gtSend(pcCallerInfo, append([]byte{id, kind, byte(len(n))}, n...)...)
}

// gtEnd ends the call on the handset when the PC or the remote side ended it.
func gtEnd(id byte) {
	gtSend(pcCallEnd, id)
	gt.pendingRelease = id
}

func gtIdleNow() { gt.state, gt.call = gtIdle, nil }

func gtNewID() byte {
	gt.nextID = gt.nextID%0x40 + 1
	return gt.nextID
}

// gtSync runs on every turn of the main loop and mirrors the call on the handset.
func gtSync() {
	if !*gtOn {
		return
	}
	gtHistory()
	if !gt.online {
		return
	}
	if gt.state != gtIdle && call != gt.call {
		gtEnd(gt.id)
		gtIdleNow()
	}
	if gt.state == gtIdle && call != nil {
		gt.id, gt.call, gt.pendingRelease, gt.since = gtNewID(), call, 0, time.Now()
		number, name := gtPeer(call)
		if !call.out {
			// 0x10 + F8EC: with 0x16 alone the handset does not ring
			gtCallerInfo(gt.id, 0x10, number, name)
			gtSend(pcConnectedOut, gt.id)
			gt.state = gtRinging
		} else { // started from the console or -call
			gtCallerInfo(gt.id, 0x10, number, name)
			gtSend(pcConnectedOut, gt.id)
			gt.state = gtTalking
		}
	}
	switch {
	case gt.state == gtRinging && call.up: // answered from the console or -auto-answer
		gtSend(pcConnected, gt.id)
		gt.state = gtTalking
	case gt.state == gtDialing && call.up && (gt.gotC5 || time.Since(gt.since) > 1500*time.Millisecond):
		gtSend(pcConnectedOut, gt.id)
		gt.state = gtTalking
	}
	if time.Since(gt.statusAt) > 2*time.Second {
		gtSendStatus()
	}
	if time.Since(gt.timeAt) > 5*time.Minute {
		gtSendTime()
	}
}

func gtGoodbye() {
	if gt.state != gtIdle {
		gtEnd(gt.id)
		gtIdleNow()
	}
	gtSend(pcStatus, 0x12) // bit 0x02: the application is exiting
}

func gtHandle(e gtEvent) {
	switch {
	case e.connected:
		gt.online, gt.rx, gt.selected, gt.pendingRelease = true, gtRx{}, "", 0
		gtIdleNow()
		gtSendStatus()
		gtSend(pcVersion)
		gtSendTime()
	case e.lost:
		gt.online = false
		gtIdleNow()
	default:
		if m := gt.rx.add(e.report); m != nil {
			if *gtLog {
				log.Printf("skype2in1: RX % x", m)
			}
			gtSync() // act on the up-to-date call state
			gtMessage(uint16(m[0])|uint16(m[1])<<8, m[4:])
			gtSync()
		}
	}
}

// gtField returns n bytes at off, or as many as there are.
func gtField(p []byte, off int, n byte) string {
	if off > len(p) {
		return ""
	}
	return string(p[off:min(len(p), off+int(n))])
}

// gtTarget checks a number received from the handset before it goes into a SIP URI.
func gtTarget(s string) string {
	for _, r := range s {
		if !(r >= '0' && r <= '9' || r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || strings.ContainsRune("+*#._-@:", r)) {
			return ""
		}
	}
	if strings.Contains(s, "@") && !strings.HasPrefix(s, "sip:") {
		s = "sip:" + s
	}
	return strings.ReplaceAll(s, "#", "%23")
}

func gtMessage(op uint16, p []byte) {
	switch op {
	case devDial: // [id][kind][n][digits]
		if len(p) < 3 {
			return
		}
		id, kind, number := p[0], p[1], gtField(p, 3, p[2])
		if number == "" {
			number = gt.selected
		}
		if number == "" && kind != 0x17 {
			number = gtLastDialed()
		}
		gt.selected = ""
		target := gtTarget(number)
		if gt.state != gtIdle || call != nil {
			log.Print("skype2in1: dial while a call is active, ignored")
			return
		}
		if kind == 0x17 || target == "" { // voicemail is not supported
			gtEnd(id)
			return
		}
		log.Print("skype2in1: dialling ", number)
		attempts = 0
		dial(target)
		if call == nil {
			gtEnd(id)
			return
		}
		gt.state, gt.call, gt.id, gt.gotC5, gt.since, gt.pendingRelease = gtDialing, call, id, false, time.Now(), 0
		gtSend(pcAccepted, id)
		gtSend(pcProceeding, id)
		_, name := gtPeer(call)
		gtCallerInfo(id, 0x10, number, name)
	case devSelected: // [type][n][m][number][name]
		if len(p) >= 3 && (p[0] == 0 || p[0] == 2) {
			gt.selected = gtField(p, 3, p[1])
		}
	case devC5:
		if gt.state == gtDialing && len(p) > 0 && p[0] == gt.id {
			gt.gotC5 = true
		}
	case devAnswer:
		if gt.state != gtRinging {
			return
		}
		answer()
		if call == gt.call && call != nil && call.up {
			gtSend(pcConnected, gt.id)
			gt.state = gtTalking
		} else {
			gtEnd(gt.id)
			gtIdleNow()
		}
	case devHangup:
		id := byte(0xF0) // all
		if len(p) > 0 {
			id = p[0]
		}
		if gt.state != gtIdle && (id == 0xF0 || id == gt.id) {
			released := gt.id
			gtIdleNow()
			hangup() // an unanswered incoming call gets 486 Busy Here
			gtSend(pcRelease, released)
			return
		}
		redialTo = "" // cancel a scheduled redial
		if id == 0xF0 {
			id = gt.pendingRelease
		}
		if id != 0 && id != 0xF0 {
			gtSend(pcRelease, id)
			if id == gt.pendingRelease {
				gt.pendingRelease = 0
			}
		}
	case devDTMF: // [id][n][digits]
		if len(p) >= 2 && gt.state != gtIdle {
			sendDTMF(gtField(p, 2, p[1]))
		}
	case devMenu:
		gtMenu(p)
	}
}
