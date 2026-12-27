package main

// Phonebook, call log and name encoding for the "2-in-1" handset.

import (
	"bufio"
	"os"
	"slices"
	"strings"
	"time"
	"unicode"
)

const (
	gtNameLen   = 17
	gtNumberLen = 33
	gtSkypeOut  = 7 // contact status of a regular phone number
	logMissed   = 0
	logAnswered = 1
	logDialed   = 2
)

type gtContact struct{ number, name string }

type gtEntry struct {
	gtContact
	at       time.Time
	duration time.Duration
}

var (
	gtContacts []gtContact  // sorted by name
	gtLogs     [3][]gtEntry // newest first; kept until exit
	gtCurrent  struct {
		call   *Call
		start  time.Time
		upAt   time.Time
		record gtContact
	}
)

func gtLoadContacts(path string) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	gtContacts = nil
	s := bufio.NewScanner(f)
	for s.Scan() {
		line := strings.TrimSpace(strings.TrimPrefix(s.Text(), "\ufeff"))
		number, name, ok := strings.Cut(line, ";")
		number, name = strings.TrimSpace(number), strings.TrimSpace(name)
		if !ok || number == "" || strings.HasPrefix(line, "//") {
			continue
		}
		if name == "" {
			name = number
		}
		gtContacts = append(gtContacts, gtContact{number, name})
	}
	slices.SortStableFunc(gtContacts, func(a, b gtContact) int {
		return strings.Compare(strings.ToLower(a.name), strings.ToLower(b.name))
	})
	return s.Err()
}

// gtPeer returns the other party's number and name: phonebook, else SIP display name.
func gtPeer(c *Call) (number, name string) {
	number = c.target
	if !c.out {
		number = uri(c.remote)
		if i := strings.IndexByte(c.remote, '<'); i > 0 {
			name = clean(strings.Trim(strings.TrimSpace(c.remote[:i]), `"`))
		}
	}
	number = strings.TrimPrefix(number, "sip:")
	number, _, _ = strings.Cut(number, "@")
	number, _, _ = strings.Cut(number, ";")
	number = strings.ReplaceAll(clean(number), "%23", "#")
	for _, x := range gtContacts {
		if x.number == number {
			return number, x.name
		}
	}
	return number, name
}

// gtHistory records finished calls.
func gtHistory() {
	h := &gtCurrent
	if h.call != nil && h.call != call {
		e := gtEntry{gtContact: h.record, at: h.start}
		kind := logMissed
		if !h.upAt.IsZero() {
			kind, e.duration = logAnswered, time.Since(h.upAt)
		}
		if h.call.out {
			kind = logDialed
		}
		gtLogs[kind] = append([]gtEntry{e}, gtLogs[kind][:min(len(gtLogs[kind]), 199)]...)
		h.call = nil
	}
	if call == nil {
		return
	}
	if h.call == nil {
		h.call, h.start, h.upAt = call, time.Now(), time.Time{}
		h.record.number, h.record.name = gtPeer(call)
	}
	if call.up && h.upAt.IsZero() {
		h.upAt = time.Now()
	}
}

func gtLastDialed() string {
	if len(gtLogs[logDialed]) > 0 {
		return gtLogs[logDialed][0].number
	}
	return ""
}

// gtRecord is the 51-byte contact record.
func gtRecord(c gtContact) []byte {
	r := make([]byte, gtNumberLen+gtNameLen+1)
	copy(r[:gtNumberLen-1], c.number)
	name := c.name
	if name == "" {
		name = c.number
	}
	copy(r[gtNumberLen:gtNumberLen+gtNameLen], gtDisplay(name))
	r[gtNumberLen+gtNameLen] = gtSkypeOut
	return r
}

func gtMenuReply(sub byte, data []byte) {
	gtSend(pcMenuReply, append([]byte{0x20, byte(2 + len(data)), sub + 1, 0}, data...)...)
}

// gtMenu answers list requests [0x20][len][sub][args...], at most 3 records at a time.
func gtMenu(p []byte) {
	if len(p) < 3 || p[0] != 0x20 {
		return
	}
	word := func(n int) []byte { return []byte{byte(n), byte(n >> 8)} }
	page := func(start, count, total int) int { return max(0, min(count, total-start, 3)) }
	switch sub := p[2]; sub {
	case 0, 2: // contacts page / jump to a letter
		if len(p) < 6 || sub == 0 && len(p) < 7 {
			return
		}
		total, start, count := len(gtContacts), 0, int(p[5])
		if sub == 0 {
			start, count = int(p[4])|int(p[5])<<8, int(p[6])
		} else {
			if count == 0 {
				return
			}
			start = max(0, total-1)
			letter := unicode.ToLower(rune(p[4]))
			for i, c := range gtContacts {
				if n := gtDisplay(c.name); len(n) > 0 && unicode.ToLower(rune(n[0])) == letter {
					start = i
					break
				}
			}
		}
		n := page(start, count, total)
		data := append([]byte{p[3]}, word(total)...)
		if sub == 2 {
			data = append(data, word(start)...)
		}
		data = append(data, byte(n))
		for i := 0; i < n; i++ {
			data = append(data, gtRecord(gtContacts[start+i])...)
		}
		gtMenuReply(sub, data)
	case 4: // call log page: [type][start LE16][count]
		if len(p) < 7 {
			return
		}
		var entries []gtEntry
		if int(p[3]) < len(gtLogs) {
			entries = gtLogs[p[3]]
		}
		start := int(p[4]) | int(p[5])<<8
		n := page(start, int(p[6]), len(entries))
		data := append([]byte{p[3]}, word(len(entries))...)
		data = append(data, byte(n))
		for i := 0; i < n; i++ {
			e := entries[start+i]
			secs := min(int(e.duration/time.Second), 0xFFFF)
			data = append(data, gtRecord(e.gtContact)...)
			data = append(data, byte(e.at.Month()), byte(e.at.Day()), byte(e.at.Hour()), byte(e.at.Minute()))
			data = append(data, word(secs)...)
		}
		gtMenuReply(sub, data)
	case 8: // delete: acknowledged, the history is left as it is
		if len(p) >= 4 {
			gtMenuReply(sub, []byte{p[3]})
		}
	case 10: // voicemail list: always empty
		gtMenuReply(sub, []byte{0, 0, 0})
	}
}

var (
	gtAccented = []rune("AAAAAAACEEEEIIIIDNOOOOOxOUUUUYTsaaaaaaaceeeeiiiidnooooo/ouuuuyty" +
		"AaAaAaCcCcCcCcDdDdEeEeEeEeEeGgGgGgGgHhHhIiIiIiIiIiIiJjKkkLlLlLlL" +
		"lLlNnNnNnnNnOoOoOoOoRrRrRrSsSsSsSsTtTtTtUuUuUuUuUuUuWwYyYZzZzZzs")
	gtCyrillic = strings.Split("A,B,V,G,D,E,Zh,Z,I,Y,K,L,M,N,O,P,R,S,T,U,F,Kh,Ts,Ch,Sh,Shch,,Y,,E,Yu,Ya,"+
		"a,b,v,g,d,e,zh,z,i,y,k,l,m,n,o,p,r,s,t,u,f,kh,ts,ch,sh,shch,,y,,e,yu,ya", ",")
	gtExtra = map[rune]struct {
		ascii  string
		cp1251 byte
	}{'Ё': {"Yo", 0xA8}, 'ё': {"yo", 0xB8}, 'Є': {"Ye", 0xAA}, 'є': {"ye", 0xBA}, 'І': {"I", 0xB2},
		'і': {"i", 0xB3}, 'Ї': {"Yi", 0xAF}, 'ї': {"yi", 0xBF}, 'Ґ': {"G", 0xA5}, 'ґ': {"g", 0xB4}}
)

// gtDisplay encodes a name for the handset, at most 17 bytes.
func gtDisplay(s string) []byte {
	var out []byte
	mode := strings.ToLower(*gtNames)
	for _, r := range s {
		var b []byte
		x, extra := gtExtra[r]
		switch {
		case unicode.IsControl(r):
		case r < 0x7F:
			b = []byte{byte(r)}
		case mode == "utf8":
			b = []byte(string(r))
		case mode == "cp1251" && r >= 'А' && r <= 'я':
			b = []byte{byte(0xC0 + r - 'А')}
		case mode == "cp1251" && extra:
			b = []byte{x.cp1251}
		case r >= 'А' && r <= 'я':
			b = []byte(gtCyrillic[r-'А'])
		case extra:
			b = []byte(x.ascii)
		case r >= 0xC0 && int(r-0xC0) < len(gtAccented):
			b = []byte(string(gtAccented[r-0xC0]))
		default:
			b = []byte("?")
		}
		if len(out)+len(b) > gtNameLen {
			break
		}
		out = append(out, b...)
	}
	return out
}
