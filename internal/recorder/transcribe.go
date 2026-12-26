package recorder

import (
	"context"
	"fmt"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"june/internal/util"
)

// Segment is one span of speech from one side of the call, with its start and end measured from the beginning of the recording (not from the beginning of its own stream).
type Segment struct {
	Start, End time.Duration
	Speaker    string // speakerMe, speakerCall, speakerRoom or speakerUnheard
	Text       string
}

// The labels a transcript line starts with. The call and the room get a voice number added when the diarizer can tell their voices apart.
const (
	speakerMe   = "me"
	speakerCall = "call"
	// speakerRoom is the microphone's side when several people were near it, so which of them is the user is not known.
	speakerRoom = "room"
	// speakerUnheard marks a stretch in which somebody spoke and whisper wrote down nothing.
	speakerUnheard = "unheard"
)

// Decoder thresholds passed to whisper on every run. Whisper decodes each window at a rising temperature and keeps the first result that passes these two tests, so tightening them makes it retry a bad window instead of printing what it invented on the first pass.
// entropyThreshold is the token-distribution entropy above which a decode counts as failed; whisper.cpp's own default is 2.40 and lowering it catches more of the flat, low-confidence decoding that produces looped sentences on near-silence.
// logProbThreshold is the mean per-token log probability below which a decode counts as failed; whisper.cpp defaults to -1.00, and raising it rejects text the model was never confident about.
// whisperMaxContext caps how much already-transcribed text whisper carries into the next window, because whisper.cpp's default of 224 tokens carries a whole repeated loop forward.
const (
	entropyThreshold  = "2.20"
	logProbThreshold  = "-0.70"
	whisperMaxContext = "160"
)

// hindiStyle is an ordinary Hinglish sentence naming nobody and nothing, which makes whisper write mixed Hindi and English speech in Latin letters and skip less of it.
const hindiStyle = "Haan toh basically humein yeh update kal tak ship karna hai, so please ek baar check kar lo."

// transcribeWAV runs whisper over one WAV and returns its segments, labelled with speaker and shifted by offset, which is how much later this stream started than the recording as a whole.
// It repairs the WAV header first, so a file left behind by a crashed daemon still transcribes.
func transcribeWAV(ctx context.Context, bin, path, speaker string, offset time.Duration) ([]Segment, error) {
	if err := repairWAV(path); err != nil {
		return nil, fmt.Errorf("repair %s: %w", path, err)
	}
	// The model flags mean a real whisper.cpp run, which decodes on the GPU, where only one run fits at a time.
	gpu := whisperCPPArgs(bin)
	args := []string{"-f", path, "-et", entropyThreshold, "-lpt", logProbThreshold, "-mc", whisperMaxContext, "-t", strconv.Itoa(whisperThreads(gpu != nil))}
	args = append(args, gpu...)
	if gpu != nil {
		GPURun.Lock()
		defer GPURun.Unlock()
		// Under the lock, so the other stream cannot slip its decode in while this one is still waiting for the card.
		if err := waitForGPU(ctx); err != nil {
			return nil, err
		}
	}
	started := time.Now()
	out, log, err := runWhisper(ctx, bin, args)
	segs := parseSegments(out, speaker, 0)
	// A file found to be Hindi is read again in that style, and the reading with more words is kept.
	if err == nil && strings.Contains(log, "auto-detected language: hi ") {
		styled, styledLog, styledErr := runWhisper(ctx, bin, append(args, "--prompt", hindiStyle))
		if styledErr != nil {
			slog.Warn("could not read the Hindi audio a second time, keeping the first transcript", "file", filepath.Base(path), "error", styledErr)
		} else if again := dropStyleEcho(parseSegments(styled, speaker, 0)); wordCount(again) > wordCount(segs) {
			segs, log = again, styledLog
		}
	}
	took := time.Since(started)
	// audio and rate say how long the meeting itself runs and how many times faster than real time this machine transcribes it, so a run's log line is enough to predict how long N hours of meetings will take to catch up on.
	audio := audioDuration(path)
	var rate float64
	if took > 0 {
		rate = audio.Seconds() / took.Seconds()
	}
	// Whisper's own account of the run used to be thrown away, which is why two meetings that failed outright looked like meetings nobody spoke in. Keep it wherever the run ends up.
	slog.Debug("whisper finished", "file", filepath.Base(path), "took", took, "audio", audio, "rate", rate, "stderr", strings.TrimSpace(quietLog(log)))
	if err != nil {
		return nil, fmt.Errorf("whisper %s: %w (%s)", filepath.Base(path), err, strings.TrimSpace(quietLog(log)))
	}
	segs = markUnheard(segs, speechIn(log))
	for i := range segs {
		segs[i].Start += offset
		segs[i].End += offset
	}
	return segs, nil
}

// dropStyleEcho removes the segments of four words or more that are a run of hindiStyle, once or repeated, which is whisper writing the prompt back.
func dropStyleEcho(segs []Segment) []Segment {
	style := strings.Join(wordsOf(hindiStyle), " ") + " "
	return slices.DeleteFunc(segs, func(s Segment) bool {
		words := wordsOf(s.Text)
		return len(words) >= 4 && strings.Contains(" "+strings.Repeat(style, len(words)/len(wordsOf(hindiStyle))+2), " "+strings.Join(words, " ")+" ")
	})
}

// wordCount is how many words the segments hold between them.
func wordCount(segs []Segment) (n int) {
	for _, s := range segs {
		n += len(strings.Fields(s.Text))
	}
	return n
}

// whisperThreads is how many threads one whisper run may use. Input: whether this run decodes on the GPU. Output: the thread count, never less than one.
//
// A GPU run holds GPURun for the whole decode, so the two streams of a call run one after the other however they were started — that run has the machine to itself and takes whisper's own default of half the logical CPUs. On the CPU path the two runs really do overlap, and each takes a quarter so they add up to the same load rather than fighting over the same cores.
// An explicit $JUNE_TRANSCRIBE_THREADS wins on either path, since the right number is a property of the machine.
func whisperThreads(gpu bool) int {
	if !gpu || os.Getenv("JUNE_TRANSCRIBE_THREADS") != "" {
		return transcribeThreads()
	}
	if n := runtime.NumCPU() / 2; n > 0 {
		return n
	}
	return 1
}

// transcribeThreads is how many threads one background transcription run may use when it shares the machine with the other runs a meeting starts: a quarter of the logical CPUs, since whisper's own default is half and two runs at a quarter each add up to the same load. Never less than one. It is what the diarizer takes, and what a whisper run that decodes on the CPU takes.
// $JUNE_TRANSCRIBE_THREADS overrides it. The right number is a property of the machine and not of the code: on a hybrid CPU the logical count is a poor guide to how many threads actually run at full speed, and the only way to know is to time a real recording both ways.
// ponytail: a quarter of the logical CPUs is a safe guess that never oversubscribes, not a tuned one. The knob is there so a machine that wants more can have it without a rebuild.
func transcribeThreads() int {
	if v := os.Getenv("JUNE_TRANSCRIBE_THREADS"); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n > 0 {
			return n
		}
	}
	if n := runtime.NumCPU() / 4; n > 0 {
		return n
	}
	return 1
}

// runChild starts cmd tied to the daemon's lifetime, waits for it, and returns its stdout and stderr separately, so a tool that reports failure on stderr while exiting 0 can still be caught. Input: a cmd not yet started, with its context, directory and environment already set. Output: its stdout, its stderr, and the start or exit error.
// whisper-cli and the diarizer run for minutes holding the GPU or every core, and the context only stops them on a shutdown the daemon gets to run; a daemon that crashed or was killed left them decoding for nobody. ChildProcAttr's parent-death signal ends them with the daemon on Linux and KillWithDaemon's job does on Windows, which is what the llama-server children already had.
func runChild(cmd *exec.Cmd) (stdout, stderr string, err error) {
	var out, errOut strings.Builder
	cmd.SysProcAttr = util.ChildProcAttr()
	cmd.Stdout = &out
	cmd.Stderr = &errOut
	if err := cmd.Start(); err != nil {
		return "", "", err
	}
	util.KillWithDaemon(cmd)
	err = cmd.Wait()
	return out.String(), errOut.String(), err
}

// runWithLibPath runs name through runChild with libDir added to the shared-library search path, for a tool whose libraries sit beside it rather than on the system path. The sherpa-onnx build ships its own ONNX Runtime that way.
// libDir is prepended to whatever LD_LIBRARY_PATH the daemon inherited rather than replacing it: a machine running under Nix, Conda or a wrapped snap sets that variable for its own system libraries, and dropping it would leave the tool unable to link anything it does not ship itself.
// dir is the directory the tool starts in, "" for the daemon's own; childPaths says when it is not.
func runWithLibPath(ctx context.Context, dir, name string, args []string, libDir string) (stdout, stderr string, err error) {
	// Windows looks for a program's DLLs on PATH, not LD_LIBRARY_PATH.
	pathVar := "LD_LIBRARY_PATH"
	if runtime.GOOS == "windows" {
		pathVar = "PATH"
	}
	path := libDir
	if inherited := os.Getenv(pathVar); inherited != "" {
		path = libDir + string(os.PathListSeparator) + inherited
	}
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), pathVar+"="+path)
	return runChild(cmd)
}

// segmentLine matches whisper's per-segment stdout line, e.g. "[00:00:07.640 --> 00:00:17.840]   text here".
var segmentLine = regexp.MustCompile(`^\[(\d+):(\d+):(\d+)\.(\d+) --> (\d+):(\d+):(\d+)\.(\d+)\]\s*(.*)$`)

// parseSegments pulls the timestamped segments out of whisper's stdout, dropping banner lines and segments with no text. Every timestamp is shifted by offset so segments from both streams share one clock.
func parseSegments(out, speaker string, offset time.Duration) []Segment {
	var segs []Segment
	for _, line := range strings.Split(out, "\n") {
		m := segmentLine.FindStringSubmatch(strings.TrimRight(line, "\r"))
		if m == nil {
			continue
		}
		text := strings.TrimSpace(m[9])
		if text == "" || util.NonSpeechLine.MatchString(text) {
			continue
		}
		segs = append(segs, Segment{
			Start:   hmsToDuration(m[1], m[2], m[3], m[4]) + offset,
			End:     hmsToDuration(m[5], m[6], m[7], m[8]) + offset,
			Speaker: speaker,
			Text:    text,
		})
	}
	return dropHallucinations(segs)
}

// cannedLine matches a segment nobody in the meeting said: the video-channel sign-offs and copyright credits whisper invents over silence, and the recorded greeting of a call that went to voicemail. The recording of 2026-09-16 11:29 was 23 seconds of exactly that, a copyright credit and a "no part of this recording may be reproduced" line on the microphone side and a voicemail greeting on the call side, and it got minutes because the no-speech check only saw that the transcript was not empty. The wordings are the ones found in the transcripts on this machine up to 2026-09-17: 21 transcript lines across 12 recordings match them, 17 on the microphone side and 4 on the call side, and none of the 21 is anything a person on the call said.
// A matching segment is dropped whole. Whisper cuts a segment every few seconds, so the phrases are held to wordings a person in a work call does not say, such as "subscribe to my channel" rather than "subscribe".
var cannedLine = regexp.MustCompile(`(?i)thanks? (you )?for watching|subscribe (to (my|our|the) channel|for more videos)|like and subscribe|hit the bell icon|copyright ©|all rights reserved|no part of this recording may be reproduced|leave (a|your) message after the (tone|beep)|when you have finished,? please hang up`)

// Thresholds for the repeat rules below, all counted in one stream.
// minLoopRun is how many identical segments in a row it takes before the run is a loop rather than someone saying the same short thing twice.
// minScatteredRepeats is how many times one sentence has to appear across the whole stream before it is treated as invented.
// loopPhraseMinWords and loopPhraseMaxWords bound what counts as a loopable sentence: below the floor it is an acknowledgement people really do repeat all meeting ("Okay.", "Yeah."), above the ceiling nobody produces the same wording by chance and it is more likely a real repeated reading.
// loopShingleWords is the width of the word window suppressDriftingLoop matches on; see that function for why a loop needs this rather than an exact match.
const (
	minLoopRun          = 3
	minScatteredRepeats = 3
	loopPhraseMinWords  = 4
	loopPhraseMaxWords  = 12
	loopShingleWords    = 4
)

// dropHallucinations removes whisper's repetition artefacts from one stream's segments, which is most of what makes a transcript of a quiet call unreadable. It does four things, in order: it drops every copy of a sentence that appears minScatteredRepeats times or more across the stream, it collapses a run of minLoopRun or more identical consecutive segments down to the first, it collapses a sentence repeated minLoopRun times or more inside a single segment's text down to one copy, and it runs suppressDriftingLoop over what is left to catch the same loop when no two copies of it were byte-identical.
// The order matters: the scattered pass usually leaves the acknowledgements that were interleaved with the invented sentence sitting next to each other, and the run pass then collapses them.
func dropHallucinations(segs []Segment) []Segment {
	counts := make(map[string]int, len(segs))
	for _, s := range segs {
		counts[s.Text]++
	}

	var kept []Segment
	for _, s := range segs {
		if counts[s.Text] >= minScatteredRepeats && loopablePhrase(s.Text) {
			continue
		}
		s.Text = collapseRepeatedPhrases(s.Text)
		kept = append(kept, s)
	}

	var out []Segment
	for i := 0; i < len(kept); {
		j := i
		for j < len(kept) && kept[j].Text == kept[i].Text {
			j++
		}
		if j-i >= minLoopRun {
			out = append(out, kept[i])
		} else {
			out = append(out, kept[i:j]...)
		}
		i = j
	}
	return suppressDriftingLoop(out)
}

// suppressDriftingLoop catches the loop the exact-match rules above miss: whisper's self-conditioning does not repeat a sentence byte for byte, it slides a decode window a little further into it each time and sometimes swaps or drops a word ("55%" for "56%", "in a positive mood" for "not in a positive mood"), so no two copies of a real hallucination loop are identical. Two 2026-09 recordings show both kinds of drift, one after the other, for most of a 15-minute and a 90-minute call.
// It pools every remaining segment's words into one stream and counts each run of loopShingleWords consecutive words (lower-cased, punctuation trimmed). A word covered by a run that recurs minScatteredRepeats times or more anywhere in the stream is dropped outright — a repeat that far apart is the decoder, not someone repeating themselves that many times verbatim — and a segment left with no surviving words is dropped here, not passed back empty for the caller to filter.
// Input: segments already past the three exact-match rules. Output: the same segments with looped words removed and empty ones gone.
func suppressDriftingLoop(segs []Segment) []Segment {
	type word struct {
		segIdx int
		raw    string
		key    string
	}
	var words []word
	for i, s := range segs {
		for _, w := range strings.Fields(s.Text) {
			words = append(words, word{i, w, strings.ToLower(strings.Trim(w, ".,!?;:\"'()"))})
		}
	}
	if len(words) < loopShingleWords {
		return segs
	}

	shingle := func(i int) string {
		keys := make([]string, loopShingleWords)
		for j := range keys {
			keys[j] = words[i+j].key
		}
		return strings.Join(keys, " ")
	}
	counts := make(map[string]int, len(words))
	for i := 0; i+loopShingleWords <= len(words); i++ {
		counts[shingle(i)]++
	}

	drop := make([]bool, len(words))
	for i := 0; i+loopShingleWords <= len(words); i++ {
		if counts[shingle(i)] >= minScatteredRepeats {
			for j := i; j < i+loopShingleWords; j++ {
				drop[j] = true
			}
		}
	}

	bySeg := make(map[int][]string, len(segs))
	for i, w := range words {
		if drop[i] {
			continue
		}
		bySeg[w.segIdx] = append(bySeg[w.segIdx], w.raw)
	}

	var out []Segment
	for i, s := range segs {
		surviving, ok := bySeg[i]
		if !ok {
			continue
		}
		s.Text = strings.Join(surviving, " ")
		out = append(out, s)
	}
	return out
}

// loopablePhrase reports whether text is the shape of a sentence whisper loops on: long enough that repeating it verbatim is not something a person does, short enough to be one of the stock sentences the model falls back on when it hears nothing.
func loopablePhrase(text string) bool {
	n := len(strings.Fields(text))
	return n >= loopPhraseMinWords && n <= loopPhraseMaxWords
}

// sentenceSplit cuts a segment's text after each sentence-ending punctuation mark, keeping the mark with the sentence it ends.
var sentenceSplit = regexp.MustCompile(`[^.!?]*[.!?]+\s*|[^.!?]+$`)

// collapseRepeatedPhrases cuts a segment's text into sentences and collapses any run of minLoopRun or more identical ones down to a single copy, leaving everything around it alone. This is the same loop as the segment-level one, one level down: whisper puts "Okay." thirteen times into one segment as readily as it puts it into thirteen segments.
func collapseRepeatedPhrases(text string) string {
	parts := sentenceSplit.FindAllString(text, -1)
	if len(parts) < minLoopRun {
		return text
	}
	var kept []string
	for i := 0; i < len(parts); {
		j := i
		for j < len(parts) && strings.TrimSpace(parts[j]) == strings.TrimSpace(parts[i]) {
			j++
		}
		if j-i >= minLoopRun {
			kept = append(kept, parts[i])
		} else {
			kept = append(kept, parts[i:j]...)
		}
		i = j
	}
	// A run of fewer than minLoopRun copies is left alone, so only text that actually shrank is rewritten and a segment nobody looped comes back byte for byte.
	if len(kept) == len(parts) {
		return text
	}
	return strings.TrimSpace(strings.Join(kept, ""))
}

// hmsToDuration turns one whisper timestamp into a duration. frac is the fractional-seconds digits exactly as printed, so its length is its scale: "64" means 640ms, "640" means 640ms, and anything past three digits is finer than this cares about and is cut.
func hmsToDuration(h, m, s, frac string) time.Duration {
	n := func(v string) int { i, _ := strconv.Atoi(v); return i }
	if len(frac) > 3 {
		frac = frac[:3]
	}
	ms := n(frac)
	for i := len(frac); i < 3; i++ {
		ms *= 10
	}
	return time.Duration(n(h))*time.Hour + time.Duration(n(m))*time.Minute + time.Duration(n(s))*time.Second + time.Duration(ms)*time.Millisecond
}

// renderTranscript sorts segments from both streams into one chronological conversation and prints one paragraph per turn: "[HH:MM:SS] [me] everything they said before the other side spoke". Whisper cuts speech into a segment every few seconds, so a line per segment shreds both speakers into fragments that read as if they were interrupting each other constantly; a turn is every run of consecutive segments from the same stream, timestamped at the first of them.
func renderTranscript(segs []Segment) string {
	sort.SliceStable(segs, func(i, j int) bool { return segs[i].Start < segs[j].Start })
	var b strings.Builder
	for i := 0; i < len(segs); {
		j := i
		var turn []string
		for j < len(segs) && segs[j].Speaker == segs[i].Speaker && (j == i || !breaksTurn(segs[i:j], segs[j])) {
			turn = append(turn, segs[j].Text)
			j++
		}
		fmt.Fprintf(&b, "[%s] [%s] %s\n", clock(segs[i].Start), segs[i].Speaker, strings.Join(turn, " "))
		if j < len(segs) {
			b.WriteString("\n")
		}
		i = j
	}
	return b.String()
}

// How long a turn may run before it is broken regardless of what the audio does.
// turnSilence is the gap between two segments that counts as a pause rather than someone drawing breath. Whisper cuts on its own token timing, so consecutive segments of one person talking sit a few hundred milliseconds apart.
// maxTurn bounds a turn that neither a pause nor a speaker marker ever ends, which is the normal case on a call where people talk over each other. About as long as one person speaks uninterrupted in a standup; past that the paragraph is more likely several people than one.
const (
	turnSilence = 2 * time.Second
	maxTurn     = time.Minute
)

// breaksTurn reports whether next starts a new turn instead of continuing the one already made of turn, which is always at least one segment and always from the same speaker as next. renderTranscript prints one paragraph per turn, so this is the only thing deciding where a transcript gets its timestamps and its boundaries.
// Input: turn, the segments gathered so far, oldest first; next, the segment being considered. Output: true to end the turn before next.
func breaksTurn(turn []Segment, next Segment) bool {
	// Whisper's own speaker-change marker. It is a hint rather than a fact — it appeared seventeen times in the first five minutes of the 2026-08-31 standup and never again — but when it does appear it is the only voice-change signal the transcript carries, so it is trusted.
	if strings.HasPrefix(strings.TrimSpace(next.Text), ">>") {
		return true
	}
	// A pause. Whisper's silence segments are dropped in parseSegments, so a hole between one segment's end and the next one's start is exactly where nobody was speaking.
	if next.Start-turn[len(turn)-1].End >= turnSilence {
		return true
	}
	// The backstop, and the one that actually matters on a busy call: six people talking over each other leave no silences and no markers, so without a ceiling the whole meeting stays one paragraph.
	return next.Start-turn[0].Start >= maxTurn
}
