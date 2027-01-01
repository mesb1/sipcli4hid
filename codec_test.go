package main

import (
	"math"
	"testing"
)

func TestCodecs(t *testing.T) {
	for name, c := range codecs {
		enc, dec := newEncoder(c), newDecoder(c)
		pcm, out := make([]int16, c.Rate/50), make([]byte, 160)
		var energy float64
		for n := 0; n < 25; n++ {
			for i := range pcm {
				pcm[i] = int16(8000 * math.Sin(2*math.Pi*400*float64(n*len(pcm)+i)/float64(c.Rate)))
			}
			size := enc(out, pcm)
			if want := map[string]int{"g729": 20}[name]; want != 0 && size != want || want == 0 && size != 160 {
				t.Fatal(name, " payload ", size)
			}
			got := dec(out[:size])
			if len(got) != len(pcm) {
				t.Fatal(name, " samples ", len(got))
			}
			for _, s := range got {
				energy += float64(s) * float64(s)
			}
		}
		if rms := math.Sqrt(energy / float64(25*len(pcm))); rms < 3000 || rms > 9000 {
			t.Fatal(name, " level ", rms)
		}
		if len(dec(nil)) != len(pcm) {
			t.Fatal(name, " lost packet")
		}
	}
}
