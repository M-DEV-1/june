package tracker

import "time"

// ocrInterval is how long a window waits between two OCR runs, and the average time between runs over all windows.
const ocrInterval = 90 * time.Second

// ocrRuns is how many OCR runs may fall inside any stretch of ocrRuns times ocrInterval: one per interval in the long run, with a few at once for a user switching between windows that publish no text.
const ocrRuns = 3

// ocrWindow is one window as OCR keeps track of it: its application and title.
type ocrWindow struct{ app, title string }

// ocrRead is the last time a window was read off its picture, and a hash of the pixels.
type ocrRead struct {
	at  time.Time
	sum uint64
}

// ocrBudget decides when OCR may run, so that a window not read yet comes before one that has been, within a fixed share of the CPU. Only the capture touches it.
type ocrBudget struct {
	runs  []time.Time
	reads map[ocrWindow]ocrRead
}

// wait says how long OCR has to wait before it may read a window. Input: the window and the time. Output: 0 when it may run now. A window read off its picture within RecentCapture waits ocrInterval between reads and leaves the last run free for a new window.
func (b *ocrBudget) wait(w ocrWindow, now time.Time) time.Duration {
	limit, left := ocrRuns, time.Duration(0)
	if b.known(w, now) {
		limit, left = ocrRuns-1, ocrInterval-now.Sub(b.reads[w].at)
	}
	if n := len(b.runs); n >= limit {
		left = max(left, ocrRuns*ocrInterval-now.Sub(b.runs[n-limit]))
	}
	return max(left, 0)
}

// known reports whether a window was read off its picture within RecentCapture.
func (b *ocrBudget) known(w ocrWindow, now time.Time) bool {
	last, ok := b.reads[w]
	return ok && now.Sub(last.at) < RecentCapture
}

// ran records one OCR run. Input: the window it read, the time, and the hash of the pixels.
func (b *ocrBudget) ran(w ocrWindow, now time.Time, sum uint64) {
	b.runs = append(b.runs, now)
	if len(b.runs) > ocrRuns {
		b.runs = b.runs[1:]
	}
	b.read(w, now, sum)
}

// read records when a window was last known to show the pixels OCR read, which costs OCR nothing.
func (b *ocrBudget) read(w ocrWindow, now time.Time, sum uint64) {
	if b.reads == nil {
		b.reads = map[ocrWindow]ocrRead{}
	}
	for old, read := range b.reads {
		if now.Sub(read.at) >= RecentCapture {
			delete(b.reads, old)
		}
	}
	b.reads[w] = ocrRead{at: now, sum: sum}
}
