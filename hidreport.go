package main

// Minimal HID report descriptor parser (the Linux counterpart of the Windows
// HidP_* functions used by tSIP-plugin-HidPhone).

import "errors"

const (
	pageLED       = 0x08
	pageTelephony = 0x0B

	usageHook   = pageTelephony<<16 | 0x20
	usageFlash  = pageTelephony<<16 | 0x21
	usageRedial = pageTelephony<<16 | 0x24
	usageMute   = pageTelephony<<16 | 0x2F

	usageLEDMute    = pageLED<<16 | 0x09
	usageLEDOffHook = pageLED<<16 | 0x17
	usageLEDRing    = pageLED<<16 | 0x18
	usageLEDOnline  = pageLED<<16 | 0x2A
)

type hidField struct {
	output             bool
	id                 byte // report ID, 0 = unnumbered
	offset, size       int  // in bits, without the report ID byte
	count              int
	variable, relative bool
	min                int
	usages             []uint32 // page<<16 | usage
}

type hidDesc struct {
	fields    []hidField
	inBytes   map[byte]int
	outBytes  map[byte]int
	numbered  bool
	telephony bool // has a Telephony application collection or a hook switch
}

func parseDescriptor(d []byte) (*hidDesc, error) {
	type global struct {
		page             uint32
		size, count, min int
		id               byte
	}
	var g global
	var stack []global
	var usages []uint32
	var umin uint32
	res := &hidDesc{inBytes: map[byte]int{}, outBytes: map[byte]int{}}
	bits := map[[2]int]int{}
	// full adds the current usage page to short (16-bit) usages.
	full := func(u uint32) uint32 {
		if u>>16 == 0 {
			u |= g.page << 16
		}
		return u
	}
	for i := 0; i < len(d); {
		b := d[i]
		if b == 0xFE { // long item
			if i+1 >= len(d) {
				return nil, errors.New("truncated descriptor")
			}
			i += 3 + int(d[i+1])
			continue
		}
		n := int(b & 3)
		if n == 3 {
			n = 4
		}
		if i+1+n > len(d) {
			return nil, errors.New("truncated descriptor")
		}
		var v uint32
		for k := 0; k < n; k++ {
			v |= uint32(d[i+1+k]) << (8 * k)
		}
		signed := int(v)
		if n > 0 && n < 4 && v&(1<<(8*n-1)) != 0 {
			signed = int(v) - 1<<(8*n)
		}
		i += 1 + n
		switch b & 0xFC {
		case 0x04:
			g.page = v
		case 0x14:
			g.min = signed
		case 0x74:
			g.size = int(v)
		case 0x84:
			g.id, res.numbered = byte(v), true
		case 0x94:
			g.count = int(v)
		case 0xA4:
			stack = append(stack, g)
		case 0xB4:
			if len(stack) > 0 {
				g, stack = stack[len(stack)-1], stack[:len(stack)-1]
			}
		case 0x08:
			usages = append(usages, v)
		case 0x18:
			umin = v
		case 0x28:
			for u := umin; u <= v && len(usages) < 4096; u++ {
				usages = append(usages, u)
			}
		case 0xA0: // collection
			if v == 1 && len(usages) > 0 && full(usages[0])>>16 == pageTelephony {
				res.telephony = true
			}
			usages = nil
		case 0xC0:
			usages = nil
		case 0x80, 0x90, 0xB0: // input, output, feature
			if g.size < 0 || g.count < 0 || g.size > 4096 || g.count > 4096 {
				return nil, errors.New("invalid report size")
			}
			kind := int(b & 0xFC)
			key := [2]int{kind, int(g.id)}
			off := bits[key]
			bits[key] = off + g.size*g.count
			if kind != 0xB0 && v&1 == 0 && len(usages) > 0 { // not constant
				f := hidField{output: kind == 0x90, id: g.id, offset: off, size: g.size, count: g.count,
					variable: v&2 != 0, relative: v&4 != 0, min: g.min}
				for _, u := range usages {
					f.usages = append(f.usages, full(u))
					res.telephony = res.telephony || full(u) == usageHook
				}
				res.fields = append(res.fields, f)
			}
			usages = nil
		}
	}
	for k, n := range bits {
		switch k[0] {
		case 0x80:
			res.inBytes[byte(k[1])] = (n + 7) / 8
		case 0x90:
			res.outBytes[byte(k[1])] = (n + 7) / 8
		}
	}
	return res, nil
}

// relative reports whether an input usage is a relative (toggle) control.
func (d *hidDesc) relative(usage uint32) bool {
	for _, f := range d.fields {
		if f.output {
			continue
		}
		for _, u := range f.usages {
			if u == usage {
				return f.relative
			}
		}
	}
	return false
}

func getBits(b []byte, off, n int) (v int) {
	for i := 0; i < n && i < 32 && (off+i)/8 < len(b); i++ {
		v |= int(b[(off+i)/8]>>((off+i)%8)&1) << i
	}
	return v
}

// decode returns the state of every button usage carried by this input report.
// Usages that belong to other reports are absent from the map.
func (d *hidDesc) decode(r []byte) map[uint32]bool {
	var id byte
	if d.numbered {
		if len(r) == 0 {
			return nil
		}
		id, r = r[0], r[1:]
	}
	res := map[uint32]bool{}
	for _, f := range d.fields {
		if f.output || f.id != id || (f.offset+f.size*f.count+7)/8 > len(r) {
			continue
		}
		if f.variable {
			for i := 0; i < f.count; i++ {
				u := f.usages[min(i, len(f.usages)-1)]
				res[u] = res[u] || getBits(r, f.offset+i*f.size, f.size) != 0
			}
			continue
		}
		for _, u := range f.usages { // array: slots hold indexes of pressed usages
			res[u] = res[u] || false
		}
		for i := 0; i < f.count; i++ {
			if x := getBits(r, f.offset+i*f.size, f.size) - f.min; x >= 0 && x < len(f.usages) {
				res[f.usages[x]] = true
			}
		}
	}
	return res
}

// encode builds output reports (report ID byte first) with the given LEDs lit.
// Every report that carries a known LED is returned, holding the full LED state.
func (d *hidDesc) encode(on map[uint32]bool) [][]byte {
	var res [][]byte
	index := map[byte]int{}
	for _, f := range d.fields {
		if !f.output || !f.variable {
			continue
		}
		for i := 0; i < f.count; i++ {
			u := f.usages[min(i, len(f.usages)-1)]
			switch u {
			case usageLEDMute, usageLEDOffHook, usageLEDRing, usageLEDOnline:
			default:
				continue
			}
			k, ok := index[f.id]
			if !ok {
				k = len(res)
				index[f.id] = k
				res = append(res, make([]byte, 1+d.outBytes[f.id]))
				res[k][0] = f.id
			}
			if bit := f.offset + i*f.size; on[u] {
				res[k][1+bit/8] |= 1 << (bit % 8)
			}
		}
	}
	return res
}
