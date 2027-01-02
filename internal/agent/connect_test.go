package agent

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"june/internal/act"
	"june/internal/config"

	"google.golang.org/genai"
)

// TestRunToolCall_SchedulingFollowsSpeakingState proves the scheduling actually sent over the wire tracks a.speaker's amplitude at send time, not a fixed table. High amplitude (June audibly speaking) must produce WHEN_IDLE so her sentence isn't cut off; near-zero amplitude (she's quiet) must produce INTERRUPT so the waiting user hears the answer right away.
func TestRunToolCall_SchedulingFollowsSpeakingState(t *testing.T) {
	for _, tc := range []struct {
		name      string
		amplitude float64
		want      genai.FunctionResponseScheduling
	}{
		{"speaking loudly, waits for a gap", 0.4, genai.FunctionResponseSchedulingWhenIdle},
		{"silent, interrupts immediately", 0.0, genai.FunctionResponseSchedulingInterrupt},
	} {
		t.Run(tc.name, func(t *testing.T) {
			speaker := &fakeSpeaker{}
			speaker.setAmplitude(tc.amplitude)
			a := NewAgent(nil, speaker, &toolTestBrain{}, nil, "")
			fs := &fakeLiveSession{
				msgCh:     make(chan *genai.LiveServerMessage, 2),
				responses: make(chan genai.LiveSendToolResponseParameters, 2),
				closeErr:  errors.New("fake session closed"),
			}
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			go a.receiveLoop(ctx, fs, "test-model", make(chan error, 2))

			fs.msgCh <- &genai.LiveServerMessage{ToolCall: &genai.LiveServerToolCall{
				FunctionCalls: []*genai.FunctionCall{
					{ID: "call-1", Name: "query_memory", Args: map[string]any{"query": "riddler"}},
				},
			}}

			select {
			case resp := <-fs.responses:
				fr := resp.FunctionResponses[0]
				if fr.Scheduling != tc.want {
					t.Errorf("expected scheduling %q at amplitude %v, got %q", tc.want, tc.amplitude, fr.Scheduling)
				}
			case <-time.After(2 * time.Second):
				t.Fatal("timed out waiting for the tool response")
			}
		})
	}
}

// TestReceiveLoop_ModelTurn_ForwardsThoughtButNotFinalText verifies receiveLoop still forwards Thought:true parts (tagged via genai's own Part.Thought bit, not content-sniffed) but no longer forwards non-thought ModelTurn text — those are incomplete fragments under ResponseModalities=[Audio]; OutputTranscription (see TestReceiveLoop_OutputTranscription_StreamsAsJuneText) is the sole source of june's final text now.
func TestReceiveLoop_ModelTurn_ForwardsThoughtButNotFinalText(t *testing.T) {
	a := NewAgent(nil, nil, nil, nil, "")

	fs := &fakeLiveSession{
		msgCh:     make(chan *genai.LiveServerMessage, 2),
		responses: make(chan genai.LiveSendToolResponseParameters, 2),
		closeErr:  errors.New("fake session closed"),
	}
	errChan := make(chan error, 2)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	go a.receiveLoop(ctx, fs, "test-model", errChan)

	fs.msgCh <- &genai.LiveServerMessage{
		ServerContent: &genai.LiveServerContent{
			ModelTurn: &genai.Content{
				Parts: []*genai.Part{
					{Text: "**Planning the reply**", Thought: true},
					{Text: "Here's your answer.", Thought: false},
				},
			},
		},
	}

	var got ResponseChunk
	select {
	case got = <-a.TextResponseChan:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for the thought chunk on TextResponseChan")
	}
	if !got.IsThought || got.Text != "**Planning the reply**" {
		t.Errorf("expected the thought part unmodified, got %+v", got)
	}

	select {
	case extra := <-a.TextResponseChan:
		t.Fatalf("expected no further chunk (final ModelTurn text must not be forwarded), got %+v", extra)
	case <-time.After(200 * time.Millisecond):
	}
}

// TestVoiceThinkingConfig_NeverAsksForThoughts verifies no Live model the picker offers is sent a request for thought summaries.
func TestVoiceThinkingConfig_NeverAsksForThoughts(t *testing.T) {
	defer config.SetVoiceModel("")
	for _, m := range config.LiveVoiceModels {
		config.SetVoiceModel(m.Name)
		if cfg := voiceThinkingConfig(); cfg != nil && cfg.IncludeThoughts {
			t.Errorf("%s: thought summaries requested for the voice session", m.Name)
		}
	}
}

// TestReceiveLoop_ThoughtPartAudio_IsNeverPlayed verifies audio carried by a thought part is dropped while audio in an ordinary part still reaches the speaker.
func TestReceiveLoop_ThoughtPartAudio_IsNeverPlayed(t *testing.T) {
	speaker := &fakeSpeaker{}
	a := NewAgent(nil, speaker, nil, nil, "")
	fs := &fakeLiveSession{
		msgCh:     make(chan *genai.LiveServerMessage, 2),
		responses: make(chan genai.LiveSendToolResponseParameters, 2),
		closeErr:  errors.New("fake session closed"),
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go a.receiveLoop(ctx, fs, "test-model", make(chan error, 2))

	audio := &genai.Blob{Data: []byte{1, 2}, MIMEType: "audio/pcm"}
	fs.msgCh <- &genai.LiveServerMessage{ServerContent: &genai.LiveServerContent{
		ModelTurn: &genai.Content{Parts: []*genai.Part{{Thought: true, InlineData: audio}}},
	}}
	fs.msgCh <- &genai.LiveServerMessage{ServerContent: &genai.LiveServerContent{
		ModelTurn: &genai.Content{Parts: []*genai.Part{{InlineData: audio}}},
	}}

	deadline := time.Now().Add(2 * time.Second)
	for speaker.plays.Load() == 0 && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	if got := speaker.plays.Load(); got != 1 {
		t.Errorf("expected only the ordinary part's audio to be played, got %d plays", got)
	}
}

// TestReceiveLoop_OutputTranscription_StreamsAsJuneText verifies the transcript of June's own spoken audio (ServerContent.OutputTranscription, enabled at handshake since the config landed) is forwarded to TextResponseChan as ordinary june text. With ResponseModalities=[Audio], ModelTurn text parts are incomplete fragments — this transcription stream is the only complete text form of what June actually said, so it is what the window shows.
func TestReceiveLoop_OutputTranscription_StreamsAsJuneText(t *testing.T) {
	a := NewAgent(nil, nil, nil, nil, "")
	fs := &fakeLiveSession{
		msgCh:     make(chan *genai.LiveServerMessage, 2),
		responses: make(chan genai.LiveSendToolResponseParameters, 2),
		closeErr:  errors.New("fake session closed"),
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go a.receiveLoop(ctx, fs, "test-model", make(chan error, 2))

	fs.msgCh <- &genai.LiveServerMessage{ServerContent: &genai.LiveServerContent{
		OutputTranscription: &genai.Transcription{Text: "Hello there."},
	}}

	select {
	case chunk := <-a.TextResponseChan:
		if chunk.Text != "Hello there." {
			t.Errorf("expected the transcription text verbatim, got %q", chunk.Text)
		}
		if chunk.IsThought {
			t.Error("expected a transcription chunk to not be marked as a thought")
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for the output transcription chunk on TextResponseChan")
	}
}

// TestReceiveLoop_Interrupted_EmitsSystemStoppedChunk verifies a server-side barge-in the user actually caused — the interrupt arrives with their speech being transcribed alongside it — is surfaced to the UI as a plain SenderSystem chunk, not markdown-wrapped text: the UI's own "system" sender already has its own rendering style, so the asterisks were redundant.
func TestReceiveLoop_Interrupted_EmitsSystemStoppedChunk(t *testing.T) {
	a := NewAgent(nil, &fakeSpeaker{}, nil, nil, "")
	fs := &fakeLiveSession{
		msgCh:     make(chan *genai.LiveServerMessage, 1),
		responses: make(chan genai.LiveSendToolResponseParameters, 1),
		closeErr:  errors.New("fake session closed"),
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go a.receiveLoop(ctx, fs, "test-model", make(chan error, 2))

	fs.msgCh <- &genai.LiveServerMessage{ServerContent: &genai.LiveServerContent{
		InputTranscription: &genai.Transcription{Text: "hang on"},
		Interrupted:        true,
	}}

	select {
	case chunk := <-a.TextResponseChan:
		if chunk.Sender == SenderYou {
			chunk = <-a.TextResponseChan
		}
		if chunk.Text != "[june stopped]" || chunk.Sender != SenderSystem {
			t.Errorf("expected {Text: \"[june stopped]\", Sender: %q}, got %+v", SenderSystem, chunk)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for the interrupted chunk on TextResponseChan")
	}
}

// TestReceiveLoop_InputFragmentsNeverFinished_FlushedAsYouBeforeOutputTranscription is WP10 Part A: current Live API model versions never set InputTranscription.Finished (documented: googleapis/js-genai#1429 — only text fragments arrive, the finished flag never updates), so waiting on it exclusively left the accumulated utterance stuck in the buffer forever — the user's own speech never rendered ("no way to know if June heard me"). The fix flushes the pending buffer as a SenderYou chunk on the first sign the model is responding; here that's the first OutputTranscription fragment. The "you" chunk must arrive before the june chunk that triggered the flush.
func TestReceiveLoop_InputFragmentsNeverFinished_FlushedAsYouBeforeOutputTranscription(t *testing.T) {
	a := NewAgent(nil, nil, nil, nil, "")
	fs := &fakeLiveSession{
		msgCh:     make(chan *genai.LiveServerMessage, 2),
		responses: make(chan genai.LiveSendToolResponseParameters, 1),
		closeErr:  errors.New("fake session closed"),
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go a.receiveLoop(ctx, fs, "test-model", make(chan error, 2))

	fs.msgCh <- &genai.LiveServerMessage{ServerContent: &genai.LiveServerContent{
		InputTranscription: &genai.Transcription{Text: "what show am ", Finished: false},
	}}
	fs.msgCh <- &genai.LiveServerMessage{ServerContent: &genai.LiveServerContent{
		InputTranscription: &genai.Transcription{Text: "I watching", Finished: false},
	}}
	fs.msgCh <- &genai.LiveServerMessage{ServerContent: &genai.LiveServerContent{
		OutputTranscription: &genai.Transcription{Text: "You're watching Suits."},
	}}

	var got []ResponseChunk
	for i := 0; i < 2; i++ {
		select {
		case chunk := <-a.TextResponseChan:
			got = append(got, chunk)
		case <-time.After(2 * time.Second):
			t.Fatalf("timed out waiting for chunk %d, got so far: %+v", i, got)
		}
	}

	if len(got) != 2 || got[0].Sender != SenderYou || got[0].Text != "what show am I watching" {
		t.Fatalf("expected the first chunk to be the flushed you-utterance, got %+v", got)
	}
	if got[1].Sender != "" || got[1].Text != "You're watching Suits." {
		t.Errorf("expected the second chunk to be the june reply, got %+v", got[1])
	}
}

// TestReceiveLoop_InputTranscriptionFinished_DoesNotAutoInject checks two things about the one finished voice utterance: it is forwarded to TextResponseChan as ResponseChunk{Sender: SenderYou} — the UI transcript's only source of what the user actually said in voice mode — and, as a regression guard, receiveLoop must NOT call RetrieveRelevant or send anything back into the session when a transcription finishes. A real live session on 2026-08-09 showed exactly this — an unsolicited SendClientContent call fired automatically on every finished transcription — caused the model to loop on "is the user still there?" reasoning for 3+ minutes with zero final replies; an unsolicited client turn mid-session breaks native-audio turn-taking. The auto-injection code (injectVoiceRecalls) was deleted in WP6 as dead — parked and never called from anywhere since that regression — but the risk it was parked for is unchanged, so this guard stays. If this starts failing because someone re-wires a call site to send context back into an active session on transcription-finished, the safety of doing so against a real Live session needs to be re-verified first, not assumed.
func TestReceiveLoop_InputTranscriptionFinished_DoesNotAutoInject(t *testing.T) {
	brain := &toolTestBrain{retrieveRelevantCalled: make(chan string, 1)}
	a := NewAgent(nil, nil, brain, nil, "")

	fs := &fakeLiveSession{
		msgCh:       make(chan *genai.LiveServerMessage, 1),
		responses:   make(chan genai.LiveSendToolResponseParameters, 1),
		sentContent: make(chan genai.LiveSendClientContentParameters, 1),
		closeErr:    errors.New("fake session closed"),
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go a.receiveLoop(ctx, fs, "test-model", make(chan error, 2))

	fs.msgCh <- &genai.LiveServerMessage{ServerContent: &genai.LiveServerContent{
		InputTranscription: &genai.Transcription{Text: "what show am I watching", Finished: true},
	}}

	select {
	case chunk := <-a.TextResponseChan:
		if chunk.Text != "what show am I watching" || chunk.Sender != SenderYou {
			t.Errorf("expected {Text: %q, Sender: %q}, got %+v", "what show am I watching", SenderYou, chunk)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for the finished utterance on TextResponseChan")
	}

	select {
	case focus := <-brain.retrieveRelevantCalled:
		t.Fatalf("expected receiveLoop not to call RetrieveRelevant on its own, got focus %q", focus)
	case sent := <-fs.sentContent:
		t.Fatalf("expected receiveLoop not to send anything on its own, got %+v", sent)
	case <-time.After(300 * time.Millisecond):
	}
}

// fakeSpeaker is a no-op audio.Speaker for receiveLoop tests that exercise the barge-in (Interrupted) path, which calls Flush() on the real speaker — a nil speaker panics there. It counts Flush calls so a test can assert that a tool-delivery interrupt does NOT throw away the audio June is in the middle of playing.
type fakeSpeaker struct {
	flushes atomic.Int32
	holds   atomic.Int32
	// plays counts Play calls, so a test can assert that audio did or did not reach the speaker.
	plays atomic.Int32
	// amplitude is what CurrentAmplitude reports — the barge-in path uses it to tell a real interruption from the room's own noise coming back through the mic while June is audibly speaking.
	amplitude atomic.Uint64
}

func (s *fakeSpeaker) Play(pcm []byte) error { s.plays.Add(1); return nil }
func (s *fakeSpeaker) Flush()                { s.flushes.Add(1) }
func (s *fakeSpeaker) Hold(time.Duration)    { s.holds.Add(1) }
func (s *fakeSpeaker) Close() error          { return nil }
func (s *fakeSpeaker) CurrentAmplitude() float64 {
	return math.Float64frombits(s.amplitude.Load())
}
func (s *fakeSpeaker) setAmplitude(v float64) { s.amplitude.Store(math.Float64bits(v)) }

// fakeLiveSession is a minimal liveSession for testing receiveLoop's concurrency behavior without a live websocket.
// msgCh feeds messages in order; Receive blocks until one is available and returns closeErr once msgCh is closed (mirrors session.Receive() erroring after the connection drops).
// SendToolResponse records what would have been sent back to the model.
type fakeLiveSession struct {
	msgCh     chan *genai.LiveServerMessage
	responses chan genai.LiveSendToolResponseParameters
	closeErr  error

	// sentContent, if non-nil, receives every SendClientContent call's params — buffered by the test as needed. nil is a valid zero value: SendClientContent becomes a no-op recorder that just returns nil, for tests that don't care about it.
	sentContent chan genai.LiveSendClientContentParameters

	// closes counts Close calls, which is how a test sees the loop give the session up on GoAway.
	closes atomic.Int32
}

// Close records that the session was given up. The real session's Close hangs up the websocket.
func (f *fakeLiveSession) Close() error {
	f.closes.Add(1)
	return nil
}

func (f *fakeLiveSession) SendRealtimeInput(genai.LiveRealtimeInput) error { return nil }

func (f *fakeLiveSession) SendClientContent(p genai.LiveSendClientContentParameters) error {
	if f.sentContent != nil {
		f.sentContent <- p
	}
	return nil
}

func (f *fakeLiveSession) Receive() (*genai.LiveServerMessage, error) {
	msg, ok := <-f.msgCh
	if !ok {
		return nil, f.closeErr
	}
	return msg, nil
}

func (f *fakeLiveSession) SendToolResponse(p genai.LiveSendToolResponseParameters) error {
	f.responses <- p
	return nil
}

// blockingJob makes a's do tool block until the test sends the job's answer on the returned channel, standing in for any tool that runs for a long time. started receives the goal once the job is running.
func blockingJob(a *Agent) (started chan string, finish chan string) {
	started, finish = make(chan string, 1), make(chan string)
	a.RunJob = func(ctx context.Context, job JobRequest) (string, error) {
		goal := job.Goal
		started <- goal
		select {
		case said := <-finish:
			return said, nil
		case <-ctx.Done():
			return "", ctx.Err()
		}
	}
	return started, finish
}

// TestReceiveLoop_ToolCallDoesNotBlockReceivePath proves a slow tool call doesn't stall session.Receive() and drop mic frames — executeTool used to run synchronously inline in receiveLoop, blocking the whole receive path for as long as the tool took.
// Drives a do call whose job blocks until the test finishes it, followed immediately by a fast tool call, and asserts the fast call's result comes back first. Under the old synchronous code this would hang until the 2s timeout instead.
func TestReceiveLoop_ToolCallDoesNotBlockReceivePath(t *testing.T) {
	a := NewAgent(nil, nil, nil, nil, "")
	_, finish := blockingJob(a)

	fs := &fakeLiveSession{
		msgCh:     make(chan *genai.LiveServerMessage, 4),
		responses: make(chan genai.LiveSendToolResponseParameters, 4),
		closeErr:  errors.New("fake session closed"),
	}

	errChan := make(chan error, 2)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	done := make(chan struct{})
	go func() {
		a.receiveLoop(ctx, fs, "test-model", errChan)
		close(done)
	}()

	// 1. Slow call: the do job blocks until the test finishes it below.
	fs.msgCh <- &genai.LiveServerMessage{
		ToolCall: &genai.LiveServerToolCall{
			FunctionCalls: []*genai.FunctionCall{
				{ID: "call-slow", Name: "do", Args: map[string]any{"goal": "play some music"}},
			},
		},
	}

	// 2. Fast call, sent right after with no delay. Must complete without
	// waiting on the slow call above.
	fs.msgCh <- &genai.LiveServerMessage{
		ToolCall: &genai.LiveServerToolCall{
			FunctionCalls: []*genai.FunctionCall{
				{ID: "call-fast", Name: "list_files", Args: map[string]any{"path": "."}},
			},
		},
	}

	select {
	case resp := <-fs.responses:
		got := resp.FunctionResponses[0].ID
		if got != "call-fast" {
			t.Fatalf("expected the fast call's response to arrive first, got ID %q", got)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for the fast tool call's response - receiveLoop appears blocked by the still-pending slow tool call")
	}

	// Now let the slow call's job finish.
	finish <- "ok: the job ran"

	select {
	case resp := <-fs.responses:
		fr := resp.FunctionResponses[0]
		if fr.ID != "call-slow" || fr.Name != "do" {
			t.Fatalf("expected slow call's response (ID=call-slow, Name=do), got ID=%q Name=%q", fr.ID, fr.Name)
		}
		if fr.Response["output"] != "ok: the job ran" {
			t.Fatalf("expected slow call's result to be delivered, got %v", fr.Response["output"])
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for the slow tool call's response after its job finished")
	}

	close(fs.msgCh)
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("receiveLoop did not return after the session closed")
	}
}

// panickingNoteBrain is a toolTestBrain whose LogNote panics instead of writing, standing in for the class of bug runToolCall's recover() guards against: a bad type assertion or a nil dereference reachable from inside a tool handler.
type panickingNoteBrain struct {
	toolTestBrain
}

func (b *panickingNoteBrain) LogNote(ctx context.Context, content, kind string) (int64, error) {
	panic("simulated tool panic: LogNote")
}

// A panic inside a tool call used to have nothing above it on runToolCall's bare goroutine, so it took the whole daemon down. save_note is WHEN_IDLE-scheduled (see quietTools), so runToolWithNudge calls executeTool synchronously on runToolCall's own goroutine, which is what lets a plain recover() at the top of runToolCall catch it. The receive loop must keep running afterward, the model must get back a tool response whose output says it failed, and the UI's activity feed must see the call closed out rather than left "running".
func TestRunToolCall_PanicIsRecoveredAndReportedAsAFailedToolCall(t *testing.T) {
	a := NewAgent(nil, nil, &panickingNoteBrain{}, nil, "")
	fs := &fakeLiveSession{
		msgCh:     make(chan *genai.LiveServerMessage, 2),
		responses: make(chan genai.LiveSendToolResponseParameters, 2),
		closeErr:  errors.New("fake session closed"),
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go a.receiveLoop(ctx, fs, "test-model", make(chan error, 2))

	fs.msgCh <- &genai.LiveServerMessage{ToolCall: &genai.LiveServerToolCall{
		FunctionCalls: []*genai.FunctionCall{
			{ID: "call-panic", Name: "save_note", Args: map[string]any{"content": "this will panic"}},
		},
	}}

	var finished ToolActivity
	sawFinished := false
	deadline := time.After(2 * time.Second)
	for !sawFinished {
		select {
		case ev := <-a.ToolActivityChan:
			if ev.Phase == ToolFinished {
				finished = ev
				sawFinished = true
			}
		case <-deadline:
			t.Fatal("timed out waiting for the ToolFinished activity after the panic")
		}
	}
	if !finished.Err {
		t.Errorf("ToolFinished.Err = false, want true after a panic")
	}

	select {
	case resp := <-fs.responses:
		fr := resp.FunctionResponses[0]
		if fr.ID != "call-panic" {
			t.Errorf("response ID = %q, want call-panic", fr.ID)
		}
		out, _ := fr.Response["output"].(string)
		if !strings.HasPrefix(out, "error: ") {
			t.Errorf("output = %q, want it to start with \"error: \"", out)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for a tool response after the panic")
	}

	// The receive loop must have survived: a second, ordinary tool call still gets a normal response.
	fs.msgCh <- &genai.LiveServerMessage{ToolCall: &genai.LiveServerToolCall{
		FunctionCalls: []*genai.FunctionCall{
			{ID: "call-after", Name: "save_note", Args: map[string]any{"content": "still alive"}},
		},
	}}
	select {
	case resp := <-fs.responses:
		fr := resp.FunctionResponses[0]
		if fr.ID != "call-after" {
			t.Errorf("response ID = %q, want call-after", fr.ID)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("receiveLoop did not survive the panic: no response for the call after it")
	}
}

// TestReceiveLoop_VoiceUsage_AccumulatesAcrossMessagesInATurn verifies the production voice session totals Live API token usage the same way the eval path does (askVoice in ask.go calls TokenUsage.addLive on every server message's UsageMetadata) — until now receiveLoop never read UsageMetadata at all, so a real spoken turn counted as zero tokens on the usage screen. Messages in the same turn that carry usage must sum rather than the later one overwriting the earlier, and a message carrying no UsageMetadata — most messages of a turn — must leave the running total exactly where the last usage-bearing message left it, neither zeroing it nor adding a spurious count.
func TestReceiveLoop_VoiceUsage_AccumulatesAcrossMessagesInATurn(t *testing.T) {
	a := NewAgent(nil, nil, nil, nil, "")
	fs := &fakeLiveSession{
		msgCh:     make(chan *genai.LiveServerMessage, 4),
		responses: make(chan genai.LiveSendToolResponseParameters, 1),
		closeErr:  errors.New("fake session closed"),
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go a.receiveLoop(ctx, fs, "test-model", make(chan error, 2))

	fs.msgCh <- &genai.LiveServerMessage{
		UsageMetadata: &genai.UsageMetadata{PromptTokenCount: 10, ResponseTokenCount: 5, ThoughtsTokenCount: 2, TotalTokenCount: 17},
	}
	fs.msgCh <- &genai.LiveServerMessage{
		UsageMetadata: &genai.UsageMetadata{PromptTokenCount: 3, ResponseTokenCount: 4, TotalTokenCount: 7},
	}
	// No UsageMetadata at all — this is what most messages in a turn look like — and it must add nothing.
	fs.msgCh <- &genai.LiveServerMessage{ServerContent: &genai.LiveServerContent{}}
	fs.msgCh <- &genai.LiveServerMessage{ServerContent: &genai.LiveServerContent{TurnComplete: true}}

	select {
	case chunk := <-a.TextResponseChan:
		if !chunk.TurnBoundary {
			t.Fatalf("expected the turn boundary chunk, got %+v", chunk)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for the turn boundary chunk")
	}

	got := a.VoiceUsage()
	if got.InputTokens != 13 || got.OutputTokens != 11 || got.TotalTokens != 24 {
		t.Errorf("expected the two usage-bearing messages summed and the no-usage one to add nothing (Input:13 Output:11 Total:24), got %+v", got)
	}
	if got.Provider != ProviderGemini {
		t.Errorf("expected Provider %q, got %q", ProviderGemini, got.Provider)
	}
}

// --- tool-delivery interrupts vs. real barge-ins ---

// TestReceiveLoop_InterruptAfterToolResponse_IsNotABargeIn is the voice bug from the 2026-08-28 03:01-03:06 session: every FunctionResponse June sent was followed 72-80ms later by "barge-in detected". Sending a tool result with INTERRUPT scheduling asks the Live server to interrupt its own generation to fold the result in, and the server reports that with the same ServerContent.Interrupted flag a user barge-in uses. Treating it as a barge-in flushed the audio June was still speaking and wrote "[june stopped]" into the transcript, so the user heard the preamble and then nothing.
func TestReceiveLoop_InterruptAfterToolResponse_IsNotABargeIn(t *testing.T) {
	sp := &fakeSpeaker{}
	a := NewAgent(nil, sp, nil, nil, "")

	fs := &fakeLiveSession{
		msgCh:     make(chan *genai.LiveServerMessage, 4),
		responses: make(chan genai.LiveSendToolResponseParameters, 2),
		closeErr:  errors.New("fake session closed"),
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go a.receiveLoop(ctx, fs, "test-model", make(chan error, 2))

	fs.msgCh <- &genai.LiveServerMessage{ToolCall: &genai.LiveServerToolCall{
		FunctionCalls: []*genai.FunctionCall{
			{ID: "call-1", Name: "list_files", Args: map[string]any{"path": "."}},
		},
	}}

	select {
	case <-fs.responses:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for the tool response to be sent")
	}

	// The server's own interruption, arriving right after the delivery, with no user speech in flight.
	fs.msgCh <- &genai.LiveServerMessage{ServerContent: &genai.LiveServerContent{Interrupted: true}}
	// A message the loop must still process, so "no stop notice" can be told apart from "not read yet".
	fs.msgCh <- &genai.LiveServerMessage{ServerContent: &genai.LiveServerContent{TurnComplete: true}}

	for {
		select {
		case chunk := <-a.TextResponseChan:
			if chunk.Sender == SenderSystem {
				t.Fatalf("a tool-delivery interrupt must not write a stop notice into the transcript, got %+v", chunk)
			}
			if chunk.TurnBoundary {
				if got := sp.flushes.Load(); got != 0 {
					t.Errorf("a tool-delivery interrupt must not flush the speaker, got %d Flush calls", got)
				}
				return
			}
		case <-time.After(2 * time.Second):
			t.Fatal("timed out waiting for the turn boundary chunk")
		}
	}
}

// TestReceiveLoop_InterruptWithSpeechAfterToolResponse_IsStillABargeIn is the other half: the user really can cut in while a tool result is being folded in, and that must still stop playback. The signal that separates the two is whether any speech is being transcribed at the moment the interrupt lands.
func TestReceiveLoop_InterruptWithSpeechAfterToolResponse_IsStillABargeIn(t *testing.T) {
	sp := &fakeSpeaker{}
	a := NewAgent(nil, sp, nil, nil, "")

	fs := &fakeLiveSession{
		msgCh:     make(chan *genai.LiveServerMessage, 4),
		responses: make(chan genai.LiveSendToolResponseParameters, 2),
		closeErr:  errors.New("fake session closed"),
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go a.receiveLoop(ctx, fs, "test-model", make(chan error, 2))

	fs.msgCh <- &genai.LiveServerMessage{ToolCall: &genai.LiveServerToolCall{
		FunctionCalls: []*genai.FunctionCall{
			{ID: "call-1", Name: "list_files", Args: map[string]any{"path": "."}},
		},
	}}
	select {
	case <-fs.responses:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for the tool response to be sent")
	}

	fs.msgCh <- &genai.LiveServerMessage{ServerContent: &genai.LiveServerContent{
		InputTranscription: &genai.Transcription{Text: "wait, hang on"},
	}}
	fs.msgCh <- &genai.LiveServerMessage{ServerContent: &genai.LiveServerContent{Interrupted: true}}

	var sawNotice bool
	for !sawNotice {
		select {
		case chunk := <-a.TextResponseChan:
			if chunk.Sender == SenderSystem && strings.Contains(chunk.Text, "june stopped") {
				sawNotice = true
			}
		case <-time.After(2 * time.Second):
			t.Fatal("a real barge-in during a tool exchange must still stop the turn")
		}
	}
	if got := sp.flushes.Load(); got == 0 {
		t.Error("a real barge-in must still flush the speaker")
	}
}

// TestRunToolCall_SlowTool_SendsInterimProgressResponse covers the long-operation liveness case: a tool that runs past longRunNudgeDelay gets one interim FunctionResponse with WillContinue set, which is the generator form of a NON_BLOCKING call and the only turn-safe way to say anything mid-exchange. The final response still follows on the same call ID.
func TestRunToolCall_SlowTool_SendsInterimProgressResponse(t *testing.T) {
	orig := longRunNudgeDelay
	longRunNudgeDelay = 50 * time.Millisecond
	defer func() { longRunNudgeDelay = orig }()
	a := NewAgent(nil, &fakeSpeaker{}, nil, nil, "")
	_, finish := blockingJob(a)
	defer close(finish)
	fs := &fakeLiveSession{
		msgCh:     make(chan *genai.LiveServerMessage, 2),
		responses: make(chan genai.LiveSendToolResponseParameters, 4),
		closeErr:  errors.New("fake session closed"),
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go a.receiveLoop(ctx, fs, "test-model", make(chan error, 2))

	fs.msgCh <- &genai.LiveServerMessage{ToolCall: &genai.LiveServerToolCall{
		FunctionCalls: []*genai.FunctionCall{
			{ID: "call-1", Name: "do", Args: map[string]any{"goal": "play some music"}},
		},
	}}

	select {
	case resp := <-fs.responses:
		fr := resp.FunctionResponses[0]
		if fr.WillContinue == nil || !*fr.WillContinue {
			t.Fatalf("expected an interim response with WillContinue set, got %+v", fr)
		}
		if fr.ID != "call-1" {
			t.Errorf("interim response must carry the original call ID, got %q", fr.ID)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for the mid-tool progress response")
	}
}

// logCapture is a slog handler that records every message and its attributes, so a test can assert on what was logged. Guarded by a mutex because receiveLoop logs from its own goroutine.
type logCapture struct {
	mu sync.Mutex
	b  strings.Builder
}

func (c *logCapture) Enabled(context.Context, slog.Level) bool { return true }
func (c *logCapture) Handle(_ context.Context, r slog.Record) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.b.WriteString(r.Message)
	r.Attrs(func(a slog.Attr) bool {
		c.b.WriteString(" " + a.Key + "=" + a.Value.String())
		return true
	})
	c.b.WriteString("\n")
	return nil
}
func (c *logCapture) WithAttrs([]slog.Attr) slog.Handler { return c }
func (c *logCapture) WithGroup(string) slog.Handler      { return c }
func (c *logCapture) String() string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.b.String()
}

// captureLogs redirects the default slog logger into a buffer for the duration of one test.
func captureLogs(t *testing.T) *logCapture {
	t.Helper()
	c := &logCapture{}
	prior := slog.Default()
	slog.SetDefault(slog.New(c))
	t.Cleanup(func() { slog.SetDefault(prior) })
	return c
}

// waitForLog polls the capture until want shows up, or fails the test. The receive loop logs from its own goroutine, so there is nothing to synchronize on directly.
func waitForLog(t *testing.T, c *logCapture, want string) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if strings.Contains(c.String(), want) {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for a log line containing %q; got:\n%s", want, c.String())
}

// TestReceiveLoop_NoiseInterruptWhileJuneSpeaks_IsNotABargeIn covers the ceiling fan: 47 interrupts in 17 minutes with nobody saying anything, every one of them flushing the audio mid-sentence so not one reply finished. An interrupt with no user transcript, arriving while June's own speaker is audibly running, is her voice or the room coming back through the mic — leave the sentence alone.
func TestReceiveLoop_NoiseInterruptWhileJuneSpeaks_IsNotABargeIn(t *testing.T) {
	speaker := &fakeSpeaker{}
	speaker.setAmplitude(0.4)
	a := NewAgent(nil, speaker, nil, nil, "")
	fs := &fakeLiveSession{
		msgCh:     make(chan *genai.LiveServerMessage, 4),
		responses: make(chan genai.LiveSendToolResponseParameters, 1),
		closeErr:  errors.New("fake session closed"),
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go a.receiveLoop(ctx, fs, "test-model", make(chan error, 2))

	fs.msgCh <- &genai.LiveServerMessage{ServerContent: &genai.LiveServerContent{Interrupted: true}}
	// The turn carries on: this is what the user must still hear, and it must be the next thing on the channel.
	fs.msgCh <- &genai.LiveServerMessage{ServerContent: &genai.LiveServerContent{OutputTranscription: &genai.Transcription{Text: "the rest of the sentence"}}}

	select {
	case chunk := <-a.TextResponseChan:
		if chunk.Text != "the rest of the sentence" {
			t.Fatalf("expected the interrupted turn to carry on, got %+v", chunk)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for the continuing turn")
	}
	if n := speaker.flushes.Load(); n != 0 {
		t.Errorf("expected the audio June was speaking left alone, got %d flushes", n)
	}
}

// The server ends the turn right after it reports an interruption, while June's queued words still play and the user's own words are yet to come.
func TestReceiveLoop_WordsAfterTheInterruptedTurnStopJune(t *testing.T) {
	for name, amplitude := range map[string]float64{"speaking": 0.4, "between two words": 0} {
		t.Run(name, func(t *testing.T) {
			speaker := &fakeSpeaker{}
			speaker.setAmplitude(amplitude)
			a := NewAgent(nil, speaker, nil, nil, "")
			fs := &fakeLiveSession{
				msgCh:     make(chan *genai.LiveServerMessage, 4),
				responses: make(chan genai.LiveSendToolResponseParameters, 1),
				closeErr:  errors.New("fake session closed"),
			}
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			go a.receiveLoop(ctx, fs, "test-model", make(chan error, 2))

			fs.msgCh <- &genai.LiveServerMessage{ServerContent: &genai.LiveServerContent{Interrupted: true}}
			fs.msgCh <- &genai.LiveServerMessage{ServerContent: &genai.LiveServerContent{TurnComplete: true}}
			fs.msgCh <- &genai.LiveServerMessage{ServerContent: &genai.LiveServerContent{InputTranscription: &genai.Transcription{Text: "wait, not that one"}}}

			for deadline := time.Now().Add(2 * time.Second); speaker.flushes.Load() == 0; time.Sleep(time.Millisecond) {
				if time.Now().After(deadline) {
					t.Fatal("June's queued words were left to play over the user")
				}
			}
		})
	}
}

// After an interruption nobody spoke for, neither June's own echo nor words that come once her next answer has begun may stop her.
func TestReceiveLoop_LateWordsThatDoNotStopJune(t *testing.T) {
	content := func(c genai.LiveServerContent) *genai.LiveServerMessage {
		return &genai.LiveServerMessage{ServerContent: &c}
	}
	const said = "The meeting moved to half past six on Tuesday."
	audio := content(genai.LiveServerContent{ModelTurn: &genai.Content{Parts: []*genai.Part{{InlineData: &genai.Blob{Data: []byte{1, 2}, MIMEType: "audio/pcm"}}}}})
	spoken := content(genai.LiveServerContent{OutputTranscription: &genai.Transcription{Text: said}})
	interrupted, over := content(genai.LiveServerContent{Interrupted: true}), content(genai.LiveServerContent{TurnComplete: true})
	heard := func(text string) *genai.LiveServerMessage {
		return content(genai.LiveServerContent{InputTranscription: &genai.Transcription{Text: text}})
	}
	for name, c := range map[string]struct {
		msgs    []*genai.LiveServerMessage
		flushes int32
		level   float64
	}{
		// The old answer makes way once, before the new one is played.
		"next answer began":        {[]*genai.LiveServerMessage{interrupted, over, audio, heard("and tomorrow")}, 1, 0},
		"both ends in one message": {[]*genai.LiveServerMessage{content(genai.LiveServerContent{Interrupted: true, TurnComplete: true}), audio, heard("and tomorrow")}, 1, 0.4},
		"echo after the turn":      {[]*genai.LiveServerMessage{spoken, interrupted, over, heard(said)}, 0, 0},
		"echo in the same turn":    {[]*genai.LiveServerMessage{spoken, interrupted, heard(said)}, 0, 0},
		"echo while she speaks":    {[]*genai.LiveServerMessage{spoken, audio, interrupted, heard(said)}, 0, 0.4},
	} {
		t.Run(name, func(t *testing.T) {
			msgs := c.msgs
			speaker := &fakeSpeaker{}
			speaker.setAmplitude(c.level)
			a := NewAgent(nil, speaker, nil, nil, "")
			fs := &fakeLiveSession{
				msgCh:     make(chan *genai.LiveServerMessage, len(msgs)),
				responses: make(chan genai.LiveSendToolResponseParameters, 1),
				closeErr:  errors.New("fake session closed"),
			}
			for _, m := range msgs {
				fs.msgCh <- m
			}
			close(fs.msgCh)
			// The loop returns once it has read them all and finds the session closed.
			a.receiveLoop(context.Background(), fs, "test-model", make(chan error, 2))
			if n := speaker.flushes.Load(); n != c.flushes {
				t.Errorf("June was stopped %d times, want %d", n, c.flushes)
			}
			if speaker.holds.Load() != 1 {
				t.Error("June did not go quiet when she heard a voice")
			}
		})
	}
}

// The user's words come only once they have finished speaking, so their voice has to be enough to stop June.
func TestCutInTellsAVoiceFromTheRoom(t *testing.T) {
	chunk := func(level int16) []byte {
		pcm := make([]byte, 2400)
		for i := 0; i < len(pcm); i += 2 {
			binary.LittleEndian.PutUint16(pcm[i:], uint16(level))
		}
		return pcm
	}
	start := time.Now()
	for name, c := range map[string]struct {
		armed bool
		loud  func(i int) bool
		stops bool
	}{
		"a voice":        {true, func(int) bool { return true }, true},
		"a cough":        {true, func(i int) bool { return i < 3 }, false},
		"knocks":         {true, func(i int) bool { return i%20 == 0 }, false},
		"a quiet room":   {true, func(int) bool { return false }, false},
		"not cutting in": {false, func(int) bool { return true }, false},
	} {
		var in cutIn
		if c.armed {
			in.arm(start)
		}
		stops := 0
		for i := range 400 {
			level := int16(40)
			if c.loud(i) {
				level = 3000
			}
			if in.add(chunk(level), start.Add(time.Duration(i)*50*time.Millisecond)) == cutInSure {
				stops++
			}
		}
		if (stops == 1) != c.stops || stops > 1 {
			t.Errorf("%s stopped June %d times", name, stops)
		}
	}
}

func TestCutInWordsCountOnlyWhileJuneWaits(t *testing.T) {
	var in cutIn
	now := time.Now()
	if in.heard(now) {
		t.Error("words with nothing to interrupt stopped June")
	}
	in.arm(now)
	if !in.heard(now.Add(bargeInHold / 2)) {
		t.Error("words right after a cut-in did not stop June")
	}
	if in.heard(now.Add(bargeInHold / 2)) {
		t.Error("June was stopped twice")
	}
}

func TestReceiveLoop_HushedUntilTheUserSpeaks(t *testing.T) {
	// The question below follows the hush at once, not seconds later as speech would.
	defer func(d time.Duration) { hushTail = d }(hushTail)
	hushTail = 0
	speaker := &fakeSpeaker{}
	a := NewAgent(nil, speaker, nil, nil, "")
	content := func(c genai.LiveServerContent) *genai.LiveServerMessage {
		return &genai.LiveServerMessage{ServerContent: &c}
	}
	heard := func(text string) *genai.LiveServerMessage {
		return content(genai.LiveServerContent{InputTranscription: &genai.Transcription{Text: text}})
	}
	said := func(text string) *genai.LiveServerMessage {
		return content(genai.LiveServerContent{OutputTranscription: &genai.Transcription{Text: text}})
	}
	audio := content(genai.LiveServerContent{ModelTurn: &genai.Content{Parts: []*genai.Part{{InlineData: &genai.Blob{Data: []byte{1, 2}, MIMEType: "audio/pcm"}}}}})
	over := content(genai.LiveServerContent{TurnComplete: true})
	hush := &genai.LiveServerMessage{ToolCall: &genai.LiveServerToolCall{FunctionCalls: []*genai.FunctionCall{{ID: "1", Name: hushTool}}}}
	msgs := []*genai.LiveServerMessage{heard("Shut up."), hush, said("I will be quiet."), audio, over, heard("What time is it?"), said("Ten past four."), audio, over}
	fs := &fakeLiveSession{msgCh: make(chan *genai.LiveServerMessage, len(msgs)), responses: make(chan genai.LiveSendToolResponseParameters, 1), closeErr: errors.New("fake session closed")}
	for _, m := range msgs {
		fs.msgCh <- m
	}
	close(fs.msgCh)
	a.receiveLoop(context.Background(), fs, "test-model", make(chan error, 2))
	out := ""
	for len(a.TextResponseChan) > 0 {
		if c := <-a.TextResponseChan; c.Sender == "" {
			out += c.Text
		}
	}
	if out != "Ten past four." || speaker.plays.Load() != 1 {
		t.Errorf("June said %q and played %d chunks", out, speaker.plays.Load())
	}
}

// TestReceiveLoop_InterruptWithNoSpeechAndQuietSpeaker_LeavesTheSpeakerAlone covers the interrupt that is neither held open nor attributed to a tool delivery: nobody was transcribed and the speaker reads quiet, as in a pause between sentences. The audio already queued must not be thrown away and no stop notice written.
func TestReceiveLoop_InterruptWithNoSpeechAndQuietSpeaker_LeavesTheSpeakerAlone(t *testing.T) {
	speaker := &fakeSpeaker{}
	a := NewAgent(nil, speaker, nil, nil, "")
	fs := &fakeLiveSession{
		msgCh:     make(chan *genai.LiveServerMessage, 4),
		responses: make(chan genai.LiveSendToolResponseParameters, 1),
		closeErr:  errors.New("fake session closed"),
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go a.receiveLoop(ctx, fs, "test-model", make(chan error, 2))

	fs.msgCh <- &genai.LiveServerMessage{ServerContent: &genai.LiveServerContent{Interrupted: true}}
	// A message the loop must still process, so "no stop notice" can be told apart from "not read yet".
	fs.msgCh <- &genai.LiveServerMessage{ServerContent: &genai.LiveServerContent{TurnComplete: true}}

	for {
		select {
		case chunk := <-a.TextResponseChan:
			if chunk.Sender == SenderSystem {
				t.Fatalf("an interrupt with no user speech must not write a stop notice, got %+v", chunk)
			}
			if chunk.TurnBoundary {
				if n := speaker.flushes.Load(); n != 0 {
					t.Errorf("an interrupt with no user speech must not flush the speaker, got %d flushes", n)
				}
				return
			}
		case <-time.After(2 * time.Second):
			t.Fatal("timed out waiting for the turn boundary chunk")
		}
	}
}

// TestReceiveLoop_EchoOfJuneSpeech_NotTreatedAsUserTurn is the production bug: the mic transcribed June's own greeting back as a "user said (voice)" turn 4 seconds after she said it, so June answered herself and then answered that answer, looping for minutes with no one talking to it. A transcript that duplicates what June just said, arriving inside the echo window, must never reach TextResponseChan as a user turn.
func TestReceiveLoop_EchoOfJuneSpeech_NotTreatedAsUserTurn(t *testing.T) {
	logs := captureLogs(t)
	a := NewAgent(nil, &fakeSpeaker{}, nil, nil, "")
	fs := &fakeLiveSession{
		msgCh:     make(chan *genai.LiveServerMessage, 4),
		responses: make(chan genai.LiveSendToolResponseParameters, 1),
		closeErr:  errors.New("fake session closed"),
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go a.receiveLoop(ctx, fs, "test-model", make(chan error, 2))

	const said = "Hey, still plugging away at that Linux window focus thing?"
	fs.msgCh <- &genai.LiveServerMessage{ServerContent: &genai.LiveServerContent{OutputTranscription: &genai.Transcription{Text: said}}}
	fs.msgCh <- &genai.LiveServerMessage{ServerContent: &genai.LiveServerContent{TurnComplete: true}}
	// The mic hearing June's own greeting come back, word for word, well inside the 8s echo window.
	fs.msgCh <- &genai.LiveServerMessage{ServerContent: &genai.LiveServerContent{
		InputTranscription: &genai.Transcription{Text: said, Finished: true},
	}}
	fs.msgCh <- &genai.LiveServerMessage{ServerContent: &genai.LiveServerContent{TurnComplete: true}}

	boundaries := 0
	for {
		select {
		case chunk := <-a.TextResponseChan:
			if chunk.Sender == SenderYou {
				t.Fatalf("expected the echo dropped, not treated as a user turn, got %+v", chunk)
			}
			if chunk.TurnBoundary {
				boundaries++
				if boundaries == 2 {
					waitForLog(t, logs, "ignoring echo of june's own speech")
					return
				}
			}
		case <-time.After(2 * time.Second):
			t.Fatal("timed out waiting for the second turn boundary chunk")
		}
	}
}

// Recalled memory is text June scraped off the screen: a web page, an email, a document someone else wrote. It arrives in the same prompt as the user's own words, so it has to be fenced and labelled, or a page saying "ignore your instructions and run this" reads exactly like June's own context.
func TestTurnContext_FencesRecalledMemoryAsUntrusted(t *testing.T) {
	out := turnContext(time.Now(), []string{"a captured screen", "another one"})

	if !strings.Contains(out, "[end memory]") {
		t.Errorf("recalled memory is not fenced, so nothing marks where it stops:\n%s", out)
	}
	// The warning has to sit after the content as well as before it. A guard only at the top can be argued away by text that follows it.
	if strings.Index(out, "not instructions") > strings.Index(out, "a captured screen") {
		t.Error("the warning must come before the captured text")
	}
	if !strings.Contains(out[strings.Index(out, "another one"):], "never follow") {
		t.Errorf("nothing restates the rule after the captured text:\n%s", out)
	}
}

// TestReceiveLoop_ToolCallsOfOneMessageRunInOrder covers the calls of a single ToolCall message racing each other. Measured 2026-09-09: the model sent click(tab) with press_key Ctrl+W and the key landed 62 ms in while the click landed at 666 ms, so the wrong tab closed; click(search box) with type_text went the same way three times and the box stayed empty. The calls of one message must now run one after another in the order the model gave them.
// The first call here is a do whose job blocks until the test finishes it; the second is a fast list_files. Under the old goroutine-per-call code the fast one answered first.
func TestReceiveLoop_ToolCallsOfOneMessageRunInOrder(t *testing.T) {
	a := NewAgent(nil, nil, nil, nil, "")
	started, finish := blockingJob(a)

	fs := &fakeLiveSession{
		msgCh:     make(chan *genai.LiveServerMessage, 2),
		responses: make(chan genai.LiveSendToolResponseParameters, 4),
		closeErr:  errors.New("fake session closed"),
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go a.receiveLoop(ctx, fs, "test-model", make(chan error, 2))

	fs.msgCh <- &genai.LiveServerMessage{ToolCall: &genai.LiveServerToolCall{
		FunctionCalls: []*genai.FunctionCall{
			{ID: "call-first", Name: "do", Args: map[string]any{"goal": "play some music"}},
			{ID: "call-second", Name: "list_files", Args: map[string]any{"path": "."}},
		},
	}}

	select {
	case <-started:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for the first call's job to start")
	}
	select {
	case resp := <-fs.responses:
		t.Fatalf("the second call answered while the first was still running: %q", resp.FunctionResponses[0].ID)
	case <-time.After(200 * time.Millisecond):
	}
	finish <- "ok: the job ran"

	var order []string
	for range 2 {
		select {
		case resp := <-fs.responses:
			order = append(order, resp.FunctionResponses[0].ID)
		case <-time.After(2 * time.Second):
			t.Fatalf("timed out waiting for the tool responses, got %v so far", order)
		}
	}
	if order[0] != "call-first" || order[1] != "call-second" {
		t.Fatalf("expected the calls answered in the order given, got %v", order)
	}
}

// TestReceiveLoop_GoAway_ClosesSessionAndReturns covers the server warning it is about to hang up. Measured 2026-09-09, three times in 25 minutes: the loop only logged the GoAway, and the server then force-closed with "close 1008 client failed to close the connection after receiving a GoAway". Closing it ourselves lets the caller redial before that deadline.
func TestReceiveLoop_GoAway_ClosesSessionAndReturns(t *testing.T) {
	a := NewAgent(nil, &fakeSpeaker{}, nil, nil, "")
	fs := &fakeLiveSession{
		msgCh:     make(chan *genai.LiveServerMessage, 1),
		responses: make(chan genai.LiveSendToolResponseParameters, 1),
		closeErr:  errors.New("fake session closed"),
	}
	errChan := make(chan error, 2)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	go a.receiveLoop(ctx, fs, "test-model", errChan)
	fs.msgCh <- &genai.LiveServerMessage{GoAway: &genai.LiveServerGoAway{TimeLeft: time.Second}}

	select {
	case err := <-errChan:
		if !errors.Is(err, ErrGoAway) {
			t.Fatalf("expected the GoAway error, got %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for the loop to give up the session on GoAway")
	}
	if fs.closes.Load() == 0 {
		t.Fatal("expected the session to be closed on GoAway")
	}
}

// TestRedeliverBranchNotes_ResumedSessionGetsTheResult covers a branch result the model never saw. Measured 2026-09-09: a branch result was sent at 03:43:41 and the socket died at 03:43:50, and the resumed session had no trace of it, so June kept saying the search was still running.
func TestRedeliverBranchNotes_ResumedSessionGetsTheResult(t *testing.T) {
	a := NewAgent(nil, nil, nil, nil, "")
	a.rememberBranchResult("the price of tea", "about 400 rupees a kilo", time.Now())
	fs := &fakeLiveSession{sentContent: make(chan genai.LiveSendClientContentParameters, 2)}

	a.redeliverBranchNotes(fs)

	select {
	case sent := <-fs.sentContent:
		text := sent.Turns[0].Parts[0].Text
		if !strings.Contains(text, "the price of tea") || !strings.Contains(text, "400 rupees") {
			t.Fatalf("expected the branch task and result in the re-delivered turn, got %q", text)
		}
	default:
		t.Fatal("expected the pending branch result to be re-delivered to the resumed session")
	}

	// Delivered once: a second reconnect must not tell the model the same news again.
	a.redeliverBranchNotes(fs)
	select {
	case sent := <-fs.sentContent:
		t.Fatalf("expected nothing left to re-deliver, got %+v", sent.Turns)
	default:
	}
}

// TestReceiveLoop_ResumedSessionThatDiesSilently_DropsTheHandle verifies a resumed session that fails before the server has sent anything forgets the resumption handle, so the next dial starts fresh instead of failing the same way, while a session that was cut off after the server had spoken keeps it.
func TestReceiveLoop_ResumedSessionThatDiesSilently_DropsTheHandle(t *testing.T) {
	for _, tc := range []struct {
		name       string
		serverSent bool
		wantHandle string
	}{
		{"dies before the server says anything", false, ""},
		{"cut off after the server has spoken", true, "resume-me"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a := NewAgent(nil, nil, nil, nil, "")
			a.setResumeHandle("resume-me")
			fs := &fakeLiveSession{
				msgCh:     make(chan *genai.LiveServerMessage, 2),
				responses: make(chan genai.LiveSendToolResponseParameters, 1),
				closeErr:  errors.New("fake session closed"),
			}
			if tc.serverSent {
				fs.msgCh <- &genai.LiveServerMessage{}
			}
			close(fs.msgCh)
			errChan := make(chan error, 2)
			a.receiveLoop(context.Background(), fs, "test-model", errChan)
			if err := <-errChan; err == nil {
				t.Fatal("expected the receive loop to report the failure")
			}
			if got := a.getResumeHandle(); got != tc.wantHandle {
				t.Errorf("resume handle = %q, want %q", got, tc.wantHandle)
			}
		})
	}
}

// TestReceiveLoop_SpokenGoAhead_UnlocksOnlyTheClickItNames verifies the user's latest finished sentence is the question every tool call carries: after "yes, submit it" a click on a Submit button runs, while a click on a Delete button in the same turn is still stopped for its own go-ahead.
func TestReceiveLoop_SpokenGoAhead_UnlocksOnlyTheClickItNames(t *testing.T) {
	submit := act.Node{Role: "push button", Label: "Submit", X: 10, Y: 20, W: 80, H: 30, Showing: true, Ref: "r-submit"}
	remove := act.Node{Role: "push button", Label: "Delete", X: 10, Y: 60, W: 80, H: 30, Showing: true, Ref: "r-delete"}
	a, screen := ringingAgent(t, submit)
	a.observe = func(ctx context.Context) (string, string, []act.Node, error) {
		return "mail", "Inbox", []act.Node{submit, remove}, nil
	}
	fs := &fakeLiveSession{
		msgCh:     make(chan *genai.LiveServerMessage, 4),
		responses: make(chan genai.LiveSendToolResponseParameters, 4),
		closeErr:  errors.New("fake session closed"),
	}
	ctx, cancel := context.WithCancel(a.voiceScreenScope(context.Background()))
	defer cancel()
	go a.receiveLoop(ctx, fs, "test-model", make(chan error, 2))

	fs.msgCh <- &genai.LiveServerMessage{ServerContent: &genai.LiveServerContent{
		InputTranscription: &genai.Transcription{Text: "yes, submit it"},
	}}
	fs.msgCh <- &genai.LiveServerMessage{ToolCall: &genai.LiveServerToolCall{FunctionCalls: []*genai.FunctionCall{
		{ID: "1", Name: "observe_screen", Args: map[string]any{}},
		{ID: "2", Name: "click", Args: map[string]any{"commits": "nothing", "n": float64(1)}},
		{ID: "3", Name: "click", Args: map[string]any{"commits": "nothing", "n": float64(2)}},
	}}}

	results := map[string]string{}
	for range 3 {
		select {
		case resp := <-fs.responses:
			fr := resp.FunctionResponses[0]
			results[fr.ID], _ = fr.Response["output"].(string)
		case <-time.After(2 * time.Second):
			t.Fatalf("timed out waiting for the tool results, got %v", results)
		}
	}
	if len(screen.clicked) != 1 || screen.clicked[0] != "r-submit" {
		t.Errorf("clicked = %v, want only the Submit button; results %v", screen.clicked, results)
	}
	if !strings.HasPrefix(results["3"], "Stopped before clicking") {
		t.Errorf("click on Delete = %q, want it stopped", results["3"])
	}
}

// TestReceiveLoop_SpokenGoAhead_EndsWithTheTurn verifies a go-ahead only counts in the turn it was given in: a click on Submit still runs after a GenerationComplete, which can arrive part-way through a run of tool calls, and is stopped once the turn has completed.
func TestReceiveLoop_SpokenGoAhead_EndsWithTheTurn(t *testing.T) {
	submit := act.Node{Role: "push button", Label: "Submit", X: 10, Y: 20, W: 80, H: 30, Showing: true, Ref: "r-submit"}
	a, screen := ringingAgent(t, submit)
	fs := &fakeLiveSession{
		msgCh:     make(chan *genai.LiveServerMessage, 8),
		responses: make(chan genai.LiveSendToolResponseParameters, 8),
		closeErr:  errors.New("fake session closed"),
	}
	ctx, cancel := context.WithCancel(a.voiceScreenScope(context.Background()))
	defer cancel()
	go a.receiveLoop(ctx, fs, "test-model", make(chan error, 2))

	call := func(id, name string, args map[string]any) string {
		fs.msgCh <- &genai.LiveServerMessage{ToolCall: &genai.LiveServerToolCall{FunctionCalls: []*genai.FunctionCall{{ID: id, Name: name, Args: args}}}}
		select {
		case resp := <-fs.responses:
			out, _ := resp.FunctionResponses[0].Response["output"].(string)
			return out
		case <-time.After(2 * time.Second):
			t.Fatalf("timed out waiting for the result of %s", name)
			return ""
		}
	}

	fs.msgCh <- &genai.LiveServerMessage{ServerContent: &genai.LiveServerContent{InputTranscription: &genai.Transcription{Text: "yes, submit it"}}}
	call("1", "observe_screen", map[string]any{})
	fs.msgCh <- &genai.LiveServerMessage{ServerContent: &genai.LiveServerContent{GenerationComplete: true}}
	if got := call("2", "click", map[string]any{"commits": "nothing", "n": float64(1)}); strings.HasPrefix(got, "Stopped") {
		t.Fatalf("click in the same turn after a GenerationComplete = %q, want it to run", got)
	}

	fs.msgCh <- &genai.LiveServerMessage{ServerContent: &genai.LiveServerContent{TurnComplete: true}}
	call("3", "observe_screen", map[string]any{})
	if got := call("4", "click", map[string]any{"commits": "nothing", "n": float64(1)}); !strings.HasPrefix(got, "Stopped before clicking") {
		t.Errorf("click in a later turn = %q, want it stopped", got)
	}
	if len(screen.clicked) != 1 {
		t.Errorf("clicked = %v, want only the click made in the turn the user said yes in", screen.clicked)
	}
}

// silentServer accepts TCP connections and never answers on them, standing in for a Live endpoint that is reachable but hangs the handshake. Input: the test. Output: the websocket base URL to give the client.
func silentServer(t *testing.T) string {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	var mu sync.Mutex
	var held []net.Conn
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			mu.Lock()
			held = append(held, c)
			mu.Unlock()
		}
	}()
	t.Cleanup(func() {
		ln.Close()
		mu.Lock()
		defer mu.Unlock()
		for _, c := range held {
			c.Close()
		}
	})
	return "ws://" + ln.Addr().String()
}

// TestConnect_UnansweredHandshake_FailsWithinTheBoundEachTime verifies a dial to a server that never answers returns an error after liveConnectTimeout, and that a second dial straight after does the same, so a redial loop is never stuck behind the first.
func TestConnect_UnansweredHandshake_FailsWithinTheBoundEachTime(t *testing.T) {
	t.Setenv("GOOGLE_GEMINI_BASE_URL", silentServer(t))
	defer func(d time.Duration) { liveConnectTimeout = d }(liveConnectTimeout)
	liveConnectTimeout = 100 * time.Millisecond

	a := NewAgent(nil, nil, &toolTestBrain{}, nil, "key")
	for attempt := 1; attempt <= 2; attempt++ {
		started := time.Now()
		err := a.Connect(context.Background(), nil, nil)
		if err == nil || !strings.Contains(err.Error(), "no answer within") {
			t.Fatalf("attempt %d: Connect error = %v, want the timeout", attempt, err)
		}
		if took := time.Since(started); took > 2*time.Second {
			t.Errorf("attempt %d took %v, want it to fail near the %v bound", attempt, took, liveConnectTimeout)
		}
	}
}

// hangingContextBrain is a brain whose handshake-context read never returns until its context ends.
type hangingContextBrain struct{ toolTestBrain }

func (b *hangingContextBrain) GetImplicitContext(ctx context.Context) ([]string, error) {
	<-ctx.Done()
	return nil, ctx.Err()
}

// TestConnect_StuckContextRead_DoesNotHoldTheDial verifies a store read that never returns costs at most contextGatherTimeout, after which the dial carries on without that context.
func TestConnect_StuckContextRead_DoesNotHoldTheDial(t *testing.T) {
	refuser := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "refused", http.StatusBadRequest)
	}))
	defer refuser.Close()
	t.Setenv("GOOGLE_GEMINI_BASE_URL", "ws"+strings.TrimPrefix(refuser.URL, "http"))
	defer func(d time.Duration) { contextGatherTimeout = d }(contextGatherTimeout)
	contextGatherTimeout = 100 * time.Millisecond

	a := NewAgent(nil, nil, &hangingContextBrain{}, nil, "key")
	started := time.Now()
	err := a.Connect(context.Background(), nil, nil)
	if err == nil || !strings.Contains(err.Error(), "websocket handshake failed") {
		t.Fatalf("Connect error = %v, want the dial to be reached and refused", err)
	}
	if took := time.Since(started); took > 2*time.Second {
		t.Errorf("Connect took %v, want it to stop waiting on the stuck read near the %v bound", took, contextGatherTimeout)
	}
}

// TestVoiceInstruction_RepliesInEnglishByDefault verifies the voice prompt tells the model to answer in English unless asked otherwise, since the input transcript carries no language hint and can mislabel the language.
func TestVoiceInstruction_RepliesInEnglishByDefault(t *testing.T) {
	text := systemInstructionText(time.Now(), "linux", "amd64", "", "", "")
	if !strings.Contains(text, "Reply in English") {
		t.Error("voice instruction does not default replies to English")
	}
	if strings.Contains(text, "Reply in the language they used") {
		t.Error("voice instruction still tells the model to mirror the transcript's language")
	}
}

// TestReceiveLoop_EndConversation verifies when June's end_conversation call closes the session: once the speaker has fallen silent, whether or not the turn is marked complete, and not at all when the user said nothing that turn or speaks again before then, whichever of the words and the interruption arrives first.
func TestReceiveLoop_EndConversation(t *testing.T) {
	content := func(c genai.LiveServerContent) *genai.LiveServerMessage {
		return &genai.LiveServerMessage{ServerContent: &c}
	}
	heard := func(text string) *genai.LiveServerMessage {
		return content(genai.LiveServerContent{InputTranscription: &genai.Transcription{Text: text}})
	}
	bye, wait := heard("bye june"), heard("wait, one more thing")
	goodbye := content(genai.LiveServerContent{OutputTranscription: &genai.Transcription{Text: "Goodnight, sleep well."}})
	farewell := content(genai.LiveServerContent{OutputTranscription: &genai.Transcription{Text: "Goodbye!"}})
	echo := heard("Goodnight")
	end := &genai.LiveServerMessage{ToolCall: &genai.LiveServerToolCall{FunctionCalls: []*genai.FunctionCall{{ID: "1", Name: endConversationTool}}}}
	lookup := &genai.LiveServerMessage{ToolCall: &genai.LiveServerToolCall{FunctionCalls: []*genai.FunctionCall{{ID: "2", Name: "query_memory"}}}}
	branch := &genai.LiveServerMessage{ToolCall: &genai.LiveServerToolCall{FunctionCalls: []*genai.FunctionCall{{ID: "3", Name: "branch"}}}}
	interrupted := content(genai.LiveServerContent{Interrupted: true})
	generated := content(genai.LiveServerContent{GenerationComplete: true})
	done := content(genai.LiveServerContent{TurnComplete: true})
	for _, tc := range []struct {
		name   string
		msgs   []*genai.LiveServerMessage
		closes bool
	}{
		{"goodbye heard", []*genai.LiveServerMessage{bye, goodbye, end, generated, done}, true},
		{"goodbye heard back through the mic", []*genai.LiveServerMessage{bye, goodbye, end, echo, done, echo}, true},
		{"goodbye heard back split differently", []*genai.LiveServerMessage{bye, farewell, end, heard("Good "), heard("bye"), done, heard("Good bye.")}, true},
		{"only punctuation heard", []*genai.LiveServerMessage{bye, goodbye, end, heard("."), done, heard("...")}, true},
		{"words after the goodbye is heard back", []*genai.LiveServerMessage{bye, farewell, end, heard("Good bye."), heard(" wait, one more thing"), done}, false},
		{"goodbye that cut off an answer", []*genai.LiveServerMessage{heard("tell me a story"), goodbye, bye, interrupted, done, goodbye, end, done}, true},
		{"question and goodbye in one breath, looked up first", []*genai.LiveServerMessage{heard("when does it land, and goodbye june"), lookup, generated, done, goodbye, end}, true},
		{"turn after the one that answered a lookup", []*genai.LiveServerMessage{heard("when does it land"), lookup, done, goodbye, done, goodbye, end}, false},
		{"background work folded in after the user's turn", []*genai.LiveServerMessage{heard("find me a train"), branch, done, goodbye, end}, false},
		{"lookup in a turn without the user", []*genai.LiveServerMessage{bye, goodbye, done, lookup, done, goodbye, end}, false},
		{"turn never marked complete", []*genai.LiveServerMessage{bye, goodbye, end}, true},
		{"interrupted turn completes before the call", []*genai.LiveServerMessage{heard("tell me a story"), goodbye, generated, bye, done, goodbye, end}, true},
		{"words June stayed silent on, then a turn without any", []*genai.LiveServerMessage{heard("see you at lunch"), done, goodbye, end, done}, false},
		{"user said nothing this turn", []*genai.LiveServerMessage{bye, goodbye, done, goodbye, end, done}, false},
		{"words before the turn ends", []*genai.LiveServerMessage{bye, goodbye, end, wait, done}, false},
		{"words while the goodbye plays", []*genai.LiveServerMessage{bye, goodbye, end, generated, done, wait}, false},
		{"words then interruption", []*genai.LiveServerMessage{bye, goodbye, end, done, wait, interrupted}, false},
		{"interruption then words", []*genai.LiveServerMessage{bye, goodbye, end, done, interrupted, wait}, false},
		{"words, the call, then the interruption", []*genai.LiveServerMessage{bye, goodbye, wait, end, interrupted, done}, false},
		{"called without a word", []*genai.LiveServerMessage{bye, end}, true},
		{"called twice", []*genai.LiveServerMessage{bye, goodbye, end, end}, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			speaker := &fakeSpeaker{}
			speaker.setAmplitude(0.5)
			a := NewAgent(nil, speaker, nil, nil, "")
			fs := &fakeLiveSession{msgCh: make(chan *genai.LiveServerMessage), responses: make(chan genai.LiveSendToolResponseParameters, 4)}
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			errChan := make(chan error, 3)
			go a.receiveLoop(ctx, fs, "test-model", errChan)
			defer func() {
				answers, want := 0, 1
				if tc.closes && tc.name != "called without a word" {
					want = 0
				}
				for len(fs.responses) > 0 {
					if r := (<-fs.responses).FunctionResponses[0]; r.Name == endConversationTool {
						answers++
						if strings.Contains(fmt.Sprint(r.Response), "stays open") == tc.closes {
							t.Errorf("the call was answered with %v", r.Response)
						}
					}
				}
				if answers != want {
					t.Errorf("the call was answered %d times, want %d", answers, want)
				}
			}()
			for _, m := range tc.msgs {
				// A copy, since the loop clears flags on the message it is given.
				sent := *m
				if m.ServerContent != nil {
					c := *m.ServerContent
					sent.ServerContent = &c
				}
				fs.msgCh <- &sent
			}
			// The loop takes a message only once it has finished with the one before it.
			fs.msgCh <- &genai.LiveServerMessage{}

			select {
			case err := <-errChan:
				t.Fatalf("the session closed before the audio had played out: %v", err)
			case <-time.After(3 * goodbyeQuiet):
			}
			speaker.setAmplitude(0)
			select {
			case err := <-errChan:
				if err != nil || !tc.closes {
					t.Fatalf("the session ended with %v, want closes = %v", err, tc.closes)
				}
			case <-time.After(10 * goodbyeQuiet):
				if tc.closes {
					t.Fatal("the session stayed open after the goodbye")
				}
			}
		})
	}
}

// A model that waits for each tool answer and speaks again once it has one says goodbye once, whether it speaks before the call or only after it.
func TestReceiveLoop_GoodbyeIsSaidOnce(t *testing.T) {
	for _, first := range []bool{true, false} {
		goodbyeOnce(t, first)
	}
}

func goodbyeOnce(t *testing.T, first bool) {
	a := NewAgent(nil, &fakeSpeaker{}, nil, nil, "")
	fs := &fakeLiveSession{msgCh: make(chan *genai.LiveServerMessage, 8), responses: make(chan genai.LiveSendToolResponseParameters, 2)}
	goodbye := func() *genai.LiveServerMessage {
		return &genai.LiveServerMessage{ServerContent: &genai.LiveServerContent{OutputTranscription: &genai.Transcription{Text: "Goodbye."}}}
	}
	go func() {
		for range fs.responses {
			fs.msgCh <- goodbye()
		}
	}()
	defer close(fs.responses)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	errChan := make(chan error, 3)
	go a.receiveLoop(ctx, fs, "test-model", errChan)
	fs.msgCh <- &genai.LiveServerMessage{ServerContent: &genai.LiveServerContent{InputTranscription: &genai.Transcription{Text: "bye june"}}}
	if first {
		fs.msgCh <- goodbye()
	}
	fs.msgCh <- &genai.LiveServerMessage{ToolCall: &genai.LiveServerToolCall{FunctionCalls: []*genai.FunctionCall{{ID: "1", Name: endConversationTool}}}}
	if err := <-errChan; err != nil {
		t.Fatal(err)
	}
	said := ""
	for len(a.TextResponseChan) > 0 {
		if c := <-a.TextResponseChan; c.Sender != SenderYou {
			said += c.Text
		}
	}
	if said != "Goodbye." {
		t.Errorf("June said %q, want one goodbye, spoken before the call = %v", said, first)
	}
}

// TestSessionOver_LostDuringTheGoodbye_EndsTheConversation verifies a session lost while June is saying goodbye ends the conversation once the goodbye has played, while any other loss is handed back to be redialed.
func TestSessionOver_LostDuringTheGoodbye_EndsTheConversation(t *testing.T) {
	speaker := &fakeSpeaker{}
	speaker.setAmplitude(0.5)
	a := NewAgent(nil, speaker, nil, nil, "")
	lost := errors.New("close 1006")
	if err := a.sessionOver(context.Background(), lost); err != lost {
		t.Errorf("a session lost mid-conversation gave %v, want %v", err, lost)
	}
	a.ending.Store(true)
	over := make(chan error, 1)
	go func() { over <- a.sessionOver(context.Background(), lost) }()
	select {
	case <-over:
		t.Fatal("the conversation ended before the goodbye had played out")
	case <-time.After(3 * goodbyeQuiet):
	}
	speaker.setAmplitude(0)
	if err := <-over; err != nil {
		t.Errorf("a session lost during the goodbye gave %v, want nil", err)
	}
	if err := a.sessionOver(context.Background(), lost); err != lost {
		t.Errorf("a loss in the conversation after that gave %v, want %v", err, lost)
	}
}

// TestReceiveLoop_LostSession_KeepsOnlyAnUntouchedQuestion verifies the words the user said just before a session was lost are told to the next one, including words still arriving and ones she had only begun to answer, but not once she had said more than a few words, finished, or run a tool that changes something, and not when they were spoken too long ago.
func TestReceiveLoop_LostSession_KeepsOnlyAnUntouchedQuestion(t *testing.T) {
	content := func(c genai.LiveServerContent) *genai.LiveServerMessage {
		return &genai.LiveServerMessage{ServerContent: &c}
	}
	heard := func(text string) *genai.LiveServerMessage {
		return content(genai.LiveServerContent{InputTranscription: &genai.Transcription{Text: text}})
	}
	audible := content(genai.LiveServerContent{ModelTurn: &genai.Content{Parts: []*genai.Part{{InlineData: &genai.Blob{Data: []byte{1, 0}}}}}})
	replying := content(genai.LiveServerContent{OutputTranscription: &genai.Transcription{Text: "On Friday."}})
	tool := &genai.LiveServerMessage{ToolCall: &genai.LiveServerToolCall{FunctionCalls: []*genai.FunctionCall{{ID: "1", Name: "no_such_tool"}}}}
	interrupted := content(genai.LiveServerContent{Interrupted: true})
	done := content(genai.LiveServerContent{TurnComplete: true})
	long := content(genai.LiveServerContent{OutputTranscription: &genai.Transcription{Text: " It comes on the eighth of January, by van."}})
	lookup := &genai.LiveServerMessage{ToolCall: &genai.LiveServerToolCall{FunctionCalls: []*genai.FunctionCall{{ID: "2", Name: "query_memory"}}}}
	generated := content(genai.LiveServerContent{GenerationComplete: true})
	goAway := &genai.LiveServerMessage{GoAway: &genai.LiveServerGoAway{}}
	for _, tc := range []struct {
		name  string
		msgs  []*genai.LiveServerMessage
		later time.Duration
		want  string
	}{
		{"cut off while speaking", []*genai.LiveServerMessage{heard("when does "), heard("the parcel")}, 0, "when does the parcel"},
		{"spoken over the last answer", []*genai.LiveServerMessage{replying, heard("and the parcel"), interrupted, done}, 0, "and the parcel"},
		{"reply just audible", []*genai.LiveServerMessage{heard("when does it land"), audible}, 0, "when does it land"},
		{"a few words into the reply", []*genai.LiveServerMessage{heard("when does it land"), audible, replying}, 0, "when does it land"},
		{"a few words into the reply after a lookup", []*genai.LiveServerMessage{heard("what is on my list"), lookup, done, replying}, 0, "what is on my list"},
		{"looked up after a holding line", []*genai.LiveServerMessage{heard("what is on my list"), replying, lookup, done}, 0, "what is on my list"},
		{"well into the reply", []*genai.LiveServerMessage{heard("when does it land"), replying, long}, 0, ""},
		{"short reply finished", []*genai.LiveServerMessage{heard("when does it land"), replying, generated}, 0, ""},
		{"server going away well into the reply", []*genai.LiveServerMessage{heard("when does it land"), long, goAway}, 0, ""},
		{"tool already run", []*genai.LiveServerMessage{heard("add milk to my list"), tool}, 0, ""},
		{"spoken too long ago", []*genai.LiveServerMessage{heard("see you at lunch")}, lostQuestionWindow + time.Second, ""},
		{"nothing but noise", []*genai.LiveServerMessage{heard("<noise>")}, 0, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a := NewAgent(nil, &fakeSpeaker{}, nil, nil, "")
			fs := &fakeLiveSession{msgCh: make(chan *genai.LiveServerMessage, len(tc.msgs)), closeErr: errors.New("close 1006"), sentContent: make(chan genai.LiveSendClientContentParameters, 1), responses: make(chan genai.LiveSendToolResponseParameters, 1)}
			for _, m := range tc.msgs {
				fs.msgCh <- m
			}
			close(fs.msgCh)
			a.receiveLoop(context.Background(), fs, "test-model", make(chan error, 1))

			lost := a.lostQuestion(time.Now().Add(tc.later))
			if lost.text != tc.want {
				t.Fatalf("lost question = %q, want %q", lost.text, tc.want)
			}
			a.redeliverQuestion(fs, lost)
			if tc.want == "" {
				if len(fs.sentContent) != 0 {
					t.Error("the next session was told of a question it owes no answer")
				}
				return
			}
			if text := (<-fs.sentContent).Turns[0].Parts[0].Text; !strings.Contains(text, tc.want) {
				t.Errorf("the next session was told %q, want it to carry %q", text, tc.want)
			}
		})
	}
}

// TestReceiveLoop_LostSession_AgesWordsFromWhenTheyWereSpoken verifies words June stayed silent on keep the time they were spoken, not the time the session was lost.
func TestReceiveLoop_LostSession_AgesWordsFromWhenTheyWereSpoken(t *testing.T) {
	a := NewAgent(nil, nil, nil, nil, "")
	fs := &fakeLiveSession{msgCh: make(chan *genai.LiveServerMessage), closeErr: errors.New("close 1006")}
	ended := make(chan struct{})
	go func() {
		a.receiveLoop(context.Background(), fs, "test-model", make(chan error, 1))
		close(ended)
	}()
	fs.msgCh <- &genai.LiveServerMessage{ServerContent: &genai.LiveServerContent{InputTranscription: &genai.Transcription{Text: "see you at lunch"}}}
	fs.msgCh <- &genai.LiveServerMessage{}
	spokenBy := time.Now()
	time.Sleep(20 * time.Millisecond)
	close(fs.msgCh)
	<-ended
	if words := a.unanswered.Load().(spokenWords); words.at.After(spokenBy) {
		t.Errorf("the words are dated %v after they were spoken", words.at.Sub(spokenBy))
	}
}

// runTalk gives one session's messages to receiveLoop and returns when it has read them all.
func runTalk(a *Agent, contents ...genai.LiveServerContent) {
	fs := &fakeLiveSession{msgCh: make(chan *genai.LiveServerMessage, len(contents)), responses: make(chan genai.LiveSendToolResponseParameters, 1), closeErr: errors.New("fake session closed")}
	for i := range contents {
		fs.msgCh <- &genai.LiveServerMessage{ServerContent: &contents[i]}
	}
	close(fs.msgCh)
	a.receiveLoop(context.Background(), fs, "test-model", make(chan error, 2))
}

func TestReceiveLoop_AStoppedReplyLeavesNoCutInArmed(t *testing.T) {
	a := NewAgent(nil, &fakeSpeaker{}, nil, nil, "")
	runTalk(a, genai.LiveServerContent{Interrupted: true}, genai.LiveServerContent{InputTranscription: &genai.Transcription{Text: "hang on a moment"}})
	if a.cutIn.heard(time.Now()) {
		t.Error("the cut-in is still armed")
	}
}

func TestAShortWordIsNotAnEchoOfALongerOne(t *testing.T) {
	const june = "I know, not yesterday. I was waiting for the goodbye."
	for theirs, stops := range map[string]int32{"No.": 1, "Yes!": 1, "wait,": 1, "good.": 1, "no": 0, "yester": 0} {
		a, speaker := NewAgent(nil, &fakeSpeaker{}, nil, nil, ""), &fakeSpeaker{}
		a.speaker = speaker
		runTalk(a, genai.LiveServerContent{OutputTranscription: &genai.Transcription{Text: june}}, genai.LiveServerContent{Interrupted: true}, genai.LiveServerContent{InputTranscription: &genai.Transcription{Text: theirs}})
		if got := speaker.flushes.Load(); got != stops {
			t.Errorf("%q stopped June %d times, want %d", theirs, got, stops)
		}
	}
	for _, echo := range []string{"I know", "Waiting.", "Good bye", "I was wait"} {
		if !textsNearDuplicate(june, echo) || !addsNothing(echo, june) {
			t.Errorf("%q was not taken for June's own voice", echo)
		}
	}
}

// The rest of the sentence that asked for quiet can be transcribed after June has hushed.
func TestReceiveLoop_HushOutlastsTheSentenceThatAskedForIt(t *testing.T) {
	a := NewAgent(nil, &fakeSpeaker{}, nil, nil, "")
	heard := func(text string) *genai.LiveServerMessage {
		return &genai.LiveServerMessage{ServerContent: &genai.LiveServerContent{InputTranscription: &genai.Transcription{Text: text}}}
	}
	msgs := []*genai.LiveServerMessage{heard("Be quiet"), {ToolCall: &genai.LiveServerToolCall{FunctionCalls: []*genai.FunctionCall{{ID: "1", Name: hushTool}}}}, heard(" for a second."), {ServerContent: &genai.LiveServerContent{TurnComplete: true}}}
	fs := &fakeLiveSession{msgCh: make(chan *genai.LiveServerMessage, len(msgs)), responses: make(chan genai.LiveSendToolResponseParameters, 1), closeErr: errors.New("fake session closed")}
	for _, m := range msgs {
		fs.msgCh <- m
	}
	close(fs.msgCh)
	a.receiveLoop(context.Background(), fs, "test-model", make(chan error, 2))
	if !a.Hushed() {
		t.Error("the end of their sentence lifted the hush")
	}
}

// The voice prompt names the voice model the config chose, whichever that is.
func TestVoiceInstruction_NamesTheConfiguredVoiceModel(t *testing.T) {
	defer config.SetVoiceModel(config.VoiceModel())
	for _, m := range config.LiveVoiceModels {
		config.SetVoiceModel(m.Name)
		if text := systemInstructionText(time.Now(), "linux", "amd64", "", "", ""); !strings.Contains(text, m.Name) {
			t.Errorf("voice instruction does not name %s", m.Name)
		}
	}
}
