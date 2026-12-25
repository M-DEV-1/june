package audio

import (
	"encoding/binary"
	"math"
)

// LevelFromRMS maps the root mean square of 16-bit samples onto the 0 to 1 loudness the windows draw.
func LevelFromRMS(rms float64) float64 { return math.Min(rms/32768.0*3.0, 1.0) }

// PCMLevel is the loudness, 0 to 1, of a block of little-endian 16-bit samples.
func PCMLevel(pcm []byte) float64 {
	var sum float64
	n := len(pcm) / 2
	for i := 0; i < n; i++ {
		v := float64(int16(binary.LittleEndian.Uint16(pcm[i*2:])))
		sum += v * v
	}
	if n == 0 {
		return 0
	}
	return LevelFromRMS(math.Sqrt(sum / float64(n)))
}
