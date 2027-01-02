package agent

import (
	"encoding/binary"
	"math"
	"sync/atomic"
)

const (
	// maxSoftness is how many times June's voice can be softened before it stays as it is.
	maxSoftness = 3
	// softenBelow is the share of each new sample the low part keeps at 24 kHz, which puts the split near 1.5 kHz, where a voice starts to sound sharp.
	softenBelow = 0.32
)

// softVoice makes June's voice quieter and less sharp, because the voice model says it will and then sounds the same (measured 2026-12-30).
type softVoice struct {
	steps atomic.Int32
	low   float64
	// save keeps the choice for the next talk, nil when nothing keeps it.
	save func(steps int)
}

// KeepSoftness starts June as soft as the user last asked for, and hands each later choice to save.
func (a *Agent) KeepSoftness(steps int, save func(steps int)) {
	a.soft.steps.Store(int32(min(max(steps, 0), maxSoftness)))
	a.soft.save = save
}

// step softens the voice once more, or brings it back to normal. Output: what the model is told.
func (v *softVoice) step(change string) string {
	switch change {
	case "softer":
		if v.steps.Add(1) > maxSoftness {
			v.steps.Store(maxSoftness)
			return "nothing changed, this is as soft as your voice goes: tell them the volume keys do the rest"
		}
	case "normal":
		v.steps.Store(0)
	default:
		return toolError(`change must be "softer" or "normal"`)
	}
	if v.save != nil {
		v.save(int(v.steps.Load()))
	}
	return "done: say a few words now so they hear it, without promising anything about your voice"
}

// apply softens one chunk of 24 kHz s16le sound. Each step takes 3 dB off the whole voice and 4 dB more off its sharp part. Output: a new chunk, or pcm itself when the voice is normal.
func (v *softVoice) apply(pcm []byte) []byte {
	steps := float64(v.steps.Load())
	if steps == 0 {
		return pcm
	}
	gain, sharp := math.Pow(10, -3*steps/20), math.Pow(10, -4*steps/20)
	out := make([]byte, len(pcm)&^1)
	for i := 0; i < len(out); i += 2 {
		x := float64(int16(binary.LittleEndian.Uint16(pcm[i:])))
		v.low += softenBelow * (x - v.low)
		binary.LittleEndian.PutUint16(out[i:], uint16(int16(gain*(v.low+sharp*(x-v.low)))))
	}
	return out
}
