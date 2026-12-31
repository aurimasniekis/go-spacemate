package chat

import (
	"log/slog"
	"slices"
	"sync"
)

const (
	// inThread and inAll bound the messages without a mention that wait for
	// their thread to be read: in one thread, and in all of them.
	inThread = 10
	inAll    = 100
)

// Lanes do the work of each thread in the order it came, outside the event
// handler of a platform, so that reading one thread holds up nothing else.
type Lanes struct {
	log *slog.Logger

	mu    sync.Mutex
	lanes map[string]*lane // only those at work
	count int              // of the messages without a mention
	wg    sync.WaitGroup
}

type lane struct{ jobs []laneJob }

type laneJob struct {
	message string // without a mention; empty: not counted
	do      func()
}

// NewLanes returns lanes for one platform.
func NewLanes(log *slog.Logger) *Lanes { return &Lanes{log: log, lanes: map[string]*lane{}} }

// Unread adds a message without a mention, whose thread has to be read first.
// One that already waits is not added again. When too much waits it is left
// alone, so a mention is needed.
func (l *Lanes) Unread(thread, message string, do func()) {
	l.mu.Lock()
	defer l.mu.Unlock()
	w := l.lanes[thread]
	n := 0
	if w != nil {
		if slices.ContainsFunc(w.jobs, func(j laneJob) bool { return j.message == message }) {
			return
		}
		for _, j := range w.jobs {
			if j.message != "" {
				n++
			}
		}
	}
	if n >= inThread || l.count >= inAll {
		l.log.Warn("a message without a mention is left alone, because too many wait for their threads to be read")
		return
	}
	l.count++
	if w == nil {
		w = &lane{}
		l.lanes[thread] = w
		l.wg.Go(func() { l.run(thread, w) })
	}
	w.jobs = append(w.jobs, laneJob{message, do})
}

// Behind adds work after what waits for a thread, and reports false when
// nothing does: then the caller does it at once.
func (l *Lanes) Behind(thread string, do func()) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	w := l.lanes[thread]
	if w != nil {
		w.jobs = append(w.jobs, laneJob{do: do})
	}
	return w != nil
}

// run does the jobs of a lane. The one at work stays first, so that it counts
// and is known.
func (l *Lanes) run(thread string, w *lane) {
	l.mu.Lock()
	defer l.mu.Unlock()
	for len(w.jobs) > 0 {
		j := w.jobs[0]
		l.mu.Unlock()
		j.do()
		l.mu.Lock()
		w.jobs = w.jobs[1:]
		if j.message != "" {
			l.count--
		}
	}
	delete(l.lanes, thread)
}

// Wait waits until no lane is at work. Its context has ended by then, so that
// what still has to be read is left.
func (l *Lanes) Wait() { l.wg.Wait() }
