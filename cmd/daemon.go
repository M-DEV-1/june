package cmd

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"runtime/debug"
	"strconv"
	"strings"
	"time"

	"june/internal/act"
	"june/internal/actjob"
	"june/internal/agent"
	"june/internal/brain"
	"june/internal/browser"
	"june/internal/codejob"
	"june/internal/components"
	"june/internal/config"
	"june/internal/db"
	"june/internal/dream"
	"june/internal/embed"
	"june/internal/hide"
	"june/internal/inbox"
	"june/internal/ipc"
	"june/internal/ipctoken"
	"june/internal/memory"
	"june/internal/proactive"
	"june/internal/pulls"
	"june/internal/recorder"
	"june/internal/rules"
	"june/internal/spend"
	"june/internal/study"
	"june/internal/tally"
	"june/internal/tracker"
	"june/internal/util"
	"june/internal/window"
	"june/internal/work"
)

// meetingRecorder is the tray's handle on the meeting recorder. startDaemonServices assigns it once the store exists, before registerSNI runs; it stays nil if the daemon never got that far, and every read of it is nil-safe.
var meetingRecorder *recorder.Recorder

// DaemonPort is the loopback port the daemon binds and every client in this package dials. Overridable via JUNE_PORT so a second daemon (a test, a dry run) can run beside the live one without fighting it for the port. Defaults to 6942.
var DaemonPort = func() string {
	if p := os.Getenv("JUNE_PORT"); p != "" {
		return p
	}
	return "6942"
}()

// pickPlacedWindow chooses which of the shell's windows the tracker.UseWindowPlacer wiring should answer for a node's window. A title alone can miss: Teams' title carries a live memory count that changes between the listing that read it and the click that verifies it, so the exact string the tracker asks for by then names nothing. The pid it also carries names the right process regardless of what its title has become, so it is tried first: the exact title among that pid's windows, then the pid's focused window, then its only window. The exact title across every window, the placer's old behaviour, is what is left when the pid itself is 0 or matches nothing. Input: the open windows the shell extension reports, the pid the accessibility bus gave for the node's connection, and the title the accessibility bus read for its window. Output: the chosen window and true, or false when nothing matches.
func pickPlacedWindow(windows []window.Window, pid uint32, title string) (window.Window, bool) {
	var byPid []window.Window
	if pid != 0 {
		for _, w := range windows {
			if w.Pid == pid {
				byPid = append(byPid, w)
			}
		}
	}
	for _, w := range byPid {
		if w.Title == title {
			return w, true
		}
	}
	for _, w := range byPid {
		if w.Focused {
			return w, true
		}
	}
	if len(byPid) == 1 {
		return byPid[0], true
	}
	for _, w := range windows {
		if w.Title == title {
			return w, true
		}
	}
	return window.Window{}, false
}

// pingHandler answers with this process's build identity — the client compares it against its own to detect a daemon that's been running since before the most recent rebuild (see checkDaemonBuildMismatch in root.go). Extracted as a named function so it's testable in isolation from the rest of the daemon's mux.
// A daemon that is quitting answers 503 {"quitting":true,"pid":N} instead. It holds the port through its slow steps, the recording's close and the activity flush, for up to a minute or more after its window has gone; answered 200, a click on June in that time found it alive, asked it for a window it no longer had, and nothing appeared however often the user clicked. With the pid the client can start the June that follows it (see startAfterQuit), and `june --quit` can wait for it.
func pingHandler(w http.ResponseWriter, r *http.Request) {
	if goingAway() {
		writeLifecycleJSON(w, http.StatusServiceUnavailable, map[string]any{"quitting": true, "pid": os.Getpid()})
		return
	}
	w.WriteHeader(http.StatusOK)
	w.Write([]byte(buildIdentity))
}

// maxDeriveStateNotes bounds how many relevance-ranked notes feed the 5-minute working-state derive, instead of the full notes table.
// concealSettle is how long the daemon waits after telling the hover to take itself off the screen, before the picture is taken. The instruction reaches the window over the event stream it is already reading, and the compositor needs one frame to redraw without it; a tenth of a second is about six frames.
const concealSettle = 100 * time.Millisecond

const maxDeriveStateNotes = 10

// maxDeriveStateEpisodes bounds how many tracked episodes the change gate reads to build its app-and-window-title signature. Two hundred: this store logged at most 60 episodes in its busiest hour on 2026-09-04, so it covers well over the ten-minute window the gate compares across, and the signature is a set so reading extra rows only costs the query.
const maxDeriveStateEpisodes = 200

func runDaemon(ctx context.Context, shutdownObs func(context.Context) error) error {
	slog.Info("Starting June Daemon...")

	// port binding instance lock to prevent double spawning
	listener, err := net.Listen("tcp", "127.0.0.1:"+DaemonPort)
	if err != nil {
		// A bind failure must say so on stderr and exit non-zero. Returning nil made the process exit 0, so systemd called a restart a success and the /ping that followed was answered by the old daemon still running the old build.
		fmt.Fprintln(os.Stderr, "june: "+bindFailure(DaemonPort, err))
		// A port another socket holds is the ordinary second start beside a running daemon, so it is a warning; a port the system refused is not, and stays an error.
		level := slog.LevelError
		if portInUse(err) {
			level = slog.LevelWarn
		}
		slog.Log(ctx, level, "daemon not started: could not bind its port", "port", DaemonPort, "error", err, "in_use", portInUse(err), "refused", portRefused(err))
		return fmt.Errorf("bind daemon port %s: %w", DaemonPort, err)
	}

	setCrashLog()
	runDaemonSupervisor(ctx, listener)
	return nil
}

// bindFailure says why the daemon's port could not be bound. Input: the port and the error net.Listen returned. Output: one line for the user.
// Not every failure is another daemon: on Windows, Hyper-V, WSL and Docker reserve ranges of ports at boot, and a bind inside one is refused with nothing listening there at all, so blaming a running daemon sent the user looking for a process that did not exist.
func bindFailure(port string, err error) string {
	switch {
	case portInUse(err):
		// The advice to quit it from here cannot reach a June another account is running.
		if message, other := otherAccountProblem(port, pingOnce); other {
			return message
		}
		return fmt.Sprintf("port %s is already in use, most likely by another June daemon that is still running (%s): %v", port, stopDaemonHint, err)
	case portRefused(err):
		return fmt.Sprintf("the system refused port %s, which is not another June daemon holding it. %s (%v)", port, portRefusedHint(port), err)
	}
	return fmt.Sprintf("could not listen on port %s: %v", port, err)
}

// setCrashLog has the runtime write a fatal panic to crash.log in the data directory as well as to stderr. junew.exe is built without a console and has no stderr at all, so without this a crash leaves no trace anywhere.
func setCrashLog() {
	path := filepath.Join(config.DataDir(), "crash.log")
	f, err := os.OpenFile(path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0600)
	if err != nil {
		slog.Warn("could not open the crash log; a fatal panic will reach stderr only", "path", path, "error", err)
		return
	}
	defer f.Close() // SetCrashOutput keeps its own duplicate of the file.
	if err := debug.SetCrashOutput(f, debug.CrashOptions{}); err != nil {
		slog.Warn("could not set the crash log; a fatal panic will reach stderr only", "path", path, "error", err)
	}
}

// startDaemonServices wires up all background services and the IPC HTTP server.
// The caller owns listener lifetime; on error the caller is responsible for closing it.
// The returned stop func shuts down the server and closes the db — safe to call once.
// The returned *tracker.Daemon allows the tray to pause/resume tracking.
func startDaemonServices(ctx context.Context, listener net.Listener) (stop func(), daemonOut *tracker.Daemon, err error) {
	startTime := time.Now()
	// The throwaway HOMEs agy runs in that a killed daemon or a failed removal left in the temp directory are swept off the startup path. Only ones untouched for hours go, so a run this daemon starts meanwhile is never one of them.
	go agent.SweepAgyHomes()
	// The config is loaded before the store is opened: a config from a June older than first-run setup has its setup_done decided on load by whether a store is already there (see config.LoadConfig), and opened first, the store a new install's first daemon creates would count as one from an earlier June and skip setup.
	appConfig := config.LoadConfig()
	store, err := db.New(filepath.Join(config.DataDir(), "db"))
	if err != nil {
		slog.Error("failed to init db", "error", err)
		return nil, nil, err
	}

	// The query_store tool's description carries the store's own schema and the vocabulary of every column that holds only a handful of values. It is read here rather than written into the tool, because a written one goes stale silently: the hand-written version claimed notes.kind included "action_item" when the real value is "action", and a query counting open action items returned zero against twenty-five real ones.
	if schema, err := store.DescribeSchema(ctx); err != nil {
		slog.Warn("could not read the store's schema for the query tool", "error", err)
	} else {
		agent.SetStoreSchema(schema)
	}

	trackerImpl, err := tracker.New()
	if err != nil {
		slog.Error("failed to init tracker", "error", err)
		store.Close()
		return nil, nil, err
	}

	// Every unattended job reads its model through config.BackgroundModel, so the choice lives in the config file rather than in each call site. Without this they all run on DefaultBackgroundModel.
	config.SetBackgroundModels(appConfig.BackgroundModels)
	// The Live model the voice session dials is a choice rather than a constant: 3.1 answers in about two seconds with one tone, 2.5 takes five to eight and carries affective dialog and proactive audio. A name the config gets wrong falls back to the default rather than dialling a model that does not exist.
	if appConfig.LiveModel != "" && !config.SetVoiceModel(appConfig.LiveModel) {
		slog.Warn("unknown live voice model in config, using the default", "model", appConfig.LiveModel, "using", config.VoiceModel())
	}

	apiKey := os.Getenv("GEMINI_API_KEY")
	// The brain the owner chose is known before anything can call one.
	agent.UseConfig(appConfig)

	// geminiQuota is the free-tier daily request ceiling shared by every Gemini-routed brain in this function — the summarizer's own direct calls below, plus evening close/morning brief and dream further down — persisted under the data dir so it survives a daemon restart; see internal/brain/quota.go. None of these are the interactive ask (that path lives in internal/agent and calls Gemini directly, bypassing this package), so everything here is metered as background, not asks.
	geminiQuota := brain.NewQuotaState(config.DataDir())
	geminiQuotaOpts := brain.DefaultQuotaOptions()

	// brainUsage keeps what each provider says about the user's own allowance, so the brain picker can draw a bar per brain. Codex fills it from the rate-limit headers of every response June already makes; Claude is read from its OAuth usage endpoint when the picker is opened; Gemini's is computed from geminiQuota below. It persists under the data dir beside brain_quota.json, so the bars are there the moment the window opens after a restart.
	brainUsage := brain.NewUsageStore(config.DataDir())
	agent.SetUsageRecorder(brainUsage)
	// A Claude row an earlier run greyed out stays greyed until something clears it; telling the agent when it was greyed lets a login the user renewed in the meantime clear it on the first look. A mark from before its time was kept is dated now, so only a login written after this start counts.
	if snap, ok := brainUsage.Get(agent.ProviderClaude); ok && snap.SignedOut {
		at := snap.SignedOutAt
		if at.IsZero() {
			at = time.Now()
		}
		agent.NoteClaudeRefused(at)
	}

	// Every Exa or Tavily call web_search makes files its own row on the same token ledger a model call does, so the cost view shows a search counting against the account's quota. See defaultWebSearch and recordSearchUse in internal/agent/websearch.go.
	fileUse := func(u db.TokenUse) {
		storeCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if _, err := store.AddTokenUse(storeCtx, u); err != nil {
			slog.Warn("could not file a token use", "provider", u.Provider, "error", err)
		}
	}
	agent.SetSearchUsageRecorder(fileUse)
	spend.Record = func(u spend.Use) {
		fileUse(db.TokenUse{Provider: u.Provider, Model: u.Model, Channel: u.Purpose, InputTokens: u.In, CachedTokens: u.Cached, OutputTokens: u.Out, Rounds: 1, DurationMS: u.Took.Milliseconds(), Estimated: u.Estimated})
	}

	meetingRecorder = recorder.New(ctx, config.DataDir(), store, apiKey)

	// The embedding server below answers only /v1/embeddings, so it cannot write the working state; this is a second llama-server on its own port running the instruction-tuned GGUF, spawned on the first derive and reaped when it goes idle. Built ahead of the summarizer because, with no Gemini key, it is what the memory duties run on.
	var textEngine *embed.TextEngine
	usesLocalText := appConfig.UsesLocalText(apiKey)
	if usesLocalText {
		textEngine = embed.NewTextEngine(appConfig)
	}
	if usesLocalText && textEngine == nil {
		slog.Warn("no local text model configured (local_text.model_path / dream.model_path), the working-state derive stays on the metered API")
	}
	// localMemory is a machine with no Gemini key and a local text model: every memory duty that is text in and text out runs on the local model. Before, the whole summarizer was built only with a key, so a configured local model was never launched, the working state was never derived and the memory compiled to raw activity logs only (2026-10-03). memoryOn is whether the memory duties have anything to run on at all.
	localMemory := apiKey == "" && textEngine != nil
	memoryOn := apiKey != "" || localMemory || agent.ServerChosen()
	if !memoryOn {
		slog.Warn("no GEMINI_API_KEY and no local text model: memory is kept as raw activity logs, with no working state, threads or notes")
	}

	// Built with or without a key: without one it has no Gemini client, and a duty runs only on a backend installed below.
	summarizer, err := memory.NewGeminiSummarizer(apiKey)
	if err != nil {
		slog.Warn("failed to init summarizer, semantic memory disabled", "error", err)
	}
	if summarizer != nil {
		// Set before anything is watched, so nothing reaches Gemini while the owner's own server is their choice.
		own := tally.Wrap(config.BrainServer, brain.FromConfig(config.BrainConfig{Provider: config.BrainServer}, ""), store)
		summarizer.SetOwnServer(func() memory.TextBackend {
			if !agent.ServerChosen() {
				return nil
			}
			return func(ctx context.Context, prompt string) (string, error) {
				text, err := own(ctx, prompt)
				return brain.StripFence(text), err
			}
		})
		// The summarizer's own direct Gemini calls (ReconcileNotes, AttributeThreads, DeriveState, ConsolidateNotes) count against the same shared daily cap as every other background brain here, rather than running unmetered.
		summarizer.SetRequestGate(&geminiRequestGate{state: geminiQuota, opts: geminiQuotaOpts})
		// The compiler otherwise reads the user's name off a calendar entry and files them as somebody they met.
		summarizer.SetIdentity(func(ctx context.Context) string {
			entries, err := store.PersonalContext(ctx)
			if err != nil {
				return ""
			}
			for _, e := range entries {
				if e.Subject == "identity" {
					return e.Content
				}
			}
			return ""
		})
	}
	// A nil *GeminiSummarizer passed straight in would be a non-nil Summarizer, and the first flush would call through it and crash the daemon. With nothing to run the duties on, the compiler keeps the raw activity log rather than failing a model call on every flush.
	var compilerLLM memory.Summarizer
	if summarizer != nil && memoryOn {
		compilerLLM = summarizer
	}
	compiler := memory.NewCompiler(compilerLLM, store)

	// The embedding engine is the local llama-server child process, and only that: there is no API-backed embedder any more. It stays nil when no local embedder is configured, which is what the shutdown path and the /embed IPC handler key off, and means no semantic half at all — HybridSearch already falls back to lexical-only when Store has no embedder/vector index set.
	embedEngine := embed.NewEngine(appConfig.Embed)
	nameServer := embed.NewNameServer()
	hide.Use(hide.Local{Begin: nameServer.Begin, People: func(ctx context.Context) []string {
		entries, _ := store.PersonalContext(ctx)
		return recorder.PersonNames(entries)
	}})
	if embedEngine == nil {
		slog.Warn("no local embedder configured (embed.llama_server / embed.model_path), hybrid search degrades to lexical-only")
	}

	// The text server yields to a whisper decode and does not climb back on until it is done. The embedding server stays: measured on this card, it holds 662 MiB of 4096 against whisper-medium's ~2.2 GB, so the two fit together with room over, and evicting it only cost every embed that arrived during a decode — hybrid search fell back to lexical and the reconcile sweep dropped its work. The text server is the one that does not fit: 1851 MiB, which with whisper on the card leaves nothing for the embedder.
	// A decode that still runs out of memory is redone on the CPU by RunWhisper, so keeping the embedder resident costs a slow transcription at worst, never a lost one.
	recorder.SetGPUReleaser(func() bool {
		return textEngine.StopIfIdle()
	})
	textEngine.SetGPUGate(recorder.GPUBusy)

	if embedEngine != nil {
		if err := store.SetVectorIndex(ctx, config.LocalEmbedDim, appConfig.Embed.Floor()); err != nil {
			slog.Warn("failed to init vector index, hybrid search degrades to lexical-only", "error", err)
		} else {
			store.SetEmbedder(&embedderAdapter{inner: embedEngine})
			// The floor the act run reference block scores past screen questions against, on the same embedder's scale as the vector index's.
			store.SetActRunSimilarityFloor(appConfig.Embed.ActRunFloor())

			go everyAfter(ctx, 0, vectorSweepEvery, "vector-sweep", func() { sweepVectors(ctx, store, embedEngine) })
		}
	}

	eventChan := make(chan tracker.Activity, 100)
	daemon := tracker.NewDaemon(trackerImpl, 2*time.Second, time.Duration(appConfig.Tracker.DwellTime)*time.Millisecond, appConfig.Tracker.Blocklist, eventChan)
	// Paused before the loop starts, so not one window is read: until first-run setup is done, which POST /setup/complete resumes it for, and while the user has it paused, which a restart, a quit or a reboot does not undo. The pause is taken up before setup is looked at, so one for a while still ends on time, but its end never turns observation on before setup is done (see pauseControl.watch).
	pauses.bind(daemon, func() bool { return !setupWaits() })
	userPaused := pauses.restore()
	switch {
	case !appConfig.SetupDone && !appConfig.Window:
		daemon.Pause()
		slog.Info(`first-run setup is not finished, and it runs in June's window, which "window": false turns off; screen observation stays paused until Resume Observation in the tray, or POST /resume, turns it on`)
	case !appConfig.SetupDone:
		daemon.Pause()
		slog.Info("first-run setup is not finished, so screen observation stays paused until it is")
	case userPaused:
		slog.Info("screen observation stays paused, as the user left it", "until", pauses.pausedUntil())
	}

	// June watches the microphone rather than the meeting apps: a call is the one thing that always takes it, and watching it needs no list of which applications count as a meeting.
	if appConfig.Meetings.OfferEnabled() || appConfig.Meetings.AutoRecord {
		go recorder.WatchForMeetings(ctx, meetingRecorder, appConfig.Meetings.AutoRecord, daemon.IsPaused)
	}

	// prompt for screenshot permission up front (Linux portal), for a look the user asks for and for the pictures OCR reads on this machine, rather than a portal dialog appearing mid-use.
	// Blocks on the dialog, so run it off the startup path. No-op on other platforms.
	if (summarizer != nil && apiKey != "") || daemon.CanOCR() {
		go tracker.WarmUpScreenshotPermission(ctx)
	}

	daemon.SetInCall(meetingRecorder.Active)
	daemon.SetSeenAgain(compiler.SeenAgain)
	// tracker loop entry point
	go daemon.Start(ctx)

	// unlessPaused leaves out a job June runs of her own accord while she is paused, which she is until first-run setup is done.
	unlessPaused := func(job func()) func() {
		return func() {
			if !daemon.IsPaused() {
				job()
			}
		}
	}

	// hourly safety-net flush: catches long idle sessions where no new activities fire.
	// Metered, because ForceFlush has no minimum-buffer gate: two minutes of captured activity is enough to pay for one attribution call, plus a ReconcileNotes call when the attribution names an identity.
	go everyMetered(ctx, store, daemon.IsPaused, time.Hour, "safety-net-flush", func() {
		if compiler != nil {
			compiler.ForceFlush(ctx)
		}
	})

	// roll up fine-grained summaries older than 7 days into daily digests every 12 h.
	// skipped when the memory duties have nothing to run on: no Gemini key and no local text model.
	if summarizer != nil && memoryOn {
		compactor := memory.NewCompactor(summarizer, store)
		// Metered: one Digest call per day-group older than seven days that has not been rolled up yet, so a restart that finds a backlog pays for it again.
		go everyMetered(ctx, store, daemon.IsPaused, 12*time.Hour, "episodic-compaction", func() {
			if err := compactor.Compact(ctx, 7*24*time.Hour); err != nil {
				slog.Error("episodic compaction failed", "error", err)
			} else {
				slog.Info("episodic compaction complete")
			}
		})

		// consolidate the notes table every 6 h: merge near-duplicates and drop transient task detail that leaked in as "facts."
		noteCompactor := db.NewNoteCompactor(summarizer, store)
		// Metered: Compact calls the model whenever there are at least twenty fact notes, which on a real store is always, so every restart bought one call.
		go everyMetered(ctx, store, daemon.IsPaused, 6*time.Hour, "note-consolidation", func() {
			if err := noteCompactor.Compact(ctx); err != nil {
				slog.Error("note consolidation failed", "error", err)
			} else {
				slog.Info("note consolidation complete")
				// The new facts have no vectors until a sweep.
				sweepVectors(ctx, store, embedEngine)
			}
		})

		// recompute the working-state cache from recent summaries + notes.
		// The tick stays at five minutes, but memory.StateGate decides whether the call is actually made: at least ten minutes since the last derive, and either a window the user was not in before or enough new summaries to be worth re-reading. Before this gate every tick that found a single new summary made an API call, which is how one unattended job spent a 500-request day by noon on 2026-09-04.
		var gate memory.StateGate
		if !usesLocalText {
			// A cloud derive spends the user's plan, so the next one waits until the last has been read.
			gate.LastRead = store.ContextReadAt
		}
		// The ten-minute floor belongs to the store, not to this process: an empty gate let the first tick of every restart through however recently the state had been derived, so a day of june-restart cycles bought a derive call each. The working state's own updated_at is when the last derive succeeded, so the loop starts from there and the first tick inside the floor records it in the gate instead of calling the model.
		var lastDerive time.Time
		if at, err := store.MemoryAsOf(ctx, "working_state"); err != nil {
			slog.Warn("could not read when the working state was last derived, the first tick will derive", "error", err)
		} else {
			lastDerive = at
		}
		go every(ctx, 5*time.Minute, "working-state-derive", unlessPaused(func() {
			now := time.Now()
			// The window starts at the last derive, or one interval back on the first tick, so the signature describes the episodes this derive would actually be covering.
			since := lastDerive
			if since.IsZero() {
				since = now.Add(-memory.StateInterval)
			}
			// Both gate reads are checked rather than ignored: a failing read used to yield an empty signature and a zero count, which match the cached values, so the gate said no and the working state went stale with nothing logged.
			episodes, err := store.EpisodesInWindow(ctx, since, now, maxDeriveStateEpisodes)
			if err != nil {
				slog.Error("working-state derive skipped: could not read the recent episodes", "error", err)
				return
			}
			windows := make([]string, 0, len(episodes))
			for _, e := range episodes {
				windows = append(windows, e.App+"|"+e.Title)
			}
			signature := memory.EpisodeSignature(windows)
			// A running total rather than a count since the last derive, so the gate can measure how many arrived between one derive and the next.
			summaryCount, err := store.CountSummariesSince(ctx, time.Time{})
			if err != nil {
				slog.Error("working-state derive skipped: could not count the summaries", "error", err)
				return
			}
			// The store says a derive already ran inside the floor, so this tick records that moment and this tick's material in the gate and spends nothing. From the next tick on the gate has its own history and decides on its own.
			if !lastDerive.IsZero() && now.Sub(lastDerive) < memory.StateInterval {
				gate.Derived(lastDerive, signature, summaryCount)
				return
			}
			if !gate.ShouldDerive(now, signature, summaryCount) {
				return
			}
			recent, _ := store.RecentSummaries(ctx, 10)
			// prepend concurrent live threads so the working state reflects everything in flight (watching + coding), not just the latest summary.
			liveThreads, _ := store.GetLiveThreads(ctx, 6)
			threadLines := make([]string, 0, len(liveThreads))
			for _, t := range liveThreads {
				if t.State != "" {
					threadLines = append(threadLines, fmt.Sprintf("Ongoing %s — %s: %s", t.Kind, t.Subject, t.State))
				} else {
					threadLines = append(threadLines, fmt.Sprintf("Ongoing %s — %s", t.Kind, t.Subject))
				}
			}
			recent = append(threadLines, recent...)
			// relevance-gated, not the whole notes table — same fix GetImplicitContext already applies for identity notes.
			noteStrings, _ := store.RelevantNotes(ctx, strings.Join(recent, " "), maxDeriveStateNotes)
			if !usesLocalText {
				redact(recent)
				redact(noteStrings)
			}
			state, err := summarizer.DeriveState(ctx, recent, noteStrings)
			if err != nil {
				slog.Warn("working-state derive failed", "error", err)
				return
			}
			if state != "" {
				if err := store.SetWorkingState(ctx, state); err != nil {
					slog.Error("set working state failed", "error", err)
				}
			}
			// Only a derive that produced something moves the gate on, so a failed call does not start the ten-minute floor running and lose the change that earned it.
			gate.Derived(now, signature, summaryCount)
			lastDerive = now
		}))
	}

	// proactive seams: the evening close writes June's diary for the day and the morning brief meets the first activity after the configured hour. One goroutine, per-minute condition checks, everything best-effort.
	// These duties are unattended, so they run on the background model like every other one: config.TextModel's free tier allows 20 requests a day against DefaultBackgroundModel's 500, and dreaming alone ticks every five minutes all night. No Job* name exists for the proactive duties yet, and BackgroundModel degrades a name it does not know to DefaultBackgroundModel, which is the model wanted here — naming it "proactive" means a later entry in background_models pins it without another change here.
	// askAgent answers /ask questions the same way the CLI's text-eval path does: no mic/speaker (text only), the daemon's own store as the ContextReader, no compiler (buffer context isn't needed here).
	askAgent := agent.NewAgent(nil, nil, store, nil, apiKey)
	askAgent.Browser = browser.New(filepath.Join(config.DataDir(), "browser"))
	// The window's asks and the live voice session spend the interactive share of the same daily Gemini count the nightly jobs are held to, so the reserve is real.
	askAgent.SetRequestGate(&geminiRequestGate{state: geminiQuota, opts: geminiQuotaOpts, forAsks: true})
	// meteredJobBrain builds the brain one unattended duty answers through: the router's providers in order, cfg's own provider first, each on the background model config.BackgroundBrainConfig picks for job and metered against the shared Gemini quota. Codex answers through the ask agent's own ChatGPT login, which is the only way it can answer a prompt. Input: the duty's brain config and its background-model job name. Output: the routed, tallied brain.
	codexAsker := agent.CodexBrain{Agent: askAgent}
	meteredJobBrain := func(cfg config.BrainConfig, job string) brain.Brain {
		build := func(provider string) brain.Brain {
			c := cfg
			if provider != cfg.Provider {
				// A model and a binary pinned for the configured provider belong to that provider's namespace; handing a Gemini model name to the Claude CLI names nothing it has. The provider being handed on to uses its own default instead.
				c.Model, c.Binary = "", ""
			}
			c.Provider = provider
			// The tally is inside the routing rather than around it, so a duty that was handed on is counted against the provider that actually answered it and not against the one that refused. A job round is filed under the same name, for the same reason (see routedJobModel).
			return reportAnswerer(brainProviderName(c), tally.Wrap(brainProviderName(c), brain.Metered(config.BackgroundBrainConfig(c, job), apiKey, geminiQuota, false, geminiQuotaOpts, codexAsker), store))
		}
		// cfg.Provider is asked first: a background_brains entry pins a duty to a plan on purpose, and the router's global order must not answer it somewhere the user did not choose.
		return spend.Named(strings.ReplaceAll(job, "_", " "), brain.RoutedFor(cfg.Provider, build))
	}
	// One accessor over the config the request goroutines share, so POST /settings writing ClaudeUsageFromLogin and the /brains and /usage handlers reading it are not touching the same struct from several goroutines at once. It is made here, ahead of the duties, because they read the picked brain through it.
	liveConfig := ipc.NewLiveConfig(&appConfig, config.ReadConfig, config.SaveConfig)
	// The tray's status line, POST /resume and a pause that ends by itself read whether observation waits for setup as it is now, since finishing setup does not restart June.
	setupWaits = func() bool {
		c := liveConfig.Get()
		return !c.SetupDone && c.Window
	}
	go pauses.watch(ctx)
	// The config file is the switch for start-on-login: make the on-disk login entry agree with it on every daemon start, so a config edited by hand (or an entry left behind by an older build) is corrected here rather than drifting. Windows' own startup switch is read first, and a change made there is taken into the config (see reconcileAutostart).
	reconcileAutostart(liveConfig)
	// liveJobBrain is meteredJobBrain on the brain picked in Settings as it is when the duty runs, not as it was at startup: built once here, a pick or a switch back to automatic moved the asks at once but left minutes, dreams and the brief on the old brain until the next start, while Settings already named the new one. Input: the duty's background-model job name. Output: the brain.
	liveJobBrain := func(job string) brain.Brain {
		return func(ctx context.Context, prompt string) (string, error) {
			return meteredJobBrain(liveConfig.Get().Brain, job)(ctx, prompt)
		}
	}
	// dutyBrain is the brain picked in Settings for one duty, which must give the plain name its tokens are filed under.
	dutyBrain := func(name string) brain.Brain { return spend.Named(name, liveJobBrain("proactive")) }
	// Every memory duty the config names a provider for is pointed at it here; a duty named nowhere stays on the Gemini API. StripFence is applied because three of these duties parse the answer as JSON and a CLI login wraps JSON in a markdown fence where the SDK could simply be told to answer in JSON, and this is the one place that knows a CLI is involved.
	if summarizer != nil {
		// A background summary whose Gemini call comes back 429 or 503 goes through the router rather than being lost.
		summarizer.SetBackgroundFallback(memory.TextBackend(liveJobBrain("memory_fallback")))
		if textEngine != nil {
			// This is what takes the five-minute working-state job off the user's free-tier daily request allowance. A derive the local model cannot answer — the card is held by a whisper decode, or the server would not start — goes through the router instead of being lost. A background_brains entry for the same job overrides both, because naming a provider in the config is the more deliberate act.
			summarizer.SetJobBackend(config.JobWorkingState, memory.TextBackend(fallThrough(textEngine.Generate, liveJobBrain(config.JobWorkingState))))
		}
		if !usesLocalText {
			summarizer.SetJobBackend(config.JobWorkingState, memory.TextBackend(liveJobBrain(config.JobWorkingState)))
		}
		if localMemory {
			// With no key the compiler's own duties run on the local model too: attributing a flush to threads, reconciling the notes it names, and the periodic consolidation and compaction. They are not handed on to the router when the local model cannot answer — a flush happens many times an hour and each would be a full command-line run on the user's plan — and a duty that fails keeps its raw activity log and runs again on its next tick.
			local := memory.TextBackend(func(ctx context.Context, prompt string) (string, error) {
				text, err := textEngine.Generate(ctx, prompt)
				return brain.StripFence(text), err
			})
			for _, job := range []string{config.JobEpisodeSummary, config.JobPersonalContext, config.JobNoteConsolidation, config.JobEpisodicCompaction} {
				summarizer.SetJobBackend(job, local)
			}
			slog.Info("no GEMINI_API_KEY: the memory duties run on the local text model", "jobs", []string{config.JobWorkingState, config.JobEpisodeSummary, config.JobPersonalContext, config.JobNoteConsolidation, config.JobEpisodicCompaction})
		}
		for job, cfg := range appConfig.BackgroundBrains {
			jobBrain := meteredJobBrain(cfg, job)
			summarizer.SetJobBackend(job, func(ctx context.Context, prompt string) (string, error) {
				text, err := jobBrain(ctx, prompt)
				return brain.StripFence(text), err
			})
			slog.Info("background duty routed to its own brain", "job", job, "provider", brainProviderName(cfg))
		}
	}
	// Meeting minutes previously built their own unmetered brain per meeting; pinning to the meeting-minutes job's own model (as defaultBrain did unmetered) and metering it against the same shared quota means an unattended write-up spends the day's allowance in the same place it always spent it, just counted now.
	// Minutes go through the router like every other duty. They used to be one brain with a Codex-only hand-over behind them, which caught nothing once Codex itself was at its monthly limit: on 2026-09-15 a broken Antigravity login lost every write-up while Grok and Claude sat signed in on the same machine.
	meetingRecorder.SetBrain(liveJobBrain(config.JobMeetingMinutes))
	scheduler := proactive.New(store, dutyBrain("diary"), proactive.NotifySend, appConfig.Proactive)
	// The evening close makes two brain calls, so its deadline is sized from the limit this machine's config puts on one of them rather than from a fixed number.
	scheduler.SetBrainTimeout(appConfig.Brain.Timeout())
	// Every other notice is posted straight to the desktop's notification service, carrying the buttons a macOS reminder carries: Open in June, Done, In an hour, This evening, Tomorrow. Presses arrive back over the session bus, so nothing blocks waiting for one, and a machine with no session bus falls back to notify-send.
	scheduler.SetNotifier(proactive.NewNotifier(ctx))
	// "Open in June", and a click on the notification body itself, do what the tray's own Open June item does.
	scheduler.SetOpenWindow(func() {
		authedDaemonGet("http://127.0.0.1:" + DaemonPort + "/window?action=open")
	})
	// "Done" on a task notice closes it through the daemon's own POST /tasks/{id}/done, so a task ticked off from a notification takes the one path that already knows a task the user typed in from an action item a meeting raised.
	scheduler.SetTaskDone(func(ctx context.Context, id string) error {
		url := "http://127.0.0.1:" + DaemonPort + "/tasks/" + id + "/done"
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, strings.NewReader(`{"done":true}`))
		if err != nil {
			return err
		}
		req.Header.Set("Content-Type", "application/json")
		ipctoken.Attach(req, ipctoken.DefaultPath())
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			return err
		}
		defer resp.Body.Close()
		if resp.StatusCode == http.StatusNotFound {
			return fmt.Errorf("closing task %s: %w", id, proactive.ErrTaskGone)
		}
		if resp.StatusCode != http.StatusOK {
			return fmt.Errorf("closing task %s answered %s", id, resp.Status)
		}
		return nil
	})
	// Sunday-only: render the week's self-accounting log, then run the distillation study pass over the same replay/trace material evals/main.go's track 6 uses — on the daemon's own main brain (claude-cli sonnet by default), which deliberately rides the user's Claude workday window rather than running overnight.
	scheduler.SetWeeklyStudy(func(ctx context.Context, now time.Time) error {
		if err := tally.RunWeeklyLog(ctx, store, now); err != nil {
			slog.Warn("weekly system log failed", "error", err)
		}
		replays, traces := weeklyStudyMaterial(config.DataDir())
		if len(replays) == 0 && len(traces) == 0 {
			slog.Info("weekly distillation study skipped: no replays and no dream traces to read")
			return nil
		}
		if res, err := study.Study(ctx, dutyBrain("weekly study"), replays, traces, filepath.Join(config.DataDir(), "study")); err != nil {
			slog.Warn("weekly distillation study failed", "error", err)
		} else {
			slog.Info("weekly distillation study complete", "replays", res.ReplaysRead, "traces", res.TracesRead, "lessons_added", res.LessonsAdded)
		}
		return nil
	})
	scheduler.Paused, scheduler.InCall = daemon.IsPaused, meetingRecorder.Active
	learned := rules.New(store, func(says string) {
		scheduler.Say(proactive.Notice{Title: "June learned something (see Settings)", Body: says, Place: "settings", Kind: "note", Actions: proactive.OpenOnly})
	})
	scheduler.Press, scheduler.Less = learned.Press, learned.Less
	go scheduler.Run(ctx)

	// overnight dreaming: while the machine idles on mains between the dream hour and the morning brief, test the diary's accumulated hypotheses, adopt new ones, rewrite the understanding doc, and leave a morning report in the diary. Judge-only this slice — every call goes to the brain.
	dreamBriefHour, _ := appConfig.Proactive.Hours()
	// The dream brain gets the dream job's own background model and the same routing the configured-dream-brain branch below gets, since a night of stages left on config.TextModel spends the next day's 20 requests before the morning brief runs.
	dreamer := dream.New(store, liveJobBrain(config.JobDream), dream.Probes{
		OnAC:              recorder.OnACPower,
		SessionLocked:     tracker.SessionLocked,
		RecorderQuiescent: meetingRecorder.Quiescent,
		InputIdle:         tracker.InputIdle,
	}, appConfig.Dream.DreamHour(), dreamBriefHour)
	// Touching this file makes the next tick dream immediately, gates bypassed — the way to watch a run without leaving the machine.
	dreamer.ForceMarker = filepath.Join(config.DataDir(), "dream-now")
	dreamer.Blocked = tracker.Blocklisted
	dreamer.Also = func(place string) string {
		if pulls.Reads(place) {
			return pulls.Offer
		}
		return ""
	}
	// Night traces: every dream brain call's raw reply lands in <data>/dreams/<night>.jsonl as raw material for a later distillation pass.
	dreamer.DataDir = config.DataDir()
	// A dream brain of its own (grok, agy) frees the night from the Claude window curfew, since it spends none of the user's Claude usage.
	if p := appConfig.Dream.Brain.Provider; p != "" {
		// On the Gemini API the night runs on the model config.BackgroundModel names for the dream job, and a provider that is spent or signed out hands the stage on to the next one the router offers.
		dreamer.SetBrain(meteredJobBrain(appConfig.Dream.Brain, config.JobDream))
		dreamer.CurfewExempt = p != config.BrainClaudeCLI
	}
	// Nightly dual-run: a local Gemma shadows the primary dream brain on the same prompts, replies logged for comparison, never acted on. The daemon owns the llama-server child for exactly one night's run — started before the stages, stopped after. The binary is the same llama-server the embedder already runs (appConfig.Embed.LlamaServer); a config with a dream model_path but no embed.llama_server falls back to PATH.
	// The shadow loads the same local model, so it is off when the local text model is.
	if appConfig.Dream.ModelPath != "" && usesLocalText {
		port := appConfig.Dream.DreamPort()
		binary := appConfig.Embed.LlamaServer
		if binary == "" {
			binary = "llama-server"
		}
		dreamer.ShadowLifecycle = dream.NewLlamaServerLifecycle(binary, appConfig.Dream.ModelPath, port, appConfig.Dream.Device)
		dreamer.Shadow = tally.Wrap("llama-shadow", spend.Named("dream shadow", brain.LlamaServer(fmt.Sprintf("http://127.0.0.1:%d", port), 600)), store)
		if embedEngine != nil {
			dreamer.GPUReleaser = embedEngine.StopIfIdle
		}
	}
	go every(ctx, 5*time.Minute, "dreaming", unlessPaused(func() { dreamer.Tick(ctx) }))

	// age out old episode JPEGs every 24 hours. Screen text is no longer cleared here: all captured text ever recorded is only 7.4 MB, and it is the source of truth for memory, so there is no storage reason to lose it.
	go every(ctx, 24*time.Hour, "episode-aging", func() {
		const keepImagesFor = 14 * 24 * time.Hour
		// JPEGs are the storage hog. Older versions stored pictures of windows: drop every one older than two weeks and keep its text.
		dropped, err := store.AgeEpisodeImages(ctx, keepImagesFor)
		if err != nil {
			slog.Error("episode image aging failed", "error", err)
		} else {
			slog.Info("episode image aging complete", "dropped_jpegs", dropped)
		}
		// The night's traces and replay artifacts are aged on the same tick: nothing else pruned them, and the Sunday study globs the whole directory every week.
		removed, err := ageDreamArtifacts(config.DataDir(), dreamArtifactRetention)
		if err != nil {
			slog.Error("dream artifact aging failed", "error", err)
		} else {
			slog.Info("dream artifact aging complete", "removed_files", removed)
		}
	})

	var ingestEpisode func(context.Context, tracker.Activity)
	if compiler != nil {
		ingestEpisode = compiler.Ingest
	}
	go drainEpisodes(ctx, eventChan, store.WriteEpisode, ingestEpisode)

	// IPC token: every handler below except /ping requires it (see requireIPCToken) — without this, any local process (or, since browsers can reach 127.0.0.1, any webpage) could read the store, ask questions as the user, or toggle tracking. Regenerated on every startup so a leftover/stale process's copy stops working.
	ipcToken, err := ipctoken.Generate(ipctoken.DefaultPath())
	if err != nil {
		slog.Error("failed to generate IPC auth token, daemon IPC will be unreachable", "error", err)
	}
	auth := func(h http.HandlerFunc) http.HandlerFunc { return requireIPCToken(ipcToken, h) }
	// authAsking is auth for the requests that come with or just before a question, which start the embedding server early and keep it for a while. The window's own reads must not, or the server would never stop.
	authAsking := func(h http.HandlerFunc) http.HandlerFunc {
		return auth(func(w http.ResponseWriter, r *http.Request) {
			if embedEngine != nil {
				embedEngine.MarkClientPresence(ctx)
			}
			h(w, r)
		})
	}

	// The window's read routes draw on the same store the daemon writes, on the compiler's buffer for what the user has been working on, and on the tracker's own read for the window in front right now.
	// What the user is in the middle of, which restartBlocker reads (see busyState): every asker is counted, so an answer being written holds off a restart nobody asked for.
	busy := &busyState{}
	ipcServer := ipc.New(countedAsker{inner: askAgent, busy: busy}, store, func() []tracker.Activity {
		if daemon.IsPaused() {
			return nil
		}
		return compiler.GetCurrentBuffer()
	}, daemon.WindowInFront)
	eventServer.Store(ipcServer)
	// June's own hover is drawn over whatever the user was looking at, so a picture of the screen taken while it is up has June's card sitting in the middle of the thing the question was about. The window takes itself off the screen for the moment the picture is taken and puts itself back exactly as it was — a window already hidden stays hidden, so this costs nothing when the hover is not up.
	// ponytail: a fixed settle wait rather than an acknowledgement from the window. The instruction reaches it over the event stream in a millisecond or two and the compositor needs a frame to redraw; if that ever proves too short the window should answer that it is hidden and this should wait for that instead.
	tracker.SetScreenGuard(func() func() {
		if !ipcServer.Subscribed(time.Minute) {
			return nil
		}
		// Every capture pays the settle wait, not only the ones taken while June's window is in front: during a computer-use job the target application holds the focus while the hover stays up over it with its live steps, and a guard keyed on focus left the hover in every picture the job took (found 2026-09-10). A window already hidden ignores the instruction, so the cost when the hover is down is the wait alone.
		ipcServer.Tell("conceal")
		time.Sleep(concealSettle)
		return func() { ipcServer.Tell("reveal") }
	})
	// The faces both windows show for what the daemon is doing on its own: a meeting being captured, and the nightly run.
	meetingRecorder.AddStateObserver(func() {
		ipcServer.Announce("recording", onOff(meetingRecorder.Active()))
		if meetingRecorder.Active() {
			// June's bar shows a running call by itself, so the desktop is told only when no window is there.
			if !ipcServer.Subscribed(time.Minute) {
				go proactive.Notify("audio-input-microphone", "Recording meeting", "June is recording. Stop it from the tray when the call ends.")
			}
			go ipcServer.StreamMeetingLevels(meetingRecorder)
		}
	})
	ipcServer.Recordings = meetingRecorder.Recordings
	meetingRecorder.AddWriteUpObserver(func() { ipcServer.Announce("meetings", "") })
	go daemon.WatchSight(ctx, filepath.Join(config.DataDir(), "sight-trouble-told"), func(text string) { proactive.Notify("dialog-warning", "I can't see your screen properly", text) })
	dreamer.OnNight = func(running bool) { ipcServer.Announce("dreaming", onOff(running)) }

	// A proactive moment goes to June's own card in the hover window when a window is there to show it, and falls back to the desktop's notifications only when none has been listening for a minute. Returning false is what makes that fallback happen, so a window that has just gone away does not swallow the notice.
	proactive.SetNoticeSender(func(n proactive.Notice) bool {
		if !ipcServer.Subscribed(time.Minute) {
			return false
		}
		// A notice that carries its own answers (the meeting recorder's) hands them to the window as buttons; the field-by-field copy keeps the two packages from importing each other.
		buttons := make([]ipc.NoticeButton, len(n.Actions))
		for i, a := range n.Actions {
			buttons[i] = ipc.NoticeButton{Key: a.Key, Label: a.Label}
		}
		ipcServer.Notice(ipc.Notice{Title: n.Title, Body: n.Body, Place: n.Place, ID: n.ID, Kind: n.Kind, Action: n.Action, Until: n.Until, Actions: buttons, Expires: n.Expires})
		return true
	})

	// A routine the user runs from the window's own Run button answers 202 and delivers its result as a notice, the same way the scheduler's tick on that routine does — through the scheduler's own say, so it falls back to a desktop notification when no window is listening.
	ipcServer.SetSay(func(n ipc.Notice) {
		scheduler.Say(proactive.Notice{Title: n.Title, Body: n.Body, Place: n.Place, ID: n.ID, Kind: n.Kind, Action: n.Action, Until: n.Until})
	})

	// point_at rings through the same overlay path POST /overlay uses, so the extension has one thing to listen to. One agent answers every ask, so the ring itself says nothing about which question drew it; the server names the ask running at that moment (see ipc.Server.DrawingAsk) and the overlay event goes out under that id, so a client watching /events can tie the ring to the question.
	askAgent.Point = func(x, y, w, h int, label string) error {
		return ipcServer.Ring(ipcServer.DrawingAsk(), x, y, w, h, label)
	}
	askAgent.Hold = func(x, y, w, h int, label string) error {
		return ipcServer.Hold(ipcServer.DrawingAsk(), x, y, w, h, label)
	}
	askAgent.Draw = ipcServer.Draw
	// A press through the real pointer is shown first as the overlay's pointer flying to the same point, under the same ask id as a ring would be.
	askAgent.Tap = func(x, y int, label string) error {
		return ipcServer.Tap(ipcServer.DrawingAsk(), x, y, label)
	}
	// show_marks marks through the same overlay path, one rect per observed item, labelled with the item's own number so the marks line up with what observe_screen just listed.
	askAgent.Marks = func(items []act.Item) error {
		rects := make([]ipc.OverlayRect, len(items))
		for i, it := range items {
			rects[i] = ipc.OverlayRect{X: it.X, Y: it.Y, W: it.W, H: it.H, Label: strconv.Itoa(it.N)}
		}
		return ipcServer.Marks(ipcServer.DrawingAsk(), rects)
	}
	// press_key, click_at and scroll_at drive the keyboard and pointer through the desktop portal, which asks the user to allow remote control the first time its session opens. The session opens on the first tool call that needs it, not here, so nobody sees that dialog until a task actually has to press a key or click a point the accessibility tree cannot reach; the grant is then restored from a token in the data directory, so the dialog is asked once rather than on every restart.
	askAgent.UsePortalInput(config.DataDir())
	// The bundled GNOME Shell extension, when the user has installed it and logged in again, raises another application's window on request; switch_window asks it first and falls back to the shell's own search through the portal keyboard when it is not there.
	// dbus.ConnectSessionBus has no timeout of its own and this runs while the IPC port is bound but nothing is accepting on it yet, so a wedged session bus used to hang startup past the client's ten-second readiness poll and print "daemon spawn failed: timed out" for a daemon that was merely stuck here. The dial is off the startup path entirely now, and lateRaiser is what the agent and the shutdown hold in the meantime, so nothing waits on it and nothing is assigned behind their backs when it finishes.
	windowRaiser := &lateRaiser{}
	askAgent.UseWindowRaiser(windowRaiser)
	// The same extension is the only thing on a Wayland desk that knows where a window is, so the tracker's listings are placed from its frame rectangles; until it answers, or on a desk without it, the tracker falls back to guessing from window size.
	// The same list says which window the compositor has in front, which is the window observe_screen reads: the accessibility bus's own idea of focus drifts between two windows of one application.
	tracker.UseWindowList(windowRaiser.List)
	tracker.UseFocusReader(func(ctx context.Context) (pid uint32, title string, ok bool) {
		windows, err := windowRaiser.List(ctx)
		if err != nil {
			return 0, "", false
		}
		for _, win := range windows {
			if win.Focused {
				return win.Pid, win.Title, true
			}
		}
		return 0, "", false
	})
	tracker.UseWindowPlacer(func(ctx context.Context, pid uint32, title string) (x, y, w, h int, ok bool) {
		windows, err := windowRaiser.List(ctx)
		if err != nil {
			return 0, 0, 0, 0, false
		}
		win, ok := pickPlacedWindow(windows, pid, title)
		if !ok || win.W <= 0 || win.H <= 0 {
			return 0, 0, 0, 0, false
		}
		return win.X, win.Y, win.W, win.H, true
	})
	go func() {
		raiser, err := window.New()
		if err != nil {
			slog.Warn("window raiser unavailable, switch_window will use the keyboard path", "error", err)
			return
		}
		windowRaiser.publish(raiser)
	}()
	// Codex answers asks the window routes to it by calling the ChatGPT backend directly with the user's own login, running the same tools through the same gate as the Gemini text path.
	ipcServer.AddBrain("codex", countedAsker{inner: agent.CodexBrain{Agent: askAgent}, busy: busy})
	// Claude answers through the Claude Code command line on the user's own subscription, with June's tools offered to it over MCP, so working on the screen does not depend on Codex's smaller monthly allowance.
	ipcServer.AddBrain("claude", countedAsker{inner: agent.ClaudeBrain{Agent: askAgent}, busy: busy})
	// Antigravity answers through the agy command line on the user's own Google plan, with June's tools offered to it over MCP the same way Claude gets them. The brain id is "antigravity" because that is the id GET /brains publishes and the window's picker posts back; the CLI it runs is called agy.
	ipcServer.AddBrain("antigravity", countedAsker{inner: agent.AgyBrain{Agent: askAgent}, busy: busy})
	// Without this line GET /brains offers Gemini while POST /ask refuses the name with a 400, which is what the window's picker hit on 2026-09-05. It is Gemini alone, not the routed default: a conversation pinned to Gemini on a machine with no key was answered by Antigravity under Gemini's name (2026-10-03), where it now says this brain has no key.
	ipcServer.AddBrain("gemini", countedAsker{inner: agent.GeminiBrain{Agent: askAgent}, busy: busy})
	ipcServer.AddBrain(agent.ProviderServer, countedAsker{inner: agent.ServerBrain{Agent: askAgent}, busy: busy})

	// A long computer-use goal runs as a job in the daemon rather than inside one HTTP request (see internal/actjob): it plans, takes one checked step at a time, and can be stopped, paused, answered and resumed. Its rounds go to a plain prompt-in, text-out brain, never through an ask — an ask would run a second tool loop inside the job's own — and its steps go through the ask's own gated tool path, so the tool gate and the stop line have one copy.
	// The default is the daemon's own configured brain, metered and tallied like every other call it makes; the CLI logins are offered by name so the same goal can be run on each and the cost compared. No API-key path is ever picked by default.
	// A round is filed under whichever provider answered it; one that nobody answered is filed under the configured brain, or "routed" when none is picked and the router chose.
	unanswered := brainProviderName(appConfig.Brain)
	if appConfig.Brain.Provider == "" {
		unanswered = "routed"
	}
	actModels := map[string]actjob.Model{"default": routedJobModel(unanswered, dutyBrain("job"))}
	for _, provider := range []string{config.BrainClaudeCLI, config.BrainAgyCLI, config.BrainGrokCLI, config.BrainServer} {
		actModels[provider] = actjob.FromPromptFunc(provider, spend.Named("job", brain.FromConfig(config.BrainConfig{Provider: provider}, apiKey)))
	}
	// askAgent is the job runner's executor, and it also carries the past-run reference block a job plans against: the runner picks that up by asserting actjob.Referencer off the executor it was given, so nothing here passes it explicitly. Asserted at compile time because a silent failure of that assertion looks exactly like a job with no history to plan against, which is what it did before 2026-09-12.
	var _ actjob.Referencer = askAgent
	// The work list reads the session files of Claude Code and Codex; its first scan runs in the background.
	claudeDir := os.Getenv("CLAUDE_CONFIG_DIR")
	if home, err := os.UserHomeDir(); err == nil && claudeDir == "" {
		claudeDir = filepath.Join(home, ".claude")
	}
	workList := work.New(store, filepath.Join(claudeDir, "projects"), config.DataDir())
	scheduler.Waits = func(ctx context.Context) bool {
		list, err := workList.List(ctx, work.DefaultDays)
		return err != nil || list.Headline.NeedsYou > 0
	}
	askAgent.SessionEnd = workList.Said
	// A step pressed on a notice, the page or the box is asked as a question that carries other people's words: June reads her memory and changes nothing.
	workList.Why = ipc.StepSentence
	workList.Press, workList.Less = learned.Press, learned.Less
	workList.Asker = func(ctx context.Context, q string) (string, error) {
		tr, err := askAgent.AskToPrepare(ctx, q, nil)
		ipcServer.RecordTokenUse(tr, "", "step")
		return tr.Answer, err
	}
	// Texts June prepares before a press are asked from her memory alone, without a look at the screen, and counted under a name of their own.
	workList.AskerAhead = func(ctx context.Context, q string) (string, error) {
		tr, err := askAgent.AskFromMemory(ctx, q)
		ipcServer.RecordTokenUse(tr, "", "prepared step")
		return tr.Answer, err
	}
	workList.Ahead = func() bool { return !liveConfig.Get().Proactive.PrepareOff }
	workList.Recording = func() bool { return meetingRecorder != nil && meetingRecorder.Active() }
	scheduler.SetTaskWorth(workList.Known, workList.Worth)
	scheduler.SetStep(workList.TextStep, func(item, label string, done func(text, note string, err error)) error {
		return workList.Take(context.WithoutCancel(ctx), item, label, func(made work.Ready, err error) { done(made.Text, made.Note, err) })
	})
	askAgent.Waits = func(ctx context.Context) []agent.Waiting {
		var waits []agent.Waiting
		for _, it := range workList.Waits(ctx) {
			// A reviewed pull request asks nothing that words can answer, and its sentence comes from somebody else's change.
			if it.Source == "review" {
				continue
			}
			waits = append(waits, agent.Waiting{ID: it.ID, Dir: it.Dir, Question: it.Question})
		}
		return waits
	}
	ipcServer.Waiting = askAgent.WaitingBlock
	// Not counted as a press, since the model does it and what it reads could ask for it.
	askAgent.PutOff = func(ctx context.Context, item string) error { return workList.SetMark(ctx, item, work.MarkHidden) }
	workList.ReadCodex(util.CodexHome())
	workList.Raise = windowRaiser.ByPid
	drafts := &inbox.Service{Store: store, Paused: daemon.IsPaused, Brain: dutyBrain(spend.Requests), Changed: func() { go workList.Refresh(ctx) }}
	drafts.Review = func(context.Context, string) (string, bool, error) { return "", false, errors.New("code jobs are off") }
	drafts.Prepare = func(ctx context.Context, question string, links []string) (string, error) {
		tr, err := askAgent.AskToPrepare(ctx, question, links)
		ipcServer.RecordTokenUse(tr, "", spend.Requests)
		return tr.Answer, err
	}
	jobEvents := busy.trackJobs(ipc.ActEmitter(ipcServer))
	actRunner := actjob.New(store, askAgent, actModels, "default", func(ev actjob.Event) {
		jobEvents(ev)
		// The work list shows a job only while it waits for the owner, so these are the events that change it.
		if ev.Kind == "question" || ev.Kind == "answered" || ev.Kind == "done" {
			go workList.Refresh(ctx)
		}
		go tellDrafts(ctx, drafts, ev)
	})
	drafts.Start = func(ctx context.Context, d db.Draft) (string, error) {
		goal := inbox.SendGoal(d)
		askAgent.ApproveSend(goal, d.Reply, d.Name(), inbox.Shown(d))
		job, err := actRunner.Start(ctx, goal, actjob.Opts{Window: d.Place})
		if err != nil {
			askAgent.EndSend(goal)
		}
		return job, err
	}
	drafts.Stop = func(d db.Draft) bool {
		_ = actRunner.Stop(d.Job)
		return askAgent.EndSend(inbox.SendGoal(d))
	}
	workList.Waiting, workList.Paused = actRunner.Waiting, daemon.IsPaused
	workList.Brain = func(ctx context.Context, prompt string) (string, error) {
		return dutyBrain("main page")(ctx, hide.Secrets(prompt))
	}
	// Every tool call a job makes is filed with the ask's and the voice session's, under path "act" and the job's id as its turn.
	actRunner.UseJobContext(func(ctx context.Context, id string) context.Context {
		return agent.WithTurnID(agent.WithToolRecorder(ctx, ipc.JobToolRecorder(store)), id)
	})
	actJobs := ipc.NewActJobs(actRunner)
	workList.Changed = ipcServer.WorkChanged
	workList.Listening = func() bool { return ipcServer.Subscribed(0) }
	kept := pulls.Open(filepath.Join(config.DataDir(), "reviews.json"))
	workList.Reviews = kept.Records
	ahead := &pulls.Watcher{Store: kept, Press: learned.Press, Less: learned.Less, Changed: func() { go workList.Refresh(ctx) }, PerDay: reviewsPerDay,
		Why: func(err error) string {
			if errors.Is(err, pulls.ErrNoRoom) {
				return "The disk is too full for it."
			}
			return cmp.Or(ipc.StepSentence(err), "The coding tool did not start. Check that it is installed and up to date.")
		},
		Tell: func(why string) { go proactive.Notify("dialog-warning", "June cannot review pull requests now", why) },
		Busy: func() bool { return daemon.IsPaused() || meetingRecorder.Active() }}
	emitCode := ipc.CodeEmitter(ipcServer)
	codeJobs, err := codejob.New(store, filepath.Join(config.DataDir(), "jobs"), func(j codejob.CodeJob, moved bool) {
		if !j.Ask.Quiet {
			emitCode(j)
		}
		if moved {
			go workList.Refresh(ctx)
		}
	})
	if err != nil {
		slog.Error("code jobs are off: could not load them", "error", err)
	} else {
		codeJobs.Usual = func() []string { return append([]string{liveConfig.Get().CodeTool}, workList.Tools(ctx)...) }
		askAgent.CodeJobs, ipcServer.CodeJobs = codeJobs, codeJobs
		workList.StartJob = func(ctx context.Context, goal, dir string) error {
			_, err := codeJobs.Start(ctx, goal, dir, "")
			return err
		}
		review := reviewer(codeJobs, workList.Dirs, filepath.Join(config.DataDir(), "jobs"), func() config.ReviewConfig { return liveConfig.Get().Review })
		drafts.Review = account(review, kept)
		ahead.Review = func(ctx context.Context, url string, before *pulls.Verdict) (pulls.Verdict, bool, error) {
			return review(context.WithValue(ctx, quietKey{}, true), url, before)
		}
		// June looks for pull requests only when a habit that says so runs, which the owner has said yes to.
		ipcServer.ReviewPulls = func() { go ahead.Look(ctx) }
	}
	go workList.Run(ctx)
	askAgent.AnswerJob = ipc.JobAnswer(actJobs, ipcServer.CodeJobs)
	drafts.Run(ctx)
	// A job the last daemon left in flight is never picked up by itself: resuming one moves things on the user's screen, so it waits to be asked for by name.
	if unfinished, err := store.UnfinishedActJobs(ctx); err == nil {
		for _, job := range unfinished {
			if strings.HasPrefix(job.ID, db.CodeJobPrefix) {
				continue
			}
			slog.Info("act job left unfinished; POST /act/{id}/resume picks it up", "job", job.ID, "goal", job.Goal, "state", job.State)
		}
	}

	// A routine asks through the same tool-calling path the window's /ask uses, so "when Vexil replies about the venue" can look at the screen and the store rather than answer from a bare prompt.
	ipcServer.Prepare = askAgent.AskToPrepare
	scheduler.SetRoutineAsk(func(ctx context.Context, r db.Routine) (string, error) {
		return ipcServer.AskRoutine(ctx, r, askAgent.AskUnattended)
	})

	// local http for IPC between the daemon and its clients (window, tray, the june command)
	mux := http.NewServeMux()

	brainLimits := brainLimitsFrom(brainUsage, geminiQuota, liveConfig, geminiQuotaOpts)

	// The local-features downloader is made here rather than with its routes, because the restart guard asks it whether a download is running and the shutdown stops it.
	exeDir := ""
	if exe, err := os.Executable(); err == nil {
		exeDir = filepath.Dir(exe)
	}
	features := components.New(components.Options{
		DataDir:      config.DataDir(),
		ExeDir:       exeDir,
		UpdateConfig: liveConfig.Update,
		Publish: func(typ, id, text, detail string, failed bool) {
			ipcServer.Publish(ipc.Event{ID: id, Type: typ, Text: text, Detail: detail, Failed: failed})
		},
	})

	registerDaemonRoutes(mux, routeDependencies{
		work:            workList,
		inbox:           drafts,
		reviews:         ahead,
		rules:           learned,
		ctx:             ctx,
		auth:            auth,
		authAsking:      authAsking,
		daemon:          daemon,
		ipcServer:       ipcServer,
		actJobs:         actJobs,
		store:           store,
		apiKey:          apiKey,
		meetingRecorder: meetingRecorder,
		scheduler:       scheduler,
		liveConfig:      liveConfig,
		brainLimits:     brainLimits,
		appConfig:       appConfig,
		startTime:       startTime,
		features:        features,
		exeDir:          exeDir,
		restartBlocker:  restartBlocker(features, busy),
		busy:            busy,
	})

	server := &http.Server{
		// Every CORS preflight is answered in front of the routes; see withPreflight for why it cannot be a route of its own.
		Handler: withPreflight(mux, auth),
		// A header-read bound, and only that: WriteTimeout stays zero because /events holds its response open for as long as a window is listening. Ten seconds is long enough for any local caller to finish a request line and short enough that a process opening connections and never finishing one does not hold them.
		ReadHeaderTimeout: 10 * time.Second,
	}

	go func() {
		if err := server.Serve(listener); err != nil && err != http.ErrServerClosed {
			slog.Error("daemon ipc server failed", "error", err)
		}
	}()

	// Names the tray mark as the desktop window's dock icon (GNOME otherwise shows a generic gear); never fatal. It runs here, after Serve, rather than on the way up: it writes a .desktop file and execs gtk-update-icon-cache, and doing that between binding the port and accepting on it meant a slow exec held every client's readiness poll on a port that was bound but answering nothing.
	if err := installDesktopEntry(); err != nil {
		slog.Warn("failed to install desktop entry", "error", err)
	}

	// The desktop window runs as the daemon's child, so the login entry starts one thing and stopping the daemon takes the window with it. It is started here, last, because the window reads the IPC token file once at startup: started any earlier it would read the token of the daemon that just exited, and every request it made would be refused for the life of the window.
	// Its life is ended by stop below and not by the daemon's context, because a restart keeps the window up after that context has ended (see stop).
	runWindow(context.WithoutCancel(ctx), appConfig.Window)
	// The window starts hidden. It is shown when the start was a click (--open) or a restart the user asked for (the marker it leaves), and on every start until first-run setup is done, since a paused June waiting on setup has nothing else to show the user that it needs them.
	if appConfig.Window && (openWindowOnStart || !appConfig.SetupDone) {
		go openWhenWindowListens(ctx, ipcServer, openWindowOnStart, func() bool { return liveConfig.Get().SetupDone })
	}

	stop = func() {
		shuttingDown.Store(true)
		// Every step here gets a bound, because shutdown runs them one after another and a step that never finishes keeps the process alive holding port 6942, which is the one thing that stops the next daemon from starting.
		// A quit takes the window down first, so it goes the moment it is asked to. A restart keeps it up, saying "Restarting June…", through the recording's close and the activity flush, which after a busy hour can take most of a minute: the replacement's window only comes up once this process has exited, and taking this one down first left no sign of June at all for that long.
		if !restartWanted.Load() {
			stopWindow()
		}
		// A recording in progress is closed first, before anything it depends on goes away. Nothing did this until a daemon restart on 2026-09-01 abandoned a meeting fourteen minutes in.
		// Five seconds: this stops the audio capture, closes mic.wav and system.wav, and calls the tray's state observer, which emits over D-Bus. All of it is local and takes milliseconds; the bound is there for a wedged session bus, not for the work.
		within("closing the running meeting recording", 5*time.Second, func() {
			if meetingRecorder != nil {
				if _, err := meetingRecorder.StopForShutdown(); err != nil {
					slog.Warn("could not close the running meeting recording on shutdown", "error", err)
				}
			}
		})
		// The compiler's activity buffer is written out next, before the store it writes into is closed. It is otherwise flushed only on the hourly tick, so a logout or an june-restart lost up to an hour of activity — the same loss the recorder above was given a shutdown step for on 2026-09-01.
		// The context is not the root one: SIGTERM has already cancelled the root context by the time stop() runs, and a flush started with it would fail on its first query. It carries the same deadline as the bound, so a flush that runs out of time stops at its next call rather than being left behind writing into a store this function is about to close.
		within("flushing the activity buffer", shutdownFlushBound, func() {
			if compiler != nil {
				flushCtx, cancelFlush := context.WithTimeout(context.Background(), shutdownFlushBound)
				defer cancelFlush()
				compiler.ForceFlush(flushCtx)
			}
		})
		// Local features downloading or installing stop next. A restart never finds one running, as restartBlocker refuses it; a quit does, and a component part-way into place is finished rather than left half-replaced.
		// Code jobs' processes are killed before the store they are saved in closes.
		if codeJobs != nil {
			within("stopping code jobs", 10*time.Second, codeJobs.Close)
		}
		within("stopping local feature downloads", featureStopBound, func() {
			closeCtx, cancelClose := context.WithTimeout(context.Background(), featureStopBound)
			defer cancelClose()
			features.Close(closeCtx)
		})
		stopWindow()
		// The event streams are ended first: Shutdown waits for open handlers but never cancels their requests, so a daemon with the window connected would otherwise hold its port for the whole timeout and the next daemon could not bind.
		ipcServer.CloseStreams()
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		server.Shutdown(shutdownCtx)
		// The embedding server is this process's child and must never outlive it — a stranded llama-server holds ~600 MB and the port the next daemon needs.
		// Ten seconds: Close interrupts the child and waits up to five for it to exit before sending SIGKILL, then waits for the reap. That is its own five plus room for the kill, so this bound only fires if the child is unkillable.
		within("stopping the embedding server", 10*time.Second, func() {
			textEngine.Close()
			nameServer.Close()
			if embedEngine != nil {
				embedEngine.Close()
			}
		})
		// Five seconds: database/sql's Close waits for every connection in use to come back, and the daemon's background sweeps — vector reconciliation, note consolidation, episodic compaction — hold one for the length of their query. Five is long enough for a statement to finish and short enough that a sweep caught mid-flight does not keep the port bound.
		// The Antigravity processes asks keep alive are this daemon's children too; left running they would hold June's tool server and answer nobody. Three seconds: the kills are immediate, and CloseAgySession waits up to two and a half for their throwaway HOMEs to be removed once the processes are gone.
		within("stopping the agy sessions", 3*time.Second, askAgent.CloseAgySession)
		within("closing the store", 5*time.Second, func() { store.Close() })
		// The window raiser's session-bus connection is this process's too, so it is released here rather than left to process exit. Two seconds: closing a D-Bus connection is local and takes microseconds; the bound is there for a wedged bus, not for the work.
		within("closing the window raiser", 2*time.Second, func() {
			if err := windowRaiser.close(); err != nil {
				slog.Warn("could not close the window raiser's bus connection", "error", err)
			}
		})
	}

	return stop, daemon, nil
}

// onOff is "on" for true and "off" for false, the two words an announce event carries.
func onOff(b bool) string {
	if b {
		return "on"
	}
	return "off"
}
