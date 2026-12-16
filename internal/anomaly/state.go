package anomaly

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/wade6716/vnstat-reporter/internal/analytics"
	"github.com/wade6716/vnstat-reporter/internal/config"
)

// Action represents the notification decision produced by the anomaly state machine.
type Action string

const (
	ActionNone     Action = "none"
	ActionAlert    Action = "alert"
	ActionSuppress Action = "suppress"
	ActionRecovery Action = "recovery"
)

// State tracks an ongoing anomaly incident across daemon ticks and Cron runs.
type State struct {
	Active          bool      `json:"active"`
	Level           string    `json:"level,omitempty"`
	LastAlertAt     time.Time `json:"last_alert_at,omitempty"`
	LastAlertBytes  int64     `json:"last_alert_bytes,omitempty"`
	LastWindowStart time.Time `json:"last_window_start,omitempty"`
	ActiveSince     time.Time `json:"active_since,omitempty"`
	PeakBytes       int64     `json:"peak_bytes,omitempty"`
	PeakAt          time.Time `json:"peak_at,omitempty"`
	ConsecutiveHits int       `json:"consecutive_hits,omitempty"`
	AlertCount      int       `json:"alert_count,omitempty"`
}

// AlertEvent packages an anomaly evaluation together with state-machine context for formatting and delivery.
type AlertEvent struct {
	Action           Action
	Reason           string // "new_anomaly", "escalated", "cooldown_reminder", "recovery", "suppressed", "pending_hits", "normal"
	Evaluation       Evaluation
	EscalatedFrom    string        // previous level if escalated from warning -> critical
	LastAlertTraffic *float64      // previous alerted window billable traffic (in TrafficUnit) when escalated
	IncidentStart    time.Time     // in DisplayTZ (ReportTZ / ResetTZ)
	IncidentDuration time.Duration // populated on recovery or ongoing reminders
	PeakTraffic      float64       // peak billable traffic during incident (in TrafficUnit)
	PeakAt           time.Time     // in DisplayTZ (ReportTZ / ResetTZ)
	AlertCount       int
}

// EvaluateTransition applies consecutive-hit confirmation, cooldown suppression, escalation override,
// recovery hysteresis, and recovery notifications to produce the next State and AlertEvent.
func EvaluateTransition(
	prev State,
	eval Evaluation,
	cfg config.AnomalyConfig,
	nowUTC time.Time,
) (State, AlertEvent) {
	if nowUTC.IsZero() {
		nowUTC = time.Now().UTC()
	} else {
		nowUTC = nowUTC.UTC()
	}

	resetTZ := eval.DisplayTZ()

	next := prev
	event := AlertEvent{
		Action:     ActionNone,
		Reason:     "normal",
		Evaluation: eval,
	}

	// If data is missing or stale, preserve existing state without emitting false alerts or false recoveries.
	if eval.SkippedReason == "no_data" || eval.SkippedReason == "stale_data" {
		event.Reason = eval.SkippedReason
		return next, event
	}

	curBytes := eval.CurrentWindow.BillBytes
	divisor := eval.UnitDivisor
	if divisor <= 0 {
		divisor = 1024 * 1024 * 1024
	}

	if eval.Triggered {
		next.ConsecutiveHits++
		if curBytes > next.PeakBytes {
			next.PeakBytes = curBytes
			next.PeakAt = nowUTC
		}

		requiredHits := cfg.ConsecutiveHits
		if requiredHits < 1 {
			requiredHits = 1
		}

		if !next.Active {
			if next.ConsecutiveHits < requiredHits {
				event.Action = ActionNone
				event.Reason = "pending_hits"
				return next, event
			}
			// New incident confirmed!
			next.Active = true
			next.Level = eval.Level
			next.ActiveSince = nowUTC
			next.LastAlertAt = nowUTC
			next.LastAlertBytes = curBytes
			next.LastWindowStart = eval.CurrentWindow.StartUTC
			next.PeakBytes = curBytes
			next.PeakAt = nowUTC
			next.AlertCount = 1

			event.Action = ActionAlert
			event.Reason = "new_anomaly"
			event.IncidentStart = next.ActiveSince.In(resetTZ)
			event.PeakTraffic = analytics.BytesToUnit(next.PeakBytes, divisor)
			event.PeakAt = next.PeakAt.In(resetTZ)
			event.AlertCount = next.AlertCount
			return next, event
		}

		// Ongoing active incident: check cooldown and escalation override.
		cooldownExpired := cfg.Cooldown == 0 || nowUTC.Sub(next.LastAlertAt) >= cfg.Cooldown
		levelEscalated := next.Level == "warning" && eval.Level == "critical"
		trafficEscalated := cfg.EscalationFactor > 0 &&
			next.LastAlertBytes > 0 &&
			float64(curBytes) >= float64(next.LastAlertBytes)*cfg.EscalationFactor

		if levelEscalated || trafficEscalated || cooldownExpired {
			prevLevel := next.Level
			prevBytes := next.LastAlertBytes

			next.Level = eval.Level
			next.LastAlertAt = nowUTC
			next.LastAlertBytes = curBytes
			next.LastWindowStart = eval.CurrentWindow.StartUTC
			next.AlertCount++

			event.Action = ActionAlert
			if levelEscalated || trafficEscalated {
				event.Reason = "escalated"
				if levelEscalated {
					event.EscalatedFrom = prevLevel
				}
				if prevBytes > 0 {
					v := analytics.BytesToUnit(prevBytes, divisor)
					event.LastAlertTraffic = &v
				}
			} else {
				event.Reason = "cooldown_reminder"
			}
			event.IncidentStart = next.ActiveSince.In(resetTZ)
			event.IncidentDuration = nowUTC.Sub(next.ActiveSince)
			event.PeakTraffic = analytics.BytesToUnit(next.PeakBytes, divisor)
			event.PeakAt = next.PeakAt.In(resetTZ)
			event.AlertCount = next.AlertCount
			return next, event
		}

		// Suppressed during cooldown.
		event.Action = ActionSuppress
		event.Reason = "suppressed"
		event.IncidentStart = next.ActiveSince.In(resetTZ)
		event.IncidentDuration = nowUTC.Sub(next.ActiveSince)
		event.PeakTraffic = analytics.BytesToUnit(next.PeakBytes, divisor)
		event.PeakAt = next.PeakAt.In(resetTZ)
		event.AlertCount = next.AlertCount
		return next, event
	}

	// Not triggered: reset consecutive hit counter.
	next.ConsecutiveHits = 0

	if !next.Active {
		return next, event
	}

	// Currently active: apply hysteresis before declaring recovery.
	if !eval.BelowRecoveryThreshold {
		event.Action = ActionNone
		event.Reason = "hysteresis_hold"
		event.IncidentStart = next.ActiveSince.In(resetTZ)
		event.IncidentDuration = nowUTC.Sub(next.ActiveSince)
		event.PeakTraffic = analytics.BytesToUnit(next.PeakBytes, divisor)
		event.PeakAt = next.PeakAt.In(resetTZ)
		event.AlertCount = next.AlertCount
		return next, event
	}

	// Cleanly recovered below hysteresis band.
	incidentStart := next.ActiveSince
	incidentDuration := nowUTC.Sub(incidentStart)
	if incidentStart.IsZero() || incidentDuration < 0 {
		incidentDuration = 0
	}
	peakBytes := next.PeakBytes
	peakAt := next.PeakAt
	alertCount := next.AlertCount

	// Reset incident fields while keeping clean state.
	next = State{}

	event.IncidentStart = incidentStart.In(resetTZ)
	event.IncidentDuration = incidentDuration
	event.PeakTraffic = analytics.BytesToUnit(peakBytes, divisor)
	if !peakAt.IsZero() {
		event.PeakAt = peakAt.In(resetTZ)
	}
	event.AlertCount = alertCount

	if cfg.NotifyRecovery {
		event.Action = ActionRecovery
		event.Reason = "recovery"
	} else {
		event.Action = ActionNone
		event.Reason = "recovered_silent"
	}
	return next, event
}

func sanitizeFilenamePart(s string) string {
	var b strings.Builder
	for _, r := range strings.ToLower(strings.TrimSpace(s)) {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || r == '-' || r == '_' {
			b.WriteRune(r)
		} else {
			b.WriteByte('_')
		}
	}
	out := strings.Trim(b.String(), "_")
	if out == "" {
		return "default"
	}
	return out
}

// ResolveStatePath resolves the state persistence file path.
// Returning "" indicates in-memory only mode.
func ResolveStatePath(configured string, serverName string) string {
	trimmed := strings.TrimSpace(configured)
	switch strings.ToLower(trimmed) {
	case "none", "memory", "off":
		return ""
	case "":
		name := fmt.Sprintf("vnstat-reporter-anomaly-%s.json", sanitizeFilenamePart(serverName))
		return filepath.Join(os.TempDir(), name)
	default:
		return trimmed
	}
}

// StateStore loads and atomically persists anomaly State, with graceful in-memory fallback.
type StateStore struct {
	mu     sync.Mutex
	path   string
	memory State
	loaded bool
}

// NewStateStore creates a StateStore backed by path (or purely in-memory if path is empty).
func NewStateStore(path string) *StateStore {
	return &StateStore{path: path}
}

// Path returns the backing file path, or "" if in-memory only.
func (s *StateStore) Path() string {
	return s.path
}

// Load returns the persisted anomaly State (or zero State if no file exists yet).
func (s *StateStore) Load() (State, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if s.path == "" {
		return s.memory, nil
	}
	data, err := os.ReadFile(s.path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			if s.loaded {
				return s.memory, nil
			}
			return State{}, nil
		}
		return s.memory, err
	}
	var st State
	if err := json.Unmarshal(data, &st); err != nil {
		return State{}, fmt.Errorf("corrupt anomaly state file %q: %w", s.path, err)
	}
	s.memory = st
	s.loaded = true
	return st, nil
}

// Save updates in-memory state and atomically persists it to disk if configured.
func (s *StateStore) Save(st State) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	s.memory = st
	s.loaded = true
	if s.path == "" {
		return nil
	}

	dir := filepath.Dir(s.path)
	if dir != "" && dir != "." {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return err
		}
	}

	payload, err := json.MarshalIndent(st, "", "  ")
	if err != nil {
		return err
	}
	payload = append(payload, '\n')

	tmp, err := os.CreateTemp(dir, ".vnstat-anomaly-*.tmp")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	if _, err := tmp.Write(payload); err != nil {
		_ = tmp.Close()
		_ = os.Remove(tmpName)
		return err
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmpName)
		return err
	}
	if err := os.Chmod(tmpName, 0o600); err != nil {
		_ = os.Remove(tmpName)
		return err
	}
	if err := os.Rename(tmpName, s.path); err != nil {
		_ = os.Remove(tmpName)
		return err
	}
	return nil
}
