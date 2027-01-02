package work

import (
	"context"
	"slices"
	"time"
)

// aheadMost is how many texts June prepared by herself may stand on the page at a time. One older than aheadFor no longer counts, so texts the owner never reads cannot stop her for good.
const (
	aheadMost = 3
	aheadFor  = 48 * time.Hour
)

// tried is the step June last took by herself on an item and failed at: its kind and the item as it was then. A step is the same step while both are the same, however the page words its label and goal, so a page written anew does not run it again; another kind of step, or an item that has moved, is a new one.
type tried struct {
	Kind string `json:"kind"`
	Fact fact   `json:"fact"`
}

// prepare takes by herself the text steps the page names, one after another in the page's order, so the owner finds the text ready. It runs after a page is written. It takes nothing while it is switched off, June is paused or a call is being recorded, never more than aheadMost of her own texts of the last aheadFor standing at a time, never an item that has a result or was put off, and never again the step it failed at. A text made this way makes no notice: it shows on the page and in the box. A failure of hers is not told either, unless the owner pressed the step meanwhile.
func (s *Service) prepare(ctx context.Context) {
	if !s.preparing.TryLock() {
		return
	}
	defer s.preparing.Unlock()
	for ctx.Err() == nil {
		list, err := s.build(ctx, DefaultDays)
		if err != nil {
			return
		}
		s.ignored(list.Items)
		s.mu.Lock()
		item, o := s.nextAhead(list.Items)
		if o == nil {
			s.mu.Unlock()
			return
		}
		s.mark(item.ID, true, "")
		s.ahead[item.ID] = o.Label
		s.mu.Unlock()
		s.Refresh(context.WithoutCancel(ctx))

		stepCtx, cancel := context.WithTimeout(ctx, stepTimeout)
		r, err := s.finish(stepCtx, item.ID, o, "")
		cancel()

		s.mu.Lock()
		pressed := s.ahead[item.ID] == ""
		delete(s.ahead, item.ID)
		waiting := s.pressed[item.ID]
		delete(s.pressed, item.ID)
		if ctx.Err() != nil {
			// June is stopping, so nothing is known of the step and it is taken again after she starts.
		} else if err != nil {
			if s.cache.Tried == nil {
				s.cache.Tried = map[string]tried{}
			}
			s.cache.Tried[item.ID] = tried{o.Kind, item.fact()}
		} else if kept, ok := s.cache.Ready[item.ID]; ok && !pressed {
			kept.Ahead = true
			s.cache.Ready[item.ID] = kept
		}
		s.mu.Unlock()
		s.save()
		for _, done := range waiting {
			done(r, err)
		}
	}
}

// ignored records as "ignored" each text June prepared that has stood unused for aheadFor, once per text.
func (s *Service) ignored(items []Item) {
	if s.Press == nil {
		return
	}
	var passed []Item
	s.mu.Lock()
	for _, it := range items {
		if r, ok := s.cache.Ready[it.ID]; ok && r.Ahead && !r.Counted && r.Text != "" && it.State != Done && time.Since(r.At) >= aheadFor {
			passed = append(passed, it)
		}
	}
	s.mu.Unlock()
	for _, it := range passed {
		s.record(it, "ignored")
	}
	if len(passed) > 0 {
		s.save()
	}
}

// nextAhead picks the step June takes next by herself: the first text step in the page's order that the rules of prepare allow, with its item, or nil. The caller holds the lock.
func (s *Service) nextAhead(items []Item) (Item, *Offer) {
	if s.Ahead == nil || !s.Ahead() || s.Asker == nil || s.cache.Page == nil || s.Paused != nil && s.Paused() || s.Recording != nil && s.Recording() {
		return Item{}, nil
	}
	if s.ahead == nil {
		s.ahead, s.pressed = map[string]string{}, map[string][]func(Ready, error){}
	}
	standing := 0
	for _, r := range s.cache.Ready {
		if r.Ahead && time.Since(r.At) < aheadFor {
			standing++
		}
	}
	if standing >= aheadMost {
		return Item{}, nil
	}
	for _, p := range s.cache.Page.Parts {
		i := slices.IndexFunc(items, func(it Item) bool { return it.ID == p.Item })
		if p.Offer == nil || p.Offer.Kind != StepAsk || i < 0 || items[i].State == Done || items[i].State == SetAside {
			continue
		}
		if _, done := s.cache.Ready[p.Item]; done || s.stepping[p.Item] || s.cache.Tried[p.Item] == (tried{p.Offer.Kind, items[i].fact()}) {
			continue
		}
		if s.Less != nil && s.Less(items[i].Source, items[i].key) {
			continue
		}
		return items[i], p.Offer
	}
	return Item{}, nil
}
