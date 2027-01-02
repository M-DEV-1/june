package agent

import (
	"google.golang.org/genai"

	"june/internal/config"
)

// drawShapeProperties are the fields one shape takes. The flat form of the draw tool and every entry of its shapes array share this one definition, so the two forms cannot drift apart and a model that learned one has learned the other.
func drawShapeProperties() map[string]*genai.Schema {
	return map[string]*genai.Schema{
		"shape": {Type: genai.TypeString, Enum: []string{"arrow", "line", "path", "box", "circle"}},
		"from":  {Type: genai.TypeNumber, Description: "number of the start element in observe_screen's list"},
		"to":    {Type: genai.TypeNumber, Description: "number of the end element in observe_screen's list"},
		"on":    {Type: genai.TypeNumber, Description: "number in observe_screen's list of the element to surround (box, circle)"},
		"points": {
			Type:        genai.TypeArray,
			Description: "[[x,y],...], 0-1000 across and down the look's picture; two, three for path. Not box or circle.",
			Items:       &genai.Schema{Type: genai.TypeArray, Items: &genai.Schema{Type: genai.TypeNumber}},
		},
		"rect": {
			Type:        genai.TypeObject,
			Description: "{x,y,w,h}, 0-1000 likewise (box, circle), instead of on",
			Properties: map[string]*genai.Schema{
				"x": {Type: genai.TypeNumber}, "y": {Type: genai.TypeNumber},
				"w": {Type: genai.TypeNumber}, "h": {Type: genai.TypeNumber},
			},
		},
		"label": {Type: genai.TypeString, Description: "A short label beside it"},
	}
}

// drawParameters are the draw tool's arguments: a list of shapes, always, even for one. Only the list is declared, because declaring a single-shape form beside it would send both field sets on every round of every screen task to say the same thing twice — and because a model shown a list draws a diagram in one call, where one shown both drew a shape per round and spent a whole turn's steps on it. The handler still accepts a bare shape (see drawShapeList), so a model that sends one anyway is answered rather than refused.
func drawParameters() *genai.Schema {
	return &genai.Schema{
		Type: genai.TypeObject,
		Properties: map[string]*genai.Schema{
			"shapes": {
				Type:        genai.TypeArray,
				Description: "All shapes in one call.",
				Items:       &genai.Schema{Type: genai.TypeObject, Properties: drawShapeProperties(), Required: []string{"shape"}},
			},
		},
		Required: []string{"shapes"},
	}
}

// endConversationTool is the tool the live model ends a spoken conversation with. No ask is offered it (see askAllowedTools); receiveLoop does the ending.
const endConversationTool = "end_conversation"

// hushTool is the tool June goes silent with while she keeps listening.
const hushTool = "hush"

// softenTool changes how loud and sharp June sounds.
const softenTool = "voice_sound"

// toolDefinitions returns June's own function declarations for the Live API.
// Every declaration is NON_BLOCKING. An unset Behavior means BLOCKING, which tells the Live API to freeze the conversation for the whole duration of a tool call — the model stops speaking and stops listening until the result lands, so a two-second memory lookup becomes two seconds of dead air on a voice call. NON_BLOCKING keeps the model talking and listening while the call runs; the result is folded back in later, at the moment picked by scheduleFor in connect.go. June's own tool execution was already off the receive loop (see runToolCall), so this changes nothing about the transport — only the model-level contract.
func toolDefinitions() []*genai.Tool {
	return []*genai.Tool{{
		FunctionDeclarations: []*genai.FunctionDeclaration{
			{
				Behavior:    genai.BehaviorNonBlocking,
				Name:        "read_file",
				Description: "Read the contents of a file on the user's filesystem. Use this to inspect code, configs, or any text file.",
				Parameters: &genai.Schema{
					Type: genai.TypeObject,
					Properties: map[string]*genai.Schema{
						"path": {Type: genai.TypeString, Description: "Absolute or relative file path to read"},
					},
					Required: []string{"path"},
				},
			},
			{
				Behavior:    genai.BehaviorNonBlocking,
				Name:        "list_files",
				Description: "List files and directories at a given path. Returns names with [dir] or [file] prefix.",
				Parameters: &genai.Schema{
					Type: genai.TypeObject,
					Properties: map[string]*genai.Schema{
						"path": {Type: genai.TypeString, Description: "Directory path to list. Defaults to current directory if empty."},
					},
				},
			},
			// The declarations from here to open_url ride on every round of every screen task (see screenRoundTools in ask.go), so each states its rule once and stops; the guidance a screen round also carries is in screenTaskGuidance.
			{
				Behavior:    genai.BehaviorNonBlocking,
				Name:        "observe_screen",
				Description: "List a window: its app and title, then every clickable or readable element showing, numbered, with its position. Names the other open windows too, minimised ones included, and can read those. Call it before point_at, and first of all whenever the answer could be in a window that is open now, though they may not say so: a message, a list, a page, a sheet, the state of some work.",
				Parameters: &genai.Schema{
					Type: genai.TypeObject,
					Properties: map[string]*genai.Schema{
						"window": {Type: genai.TypeString, Description: "Words of its title or app, on any screen. Default: the one in front"},
					},
				},
			},
			{
				Behavior:    genai.BehaviorNonBlocking,
				Name:        "look",
				Description: "See a window as a picture, for what observe_screen cannot list: video, photos, drawings, maps, charts, or a frame-only window. The result names the other open windows.",
				Parameters: &genai.Schema{
					Type: genai.TypeObject,
					Properties: map[string]*genai.Schema{
						"window": {Type: genai.TypeString, Description: "Words of its title or app, on any screen. Default: the one in front"},
					},
				},
			},
			{
				Behavior:    genai.BehaviorNonBlocking,
				Name:        "point_at",
				Description: "Ring one element from the latest observe_screen list so the user can see which you mean. When they want to be shown how, they do the pressing: ring one step at a time with wait, and never click it for them.",
				Parameters: &genai.Schema{
					Type: genai.TypeObject,
					Properties: map[string]*genai.Schema{
						"n":     {Type: genai.TypeNumber, Description: "Element number"},
						"label": {Type: genai.TypeString, Description: "Two or three words beside the ring"},
						"wait":  {Type: genai.TypeBoolean, Description: "In a walkthrough: they press it, and this returns once they act"},
					},
					Required: []string{"n"},
				},
			},
			{
				Behavior:    genai.BehaviorNonBlocking,
				Name:        "show_marks",
				Description: "Draw a numbered mark over every element in the latest observe_screen list.",
				Parameters:  &genai.Schema{Type: genai.TypeObject},
			},
			{
				Behavior:    genai.BehaviorNonBlocking,
				Name:        "draw",
				Description: "Mark up the screen, all shapes in one call, at places in the picture look last gave you, so call look first. arrow/line take from/to or points, path takes points, box/circle take on or rect. Nothing is clicked.",
				Parameters:  drawParameters(),
			},
			{
				Behavior:    genai.BehaviorNonBlocking,
				Name:        "click",
				Description: "Press something. n presses a numbered element from the latest observe_screen list through its own accessibility action, no pointer moves. x,y off the last look's picture clicks a bare point, for what the list has no element or action for. then is further taps fired at once, only for UI that closes before another round can see it: a menu or a toast. Call observe_screen after. Never click anything that sends, pays, deletes or submits unless the user said go.",
				Parameters: &genai.Schema{
					Type: genai.TypeObject,
					Properties: map[string]*genai.Schema{
						"n":       {Type: genai.TypeNumber, Description: "Element number"},
						"x":       {Type: genai.TypeNumber, Description: "0-1000 across the look's picture"},
						"y":       {Type: genai.TypeNumber, Description: "0-1000 down the look's picture"},
						"button":  {Type: genai.TypeString, Description: "right for the context menu; left by default"},
						"commits": {Type: genai.TypeString, Description: commitsDescription},
						"then": {
							Type:        genai.TypeArray,
							Description: "Further taps, each {n} or {x,y}",
							Items: &genai.Schema{
								Type: genai.TypeObject,
								Properties: map[string]*genai.Schema{
									"n": {Type: genai.TypeNumber},
									"x": {Type: genai.TypeNumber},
									"y": {Type: genai.TypeNumber},
								},
							},
						},
					},
					Required: []string{"commits"},
				},
			},
			{
				// Kept deliberately short: this declaration rides on every round of every screen task, and the four kinds fit in one line of the kind argument rather than needing an enum as well.
				Behavior:    genai.BehaviorNonBlocking,
				Name:        "wait_for",
				Description: "Wait for the change an action was expected to make, instead of looking again. Polls to 5s and says what it found.",
				Parameters: &genai.Schema{
					Type: genai.TypeObject,
					Properties: map[string]*genai.Schema{
						"kind":       {Type: genai.TypeString, Description: "title_contains, item_present, item_absent, field_holds, or screen_changed for what no list shows"},
						"value":      {Type: genai.TypeString, Description: "the text to look for"},
						"timeout_ms": {Type: genai.TypeNumber, Description: "milliseconds, 5000 by default"},
					},
					Required: []string{"kind", "value"},
				},
			},
			{
				Behavior:    genai.BehaviorNonBlocking,
				Name:        "scroll_to",
				Description: "Scroll the numbered element from the latest observe_screen list into view.",
				Parameters: &genai.Schema{
					Type: genai.TypeObject,
					Properties: map[string]*genai.Schema{
						"n": {Type: genai.TypeNumber, Description: "Element number"},
					},
					Required: []string{"n"},
				},
			},
			{
				Behavior:    genai.BehaviorNonBlocking,
				Name:        "type_text",
				Description: "Type into whatever has focus; click the field first. All text goes through here, and never a password, card number or other secret.",
				Parameters: &genai.Schema{
					Type: genai.TypeObject,
					Properties: map[string]*genai.Schema{
						"text":    {Type: genai.TypeString, Description: "The text to type"},
						"commits": {Type: genai.TypeString, Description: commitsDescription},
						"enter":   {Type: genai.TypeBoolean, Description: "Press Enter after the text"},
					},
					Required: []string{"text", "commits"},
				},
			},
			{
				Behavior:    genai.BehaviorNonBlocking,
				Name:        "press_key",
				Description: "Press a key or chord, for what no listed element can do; type_text is for text, press_key for keys. It lands where the keyboard focus is, so click the field or player first.",
				Parameters: &genai.Schema{
					Type: genai.TypeObject,
					Properties: map[string]*genai.Schema{
						"keys":    {Type: genai.TypeString, Description: "One key, or one chord. Enter, Escape, Tab, Space, Up, Down, Left, Right, Backspace, Delete, Home, End, PageUp, PageDown, Insert, Print, F1 to F12, a digit, a letter, a punctuation mark, or a chord like Ctrl+L. One press per call: \"Tab Tab\" is not a key, call press_key twice."},
						"commits": {Type: genai.TypeString, Description: commitsDescription},
					},
					Required: []string{"keys", "commits"},
				},
			},
			{
				Behavior:    genai.BehaviorNonBlocking,
				Name:        "scroll_at",
				Description: "Scroll at a point, for a pane or player with no element in the list.",
				Parameters: &genai.Schema{
					Type: genai.TypeObject,
					Properties: map[string]*genai.Schema{
						"x":  {Type: genai.TypeNumber, Description: "0-1000 across the look's picture"},
						"y":  {Type: genai.TypeNumber, Description: "0-1000 down the look's picture"},
						"dy": {Type: genai.TypeNumber, Description: "steps to scroll, positive is down"},
					},
					Required: []string{"x", "y", "dy"},
				},
			},
			{
				Behavior:    genai.BehaviorNonBlocking,
				Name:        "open_app",
				Description: "Open an installed application by name, starting it if needed, and bring its window to the front. Spotify, Settings, Slack: this, never open_url.",
				Parameters: &genai.Schema{
					Type: genai.TypeObject,
					Properties: map[string]*genai.Schema{
						"app": {Type: genai.TypeString, Description: "The application, as named"},
					},
					Required: []string{"app"},
				},
			},
			{
				Behavior:    genai.BehaviorNonBlocking,
				Name:        "open_url",
				Description: "Open a URL in the default browser, only to reach a page not open yet, never a site's root over one of its own pages, never for an installed application (open_app). It opens the page and reaches nothing on it; the screen tools do that.",
				Parameters: &genai.Schema{
					Type: genai.TypeObject,
					Properties: map[string]*genai.Schema{
						"url": {Type: genai.TypeString, Description: "The URL to open"},
					},
					Required: []string{"url"},
				},
			},
			{
				Behavior: genai.BehaviorNonBlocking,
				Name:     "query_memory",
				Description: "Search June's record of what the user has done, seen and been told, plans still to come included, or read one item of it in full. " +
					"It holds screen captures, facts, threads and period summaries, and reaches nothing on the web or the screen. When nothing fits, search again in other words for the same thing; when a hit only names the thing, open it and read on. " +
					"A search returns the passages that match, each with a reference such as episode#12 and, when only part is shown, the length of the whole text; open takes that reference and returns the text itself. " +
					"since/until limit the search to when things were recorded, which is not the date they are about. " +
					"kind='meeting' lists the minutes of meetings in that window. recall gives a timeline.",
				Parameters: &genai.Schema{
					Type: genai.TypeObject,
					Properties: map[string]*genai.Schema{
						"kind":   {Type: genai.TypeString, Description: "Optional. 'meeting' lists meeting minutes in the window (newest first, query ignored). Omit for a ranked search."},
						"query":  {Type: genai.TypeString, Description: "What to find: the user's whole question in their own words, without the days, times or app to search in, which have parameters of their own. The search goes by meaning as well as by words, so one or two bare words find less."},
						"open":   {Type: genai.TypeString, Description: "Optional, instead of query. A reference from a result, to read that item in full; a long one comes in parts, and episode#12/2 is the second."},
						"domain": {Type: genai.TypeString, Description: "Optional. Restrict to 'work' or 'personal' memories only. Omit to search everything, weighted toward whichever domain you're currently in."},
						"app":    {Type: genai.TypeString, Description: "Optional. Restrict moments to this application name (case-insensitive substring, e.g. slack, firefox, code)."},
						"since":  {Type: genai.TypeString, Description: "Optional. Start of the time window results must fall in. 'today', 'yesterday', a bare date (2026-07-05) meaning its start, or a timestamp (2026-07-05T09:30:00). You know the current date/time, convert other phrases into a concrete date yourself. Omit for no lower bound."},
						"until":  {Type: genai.TypeString, Description: "Optional. End of the time window (same formats as 'since'; a bare date covers through the end of that day). Omit to mean up to now. For a single day, set since and until to that same date."},
					},
				},
			},
			{
				Behavior: genai.BehaviorNonBlocking,
				Name:     "query_store",
				Description: "Run one read-only SQL query straight against June's sqlite store, for structural and aggregate questions that a relevance-ranked search cannot answer, counts, group-bys, joins, \"which meetings did I attend today\", \"what hour do I usually stop working\". " +
					"Only SELECT, PRAGMA table_info(...) and EXPLAIN do anything: writes fail at the database, not by a filter on your text. " +
					"Every *_at/*_time column is UTC text, for anything the user would call \"today\" or an hour of day, wrap it: datetime(created_at,'localtime') BETWEEN ... " +
					"Results render as a header line of column names, then one line per row with values separated by a TAB, window titles routinely contain pipes and spaces, so a tab is the only separator that stays unambiguous. A query matching nothing says \"no rows matched\" plainly. Output is capped in rows and characters, add LIMIT or aggregate rather than pulling raw rows if you hit the cap. " +
					"Meetings are NOT episodes: an episode is a screen capture, so searching episodes for an app called Teams or Zoom finds the window and never the meeting. A meeting's minutes are a note with kind='meeting'. " +
					"An action note carries its state as a [state/priority] prefix at the start of content, so the things still owed are kind='action' AND content LIKE '[open/%'. " +
					"episodes_fts and memory_fts are full-text indexes: use \"episodes_fts MATCH 'word'\" and join its rowid to episodes.id, or \"memory_fts MATCH 'word'\" where source names the table ref_id points into. " +
					"There is no table called \"memory\", and none called \"tasks\". Facts are in notes, captures in episodes, conversations in threads; memory_fts is only the full-text shadow of notes. The schema below is the whole of it, read from the store itself — nothing outside it exists. " +
					"Schema. A column listed as \"is one of\" holds only those values:\n" + storeSchemaBlock(),
				Parameters: &genai.Schema{
					Type: genai.TypeObject,
					Properties: map[string]*genai.Schema{
						"query": {Type: genai.TypeString, Description: "One read-only SQL statement, no trailing statements."},
					},
					Required: []string{"query"},
				},
			},
			{
				Behavior: genai.BehaviorNonBlocking,
				Name:     "recall",
				Description: "Timeline or subject recall. Use since/until for chronological periods (yesterday, last Tuesday). " +
					"A part of a day gets timestamp bounds rather than the whole day, morning roughly 06:00-12:00, afternoon 12:00-18:00, evening and night after that. " +
					"Use subject for an ongoing arc. Use app to keep only that application's moments. " +
					"Each line says when it was seen and where.",
				Parameters: &genai.Schema{
					Type: genai.TypeObject,
					Properties: map[string]*genai.Schema{
						"subject": {Type: genai.TypeString, Description: "Optional. A subject/topic to recall (its threads, then all else on it). Cannot be combined with app, since, or until, use one or the other."},
						"since":   {Type: genai.TypeString, Description: "Optional. Start of the timeline window: 'today', 'yesterday', a bare date (2026-07-05), or a timestamp (2026-07-05T00:00:00). You know the current date/time, convert other phrases like 'July 5th' or 'last week' into a concrete date yourself. Defaults to the start of today."},
						"until":   {Type: genai.TypeString, Description: "Optional. End of the timeline window (same formats as 'since'). A bare date covers the whole day. Defaults to now. For a single day, set since and until to that same date."},
						"app":     {Type: genai.TypeString, Description: "Optional. Restrict moments to this application name (case-insensitive substring)."},
					},
				},
			},
			{
				Behavior: genai.BehaviorNonBlocking,
				Name:     "do",
				Description: "Carry out a job of several actions on the user's machine: it plans the whole thing first, takes one step at a time, checks after each step that the change it expected actually happened, and reads what this machine did the last few times it was asked something similar. " +
					"Use it the moment a request needs more than about three actions, or spans more than one application — \"open Spotify and play this, then open Teams and message Vexil, then see if anyone's replied\", \"open a terminal, start Claude and paste this prompt in\" — and for anything you would otherwise drive by calling observe_screen and click over and over. " +
					"Pass the whole job as one goal in the user's own words, with everything the job needs inside it: a message to send, a prompt to type, a song to play, all of it, because the job cannot hear the conversation it came from. " +
					"It runs beside you and takes minutes, so carry on talking while it does; the outcome arrives as this call's result and that is when to say how it went. " +
					"When a job comes back with a question, ask the user it, and call this again with that job's id and their answer in their own words; never answer for them. " +
					"For one action on the window already in front, use the screen tools directly instead. For a question about the world, use branch.",
				Parameters: &genai.Schema{
					Type: genai.TypeObject,
					Properties: map[string]*genai.Schema{
						"goal":   {Type: genai.TypeString, Description: "The whole job in one sentence or two, in the user's own words, carrying every detail the job needs."},
						"window": {Type: genai.TypeString, Description: "The application or window on the user's own screen, only when they asked for something to be done there while they are at it. Leave it out for anything the web can do: the job then works in June's own browser, out of their way."},
						"id":     {Type: genai.TypeString, Description: "The waiting job an answer is for."},
						"answer": {Type: genai.TypeString, Description: "What the user said to that job's question."},
					},
				},
			},
			{
				Behavior: genai.BehaviorNonBlocking,
				Name:     "branch",
				Description: "Think harder about one question. where=their_life: anything about the user that needs reading over days or weeks and judging (the funniest thing they did, how they have been, what they keep putting off, what was decided about something over a month). " +
					"where=world: THE ONLY WAY TO REACH THE WEB, for anything outside their life or a fact you are not certain of; never open a browser to answer. Results carry page URLs: pass one to open_url when asked, never type your own. " +
					"It takes a few seconds: think aloud like a person meanwhile, but say no part of the answer until the result is here, then carry on with it. Use query_memory or recall for one simple lookup.",
				Parameters: &genai.Schema{
					Type: genai.TypeObject,
					Properties: map[string]*genai.Schema{
						"task":  {Type: genai.TypeString, Description: "The question, in full."},
						"where": {Type: genai.TypeString, Enum: []string{"their_life", "world"}, Description: "Where the answer lies."},
						"since": {Type: genai.TypeString, Description: "Optional, their_life only. Start of the period, same formats as query_memory. Defaults to 60 days back."},
						"until": {Type: genai.TypeString, Description: "Optional, their_life only. End of the period. Defaults to now."},
					},
					Required: []string{"task", "where"},
				},
			},
			{
				Behavior: genai.BehaviorNonBlocking,
				Name:     "add_task",
				Description: "Put something on the user's task list. Use this whenever they ask for a todo, a task, a reminder to do " +
					"something, or say to add something to their list, anything they intend to DO. " +
					"save_note is for a fact to remember and files nothing on the list, so a task saved as a note never appears in " +
					"Tasks: if the user asked for a todo and you called save_note, you did not do what they asked. " +
					"Write the title as the work itself, in the user's own words, short enough to read in a list: " +
					"\"add source pdfs to the excel files and link to the exact pages\", not \"the user wants to...\". " +
					"It comes back with the task's ref, \"task#N\", which revise takes if they correct or drop it a moment later.",
				Parameters: &genai.Schema{
					Type: genai.TypeObject,
					Properties: map[string]*genai.Schema{
						"title": {Type: genai.TypeString, Description: "The work to do, as the user would read it back on their list."},
					},
					Required: []string{"title"},
				},
			},
			{
				Behavior:    genai.BehaviorNonBlocking,
				Name:        "save_note",
				Description: "Save something the user tells you in conversation that is worth finding again later, such as a plan or what happened. It is found only by searching. Who they are, the people in their life, which projects they are in or have left, and preferences go to personal_context instead. Not for a todo, that is add_task.",
				Parameters: &genai.Schema{
					Type: genai.TypeObject,
					Properties: map[string]*genai.Schema{
						"content": {Type: genai.TypeString, Description: "The fact to remember, as a durable statement, not a command."},
					},
					Required: []string{"content"},
				},
			},
			{
				Behavior: genai.BehaviorNonBlocking,
				Name:     "personal_context",
				Description: "The small store of things known for CERTAIN about the user: who they are, the people in their life " +
					"(family, colleagues, friends), the projects they are part of and whether each still goes on, and preferences they have stated. Every entry goes into every conversation you " +
					"have with them, so it stays small and it stays true. " +
					"action \"set\" is only for something the user said about themselves, or confirmed when you asked them. Never " +
					"put in something you inferred, guessed, or read off their screen, an observation belongs in save_note instead. " +
					"Call action \"view\" before writing: subjects you already have come back with it, and if one of them covers what " +
					"you were about to add, edit that subject rather than making a near-duplicate. " +
					"When they say something here has changed or ended, set it here at once, under the project's or person's own name, so the next conversation starts from it; a note alone would leave these entries saying the old thing. " +
					"action \"delete\" is for an entry the user says is wrong or no longer true.",
				Parameters: &genai.Schema{
					Type: genai.TypeObject,
					Properties: map[string]*genai.Schema{
						"action":  {Type: genai.TypeString, Description: "\"view\" to read everything stored, \"set\" to write or edit one subject, \"delete\" to remove one."},
						"subject": {Type: genai.TypeString, Description: "Short key for the entry, lowercase and hyphenated: \"identity\", \"vexil-quorin\", \"preferences-communication\". Required for set and delete. Reuse an existing subject to edit it."},
						"content": {Type: genai.TypeString, Description: "For set: the whole entry, written as plain prose about the user or that person. It replaces the subject's previous content, so include what still holds, not just the new part."},
					},
					Required: []string{"action"},
				},
			},
			{
				Behavior: genai.BehaviorNonBlocking,
				Name:     "revise",
				Description: "Fix or remove something June remembered wrong, or something on the task list: a note, an action item, a thread, or a task. " +
					"Look it up first with query_memory or recall to get its ref, the \"[note#N]\" or \"[thread#N]\" a result showed you, then call this. A task's ref is the \"task#N\" add_task handed back, or its id in user_tasks. " +
					"Pass content to correct the text. When they say a thing is over or has changed, set its thread to how it stands now right then. For an action item, pass state (open, done, or dropped) instead, never leave a task the user says is done still open, and priority (high, normal, or low) when they say how much it matters. " +
					"Pass remove to delete a note or a task entirely (a thread cannot be removed, only corrected). A task the user says to drop is deleted, since the list has nowhere to keep a dropped one. " +
					"Never say you cannot change something on the list.",
				Parameters: &genai.Schema{
					Type: genai.TypeObject,
					Properties: map[string]*genai.Schema{
						"ref":      {Type: genai.TypeString, Description: "The reference exactly as a result showed it: \"note#12\", \"thread#3\" or \"task#5\", brackets optional."},
						"content":  {Type: genai.TypeString, Description: "Optional. The corrected text. Omit to leave it unchanged."},
						"state":    {Type: genai.TypeString, Description: "Optional. For an action item or a task: open, done, or dropped."},
						"priority": {Type: genai.TypeString, Description: "Optional. For an action item only: high, normal, or low. Everything starts normal, so set this only when the user says how much something matters."},
						"remove":   {Type: genai.TypeBoolean, Description: "Optional. Delete the row entirely, cannot be combined with content, state, or priority."},
					},
					Required: []string{"ref"},
				},
			},
			{
				Behavior:    genai.BehaviorNonBlocking,
				Name:        "action_items",
				Description: "List what the user still has to do: the tasks on their list and what they agreed to in meetings, open ones only. It knows nothing of what an open window asks of them. Each carries the reference revise takes.",
				Parameters:  &genai.Schema{Type: genai.TypeObject, Properties: map[string]*genai.Schema{}},
			},
			{
				Behavior: genai.BehaviorNonBlocking,
				Name:     endConversationTool,
				Description: "End this spoken conversation and turn the microphone off. Call it when the user is clearly finished with you: they say goodbye, or that this is all, in any language. " +
					"Say your goodbye first, then call this last; it closes once your goodbye has been heard. " +
					"A pause, a thank you or a finished task is not a goodbye: stay open for those.",
				Parameters: &genai.Schema{Type: genai.TypeObject, Properties: map[string]*genai.Schema{}},
			},
			{
				Behavior: genai.BehaviorNonBlocking,
				Name:     hushTool,
				Description: "Go silent and keep listening. Call it, and say nothing at all, not even a yes, when the user wants you to be quiet, shut up, wait or stop talking, in any language. " +
					"You can be heard again as soon as they next say something.",
				Parameters: &genai.Schema{Type: genai.TypeObject, Properties: map[string]*genai.Schema{}},
			},
			{
				Behavior: genai.BehaviorNonBlocking,
				Name:     softenTool,
				Description: "Change how your own voice sounds to them. This is the only way to do it: saying you are softer changes nothing unless you call this. " +
					"Call it each time they want you lower, softer, quieter, calmer or less sharp, again if it is still too much (every new request for a change is another call), and with normal when they want the usual voice back. It stays that way in later talks.",
				Parameters: &genai.Schema{
					Type:       genai.TypeObject,
					Properties: map[string]*genai.Schema{"change": {Type: genai.TypeString, Enum: []string{"softer", "normal"}, Description: "softer takes one more step down each time"}},
					Required:   []string{"change"},
				},
			},
			// The code_job tool is declared in codejob_tool.go beside its handler; screen rounds trim to screenRoundTools, so it costs them nothing.
			codeJobTool,
		},
	}}
}

// liveTools returns every tool exposed to the Live API session: June's own FunctionDeclarations (query_memory, save_note, etc.) plus Gemini's native GoogleSearch grounding tool, so June can look something up instead of guessing from memory.
// Verified live (2026-07-25) that both tool types work together on config.VoiceModel() (gemini-2.5-flash-native-audio-preview-12-2025) — not guaranteed on every Gemini model/endpoint.
// GoogleSearch calls are grounded server-side by Gemini and never surface as a ToolCall, so they don't show up in ToolActivityChan the way the FunctionDeclarations tools do.
func liveTools() []*genai.Tool {
	return liveToolsFor(config.VoiceModel())
}

// liveToolsFor is liveTools for a named Live model. Google Search grounding rides beside the function tools on the 2.5 model; on the 3.x Live models the same pairing closes the session with "You exceeded your current quota" before the first word (probed on 2026-09-02, every other part of the handshake passes), so there it is left out and the model has no web search.
func liveToolsFor(model string) []*genai.Tool {
	tools := dropDeclarations(toolDefinitions(), approvalGatedTools)
	// Flip point for gemini-3.8-live: its docs list Google Search grounding as supported (read 2026-09-17), so once someone dials a real session with grounding sent beside the function tools and it survives past the first word, exempt config.Live38Model from this branch the way thinkingConfigFor already does. Until that probe it stays off, because a 429 closes the whole voice session a quarter second after connect while a missing web search only degrades it.
	if model != config.Live25Model {
		return tools
	}
	return append(tools, &genai.Tool{GoogleSearch: &genai.GoogleSearch{}})
}

// dropDeclarations returns the tools with every declaration named in drop taken out. Input: the declared tools and the set of names to remove; the originals are not modified. Output: a copy of each tool that still has a declaration left, plus any entry carrying no declarations at all (Gemini's own search grounding) as it is.
func dropDeclarations(tools []*genai.Tool, drop map[string]bool) []*genai.Tool {
	out := make([]*genai.Tool, 0, len(tools))
	for _, tool := range tools {
		if len(tool.FunctionDeclarations) == 0 {
			out = append(out, tool)
			continue
		}
		copyTool := *tool
		copyTool.FunctionDeclarations = withoutDeclarations(tool.FunctionDeclarations, drop)
		if len(copyTool.FunctionDeclarations) > 0 {
			out = append(out, &copyTool)
		}
	}
	return out
}
