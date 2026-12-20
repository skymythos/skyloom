package runtimeactivity

import (
	"encoding/json"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"
)

type Source func() (bool, error)

// DetailedSnapshot describes runtime activity together with active reasons and user process count.
type DetailedSnapshot struct {
	Active           bool      `json:"active"`
	LastActivityAt   time.Time `json:"lastActivityAt"`
	ActiveReasons    []string  `json:"activeReasons,omitempty"`
	UserProcessCount int       `json:"userProcessCount,omitempty"`
}

type Tracker struct {
	mu                sync.Mutex
	now               func() time.Time
	active            int
	last              time.Time
	sources           []Source
	observed          bool
	observedSet       bool
	procRoot          string
	managedRoots      map[int]int
	interactiveShells map[int]int
}

func New(sources ...Source) *Tracker {
	now := time.Now
	return &Tracker{
		now:               now,
		last:              now().UTC(),
		sources:           sources,
		procRoot:          "/proc",
		managedRoots:      make(map[int]int),
		interactiveShells: make(map[int]int),
	}
}

// SetProcRoot sets the procfs root directory scanned by DetailedSnapshot.
func (t *Tracker) SetProcRoot(dir string) {
	t.mu.Lock()
	t.procRoot = dir
	t.mu.Unlock()
}

// RegisterManagedRoot registers a platform-managed long-lived root PID and returns an idempotent unregister func.
func (t *Tracker) RegisterManagedRoot(pid int) func() {
	return t.registerPID(&t.managedRoots, pid)
}

// RegisterInteractiveShell registers a top-level interactive shell PID and returns an idempotent unregister func.
func (t *Tracker) RegisterInteractiveShell(pid int) func() {
	return t.registerPID(&t.interactiveShells, pid)
}

func (t *Tracker) registerPID(target *map[int]int, pid int) func() {
	if t == nil || pid <= 0 {
		return func() {}
	}
	t.mu.Lock()
	if *target == nil {
		*target = make(map[int]int)
	}
	(*target)[pid]++
	t.mu.Unlock()
	var once sync.Once
	return func() {
		once.Do(func() {
			t.mu.Lock()
			if count := (*target)[pid]; count <= 1 {
				delete(*target, pid)
			} else {
				(*target)[pid] = count - 1
			}
			t.mu.Unlock()
		})
	}
}

func (t *Tracker) AddSource(source Source) {
	t.mu.Lock()
	t.sources = append(t.sources, source)
	t.mu.Unlock()
}

func (t *Tracker) Begin() func() {
	t.mu.Lock()
	t.active++
	t.last = t.now().UTC()
	t.mu.Unlock()
	var once sync.Once
	return func() {
		once.Do(func() {
			t.mu.Lock()
			if t.active > 0 {
				t.active--
			}
			t.last = t.now().UTC()
			t.mu.Unlock()
		})
	}
}

func (t *Tracker) Touch() {
	t.mu.Lock()
	t.last = t.now().UTC()
	t.mu.Unlock()
}

func (t *Tracker) Snapshot() (bool, time.Time, error) {
	manual, sourceActive, err := t.evaluateSources()
	if err != nil {
		return false, time.Time{}, err
	}
	active := manual || sourceActive
	return active, t.recordObserved(active), nil
}

// DetailedSnapshot returns runtime activity along with active reasons and user process count.
// When manual activity and registered sources are all inactive, it scans procRoot on demand.
func (t *Tracker) DetailedSnapshot() (DetailedSnapshot, error) {
	manual, sourceActive, err := t.evaluateSources()
	if err != nil {
		return DetailedSnapshot{}, err
	}
	var reasons []string
	if manual {
		reasons = append(reasons, "manual")
	}
	if sourceActive {
		reasons = append(reasons, "source")
	}
	active := manual || sourceActive
	userProcessCount := 0
	if !active {
		count, scanErr := t.scanProc()
		if scanErr != nil {
			return DetailedSnapshot{}, scanErr
		}
		userProcessCount = count
		if userProcessCount > 0 {
			active = true
			reasons = append(reasons, "user_process")
		}
	}
	last := t.recordObserved(active)
	return DetailedSnapshot{
		Active:           active,
		LastActivityAt:   last,
		ActiveReasons:    reasons,
		UserProcessCount: userProcessCount,
	}, nil
}

func (t *Tracker) evaluateSources() (bool, bool, error) {
	t.mu.Lock()
	manual := t.active > 0
	sources := append([]Source(nil), t.sources...)
	t.mu.Unlock()
	sourceActive := false
	for _, source := range sources {
		value, err := source()
		if err != nil {
			return false, false, err
		}
		sourceActive = sourceActive || value
	}
	return manual, sourceActive, nil
}

func (t *Tracker) recordObserved(active bool) time.Time {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.observedSet && active != t.observed {
		t.last = t.now().UTC()
	}
	t.observed, t.observedSet = active, true
	return t.last
}

func Handler(owner string, generation uint64, tracker *Tracker) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		actualGeneration, err := strconv.ParseUint(strings.TrimSpace(r.Header.Get("X-Fusion-Runtime-Generation")), 10, 64)
		if owner == "" || generation == 0 || r.Header.Get("X-Forwarded-User") != owner || err != nil || actualGeneration != generation {
			http.Error(w, "forbidden", http.StatusForbidden)
			return
		}
		snapshot, err := tracker.DetailedSnapshot()
		if err != nil {
			http.Error(w, "runtime activity unavailable", http.StatusServiceUnavailable)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Cache-Control", "no-store")
		_ = json.NewEncoder(w).Encode(struct {
			Active           bool     `json:"active"`
			LastActivityAt   string   `json:"lastActivityAt"`
			ActiveReasons    []string `json:"activeReasons,omitempty"`
			UserProcessCount int      `json:"userProcessCount,omitempty"`
		}{
			Active:           snapshot.Active,
			LastActivityAt:   snapshot.LastActivityAt.Format(time.RFC3339Nano),
			ActiveReasons:    snapshot.ActiveReasons,
			UserProcessCount: snapshot.UserProcessCount,
		})
	})
}
