package main

import (
	"bytes"
	"encoding/binary"
	"math"
	"math/rand"
	"sync"
)

// Звуки жирного лота. Записей тут нет: программа собирает их из чистых тонов,
// поэтому на звуки игры и Windows они не похожи.

const soundRate = 44100

// Порядок такой же, как в настройках.
var fatSounds = []string{"kassa", "monety", "fanfara", "gong"}

var (
	soundMu    sync.Mutex
	soundCache = map[string][]byte{}
)

// track это звуковая дорожка, куда складываются отдельные звуки.
type track []float64

func newTrack(seconds float64) track { return make(track, int(seconds*soundRate)) }

// ring это удар по металлу: несколько тонов, высокие затихают быстрее.
func (t track) ring(at, freq, loud, long float64, tones ...float64) {
	from := int(at * soundRate)
	for i := from; i < len(t); i++ {
		x := float64(i-from) / soundRate
		s := 0.0
		for k, m := range tones {
			s += math.Sin(2*math.Pi*freq*m*x) * math.Exp(-x*(1+float64(k)*.6)/long*4) / float64(k+1)
		}
		t[i] += s * loud * math.Min(x*800, 1)
	}
}

// brass это нота трубы: много призвуков, которые не затухают до конца ноты.
func (t track) brass(at, freq, loud, long float64) {
	from := int(at * soundRate)
	for i := from; i < min(len(t), from+int(long*soundRate)); i++ {
		x := float64(i-from) / soundRate
		s := 0.0
		for k := 1.0; k <= 7; k++ {
			s += math.Sin(2*math.Pi*freq*k*x+math.Sin(x*34)*.05*k) / math.Pow(k, 1.25)
		}
		t[i] += s * loud * math.Min(x*60, 1) * math.Min((long-x)*25, 1)
	}
}

// clack это сухой щелчок механизма.
func (t track) clack(at, loud, long float64, r *rand.Rand) {
	from, last := int(at*soundRate), 0.0
	for i := from; i < min(len(t), from+int(long*soundRate)); i++ {
		x := float64(i-from) / soundRate
		n := r.Float64()*2 - 1
		t[i] += (n - last) * loud * math.Exp(-x/long*5)
		last = n
	}
}

func fatSound(name string) []byte {
	soundMu.Lock()
	defer soundMu.Unlock()
	if b := soundCache[name]; b != nil {
		return b
	}
	r := rand.New(rand.NewSource(5))
	var t track
	switch name {
	case "monety": // горсть монет на стол
		t = newTrack(1.5)
		at := 0.0
		for i := 0; i < 11; i++ {
			t.ring(at, 2300+r.Float64()*1500, .5-float64(i)*.03, .32, 1, 1.71, 2.43)
			at += .05 + r.Float64()*.06
		}
	case "fanfara": // та-та-та-даа
		t = newTrack(1.25)
		for i, f := range []float64{392, 523.25, 659.25} {
			t.brass(float64(i)*.12, f, .4, .13)
		}
		t.brass(.36, 783.99, .4, .75)
		t.brass(.36, 523.25, .22, .75)
	case "gong": // низкий гулкий удар
		t = newTrack(2.4)
		t.ring(0, 147, .8, 2.2, 1, 1.52, 2.03, 2.74, 3.41, 4.6)
		t.ring(.26, 196, .6, 2.0, 1, 1.52, 2.03, 2.74, 3.41, 4.6)
	default: // касса: ящик выехал и звякнул
		name = "kassa"
		t = newTrack(1.5)
		t.clack(0, .5, .05, r)
		t.clack(.085, .6, .07, r)
		t.ring(.17, 2093, .6, 1.1, 1, 2.01, 3.02)
		t.ring(.25, 2637, .6, 1.2, 1, 2.01, 3.02)
	}
	b := t.wav()
	soundCache[name] = b
	return b
}

// wav упаковывает дорожку в обычный звуковой файл, ровняя громкость.
func (t track) wav() []byte {
	top, end := 1e-9, len(t)
	for _, v := range t {
		top = math.Max(top, math.Abs(v))
	}
	pcm := make([]int16, end)
	for i, v := range t {
		tail := math.Min(float64(end-i)/(soundRate*.05), 1) // в конце гасим, чтобы не щёлкнуло
		pcm[i] = int16(v / top * .8 * tail * 32767)
	}
	var b bytes.Buffer
	size := uint32(len(pcm) * 2)
	b.WriteString("RIFF")
	binary.Write(&b, binary.LittleEndian, 36+size)
	b.WriteString("WAVEfmt ")
	binary.Write(&b, binary.LittleEndian, []uint32{16, 1<<16 | 1, soundRate, soundRate * 2, 16<<16 | 2})
	b.WriteString("data")
	binary.Write(&b, binary.LittleEndian, size)
	binary.Write(&b, binary.LittleEndian, pcm)
	return b.Bytes()
}
