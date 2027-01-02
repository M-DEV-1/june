package audio

import "math"

const (
	// speechTarget is the loudness, as an RMS out of 32768, that a quiet voice is raised to: -22 dBFS, where ordinary speech on a well-set microphone sits.
	speechTarget = 2500.0

	// minVoiceRMS is the least a sound must measure to count as the user's voice. On the owner's laptop the built-in microphone stood at -32 dB, 12 dB under the -20 dB its driver calls neutral, and the canceller's source took off 14 dB more. Assuming ordinary speech reaches speechTarget at neutral, it arrives there at an RMS of about 125, and the person in testdata/echoguard_replay.s16 measures 183. This is 10 dB under the 125, for a soft speaker; anything fainter cannot be told from a voice across the room.
	minVoiceRMS = 40.0

	// maxMicGain is the most a microphone is raised, 22 dB: a sound too faint to be the user's voice stays under an RMS of 500, which the agent takes for speech (speechLevel in internal/agent/unheard.go).
	maxMicGain = 500 / minVoiceRMS

	// voiceOverRoom is how many times louder than the room a sound must be to count as a voice.
	voiceOverRoom = 4.0

	// quietMicGain is how much raising, 12 dB, makes a microphone worth calling very quiet.
	quietMicGain = 4.0

	// minVoiceSamples is how long a sound must last to teach the gain, 150 ms at 24 kHz, which a key press does not.
	minVoiceSamples = 3600

	// voiceStepSamples is how much speech, 0.25 s at 24 kHz, it takes for the learned level to double or halve, so a cough moves it by less than that.
	voiceStepSamples = 6000.0

	// roomRiseSamples is how long, 2 s at 24 kHz, the room level takes to double.
	roomRiseSamples = 48000.0
)

// micGain raises June's own copy of a quiet microphone to an ordinary speaking level and never touches the user's volume. One per capture stream, used from the stream's single callback.
type micGain struct {
	// voice is how loud the user's voice usually is and room how loud the room is, both 0 until heard.
	voice, room float64
	// run is how many samples in a row have counted as a voice.
	run int
	// last is how much the end of the last chunk was raised, 0 before the first.
	last float64
}

// gain is how many times a voice is raised, 1 until one has been heard.
func (g *micGain) gain() float64 {
	if g.voice == 0 {
		return 1
	}
	return math.Max(1, math.Min(speechTarget/g.voice, maxMicGain))
}

// process raises samples in place. Input: one chunk of 24 kHz samples, and whether to learn from it, which is false while June herself may be what the microphone hears.
func (g *micGain) process(samples []int16, learn bool) {
	rms, peak := sampleRMS(samples), 1.0
	for _, s := range samples {
		peak = math.Max(peak, math.Abs(float64(s)))
	}
	if learn {
		g.learn(rms, len(samples))
	}
	// A chunk louder than the voice is raised no further than twice speechTarget, and never past what fits in 16 bits.
	limit := math.Max(1, math.Min(math.MaxInt16/peak, 2*speechTarget/math.Max(rms, 1)))
	from, to := math.Min(math.Max(g.last, 1), limit), math.Min(g.gain(), limit)
	g.last = to
	if from == 1 && to == 1 {
		return
	}
	for i, s := range samples {
		// The step from the last chunk's gain is spread over this one, so it does not click.
		samples[i] = int16(float64(s) * (from + (to-from)*float64(i+1)/float64(len(samples))))
	}
}

// learn follows the level of the room and, over it, the usual level of the user's voice.
func (g *micGain) learn(rms float64, n int) {
	if g.room == 0 {
		g.room = math.Max(rms, 1)
	}
	g.room = math.Max(1, math.Min(rms, g.room*math.Exp2(float64(n)/roomRiseSamples)))
	if rms < minVoiceRMS || rms < voiceOverRoom*g.room {
		g.run = 0
		return
	}
	if g.run += n; g.run < minVoiceSamples {
		return
	}
	if g.voice == 0 {
		g.voice = rms
	}
	step := math.Exp2(float64(n) / voiceStepSamples)
	g.voice = math.Max(g.voice/step, math.Min(rms, g.voice*step))
}
