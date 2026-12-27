package main

// HID device discovery and I/O through Linux hidraw (-hid).

import (
	"flag"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"
)

var (
	hidOn  = flag.Bool("hid", false, "use the buttons and LEDs of a HID telephony headset (/dev/hidraw*)")
	hidDev = flag.String("hid-device", "", "with -hid: /dev/hidrawN or VID:PID in hex (default: first telephony device)")
	hidLog = flag.Bool("hid-debug", false, "with -hid: log raw HID reports")
)

type hidLEDs struct{ online, ring, offHook, mute bool }

// hidEvent is sent to the main loop: a newly opened device or an input report.
type hidEvent struct {
	desc   *hidDesc // non-nil: device connected
	report []byte
}

var (
	hidEvents chan hidEvent
	hidWant   chan hidLEDs // latest LED state for the I/O goroutine
	hidStop   chan struct{}
	hidDone   chan struct{}
)

const hidSysfs = "/sys/class/hidraw"

// hidFind returns the device node and descriptor selected by want.
func hidFind(sysfs, want string) (string, *hidDesc, error) {
	names, _ := filepath.Glob(filepath.Join(sysfs, "hidraw*"))
	for _, dir := range names {
		dev := "/dev/" + filepath.Base(dir)
		if strings.HasPrefix(want, "/") {
			if real, err := filepath.EvalSymlinks(want); err != nil || real != dev {
				continue
			}
		} else if want != "" && !hidMatch(filepath.Join(dir, "device", "uevent"), want) {
			continue
		}
		raw, err := os.ReadFile(filepath.Join(dir, "device", "report_descriptor"))
		if err != nil {
			continue
		}
		if d, err := parseDescriptor(raw); err == nil && d.telephony {
			return dev, d, nil
		}
	}
	return "", nil, fmt.Errorf("no HID telephony device found")
}

// hidMatch compares VID:PID with the HID_ID=bus:vendor:product line of uevent.
func hidMatch(uevent, want string) bool {
	data, err := os.ReadFile(uevent)
	if err != nil {
		return false
	}
	v, p, ok := strings.Cut(want, ":")
	wv, err1 := strconv.ParseUint(v, 16, 16)
	wp, err2 := strconv.ParseUint(p, 16, 16)
	if !ok || err1 != nil || err2 != nil {
		return false
	}
	for _, l := range strings.Split(string(data), "\n") {
		if id, found := strings.CutPrefix(l, "HID_ID="); found {
			f := strings.Split(id, ":")
			if len(f) != 3 {
				return false
			}
			gv, _ := strconv.ParseUint(f[1], 16, 32)
			gp, _ := strconv.ParseUint(f[2], 16, 32)
			return gv == wv && gp == wp
		}
	}
	return false
}

func hidStart() {
	if *hidDev != "" && !strings.HasPrefix(*hidDev, "/") {
		v, p, ok := strings.Cut(*hidDev, ":")
		_, err1 := strconv.ParseUint(v, 16, 16)
		_, err2 := strconv.ParseUint(p, 16, 16)
		if !ok || err1 != nil || err2 != nil {
			log.Fatal("invalid -hid-device, expected /dev/hidrawN or VID:PID")
		}
	}
	hidEvents = make(chan hidEvent, 32)
	hidWant = make(chan hidLEDs, 1)
	hidStop, hidDone = make(chan struct{}), make(chan struct{})
	go hidRun()
}

// hidClose switches the LEDs off and closes the device.
func hidClose() {
	if hidStop == nil {
		return
	}
	close(hidStop)
	select {
	case <-hidDone:
	case <-time.After(2 * time.Second):
	}
}

// hidSet replaces the pending LED state without blocking the SIP loop.
func hidSet(l hidLEDs) {
	select {
	case <-hidWant:
	default:
	}
	select {
	case hidWant <- l:
	default:
	}
}

// hidRun owns the device: (re)connects, forwards input reports, writes LEDs.
func hidRun() {
	defer close(hidDone)
	var leds hidLEDs
	lastErr := ""
	for {
		path, desc, err := hidFind(hidSysfs, *hidDev)
		var f *os.File
		if err == nil {
			// O_NONBLOCK lets Close interrupt a pending Read.
			f, err = os.OpenFile(path, os.O_RDWR|syscall.O_NONBLOCK, 0)
		}
		if err == nil {
			log.Print("hid: connected ", path)
			lastErr = ""
			hidSession(f, desc, &leds)
			log.Print("hid: disconnected")
		} else if err.Error() != lastErr {
			lastErr = err.Error()
			log.Print("hid: ", err, " (will keep trying)")
		}
		retry := time.After(3 * time.Second)
		for waiting := true; waiting; {
			select {
			case leds = <-hidWant:
			case <-hidStop:
				return
			case <-retry:
				waiting = false
			}
		}
	}
}

// hidSession runs until the device fails or hidStop is closed.
func hidSession(f *os.File, desc *hidDesc, leds *hidLEDs) {
	defer f.Close()
	write := func(l hidLEDs) bool {
		for _, r := range desc.encode(map[uint32]bool{usageLEDOnline: l.online, usageLEDRing: l.ring,
			usageLEDOffHook: l.offHook, usageLEDMute: l.mute}) {
			if *hidLog {
				log.Printf("hid: write % x", r)
			}
			if _, err := f.Write(r); err != nil {
				log.Print("hid: write: ", err)
				return false
			}
		}
		return true
	}
	select {
	case hidEvents <- hidEvent{desc: desc}:
	case <-hidStop:
		return
	}
	if !write(*leds) {
		return
	}
	failed := make(chan struct{})
	go func() {
		defer close(failed)
		buf := make([]byte, 4096)
		for {
			n, err := f.Read(buf)
			if err != nil {
				return
			}
			select {
			case hidEvents <- hidEvent{report: append([]byte{}, buf[:n]...)}:
			case <-hidStop:
				return
			}
		}
	}()
	for {
		select {
		case *leds = <-hidWant:
			if !write(*leds) {
				return
			}
		case <-failed:
			return
		case <-hidStop:
			write(hidLEDs{})
			return
		}
	}
}
