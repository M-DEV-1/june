package work

import (
	"context"
	"errors"
	"slices"
	"time"

	"june/internal/util"
)

// Ready is what June made when the owner pressed an item's step: the step's label, the text, and when it was finished.
type Ready struct {
	Label string    `json:"label"`
	Text  string    `json:"text"`
	At    time.Time `json:"at"`
}

// ErrNoStep means the item has no step June can run by herself, or the step is running or already done.
var ErrNoStep = errors.New("there is no step to take on that item")

// readyRunes caps a kept result, about 1,500 tokens.
const readyRunes = 6000

// StepLabel returns the label of the step June can run by herself on an item, the kind that writes a text, or "" when the page has none for it or it is running or done.
func (s *Service) StepLabel(item string) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	if o := s.stepOf(item); o != nil {
		return o.Label
	}
	return ""
}

// stepOf returns the page's ask step for an item that is not running and has no result yet. The caller holds the lock.
func (s *Service) stepOf(item string) *Offer {
	if s.cache.Page == nil || s.stepping[item] || s.cache.Ready[item].Text != "" {
		return nil
	}
	for _, p := range s.cache.Page.Parts {
		if p.Item == item && p.Offer != nil && p.Offer.Kind == StepAsk {
			return p.Offer
		}
	}
	return nil
}

// RunStep takes an item's step once: it asks June the step's goal with the item's own words under it as quoted material, keeps the answer with the item and tells the listeners the page changed. Input: the item's id. Output: what she made, ErrNoStep when there is no step to run or it has been run, or the ask's error, after which the step can be pressed again.
func (s *Service) RunStep(ctx context.Context, item string) (Ready, error) {
	s.mu.Lock()
	o := s.stepOf(item)
	if o == nil || s.Asker == nil {
		s.mu.Unlock()
		return Ready{}, ErrNoStep
	}
	if s.stepping == nil {
		s.stepping = map[string]bool{}
	}
	s.stepping[item] = true
	label, goal := o.Label, o.Goal
	s.mu.Unlock()

	about := ""
	if list, err := s.build(ctx, DefaultDays); err == nil {
		if i := slices.IndexFunc(list.Items, func(it Item) bool { return it.ID == item }); i >= 0 {
			about = util.Quote(list.Items[i].Title + "\n" + list.Items[i].Question)
		}
	}
	text, err := s.Asker(ctx, goal+"\nWrite the finished text itself, ready to read or send, and say plainly what you could not find. Send nothing.\n"+about)

	s.mu.Lock()
	delete(s.stepping, item)
	made := Ready{Label: label, Text: util.Runes(text, readyRunes), At: time.Now()}
	if err == nil && made.Text != "" {
		if s.cache.Ready == nil {
			s.cache.Ready = map[string]Ready{}
		}
		s.cache.Ready[item] = made
	} else if err == nil {
		err = errors.New("she came back with nothing")
	}
	s.mu.Unlock()
	if err != nil {
		return Ready{}, err
	}
	s.save()
	s.Refresh(context.WithoutCancel(ctx))
	return made, nil
}

// dress puts what June made on the page: each result with its item, no step on an item whose step is running or done, and a sentence of her own when she wrote none. A result goes when its item is done or gone. The caller holds the lock.
func (s *Service) dress(page *Page, items []Item) *Page {
	for id := range s.cache.Ready {
		if !slices.ContainsFunc(items, func(it Item) bool { return it.ID == id && it.State != Done }) {
			delete(s.cache.Ready, id)
		}
	}
	for i, p := range page.Parts {
		if made, ok := s.cache.Ready[p.Item]; ok {
			page.Parts[i].Ready, page.Parts[i].Offer = &made, nil
			if page.Ahead == "" {
				page.Ahead, page.AheadItem = "I have a text ready for you: "+made.Label+".", p.Item
			}
		} else if s.stepping[p.Item] {
			page.Parts[i].Offer = nil
		}
	}
	return page
}
