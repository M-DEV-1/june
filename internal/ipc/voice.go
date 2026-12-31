package ipc

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"june/internal/act"
	"june/internal/agent"
	"june/internal/audio"
	"june/internal/config"
	"june/internal/db"
	"june/internal/util"
)

// voiceRunner is the part of a live *agent.Agent a voice session drives: the blocking session loop, the two channels the agent already writes everything it hears, says and calls to, and what the turn that just finished cost. Narrowed to an interface so the tests run the whole session against a fake instead of dialing Gemini and opening the user's microphone.
type voiceRunner interface {
	// Run holds one live session open until it fails or its context is cancelled, reading microphone audio from mic, and calls opened once the session is up. It returns nil when June ended the conversation herself.
	Run(ctx context.Context, mic <-chan []byte, opened func()) error
	// Text carries the user's transcribed speech (Sender "you"), June's own transcribed speech (no sender), her thoughts, and the end-of-turn marker.
	Text() <-chan agent.ResponseChunk
	// Tools carries a started/finished pair for every tool call the model makes.
	Tools() <-chan agent.ToolActivity
	// Usage is what the turn that just finished cost in tokens, read at the end-of-turn marker on Text and before the next turn finishes.
	Usage() agent.TokenUsage
	// Hushed reports whether June is listening with nothing she says played or shown.
	Hushed() bool
}

// liveAgent adapts a real *agent.Agent to voiceRunner. The agent exposes its channels as fields rather than methods, so this is the whole adaptation.
type liveAgent struct{ a *agent.Agent }

func (l liveAgent) Run(ctx context.Context, mic <-chan []byte, opened func()) error {
	return l.a.Connect(ctx, mic, opened)
}
func (l liveAgent) Text() <-chan agent.ResponseChunk { return l.a.TextResponseChan }
func (l liveAgent) Tools() <-chan agent.ToolActivity { return l.a.ToolActivityChan }
func (l liveAgent) Usage() agent.TokenUsage          { return l.a.VoiceUsage() }
func (l liveAgent) Hushed() bool                     { return l.a.Hushed() }

// voiceReconnectDelay is how long a dropped live session waits before its first redial. Each further failure in the same run of retries doubles it (see voiceBackoff), up to voiceMaxReconnectDelay, so a stretch of bad luck is retried patiently rather than hammered. A variable only so a test can shrink it.
var voiceReconnectDelay = 500 * time.Millisecond

// voiceMaxReconnectDelay caps the backoff voiceBackoff computes, so a session that has been failing for a while still tries again every so often rather than the wait growing without bound.
var voiceMaxReconnectDelay = 30 * time.Second

// voiceMaxConsecutiveFailures is how many times in a row dial will redial a run that keeps failing before it gives up on the session rather than trying again. Past this many failures the cause is almost certainly not transient — an expired or revoked API key, say (a missing one is refused by Start before the microphone opens) — and retrying for ever would just hold the microphone open and fill the log with the same error. A variable only so a test can shrink it.
var voiceMaxConsecutiveFailures = 10

// voiceMaxQuotaFailures is how many runs in a row may fail before a refusal for Google's usage limit ends the talk and says so, about eight seconds, because the limit can last a minute or the rest of the day.
const voiceMaxQuotaFailures = 5

// voiceQuotaSentence is what the window shows then.
const voiceQuotaSentence = "Google's limit is reached for now. Try again in a bit."

// voiceHealthyRun is how long a run must have lasted before it ends in a drop for the failure count and the backoff to start over. A run that cannot work, such as a bad key or a refused handshake, dies within seconds, and a working one ends on the server's own limit about every ten minutes, so two minutes tells the two apart. A variable only so a test can shrink it.
var voiceHealthyRun = 2 * time.Minute

// voiceStopTimeout bounds how long POST /voice/stop waits for the session goroutine to return before closing the audio devices anyway, so a wedged session cannot hang the request.
var voiceStopTimeout = 5 * time.Second

// What a "line" event says about the connection to the voice model.
const (
	lineConnecting   = "connecting"
	lineOpen         = "open"
	lineReconnecting = "reconnecting"
)

// nothingHeardAfter is how long after speech-like sound has ended without a word made out of it a "nothing_heard" event says so.
const nothingHeardAfter = 5 * time.Second

// speechTicks is how many loud microphone readings, 400 ms of them, make a sound speech-like rather than a knock, and speechPause the longest quiet inside one sound.
const (
	speechTicks = 8
	speechPause = time.Second
)

// hearingFor is how long words still being spoken stay shown when nothing more and no final sentence comes.
const hearingFor = 4 * time.Second

// levelTickInterval is how often a running voice session samples the microphone's and the speaker's amplitude for the window's waveform.
const levelTickInterval = 50 * time.Millisecond

// levelChangeThreshold is how far a reading has to move from the last one broadcast, on either channel, before levels sends again. A session sitting in silence reads the same near-zero amplitude tick after tick, so without this it would still cost a "level" event twenty times a second for nothing on screen.
const levelChangeThreshold = 0.005

// levels samples mic's and speaker's amplitude every levelTickInterval and broadcasts a "level" event carrying both as JSON in Detail — {"mic":0.0-1.0,"speaker":0.0-1.0} — so the window can drive its waveform from the two CurrentAmplitude() calls (see internal/audio/capture_linux.go and player_linux.go). Input: the session's context (levels returns once it is cancelled, so the ticker starts and stops with the session itself), the session's id to stamp the event with, the mic and speaker the session opened, and the channel watch gets each reading on. Output: none. A reading within levelChangeThreshold of the last one sent on both channels is skipped, so a silent session emits nothing.
func (v *VoiceSession) levels(ctx context.Context, id string, mic audio.Microphone, speaker audio.Speaker, playing chan<- loudness) {
	ticker := time.NewTicker(levelTickInterval)
	defer ticker.Stop()
	lastMic, lastSpeaker := -1.0, -1.0 // unreachable by a real amplitude, so the first sample always sends even if it happens to be silence.
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			if r, ok := mic.(audio.MicReporter); ok {
				v.setPart(id, "mic", &v.micState, r.MicState())
			}
			m, s := mic.CurrentAmplitude(), speaker.CurrentAmplitude()
			select {
			case playing <- loudness{m, s}:
			default: // watch is busy filing something and takes the next one.
			}
			if math.Abs(m-lastMic) < levelChangeThreshold && math.Abs(s-lastSpeaker) < levelChangeThreshold {
				continue
			}
			lastMic, lastSpeaker = m, s
			v.hub.level(id, m, s)
		}
	}
}

// loudness is one reading of the microphone and the speaker, each 0 to 1.
type loudness struct{ mic, speaker float64 }

// VoiceSession runs the Gemini Live voice loop inside the daemon, so the desktop window gets a voice conversation without needing its own audio stack. At most one session exists at a time. Everything it hears, says and calls is broadcast on the same hub /events already serves, tagged with the session's id, so the window reads voice off the stream it is already reading.
type VoiceSession struct {
	// Settings keeps how soft June sounds from one talk to the next, nil when nothing keeps it.
	Settings *LiveConfig
	hub      *hub
	// store is the token ledger a finished turn is filed in, so the voice model shows up on the usage screen next to the typed one. nil files nothing, for a daemon or a test running without a store.
	store *db.Store
	// open builds the microphone, the speaker and the agent for one session. A field rather than a call so the tests can substitute fakes for the user's real hardware.
	open func() (audio.Microphone, audio.Speaker, voiceRunner, error)
	// touch tells the server a conversation began or ended (see Server.LastUse), so a restart June makes on its own account does not land the moment one has hung up. nil tells nobody.
	touch func()

	mu    sync.Mutex
	seq   int
	id    string
	state string
	// line and micState are the last "line" and "mic" events sent, for a window that opens mid-session. micState is "" on a microphone that cannot say.
	line     string
	micState string
	// quietAfter is nothingHeardAfter, a field so a test can shrink it.
	quietAfter time.Duration
	// hearingFor is the constant of the same name, a field so a test can shrink it.
	hearingFor time.Duration
	cancel     context.CancelFunc
	done       chan struct{}
	mic        audio.Microphone
	speaker    audio.Speaker
}

// noVoiceKeySentence is what POST /voice/start answers with when there is no Gemini key, which the hover shows as it is.
const noVoiceKeySentence = "Talking to June needs a free Gemini key. Add one in Settings → Models and accounts."

// markNoKey tags an answer as "there is no Gemini key" with X-June-Error: no_key, so a window that knows the word can offer to open Settings. The header is also named in Access-Control-Expose-Headers on this response: the window's fetch is cross-origin, and a browser hides every response header outside the CORS safelist from script unless the response names it.
func markNoKey(w http.ResponseWriter) {
	w.Header().Set("X-June-Error", "no_key")
	w.Header().Add("Access-Control-Expose-Headers", "X-June-Error")
}

// errNoVoiceKey is what a session's open returns when there is no Gemini API key, which a live session cannot be dialled without, and Start answers it 503. It is a refusal up front rather than a failure in dial: Start used to open the microphone, report "listening" and then redial "api key is required" with a growing backoff for about two minutes before giving up, holding the microphone the whole time with nothing on the other end.
var errNoVoiceKey = errors.New("no Gemini API key")

// NewVoice builds the daemon's voice session. Input: the server whose hub the session broadcasts on and whose live activity buffer the handshake reads, the store the agent uses as its memory and the session files each turn's token count in, the Gemini API key, and the way a spoken chain of work reaches the job runner — ActJobs.Spoken in the daemon, nil for a session that cannot start one, which makes the do tool say so. Output: the session, idle; register its Start, Stop and Status methods on the mux (see cmd/daemon.go for the route names).
func NewVoice(s *Server, store *db.Store, apiKey string, runJob func(context.Context, agent.JobRequest) (string, error)) *VoiceSession {
	v := &VoiceSession{hub: s.hub, store: store, state: "idle", touch: s.use.touch, quietAfter: nothingHeardAfter, hearingFor: hearingFor}
	v.open = func() (audio.Microphone, audio.Speaker, voiceRunner, error) {
		// Checked before either device is touched, so a machine with no key never has its microphone opened for a session that cannot connect.
		if strings.TrimSpace(apiKey) == "" {
			return nil, nil, nil, errNoVoiceKey
		}
		mic, err := audio.NewVoiceMic()
		if err != nil {
			return nil, nil, nil, fmt.Errorf("microphone: %w", err)
		}
		speaker, err := audio.NewSpeaker()
		if err != nil {
			mic.Close()
			return nil, nil, nil, fmt.Errorf("speaker: %w", err)
		}
		a := newVoiceAgent(s, mic, speaker, store, apiKey, runJob)
		if v.Settings != nil {
			a.KeepSoftness(v.Settings.Get().VoiceSoftness, func(steps int) {
				if err := v.Settings.Update(func(c *config.JuneConfig) { c.VoiceSoftness = steps }); err != nil {
					slog.Warn("voice: could not keep how soft June sounds", "error", err)
				}
			})
		}
		return mic, speaker, liveAgent{a}, nil
	}
	return v
}

// newVoiceAgent builds the live agent one voice session drives. Input: the server the session broadcasts on, the session's microphone and speaker, the store the agent uses as its memory, and the Gemini API key. Output: the agent, configured with the live model and the user's chosen voice and wired to the screen. Extracted from NewVoice so the wiring is testable without opening the user's real microphone.
func newVoiceAgent(s *Server, mic audio.Microphone, speaker audio.Speaker, store *db.Store, apiKey string, runJob func(context.Context, agent.JobRequest) (string, error)) *agent.Agent {
	a := agent.NewAgent(mic, speaker, store, nil, apiKey)
	a.SetModel(config.VoiceModel())
	a.SetVoice(config.LoadConfig().Voice)
	a.ShowLiveWords()
	// The handshake's "[working]" context comes from the same live activity buffer the window's read routes draw on, which the daemon already wired into the server.
	if s.screen != nil {
		a.SetBufferProvider(s.screen)
	}
	// do hands a whole chain of work to the job runner, which plans it, checks each step and reads what this machine did the last few times (see ActJobs.Spoken). Without this a spoken "open Spotify and play this, then message Vexil" is driven one raw tool call at a time inside the conversation, with no plan and nothing verified.
	a.RunJob = runJob
	a.CodeJobs, a.Review = s.CodeJobs, s.Review
	// point_at rings through the same overlay path POST /overlay uses, so the extension has one thing to listen to whether the ring came from a typed ask or from speech. A spoken ring belongs to no /ask, so it is stamped with the non-ask id rather than with an id that names a question the user never typed.
	a.Point = func(x, y, w, h int, label string) error { return s.Ring(overlayNoAsk, x, y, w, h, label) }
	a.Hold = func(x, y, w, h int, label string) error { return s.Hold(overlayNoAsk, x, y, w, h, label) }
	// draw goes through the same overlay path as point_at and show_marks. Server.Draw stamps it with whichever ask is running, which for a spoken session is none, so it lands under the same non-ask id the other two use.
	a.Draw = s.Draw
	// A keyboard and a pointer, through the same desktop portal the typed ask has always had. Without one press_key, click_at and scroll_at refused every call with "this session cannot reach the keyboard or the pointer", so a spoken request to scroll down a page ended with June asking the user to scroll it themselves — which is what happened on 2026-09-07 against a blog the user asked it to read. The portal asks for consent once and remembers it, so this does not put a dialog in front of the user on every session.
	a.UsePortalInput(config.DataDir())
	// show_marks marks through the same overlay path, one rect per observed item, labelled with the item's own number so the marks line up with what observe_screen just listed.
	a.Marks = func(items []act.Item) error {
		rects := make([]OverlayRect, len(items))
		for i, it := range items {
			rects[i] = OverlayRect{X: it.X, Y: it.Y, W: it.W, H: it.H, Label: strconv.Itoa(it.N)}
		}
		return s.Marks(overlayNoAsk, rects)
	}
	return a
}

// emit broadcasts one voice event under the session's id. Evidence and Actions are sent empty rather than nil so the JSON matches every other event on the stream.
func (v *VoiceSession) emit(id, typ, text string) {
	v.hub.broadcast(Event{ID: id, Type: typ, Text: text, Evidence: []EvidenceItem{}, Actions: []ActionItem{}})
}

// setState records the session's new state and broadcasts it, but only when it actually changed and only while id is still the running session — June's speech arrives word by word, so without this every chunk would repeat "speaking".
func (v *VoiceSession) setState(id, state string) {
	v.mu.Lock()
	if v.id != id || v.state == state {
		v.mu.Unlock()
		return
	}
	v.state = state
	v.mu.Unlock()
	v.emit(id, "state", state)
}

// setPart records what one part of the session is doing and broadcasts it as an event of type typ, only when it changed and only while id is still the running session. Input: part is v.line or v.micState.
func (v *VoiceSession) setPart(id, typ string, part *string, now string) {
	v.mu.Lock()
	if v.id != id || *part == now {
		v.mu.Unlock()
		return
	}
	*part = now
	v.mu.Unlock()
	v.emit(id, typ, now)
}

// lineIsOpen reports whether id is the running session and its line is open.
func (v *VoiceSession) lineIsOpen(id string) bool {
	v.mu.Lock()
	defer v.mu.Unlock()
	return v.id == id && v.line == lineOpen
}

// Start handles POST /voice/start. Input: no body. Output: 405 for any method but POST — a GET would otherwise open the microphone; 202 with JSON {"id": string} once the microphone, the speaker and the live session are up, or 409 when a session is already running (or was stopped while this call was still opening its hardware), 503 with a plain sentence when there is no Gemini API key and so nothing to talk to, or 500 when the audio devices cannot be opened. The session then runs in the background and everything it hears and says arrives on /events under that id.
//
// The lock is held only to claim the id and to install the opened hardware, never across v.open or mic.StartCapture themselves — those reach real devices and can take a while, and Status and Stop must keep answering while they do, the same shape Dictation.Start already uses. The claim is a reservation under v.id with state "starting": Status sees a session already turning on, a second Start sees one already running, and a Stop landing during the reservation clears v.id, which the check after opening the hardware reads back to know its own start was cancelled out from under it.
func (v *VoiceSession) Start(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	v.mu.Lock()
	if v.id != "" {
		v.mu.Unlock()
		refuseStart(w, http.StatusConflict, "a voice session is already running")
		return
	}
	v.seq++
	id := fmt.Sprintf("voice-%d", v.seq)
	v.id, v.state, v.line, v.micState = id, "starting", "", ""
	v.mu.Unlock()

	mic, speaker, run, err := v.open()
	if err != nil {
		v.clearReservation(id)
		if errors.Is(err, errNoVoiceKey) {
			// Plain text, since the hover shows the body as it is. The window has a key box in Settings and in setup, so that is where this points rather than at a file.
			markNoKey(w)
			refuseStart(w, http.StatusServiceUnavailable, noVoiceKeySentence)
			return
		}
		refuseStart(w, http.StatusInternalServerError, err.Error())
		return
	}

	ctx, cancel := context.WithCancel(context.Background())
	// A spoken session belongs to no conversation, so its calls are filed under conversation 0 — until now it recorded nothing at all, which is why a voice turn that used look and draw looked, from the store, like a turn that used no tools.
	ctx = agent.WithToolRecorder(ctx, toolRecorder(v.store, "voice", 0))
	// Capture starts once and outlives every reconnect below.
	micChan, err := mic.StartCapture(ctx)
	if err != nil {
		cancel()
		mic.Close()
		speaker.Close()
		v.clearReservation(id)
		refuseStart(w, http.StatusInternalServerError, err.Error())
		return
	}

	done := make(chan struct{})
	v.mu.Lock()
	if v.id != id {
		// A Stop landed while the hardware was opening, or already claimed the reservation for itself; whatever was just opened is never wired up, so it is released here rather than left running with nothing watching it.
		v.mu.Unlock()
		cancel()
		mic.Close()
		speaker.Close()
		refuseStart(w, http.StatusConflict, "voice session was stopped while starting")
		return
	}
	v.state, v.cancel, v.done, v.mic, v.speaker = "listening", cancel, done, mic, speaker
	v.mu.Unlock()

	slog.Info("voice session started", "id", id)
	v.emit(id, "state", "listening")
	v.setPart(id, "line", &v.line, lineConnecting)
	v.touched()
	playing := make(chan loudness)
	go v.watch(ctx, id, run, playing)
	go v.dial(ctx, id, run, micChan, done)
	go v.levels(ctx, id, mic, speaker, playing)

	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusAccepted)
	json.NewEncoder(w).Encode(map[string]string{"id": id})
}

// refuseStart answers a POST /voice/start that did not produce a session and logs why, so a start that went nowhere leaves a line in the log. Input: the response, its status code and the plain-text reason sent as the body.
func refuseStart(w http.ResponseWriter, code int, reason string) {
	slog.Warn("voice start refused", "status", code, "reason", reason)
	http.Error(w, reason, code)
}

// clearReservation releases the id Start reserved for a session whose hardware never came up, but only while that reservation is still standing — a concurrent Stop may already have cleared it, in which case there is nothing left for this to undo.
func (v *VoiceSession) clearReservation(id string) {
	v.mu.Lock()
	if v.id == id {
		v.id, v.state = "", "idle"
	}
	v.mu.Unlock()
}

// voiceBackoff returns how long dial should wait before its next redial, given the delay it waited last time. It doubles, capped at voiceMaxReconnectDelay. Input: the previous delay (voiceReconnectDelay for the first retry after a failure). Output: the delay to wait before the next one.
func voiceBackoff(prev time.Duration) time.Duration {
	next := prev * 2
	if next > voiceMaxReconnectDelay {
		next = voiceMaxReconnectDelay
	}
	return next
}

// dial holds the live session open, redialing when it drops, until the session's context is cancelled or the run has failed voiceMaxConsecutiveFailures times in a row. Closing done tells Stop the run is over. A run that keeps failing — an expired API key holds the microphone open on nothing, say — is retried with a growing backoff rather than every voiceReconnectDelay for ever, and once the failures run out dial tears the session down itself so the microphone is not left open with nobody watching.
func (v *VoiceSession) dial(ctx context.Context, id string, run voiceRunner, micChan <-chan []byte, done chan struct{}) {
	defer close(done)
	// delay and failures are only touched once a run has actually failed, so a session whose run never fails never reads voiceReconnectDelay, voiceMaxReconnectDelay or voiceMaxConsecutiveFailures at all — the same as before backoff and giving-up existed.
	var delay time.Duration
	failures := 0
	for {
		slog.Info("daemon voice session dialing", "id", id, "failures_so_far", failures)
		started := time.Now()
		err := run.Run(ctx, micChan, func() {
			v.setPart(id, "line", &v.line, lineOpen)
		})
		if ctx.Err() != nil {
			return
		}
		if err == nil {
			v.finish(id, "June ended the conversation")
			return
		}
		v.setPart(id, "line", &v.line, lineReconnecting)
		// A run that ended on the server's GoAway closed itself so it could be resumed before the server's deadline: it is redialed at once and counts for nothing, since a conversation that has merely lasted long is not failing.
		if errors.Is(err, agent.ErrGoAway) {
			slog.Info("live session ended on GoAway, resuming", "id", id)
			continue
		}
		// A run that worked for a while before it dropped is a fresh start, not the next failure in a row.
		if time.Since(started) >= voiceHealthyRun {
			failures, delay = 0, 0
		}
		failures++
		if failures >= voiceMaxQuotaFailures && util.ContainsAny(err.Error(), "exceeded your current quota", "resource_exhausted") {
			slog.Error("daemon voice session refused for its usage limit, giving up", "id", id, "error", err)
			v.finish(id, voiceQuotaSentence)
			return
		}
		if failures >= voiceMaxConsecutiveFailures {
			slog.Error("daemon voice session failed too many times in a row, giving up — check that the Gemini API key (GEMINI_API_KEY) is set and valid", "id", id, "error", err, "attempts", failures)
			v.finish(id, "")
			return
		}
		if delay == 0 {
			delay = voiceReconnectDelay
		} else {
			delay = voiceBackoff(delay)
		}
		slog.Error("daemon voice session lost, reconnecting", "id", id, "error", err, "in", delay, "attempt", failures)
		select {
		case <-time.After(delay):
		case <-ctx.Done():
			return
		}
	}
}

// finish tears a session down from inside dial itself, when June has ended the conversation or when redialing keeps failing: it releases the microphone and the speaker and broadcasts idle with the reason in Detail, the same as Stop otherwise, but does not wait on done — dial is the very goroutine that closes done, on its way out right after this returns, so waiting on it here would deadlock. It does still call cancel, same as Stop/end: without it the session's ctx is never cancelled, and watch's goroutine — parked on ctx.Done() and the agent's channels — leaks forever instead of returning once dial does. Input: the id of the session dial was running and why it is over. Output: nothing. A stop landing at the same moment is safe either way: whichever of the two clears v.id first does the teardown, and the other finds nothing left of this session to do.
func (v *VoiceSession) finish(id, reason string) {
	v.mu.Lock()
	if v.id != id {
		v.mu.Unlock()
		return
	}
	cancel, mic, speaker := v.cancel, v.mic, v.speaker
	v.id, v.state, v.line, v.micState, v.cancel, v.done, v.mic, v.speaker = "", "idle", "", "", nil, nil, nil, nil
	v.mu.Unlock()

	if cancel != nil {
		cancel()
	}
	if mic != nil {
		mic.Close()
	}
	if speaker != nil {
		speaker.Close()
	}
	slog.Info("voice session stopped", "id", id, "reason", reason)
	v.hub.broadcast(Event{ID: id, Type: "state", Text: "idle", Detail: reason, Evidence: []EvidenceItem{}, Actions: []ActionItem{}})
	v.touched()
}

// voiceConversationTitle names the conversation a voice session's turns are filed in.
const voiceConversationTitle = "Voice conversation"

// voiceTranscript files what a voice session hears and says as turns of one conversation, opened when the first turn is filed. Speech arrives in pieces, so the user's pieces and June's pieces are each held until the other side starts or the turn ends, and then filed as one turn.
type voiceTranscript struct {
	// store is where the turns go. nil files nothing, for a daemon or a test running without a store.
	store  *db.Store
	convID int64
	you    strings.Builder
	june   strings.Builder
}

// heard adds a piece of what the user said. June's reply so far is filed first, since the user speaking ends it.
func (t *voiceTranscript) heard(text string) {
	t.file("june", &t.june)
	if t.you.Len() > 0 {
		t.you.WriteString(" ")
	}
	t.you.WriteString(text)
}

// said adds a piece of what June said. The user's words so far are filed first, since June replying ends them. Pieces carry their own spacing, so they are joined as they come.
func (t *voiceTranscript) said(text string) {
	t.file("you", &t.you)
	t.june.WriteString(text)
}

// flush files whatever is held from both sides.
func (t *voiceTranscript) flush() {
	t.file("you", &t.you)
	t.file("june", &t.june)
}

// file stores the held text as one voice turn by role and empties the buffer. A store that cannot be written is logged and the text dropped, so a failing store never disturbs the session.
func (t *voiceTranscript) file(role string, held *strings.Builder) {
	text := strings.TrimSpace(held.String())
	held.Reset()
	if text == "" || t.store == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), storeTurnTimeout)
	defer cancel()
	if t.convID == 0 {
		id, err := t.store.CreateConversation(ctx, voiceConversationTitle, "")
		if err != nil {
			slog.Error("voice: could not open a conversation", "error", err)
			return
		}
		t.convID = id
	}
	if _, err := t.store.AddTurn(ctx, t.convID, role, text, "voice", nil, nil); err != nil {
		slog.Error("voice: could not store a turn", "conversation_id", t.convID, "error", err)
	}
}

// voiceQuietAfter is how long the speaker must be silent before the session is shown as listening, so a pause between two sentences does not count.
const voiceQuietAfter = 700 * time.Millisecond

// watch turns the agent's own channels into events on the hub for as long as the session runs: what the user said becomes "heard", words still being spoken "hearing", speech-like sound that gave no word "nothing_heard", what June said becomes "said", each tool call becomes "tool", and the session's state changes, "hushed" among them, become "state". It also files the conversation as voice turns, and files what is left when the session ends.
func (v *VoiceSession) watch(ctx context.Context, id string, run voiceRunner, playing <-chan loudness) {
	transcript := &voiceTranscript{store: v.store}
	defer transcript.flush()
	// June's words are generated seconds before they have all been played, so the speaker says whether she is still speaking. thinking is what she is doing once it is silent.
	thinking, lastAudible := false, time.Now()
	// replyOver is whether the last thing June said is finished or cut off, so what she says next needs a space before it.
	replyOver := false
	// loud counts the loud readings no word has come of yet, the last at loudAt. told is true after "nothing_heard" until more sound or words come.
	var loud int
	var loudAt time.Time
	told := false
	// juneAt is when June was last audible, since the microphone may go on hearing her for a moment.
	var juneAt time.Time
	// hearingAt is when words still being spoken last came, zero when none are shown.
	var hearingAt time.Time
	settle := func() {
		if run.Hushed() {
			v.setState(id, "hushed")
			return
		}
		if time.Since(lastAudible) < voiceQuietAfter {
			return
		}
		if thinking {
			v.setState(id, "thinking")
		} else {
			v.setState(id, "listening")
		}
	}
	for {
		select {
		case <-ctx.Done():
			return
		case l := <-playing:
			if l.speaker > agent.SpeakerAudible && !run.Hushed() {
				lastAudible, juneAt = time.Now(), time.Now()
				v.setState(id, "speaking")
			} else {
				settle()
			}
			if !hearingAt.IsZero() && time.Since(hearingAt) >= v.hearingFor {
				hearingAt = time.Time{}
				v.emit(id, "hearing", "")
			}
			switch {
			case thinking || l.speaker > agent.SpeakerAudible || !v.lineIsOpen(id):
				loud = 0
			case l.mic >= agent.SpeechLevel && time.Since(juneAt) >= voiceQuietAfter:
				if loud < speechTicks && time.Since(loudAt) > speechPause {
					loud = 0
				}
				loud, loudAt = loud+1, time.Now()
				// Sound is coming in again, so what was said of the last one is taken back.
				if told {
					told = false
					v.emit(id, "hearing", "")
				}
			case loud >= speechTicks && time.Since(loudAt) >= v.quietAfter:
				loud, told = 0, true
				v.emit(id, "nothing_heard", "")
			}
		case chunk := <-run.Text():
			switch {
			case chunk.TurnBoundary:
				loud = 0
				transcript.flush()
				replyOver = true
				thinking, lastAudible = false, time.Now()
				// The end-of-turn marker is the one thing the live session sends per turn, so it is where the turn's token count is read and filed.
				v.recordTurnUsage(run.Usage())
			case chunk.Partial:
				loud, told, hearingAt = 0, false, time.Now()
				v.emit(id, "hearing", chunk.Text)
			case chunk.Sender == agent.SenderYou:
				loud, told, hearingAt = 0, false, time.Time{}
				transcript.heard(chunk.Text)
				v.emit(id, "heard", chunk.Text)
				if isStopPhrase(chunk.Text) {
					// end waits for the run to return, and the run may be blocked writing the next chunk to the channel this loop reads, so it cannot be waited on from here.
					go v.end()
				}
			case chunk.Sender == agent.SenderSystem:
				// Connection notices and "[june stopped]" are the terminal transcript's business, not the window's. Both cut off what June was saying.
				replyOver = true
			case chunk.IsThought:
				thinking = true
				settle()
			case chunk.Text != "":
				thinking, lastAudible = false, time.Now()
				// The first transcribed word of a reply is the closest thing to the first sound the agent reports outside its logs, so it is what marks the session as speaking.
				v.setState(id, "speaking")
				said := chunk.Text
				if replyOver && !strings.HasPrefix(said, " ") {
					said = " " + said
				}
				replyOver = false
				transcript.said(said)
				v.emit(id, "said", said)
			}
		case tool := <-run.Tools():
			if tool.Phase == agent.ToolStarted {
				thinking = true
				settle()
				v.hub.broadcast(Event{ID: id, Type: "tool", Text: tool.Name, Detail: tool.ArgsSummary, Evidence: []EvidenceItem{}, Actions: []ActionItem{}})
			} else if tool.Phase == agent.ToolFinished {
				v.hub.broadcast(Event{ID: id, Type: "tool", Text: tool.Name, Failed: tool.Err, Evidence: []EvidenceItem{}, Actions: []ActionItem{}})
			}
		}
	}
}

// recordTurnUsage files what one finished voice turn cost in tokens, so the user can see what the voice model is costing them rather than reading zero however long they talk. Input: the turn's usage as the live session accumulated it. The model is the configured voice model, the channel is "voice", and the provider is the one the usage names, falling back to Gemini since a Live session is a Gemini call whatever it counted. The write runs on its own bounded context and a failure is logged rather than returned — recording usage must never disturb the session, the same as it never fails an ask (see RecordTokenUse in ipc.go).
// A turn that reported nothing at all is not filed. Zeroes used to be written on the argument that the user was charged for a turn whose count never arrived, but the ledger says otherwise: on 2026-09-07 the Recent calls table alternated a real count with a zero, turn after turn, because a boundary arrives for every turn while the usage is snapshotted and reset on only some of them. So a zero row is the same turn counted twice, once with its tokens and once without, and half the ledger was a duplicate of the other half.
func (v *VoiceSession) recordTurnUsage(usage agent.TokenUsage) {
	if v.store == nil || emptyUsage(usage) {
		return
	}
	provider := usage.Provider
	if provider == "" {
		provider = agent.ProviderGemini
	}
	storeCtx, storeCancel := context.WithTimeout(context.Background(), storeTokenUseTimeout)
	defer storeCancel()
	if _, err := v.store.AddTokenUse(storeCtx, db.TokenUse{
		Provider:     provider,
		Model:        config.VoiceModel(),
		Channel:      "voice",
		InputTokens:  usage.InputTokens,
		OutputTokens: usage.OutputTokens,
		TotalTokens:  usage.TotalTokens,
		CachedTokens: usage.CachedInputTokens,
		Rounds:       usage.Rounds,
	}); err != nil {
		slog.Error("voice: could not record the token use", "error", err)
	}
}

// stopWords are the whole utterances that end a session when the user says one. The window is often hidden while a session runs, so a key press is not always available and the spoken command has to work from the daemon's side.
var stopWords = map[string]bool{"stop": true, "june stop": true, "june, stop": true}

// isStopPhrase reports whether what the user just said is the spoken command to end the session. Input: one transcribed utterance. Output: true for "stop" and "June, stop" in any case, with surrounding space and trailing punctuation ignored; false for a sentence that merely contains the word.
func isStopPhrase(text string) bool {
	return stopWords[strings.ToLower(strings.Trim(strings.TrimSpace(text), ".!?…"))]
}

// end tears one session down: it cancels the run, closes the microphone, waits for the run to return, releases the speaker, and broadcasts the idle state so every window — including one that is hidden and never asked for this — sees the session finish. Input: nothing. Output: nothing; ending when nothing is running does nothing.
func (v *VoiceSession) end() {
	v.mu.Lock()
	id, cancel, done, mic, speaker := v.id, v.cancel, v.done, v.mic, v.speaker
	v.id, v.state, v.line, v.micState, v.cancel, v.done, v.mic, v.speaker = "", "idle", "", "", nil, nil, nil, nil
	v.mu.Unlock()

	if cancel != nil {
		cancel()
	}
	// The window says the talk is over with the press, so the microphone closes before the wait for the session.
	if mic != nil {
		mic.Close()
	}
	if done != nil {
		select {
		case <-done:
		case <-time.After(voiceStopTimeout):
			slog.Warn("daemon voice session did not end in time, closing its speaker anyway", "id", id)
		}
	}
	if speaker != nil {
		speaker.Close()
	}
	if id != "" {
		slog.Info("voice session stopped", "id", id, "reason", "stop requested")
		v.emit(id, "state", "idle")
		v.touched()
	}
}

// touched tells the server a conversation began or ended, when there is one to tell.
func (v *VoiceSession) touched() {
	if v.touch != nil {
		v.touch()
	}
}

// Stop handles POST /voice/stop. Input: no body. Output: 405 for any method but POST; 200 with JSON {"active": false} once the live session has ended and the microphone and speaker are closed. Stopping when nothing is running is not an error.
func (v *VoiceSession) Stop(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	v.end()
	util.WriteJSON(w, map[string]any{"active": false})
}

// Talking reports whether a talk is running or starting.
func (v *VoiceSession) Talking() bool {
	v.mu.Lock()
	defer v.mu.Unlock()
	return v.id != ""
}

// Status handles GET /voice/status. Output: JSON {"active": bool, "id": string, "state": string, "line": string, "mic": string}, where state is "idle" when nothing is running and otherwise "listening", "speaking" or "thinking", line is "connecting", "open" or "reconnecting", and mic is one of the audio.Mic constants or "" when it cannot be told. line and mic are "" when nothing is running.
func (v *VoiceSession) Status(w http.ResponseWriter, r *http.Request) {
	v.mu.Lock()
	active, id, state, line, mic := v.id != "", v.id, v.state, v.line, v.micState
	v.mu.Unlock()

	util.WriteJSON(w, map[string]any{"active": active, "id": id, "state": state, "line": line, "mic": mic})
}

// emptyUsage reports whether a turn's usage carries no count of any kind, which is what a boundary that arrived between snapshots looks like. Input: the usage. Output: true when every field the ledger stores is zero.
func emptyUsage(u agent.TokenUsage) bool {
	return u.InputTokens == 0 && u.OutputTokens == 0 && u.TotalTokens == 0 && u.CachedInputTokens == 0 && u.Rounds == 0
}
