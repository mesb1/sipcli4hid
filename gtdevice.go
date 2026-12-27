package main

// Giant Telecom USB DECT "Skype" phones (-skype2in1): hidraw access and framing.
// A message is [opcode LE16][total length LE16][payload], split into 16-byte reports.

import (
	"encoding/binary"
	"flag"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"time"
)

var (
	gtOn    = flag.Bool("skype2in1", false, `use a Giant Telecom "2-in-1" Skype phone (USB 0fd1:0004)`)
	gtDev   = flag.String("skype2in1-device", "", "with -skype2in1: /dev/hidrawN (default: find by USB ID)")
	gtNames = flag.String("skype2in1-names", "ascii", "with -skype2in1: names on the handset: ascii, utf8 or cp1251")
	gtBook  = flag.String("contacts", "", "with -skype2in1: phonebook file, one number;name per line")
	gtLog   = flag.Bool("skype2in1-debug", false, "with -skype2in1: log protocol messages")
)

const (
	gtPacket = 16
	gtMaxMsg = 200
)

// gtEvent is sent to the main loop.
type gtEvent struct {
	connected, lost bool
	report          []byte
}

var (
	gtEvents chan gtEvent
	gtOut    chan [][]byte // one item = all reports of a message
	gtStop   chan struct{}
	gtDone   chan struct{}
)

// gtReports splits a message into reports, each with the report ID byte 0.
func gtReports(op uint16, payload []byte) [][]byte {
	msg := make([]byte, 4, 4+len(payload))
	binary.LittleEndian.PutUint16(msg, op)
	binary.LittleEndian.PutUint16(msg[2:], uint16(4+len(payload)))
	msg = append(msg, payload...)
	var res [][]byte
	for off := 0; off < len(msg); off += gtPacket {
		r := make([]byte, 1+gtPacket)
		copy(r[1:], msg[off:])
		res = append(res, r)
	}
	return res
}

// gtRx reassembles incoming reports.
type gtRx struct {
	buf  []byte
	want int
	at   time.Time
}

func (x *gtRx) add(r []byte) []byte {
	if x.want > 0 && time.Since(x.at) > time.Second {
		x.want = 0 // the rest of the message was lost
	}
	if x.want == 0 {
		if len(r) < 4 || r[1] != 0xF8 {
			return nil
		}
		n := int(binary.LittleEndian.Uint16(r[2:]))
		if n < 4 || n > gtMaxMsg {
			return nil
		}
		x.want, x.buf = n, nil
	}
	x.at = time.Now()
	x.buf = append(x.buf, r[:min(len(r), x.want-len(x.buf), gtPacket)]...)
	if len(x.buf) < x.want {
		return nil
	}
	x.want = 0
	return x.buf
}

// gtFind picks the hidraw node of the phone that carries the 16-byte reports.
func gtFind(sysfs string) (string, error) {
	names, _ := filepath.Glob(filepath.Join(sysfs, "hidraw*"))
	for _, dir := range names {
		if !hidMatch(filepath.Join(dir, "device", "uevent"), "0fd1:0004") {
			continue
		}
		raw, err := os.ReadFile(filepath.Join(dir, "device", "report_descriptor"))
		if err != nil {
			continue
		}
		if d, err := parseDescriptor(raw); err == nil && d.inBytes[0] >= gtPacket && d.outBytes[0] >= gtPacket {
			return "/dev/" + filepath.Base(dir), nil
		}
	}
	return "", fmt.Errorf("no 0fd1:0004 phone found")
}

func gtStart() {
	if n := strings.ToLower(*gtNames); n != "ascii" && n != "utf8" && n != "cp1251" {
		log.Fatal("-skype2in1-names must be ascii, utf8 or cp1251")
	}
	if *gtBook != "" {
		if err := gtLoadContacts(*gtBook); err != nil {
			log.Fatal(err)
		}
	}
	gtEvents = make(chan gtEvent, 64)
	gtOut = make(chan [][]byte, 64)
	gtStop, gtDone = make(chan struct{}), make(chan struct{})
	go gtRun()
}

// gtClose tells the handset that the PC is going away.
func gtClose() {
	if gtStop == nil {
		return
	}
	gtGoodbye()
	close(gtStop)
	select {
	case <-gtDone:
	case <-time.After(2 * time.Second):
	}
}

func gtRun() {
	defer close(gtDone)
	lastErr := ""
	for {
		path := *gtDev
		var err error
		if path == "" {
			path, err = gtFind(hidSysfs)
		}
		var f *os.File
		if err == nil {
			f, err = os.OpenFile(path, os.O_RDWR|syscall.O_NONBLOCK, 0)
		}
		if err == nil {
			log.Print("skype2in1: connected ", path)
			lastErr = ""
			gtSession(f)
			log.Print("skype2in1: disconnected")
		} else if err.Error() != lastErr {
			lastErr = err.Error()
			log.Print("skype2in1: ", err, " (will keep trying)")
		}
		select {
		case <-gtStop:
			return
		case <-time.After(3 * time.Second):
		}
	}
}

func gtPost(e gtEvent) {
	select {
	case gtEvents <- e:
	case <-gtStop:
	}
}

func gtSession(f *os.File) {
	defer f.Close()
	for len(gtOut) > 0 { // messages for a previous connection
		<-gtOut
	}
	gtPost(gtEvent{connected: true})
	defer gtPost(gtEvent{lost: true})
	failed := make(chan struct{})
	go func() {
		defer close(failed)
		buf := make([]byte, 64)
		for {
			n, err := f.Read(buf)
			if err != nil {
				return
			}
			gtPost(gtEvent{report: append([]byte{}, buf[:n]...)})
		}
	}()
	write := func(reports [][]byte) bool {
		for _, r := range reports {
			if _, err := f.Write(r); err != nil {
				log.Print("skype2in1: write: ", err)
				return false
			}
		}
		return true
	}
	for {
		select {
		case m := <-gtOut:
			if !write(m) {
				return
			}
		case <-failed:
			return
		case <-gtStop:
			for len(gtOut) > 0 && write(<-gtOut) {
			}
			return
		}
	}
}
