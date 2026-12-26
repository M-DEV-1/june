package work

import (
	"cmp"
	"slices"
	"strconv"
	"strings"
	"time"
)

// due is when an item has to be done, as June read it from the item's title. A day has no clock time, and At is then the end of it.
type due struct {
	At    time.Time
	Day   bool
	Title string
}

// readDue keeps what June read only if she copied said from the title of an open task or promise, and the time is no earlier than the day that was written down and no later than dueWithin after it.
func readDue(it Item, when, said string, loc *time.Location) (d due, ok bool) {
	if said = strings.TrimSpace(said); said == "" || !it.dated() || !strings.Contains(it.Title, said) {
		return d, false
	}
	at, err := time.Parse(time.RFC3339, when)
	hour := strconv.Itoa((at.Hour()+11)%12 + 1)
	if day, dayErr := time.ParseInLocation(time.DateOnly, when, loc); dayErr == nil {
		d.Day, at = true, day.AddDate(0, 0, 1)
	} else if named := numbers(said); err != nil || len(named) == 0 && at.Format("15:04") != "12:00" || len(named) > 0 && !slices.ContainsFunc(named, func(n string) bool { return strings.TrimLeft(n, "0") == hour || n == at.Format("15") }) {
		// A clock time whose hour is not in the words was made up. Only noon is said without a number.
		return d, false
	}
	from := it.LastAt.In(loc)
	d.At, d.Title = at.In(loc), it.Title
	return d, d.At.After(time.Date(from.Year(), from.Month(), from.Day(), 0, 0, 0, 0, loc)) && !d.At.After(from.Add(dueWithin))
}

// dated reports whether the item is one whose words can say when it is due: an open task or promise of the owner's.
func (it Item) dated() bool { return it.State == NotStarted && it.Source != "job" }

// acts reports whether the owner can do something about the item now.
func (it Item) acts() bool {
	return it.State == NeedsYou || it.dated()
}

// needs reports whether the item waits for the owner and can be settled where June shows it: a job of hers that an answer restarts or that failed and can be tried again, a reply she has ready to send, a pull request she reviewed, or a session with a folder she can open that asked within askedFor.
func (it Item) needs(now time.Time) bool {
	return it.State == NeedsYou && (it.Asks || it.failed || it.Draft != "" || it.Source == "review" || it.Resume != "" && it.Dir != "" && now.Sub(it.LastAt) < askedFor)
}

// reportFor is how long a finished job's account stays on the page unless the owner puts it away first.
const reportFor = 48 * time.Hour

// reports says whether a finished job of June's still shows what it did.
func (it Item) reports(now time.Time) bool {
	return it.Source == "job" && it.State == Done && it.say != "" && now.Sub(it.ended) < reportFor
}

// place says where one item belongs from what is known about it, without a model, and gives it its own words.
func place(it Item, now time.Time) Part {
	title, question := plain(it.Title, textRunes), plain(cmp.Or(it.more, it.Question), askTailRunes)
	p := Part{Item: it.ID, Text: cmp.Or(title, "No title"), More: question, Tier: Later, Why: [2]string{whyLater, "Yours to start"}, Replies: []string{}}
	set := func(t Tier, kind, words string) { p.Tier, p.Why = t, [2]string{kind, words} }
	at := it.due.At
	switch {
	case it.Running && it.Source == "session":
		set(Mine, whyJune, "A session is on it")
	case it.Running:
		set(Mine, whyJune, "June is on it")
	case it.State == NotStarted && it.Source == "job":
		set(Mine, whyJune, "June starts it when there is room")
	case it.State == NeedsYou && it.Asks:
		set(Now, whyBlocks, "Stopped until you answer")
	case it.State == NeedsYou && it.failed:
		// A job of June's that broke comes after a person or a day that waits for the owner.
		set(Next, whyFailed, "This job failed")
	case it.State == NeedsYou && it.Source == "draft":
		set(Now, whyWaits, "Waits for your reply")
	case it.State == NeedsYou && it.Source == "review":
		set(Next, whyWaits, "Reviewed, waits for you")
	case it.State == NeedsYou && it.Source == "chat":
		set(Next, whyWaits, "Needs your yes or no")
	case it.State == NeedsYou:
		set(Next, whyWaits, "Waits for your answer")
	case it.State == InProgress:
		p.Why[1] = "Paused"
	case it.State == Done:
		p.Why[1] = "Finished"
	case it.State == SetAside:
		p.Why[1] = "Set aside"
	case it.dated() && !at.IsZero():
		tier, words := Later, "Due "
		if left := at.Sub(now); left <= dueSoon && left > -dueNear {
			tier = Now
		} else if left <= dueNear {
			tier = Next
		}
		if !at.After(now) {
			words = "Was due "
		}
		// The end of a day is the first moment of the next, so the day is read a second earlier.
		day := at.Add(-time.Second)
		if off := day.Sub(now).Abs(); off > 6*24*time.Hour {
			words += day.Format("2 January ")
		} else if day.Format(time.DateOnly) != now.Format(time.DateOnly) {
			words += day.Format("Monday ")
		} else if it.due.Day {
			words += "today"
		}
		if !it.due.Day {
			words, p.When = words+at.Format("15:04"), &at
		}
		set(tier, whyTime, strings.TrimSpace(words))
	}
	return p
}

// arrange makes the page the owner reads: June's words where an item is still as it was when she wrote them, and what is known about the item everywhere else.
// Input: the last page she wrote or nil, the facts behind it, and the items now. Output: every item that is not done, once, with at most nowMost of them now and nextMost next.
func arrange(words *Page, written map[string]fact, items []Item, now time.Time) *Page {
	page := &Page{At: now, Parts: []Part{}, Needs: []string{}}
	if words != nil {
		page.At = words.At
	} else {
		words = &Page{}
	}
	type row struct {
		Part
		fact  Tier
		order int
		off   time.Duration
		since time.Time
		known bool
		needs bool
	}
	var rows []row
	holds, unsaid := 0, len(words.Parts)
	for _, it := range items {
		// What is done is off the page, except a job of June's that has just finished and says what it did.
		if it.State == Done && !it.reports(now) {
			continue
		}
		r := row{Part: place(it, now), order: unsaid, since: it.LastAt, known: written[it.ID] == it.fact()}
		if !it.due.At.IsZero() {
			r.off = it.due.At.Sub(now).Abs()
		}
		r.fact = r.Tier
		// A job's or a session's question is shown in its own words, so it counts before June has written about it. A prepared reply waits for her words.
		r.needs = it.needs(now) && it.Draft == ""
		if n := slices.IndexFunc(words.Parts, func(w Part) bool { return r.known && w.Item == it.ID }); n >= 0 {
			w := words.Parts[n]
			holds++
			// Suggested answers show only while they can be sent. They are kept, so they are back when the tool is at its prompt again.
			if it.answerable() {
				r.Replies = w.Replies
			}
			if r.order, r.Offer = n, w.Offer; w.Text != "" {
				r.Text, r.About, r.More, r.needs = w.Text, w.About, plain(cmp.Or(it.more, it.Question), askTailRunes), it.needs(now) && (it.Draft == "" || !w.Unclear)
			}
			// June can move up what the owner can act on, behind what the facts put there, and can move nothing down.
			if it.acts() && (w.Tier == Now || w.Tier == Next && r.Tier == Later) {
				r.Tier = w.Tier
			}
		}
		rows = append(rows, r)
	}
	rank := func(t Tier) int { return slices.Index(tiers, t) }
	sort := func() {
		slices.SortStableFunc(rows, func(a, b row) int {
			waited := a.since.Compare(b.since)
			if a.Tier == Later {
				waited = -waited
			}
			return cmp.Or(rank(a.Tier)-rank(b.Tier), cmp.Compare(rank(a.fact), rank(a.Tier))-cmp.Compare(rank(b.fact), rank(b.Tier)), a.order-b.order, slices.Index(whys, a.Why[0])-slices.Index(whys, b.Why[0]), cmp.Compare(a.off, b.off), waited, cmp.Compare(a.Item, b.Item))
		})
	}
	// What a tier has no room for goes to the one below it, where what the facts put higher comes first and what June moved up last.
	room := func(t Tier, most int, below Tier) {
		n := 0
		for i := range rows {
			if rows[i].Tier == t {
				if n++; n > most {
					rows[i].Tier = below
				}
			}
		}
		sort()
	}
	sort()
	room(Now, nowMost, Next)
	room(Next, nextMost, Later)
	// Her lead is about what is in front, so it goes when that is something else or something new has come up.
	says := holds == len(words.Parts)
	for i, r := range rows {
		if r.Tier == Now || r.Tier == Next {
			says = says && r.known && (i > 0 || r.order < unsaid)
		}
	}
	for _, r := range rows {
		page.Parts = append(page.Parts, r.Part)
		if r.needs {
			page.Needs = append(page.Needs, r.Item)
		}
	}
	if says {
		page.Lead = words.Lead
	}
	// The goals stand until she writes again, without the items that are gone; what she has ready is said only while its item is there, ready and unchanged.
	page.Goals = []Goal{}
	for _, g := range words.Goals {
		g.Items = slices.DeleteFunc(slices.Clone(g.Items), func(id string) bool { return !slices.ContainsFunc(items, func(it Item) bool { return it.ID == id }) })
		page.Goals = append(page.Goals, g)
	}
	if i := slices.IndexFunc(items, func(it Item) bool { return it.ID == words.AheadItem }); i >= 0 && ready(items[i]) && written[words.AheadItem] == items[i].fact() {
		page.Ahead, page.AheadItem = words.Ahead, words.AheadItem
	}
	// The pill's line is about one item, so it stands only while that item is as it was when she wrote it and no other needs the owner first.
	if words.BarItem != "" && (len(page.Needs) == 0 || page.Needs[0] == words.BarItem) && written[words.BarItem] == factsOf(items)[words.BarItem] {
		page.Bar = words.Bar
	}
	return page
}
