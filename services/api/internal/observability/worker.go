package observability

import (
	"sort"
	"sync"
	"time"
)

// WorkerMetrics is the scrape surface for one worker process. Each process
// owns the tracker for every loop it runs and exposes only aggregate counters
// and timestamps; no job identifiers, payloads, or errors are included.
type WorkerMetrics struct {
	mu      sync.Mutex
	workers map[string]*WorkerTracker
	now     func() time.Time
}

func NewWorkerMetrics() *WorkerMetrics {
	return &WorkerMetrics{
		workers: make(map[string]*WorkerTracker),
		now:     func() time.Time { return time.Now().UTC() },
	}
}

func (m *WorkerMetrics) Tracker(name string, enabled bool) *WorkerTracker {
	m.mu.Lock()
	defer m.mu.Unlock()
	if existing, ok := m.workers[name]; ok {
		existing.SetEnabled(enabled)
		return existing
	}
	tracker := &WorkerTracker{name: name, enabled: enabled, now: m.now}
	m.workers[name] = tracker
	return tracker
}

// Samples returns one sorted set of the five worker metric families. Every
// registered loop is present even before its first cycle completes.
func (m *WorkerMetrics) Samples() []Sample {
	m.mu.Lock()
	names := make([]string, 0, len(m.workers))
	trackers := make(map[string]*WorkerTracker, len(m.workers))
	for name, tracker := range m.workers {
		names = append(names, name)
		trackers[name] = tracker
	}
	m.mu.Unlock()
	sort.Strings(names)
	samples := make([]Sample, 0, len(names)*5)
	for _, name := range names {
		state := trackers[name].State()
		labels := []Label{{Name: "worker", Value: name}}
		samples = append(samples,
			Sample{Name: "alulum_worker_enabled", Labels: labels, Value: boolValue(state.Enabled)},
			Sample{Name: "alulum_worker_last_success_timestamp_seconds", Labels: labels, Value: timestampValue(state.LastSuccess)},
			Sample{Name: "alulum_worker_cycles_total", Labels: labels, Value: float64(state.Cycles)},
			Sample{Name: "alulum_worker_errors_total", Labels: labels, Value: float64(state.Errors)},
			Sample{Name: "alulum_worker_last_batch_items", Labels: labels, Value: float64(state.LastBatch)},
		)
	}
	return samples
}

type WorkerState struct {
	Enabled     bool
	LastSuccess time.Time
	Cycles      uint64
	Errors      uint64
	LastBatch   int
}

// WorkerTracker owns the lifecycle counters of one worker loop. A nil tracker
// is intentionally a no-op so tests and commands can leave metrics disabled.
type WorkerTracker struct {
	name    string
	now     func() time.Time
	mu      sync.Mutex
	enabled bool
	last    time.Time
	cycles  uint64
	errors  uint64
	batch   int
}

func (t *WorkerTracker) Start() {
	if t == nil {
		return
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	t.last = t.now()
}

// Record completes one loop iteration. Success advances last_success; any
// error increments errors_total and leaves last_success unchanged.
func (t *WorkerTracker) Record(batch int, err error) {
	if t == nil {
		return
	}
	if batch < 0 {
		batch = 0
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	t.cycles++
	t.batch = batch
	if err != nil {
		t.errors++
		return
	}
	t.last = t.now()
}

func (t *WorkerTracker) SetEnabled(enabled bool) {
	if t == nil {
		return
	}
	t.mu.Lock()
	t.enabled = enabled
	t.mu.Unlock()
}

func (t *WorkerTracker) State() WorkerState {
	if t == nil {
		return WorkerState{}
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	return WorkerState{
		Enabled: t.enabled, LastSuccess: t.last, Cycles: t.cycles, Errors: t.errors, LastBatch: t.batch,
	}
}

func boolValue(value bool) float64 {
	if value {
		return 1
	}
	return 0
}

func timestampValue(value time.Time) float64 {
	if value.IsZero() {
		return 0
	}
	return float64(value.Unix())
}
