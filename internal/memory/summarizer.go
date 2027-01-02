package memory

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"june/internal/util"
	"maps"
	"slices"
	"strings"
	"sync"

	"google.golang.org/genai"

	"june/internal/config"
	"june/internal/hide"
	"june/internal/obs"
	"june/internal/spend"
	"june/internal/tracker"
)

// GeminiSummarizer implements Summarizer via the genai SDK. Other providers can implement the same interface later.
type GeminiSummarizer struct {
	client *genai.Client
	// identity, when set, returns who the user is (the personal-context "identity" entry) so the attribution prompt can say it. Without it the model reads a calendar entry naming the user and writes them up as somebody they met.
	identity func(context.Context) string
	// backendMu guards jobBackends, backgroundFallback and gate, which the daemon installs after the background goroutines that read them have already started.
	backendMu sync.RWMutex
	// jobBackends holds the backend answering each background duty, keyed by config.Job* name. A duty with no entry calls the Gemini API directly, which is what every duty did before this map existed. See SetJobBackend.
	jobBackends map[string]TextBackend
	// backgroundFallback, when set, answers a background prompt whose Gemini call came back 429 or 503. See SetBackgroundFallback.
	backgroundFallback TextBackend
	// gate, when set, is checked before every direct Gemini request this summarizer makes. See SetRequestGate.
	gate RequestGate
	// own, when set, returns the owner's own model server while that is their choice, and nil otherwise. See SetOwnServer.
	own func() TextBackend
}

// SetOwnServer tells the summarizer how to find the owner's own server. While it returns a backend every text duty is written there and no picture is sent anywhere. It is asked at each call, so a new choice holds from the next one. The daemon sets it before any duty runs.
func (g *GeminiSummarizer) SetOwnServer(own func() TextBackend) { g.own = own }

// SetIdentity gives the summarizer a way to look up who the user is at prompt time. It is a lookup rather than a string because the entry can be corrected mid-session.
func (g *GeminiSummarizer) SetIdentity(lookup func(context.Context) string) {
	g.identity = lookup
}

// SetRequestGate installs the check every direct Gemini request runs first, so this summarizer's calls count against the same shared daily quota as the daemon's other Gemini-routed brains. A nil gate (the default) leaves every call unmetered.
func (g *GeminiSummarizer) SetRequestGate(gate RequestGate) {
	g.backendMu.Lock()
	defer g.backendMu.Unlock()
	g.gate = gate
}

// gateFn reads the installed request gate under the lock, for the same reason stateBackendFn does: a background goroutine must never race the daemon installing one.
func (g *GeminiSummarizer) gateFn() RequestGate {
	g.backendMu.RLock()
	defer g.backendMu.RUnlock()
	return g.gate
}

// allow checks the installed gate, if any, before a call spends a request on model. Output: nil when the call may proceed.
func (g *GeminiSummarizer) allow(model string) error {
	if gate := g.gateFn(); gate != nil {
		return gate.Allow(model)
	}
	return nil
}

// errNoModelText is what text returns when the model answered with no text at all. Callers wrap it with their own duty name, so the message a caller produces is unchanged from when each of them checked the candidate list itself.
var errNoModelText = errors.New("empty response from model")

// SetJobBackend points one background duty at backend instead of the Gemini API. Input: one of the config.Job* names and the backend to answer it, or nil to put that duty back on the Gemini path. Output: none.
// This is the one seam every background duty shares: the daemon decides per duty which provider answers it — the local llama-server, a CLI login, or Gemini — and nothing in this package knows or cares which it got.
func (g *GeminiSummarizer) SetJobBackend(job string, backend TextBackend) {
	g.backendMu.Lock()
	defer g.backendMu.Unlock()
	if backend == nil {
		delete(g.jobBackends, job)
		return
	}
	if g.jobBackends == nil {
		g.jobBackends = make(map[string]TextBackend, 1)
	}
	g.jobBackends[job] = backend
}

// jobBackend reads the backend installed for a duty under the lock, because a background goroutine must never race the daemon installing one.
func (g *GeminiSummarizer) jobBackend(job string) TextBackend {
	g.backendMu.RLock()
	defer g.backendMu.RUnlock()
	return g.jobBackends[job]
}

// text answers one background duty's prompt. Input: the config.Job* name the duty runs as, the prompt, and the shape of the JSON it must answer in, nil for plain text. Output: the model's text, or an error — errNoModelText when the model answered with nothing, the provider's own error otherwise.
// A duty with a backend installed goes to it and the metered request gate is never consulted, because a backend is by definition not the metered API and reserving a slot for it would spend the allowance the move was meant to protect. A duty with no backend takes the same direct Gemini call every duty took before this existed.
// A backend cannot be told to answer in JSON the way the SDK can with ResponseMIMEType, so a JSON duty routed to one gets whatever that provider wraps its JSON in; the daemon strips a markdown fence when it installs the backend, which is where the knowledge of that lives.
func (g *GeminiSummarizer) text(ctx context.Context, job, prompt string, shape *genai.Schema) (string, error) {
	ctx = spend.For(ctx, strings.ReplaceAll(job, "_", " "))
	if g.own != nil {
		if own := g.own(); own != nil {
			return own(ctx, prompt)
		}
	}
	if backend := g.jobBackend(job); backend != nil {
		return backend(ctx, prompt)
	}
	if g.client == nil {
		return "", ErrNoGeminiKey
	}
	model := config.BackgroundModel(job)
	if err := g.allow(model); err != nil {
		return "", err
	}
	var cfg *genai.GenerateContentConfig
	if shape != nil {
		cfg = &genai.GenerateContentConfig{ResponseMIMEType: "application/json", ResponseSchema: shape}
	}
	return hide.Call(ctx, prompt, func(hidden string) (string, error) { return g.generate(ctx, model, hidden, genai.Text(hidden), cfg) })
}

// generate makes one direct Gemini request and files its cost. words is the text of contents.
func (g *GeminiSummarizer) generate(ctx context.Context, model, words string, contents []*genai.Content, cfg *genai.GenerateContentConfig) (string, error) {
	return spend.Wrap("gemini", model, func(ctx context.Context, _ string) (string, error) {
		resp, err := g.client.Models.GenerateContent(ctx, model, contents, cfg)
		if err != nil {
			return "", err
		}
		spend.ReportGemini(ctx, resp.UsageMetadata)
		// An answer can come in several parts.
		text := resp.Text()
		if text == "" {
			return "", errNoModelText
		}
		return text, nil
	})(ctx, words)
}

// ErrNoGeminiKey is what a duty with no backend of its own fails with on a summarizer built without a key.
var ErrNoGeminiKey = errors.New("no GEMINI_API_KEY, and no other backend is set for this duty")

// NewGeminiSummarizer builds the summarizer. Input: the Gemini API key, "" for none. Output: the summarizer — with no key it has no Gemini client, and only the duties given a backend through SetJobBackend can answer, which is how a machine with a local text model and no key still derives its working state and compiles its memory.
func NewGeminiSummarizer(apiKey string) (*GeminiSummarizer, error) {
	if apiKey == "" {
		return &GeminiSummarizer{}, nil
	}
	ctx := context.Background()
	client, err := genai.NewClient(ctx, &genai.ClientConfig{
		APIKey:  apiKey,
		Backend: genai.BackendGeminiAPI,
	})
	if err != nil {
		return nil, err
	}

	return &GeminiSummarizer{
		client: client,
	}, nil
}

// ReconcileNotes calls TextModel with structured JSON output to decide, per candidate, whether to add, update, or skip relative to existing notes.
func (g *GeminiSummarizer) ReconcileNotes(ctx context.Context, existing []NoteRef, candidates []string) ([]NoteOp, error) {
	if len(candidates) == 0 {
		return nil, nil
	}

	tracer := obs.GetTracer(ctx, "june.memory")
	ctx, span := tracer.Start(ctx, "GeminiSummarizer.ReconcileNotes")
	defer span.End()

	// The genai client has no HTTP timeout of its own, so every call this type makes gets one here.
	ctx, cancel := context.WithTimeout(ctx, summarizerCallTimeout)
	defer cancel()

	var existingLines []string
	for _, n := range existing {
		existingLines = append(existingLines, fmt.Sprintf("%d: %s", n.ID, n.Content))
	}

	prompt := fmt.Sprintf(`You are a memory deduplication engine. You will be given a list of existing stored facts (id: content) and a list of candidate new facts. For EACH candidate decide:
- "add"    — genuinely new, durable information not covered by ANY existing note. Use sparingly.
- "update" — relates to, refines, supersedes, or overlaps an existing note. STRONGLY prefer this over "add" whenever the candidate is about the same topic/project/preference as an existing note; provide that note's id and the merged content. Default to merging.
- "skip"   — already known, OR the candidate is transient task detail (a command, flag, path, version, today's bug) rather than a durable user trait. Drop those.

Bias hard toward "update" and "skip": the goal is a small, stable set of facts, NOT an ever-growing list. Only "add" when nothing existing is even tangentially related.

Existing notes:
%s

Candidate facts:
%s

Return a JSON array with one object per candidate in the same order:
[{"action":"add"|"update"|"skip","id":<existing_id or 0>,"content":"<text for add/update, empty for skip>"}]
Be deterministic. Do not invent facts. Merge wording when updating.`,
		util.Quote(strings.Join(existingLines, "\n")),
		util.Quote(strings.Join(candidates, "\n")))

	_, genSpan := tracer.Start(ctx, "Generate.ReconcileNotes")
	text, err := g.text(ctx, config.JobPersonalContext, prompt, noteOpsShape)
	if err != nil {
		genSpan.RecordError(err)
		genSpan.End()
		return nil, fmt.Errorf("reconcile notes: %w", err)
	}
	genSpan.End()

	var ops []NoteOp
	if err := json.Unmarshal([]byte(text), &ops); err != nil {
		return nil, fmt.Errorf("parse reconcile ops: %w", err)
	}
	return ops, nil
}

// attributionRules is the rule block of the attribution prompt. "summary" is the line that ends up in memory as the record of a slice of the day, so it is told to name the activity rather than the application it happened in; "state" is held to the same voice for the same reason.
const attributionRules = `Rules:
- Say what the activity was first, in "summary" and "subject", and only then choose "id". Reuse an id only when that thread's own subject, before the "::", names this activity. What stands after the "::" is only where it was last seen and can be misfiled, so it is no reason to reuse it. Otherwise use 0 and a subject of its own.
- Emit MULTIPLE threads for concurrent activities. NEVER collapse entertainment into work or vice-versa.
- "state" is the SPECIFIC position within the thread, from the screen: the scene of a show, the section of an article, the feature being worked on. Name the thing, not the app; no counts or times.
- "summary" is what the user did here, in plain words: the activity itself, never the app or site it happened in.
- "subject" is what the user would call this to a friend: short, stable, plain-spoken; no title case, ampersands, app or file names, or report labels.
- "novel" is true only if this throughline appears genuinely new.
- "identity" holds ONLY durable facts about the PERSON (identity, lasting preferences, skills, relationships). Projects and shows are threads, NOT identity. Usually empty.`

// noteOpsShape, mergedNotesShape and attributionShape are the JSON the duties must answer in, field for field what NoteOp, MergedNote and ThreadAttribution read.
var (
	word         = &genai.Schema{Type: genai.TypeString}
	number       = &genai.Schema{Type: genai.TypeInteger}
	noteOpsShape = listOf(object(map[string]*genai.Schema{
		"action": {Type: genai.TypeString, Enum: []string{"add", "update", "skip"}}, "id": number, "content": word,
	}))
	mergedNotesShape = listOf(object(map[string]*genai.Schema{"text": word, "from": listOf(number)}))
	attributionShape = object(map[string]*genai.Schema{
		"threads": listOf(inOrder(object(map[string]*genai.Schema{
			"id": number, "subject": word, "state": word, "summary": word, "novel": {Type: genai.TypeBoolean},
			"kind": {Type: genai.TypeString, Enum: []string{"work", "project", "entertainment", "learning", "routine", "person"}},
		}), "summary", "subject", "id", "kind", "state", "novel")),
		"identity": listOf(word),
	})
)

func listOf(item *genai.Schema) *genai.Schema {
	return &genai.Schema{Type: genai.TypeArray, Items: item}
}

// object is a JSON object that must hold every one of its fields.
func object(fields map[string]*genai.Schema) *genai.Schema {
	return &genai.Schema{Type: genai.TypeObject, Properties: fields, Required: slices.Sorted(maps.Keys(fields))}
}

// inOrder makes a model write an object's fields in this order, so that what it wrote first can guide the rest.
func inOrder(shape *genai.Schema, fields ...string) *genai.Schema {
	shape.PropertyOrdering = fields
	return shape
}

// AttributeThreads maps recent screen activity onto ongoing threads, one update per concurrent throughline (so watching + coding never collapse into one thread) with the SPECIFIC state within each, plus any durable PERSON facts as identity.
func (g *GeminiSummarizer) AttributeThreads(ctx context.Context, activities []tracker.Activity, existing []Thread) (*ThreadAttribution, error) {
	tracer := obs.GetTracer(ctx, "june.memory")
	ctx, span := tracer.Start(ctx, "GeminiSummarizer.AttributeThreads")
	defer span.End()

	ctx, cancel := context.WithTimeout(ctx, summarizerCallTimeout)
	defer cancel()

	var identity string
	if g.identity != nil {
		identity = g.identity(ctx)
	}
	prompt := AttributePrompt(activities, existing, identity)

	_, genSpan := tracer.Start(ctx, "Generate.AttributeThreads")
	text, err := g.text(ctx, config.JobEpisodeSummary, prompt, attributionShape)
	if err != nil {
		if fallback, ok := g.fallbackText(ctx, err, prompt); ok {
			text, err = fallback, nil
		}
	}
	if err != nil {
		genSpan.RecordError(err)
		genSpan.End()
		return nil, fmt.Errorf("attribute threads: %w", err)
	}
	genSpan.End()

	var attr ThreadAttribution
	if err := json.Unmarshal([]byte(text), &attr); err != nil {
		return nil, fmt.Errorf("parse thread attribution: %w", err)
	}
	return &attr, nil
}

// AttributePrompt renders the attribution call's prompt. Input: the recent activities, the existing threads, and who the user is ("" when unknown). Output: the prompt text. Exported so the prompt shape is testable without a model.
func AttributePrompt(activities []tracker.Activity, existing []Thread, identity string) string {
	var activityList []string
	for _, a := range activities {
		entry := fmt.Sprintf("- %s: %s", a.App, a.Title)
		if a.ScreenText != "" {
			entry += fmt.Sprintf("\n  screen: %s", a.ScreenText)
		}
		activityList = append(activityList, entry)
	}

	var existingLines []string
	for _, t := range existing {
		existingLines = append(existingLines, fmt.Sprintf("id=%d [%s] %s :: %s", t.ID, t.Kind, t.Subject, t.State))
	}

	who := ""
	if identity != "" {
		who = fmt.Sprintf("\nWHO THE USER IS: %s\nEvery activity below is this person's own screen. When their name appears in a title, a calendar entry or a chat, it is them, never a third party: write \"attended the standup\", never \"met with <their name>\".\n", identity)
	}

	return fmt.Sprintf(`You are the memory compiler for an ambient OS companion. The user often does several things AT ONCE (e.g. watching a show while coding). Attribute the recent screen activity to ongoing "threads" — durable throughlines in the user's life — and say where they currently are within each.

You are given EXISTING THREADS (id, kind, subject :: current state) and RECENT ACTIVITIES (app, window title, and any screen text/description).
%s
%s

EXISTING THREADS:
%s

RECENT ACTIVITIES:
%s

Respond strictly as JSON:
{"threads":[{"summary":"","subject":"","id":0,"kind":"work|project|entertainment|learning|routine|person","state":"","novel":false}],"identity":[]}`,
		who,
		attributionRules,
		util.Quote(strings.Join(existingLines, "\n")),
		util.Quote(strings.Join(activityList, "\n")))
}
