package main

// What happens on an incoming call: blacklist, ringtone on the computer,
// external program, automatic hang-up after -auto-answer.

import (
	"encoding/binary"
	"errors"
	"flag"
	"fmt"
	"log"
	"math"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"time"
)

var (
	ringOn        = flag.Bool("ring", false, "play a ringtone on the computer for incoming calls")
	ringFile      = flag.String("ring-file", "", "own ringtone, any format ffmpeg reads (implies -ring unless -ring-for is set)")
	ringFor       = flag.String("ring-for", "", "ring for these numbers: num[=file],... or @listfile")
	ringDevice    = flag.String("ring-device", "", "PulseAudio sink for the ringtone (default: system default)")
	onCall        = flag.String("on-call", "", "program to run on an incoming call (arguments: number, name)")
	onCallFor     = flag.String("on-call-for", "", "program per number: num=program,... or @listfile")
	blackFlag     = flag.String("blacklist", "", "decline calls from these numbers: num,... or @listfile")
	answerForFlag = flag.String("auto-answer-duration", "", "with -auto-answer: hang up after 30, 10s, 20m, 30h")

	ringRules, runRules map[string]string // number -> file or program ("" = default)
	blacklist           map[string]string
	answerFor           time.Duration
)

// normNumber drops the punctuation people put into phone numbers.
func normNumber(s string) string {
	return strings.NewReplacer(" ", "", "-", "", "(", "", ")", "").Replace(s)
}

// parseRules reads "num[=value],..." or "@file" with one entry per line.
func parseRules(s string) (map[string]string, error) {
	var items []string
	if path, ok := strings.CutPrefix(s, "@"); ok {
		data, err := os.ReadFile(path)
		if err != nil {
			return nil, err
		}
		items = strings.Split(strings.TrimPrefix(string(data), "\ufeff"), "\n")
	} else if s != "" {
		items = strings.Split(s, ",")
	}
	res := map[string]string{}
	for _, item := range items {
		item = strings.TrimSpace(item)
		if item == "" || strings.HasPrefix(item, "//") || strings.HasPrefix(item, "# ") {
			continue
		}
		number, value, _ := strings.Cut(item, "=")
		if number = normNumber(number); number == "" {
			return nil, fmt.Errorf("empty number in %q", item)
		}
		res[number] = strings.TrimSpace(value)
	}
	return res, nil
}

// setupIncoming checks the options at start, not at the first call.
func setupIncoming() error {
	var err error
	if ringRules, err = parseRules(*ringFor); err != nil {
		return fmt.Errorf("-ring-for: %w", err)
	}
	if runRules, err = parseRules(*onCallFor); err != nil {
		return fmt.Errorf("-on-call-for: %w", err)
	}
	if blacklist, err = parseRules(*blackFlag); err != nil {
		return fmt.Errorf("-blacklist: %w", err)
	}
	files := []string{*ringFile}
	for _, f := range ringRules {
		files = append(files, f)
	}
	for _, f := range files {
		if f == "" {
			continue
		}
		if st, err := os.Stat(f); err != nil || st.IsDir() {
			return fmt.Errorf("ringtone file %q not found", f)
		}
		if _, err := exec.LookPath("ffmpeg"); err != nil {
			return errors.New("own ringtones need ffmpeg")
		}
	}
	programs := []string{*onCall}
	for number, p := range runRules {
		if p == "" {
			return fmt.Errorf("-on-call-for: no program for %s", number)
		}
		programs = append(programs, p)
	}
	for _, p := range programs {
		if p != "" {
			if _, err := exec.LookPath(p); err != nil {
				return fmt.Errorf("cannot run %q: %w", p, err)
			}
		}
	}
	if answerFor, err = parseLimit(*answerForFlag); err != nil {
		return errors.New("invalid -auto-answer-duration, expected for example 30, 10s, 20m or 30h")
	}
	if answerFor > 0 && !*autoAns {
		return errors.New("-auto-answer-duration needs -auto-answer")
	}
	return nil
}

// ringChoice tells whether to ring for this number, and with which file.
func ringChoice(number string) (string, bool) {
	file, listed := ringRules[normNumber(number)]
	all := *ringOn || *ringFile != "" && len(ringRules) == 0
	if !listed && !all {
		return "", false
	}
	if file == "" {
		file = *ringFile // "" = built-in
	}
	return file, true
}

func programFor(number string) string {
	if p, ok := runRules[normNumber(number)]; ok {
		return p
	}
	return *onCall
}

// blocked declines a blacklisted caller before anything else notices the call.
func blocked(m *Msg) bool {
	number, _ := gtPeer(&Call{remote: m.Get("from")})
	if _, ok := blacklist[normNumber(number)]; !ok {
		return false
	}
	log.Printf("call from blacklisted number %s declined", number)
	reply(m, 603, "Decline", token(), "")
	return true
}

// runProgram starts the program for this caller. No shell is involved: the
// number and name come from the network.
func runProgram(c *Call) {
	number, name := gtPeer(c)
	p := programFor(number)
	if p == "" {
		return
	}
	cmd := exec.Command(p, number, name)
	cmd.Env = append(os.Environ(), "SIP_NUMBER="+number, "SIP_NAME="+name)
	cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
	if err := cmd.Start(); err != nil {
		log.Print("on-call: ", err)
		return
	}
	go func() {
		if err := cmd.Wait(); err != nil {
			log.Print("on-call: ", p, ": ", err)
		}
	}()
}

var bell struct {
	call  *Call // the ringing call already handled
	procs []*exec.Cmd
}

// ringSync starts and stops the ringtone to follow the call state.
func ringSync() {
	if !ringing() {
		ringStop()
		bell.call = nil
		return
	}
	if bell.call == call {
		return
	}
	ringStop()
	bell.call = call
	number, _ := gtPeer(call)
	if file, ok := ringChoice(number); ok {
		if err := ringStart(file); err != nil {
			log.Print("ring: ", err)
			ringStop()
		}
	}
}

func ringStart(file string) error {
	rate := 8000
	if file != "" {
		rate = 44100
	}
	a := []string{"--raw", "--format=s16le", "--channels=1", "--latency-msec=100", "--rate=" + strconv.Itoa(rate)}
	if *ringDevice != "" {
		a = append(a, "--device="+*ringDevice)
	}
	play := exec.Command("pacat", a...)
	if file == "" {
		w, err := play.StdinPipe()
		if err != nil {
			return err
		}
		if err := play.Start(); err != nil {
			return err
		}
		bell.procs = []*exec.Cmd{play}
		go func() { // ends when pacat is killed
			for tone := builtinRing(rate); ; {
				if _, err := w.Write(tone); err != nil {
					return
				}
			}
		}()
		return nil
	}
	src := exec.Command("ffmpeg", "-nostdin", "-loglevel", "error", "-stream_loop", "-1", "-i", "file:"+file,
		"-vn", "-f", "s16le", "-ac", "1", "-ar", strconv.Itoa(rate), "-")
	src.Stderr = os.Stderr
	out, err := src.StdoutPipe()
	if err != nil {
		return err
	}
	play.Stdin = out
	if err := src.Start(); err != nil {
		return err
	}
	bell.procs = []*exec.Cmd{src}
	if err := play.Start(); err != nil {
		return err
	}
	bell.procs = []*exec.Cmd{play, src}
	return nil
}

func ringStop() {
	for _, p := range bell.procs {
		p.Process.Kill()
	}
	for _, p := range bell.procs {
		p.Wait()
	}
	bell.procs = nil
}

// builtinRing is one period of the default ringtone: two short warbles, then a pause.
func builtinRing(rate int) []byte {
	out := make([]byte, 2*rate*3) // 3 s
	for i := 0; i < len(out)/2; i++ {
		t := float64(i) / float64(rate)
		if !(t < 0.4 || t >= 0.6 && t < 1.0) {
			continue
		}
		f := 800.0
		if int(t*20)%2 == 1 {
			f = 1000
		}
		binary.LittleEndian.PutUint16(out[2*i:], uint16(int16(8000*math.Sin(2*math.Pi*f*t))))
	}
	return out
}
