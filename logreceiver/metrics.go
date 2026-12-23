package main

import (
	"encoding/json"
	"fmt"
	"io"
	"sync"
	"time"
)

// ReceiverMetrics keeps measurement counters separate from rate-control windows.
// Writers are serialized; completion records count output operations, not unique IDs.
type ReceiverMetrics struct {
	mu              sync.Mutex
	Stats           io.Writer
	Completions     io.Writer
	started, last   time.Time
	total, previous uint64
	err             error
}

type completionRecord struct {
	Type            string    `json:"type"`
	CompletedAt     time.Time `json:"completed_at"`
	ElapsedSeconds  float64   `json:"elapsed_seconds"`
	CompletionIndex uint64    `json:"completion_index"`
	RunID           string    `json:"run_id,omitempty"`
	Sequence        int64     `json:"sequence,omitempty"`
	LogID           string    `json:"log_id,omitempty"`
	EventID         string    `json:"event_id,omitempty"`
	Raw             string    `json:"raw"`
}

type receiverStats struct {
	Type           string    `json:"type"`
	Time           time.Time `json:"time"`
	ElapsedSeconds float64   `json:"elapsed_seconds"`
	WindowSeconds  float64   `json:"window_seconds"`
	CompletedCount uint64    `json:"completed_count"`
	CompletedTotal uint64    `json:"completed_total"`
	CompletionRate float64   `json:"completion_rate_per_second"`
	RatePerSecond  int       `json:"rate_per_second"`
	BusyRatio      float64   `json:"busy_ratio"`
	Final          bool      `json:"final"`
}

func (m *ReceiverMetrics) start(now time.Time) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.started, m.last = now, now
}

func (m *ReceiverMetrics) record(line string, completed time.Time) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.err != nil {
		return m.err
	}
	if m.started.IsZero() {
		m.started, m.last = completed, completed
	}
	m.total++
	if m.Completions == nil {
		return nil
	}
	type logMetadata struct {
		RunID    string `json:"run_id"`
		Sequence int64  `json:"sequence"`
		LogID    string `json:"log_id"`
		EventID  string `json:"event_id"`
	}
	var metadata logMetadata
	// Plain-text logs remain valid. IDs are available only when supplied as JSON.
	if err := json.Unmarshal([]byte(line), &metadata); err != nil {
		metadata = logMetadata{}
	}

	record := completionRecord{Type: "completion", CompletedAt: completed.UTC(), ElapsedSeconds: completed.Sub(m.started).Seconds(), CompletionIndex: m.total, RunID: metadata.RunID, Sequence: metadata.Sequence, LogID: metadata.LogID, EventID: metadata.EventID, Raw: line}
	if err := json.NewEncoder(m.Completions).Encode(record); err != nil {
		m.err = fmt.Errorf("write completion metrics: %w", err)
	}
	return m.err
}

func (m *ReceiverMetrics) sample(now time.Time, rate *RateLimiter, final bool) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.err != nil {
		return m.err
	}
	if m.Stats == nil {
		return nil
	}
	seconds := now.Sub(m.last).Seconds()
	count := m.total - m.previous
	throughput := float64(0)
	if seconds > 0 {
		throughput = float64(count) / seconds
	}
	stats := receiverStats{Type: "receiver_stats", Time: now.UTC(), ElapsedSeconds: now.Sub(m.started).Seconds(), WindowSeconds: seconds, CompletedCount: count, CompletedTotal: m.total, CompletionRate: throughput, Final: final}
	if rate != nil {
		rate.mu.Lock()
		stats.RatePerSecond, stats.BusyRatio = rate.currentRate, rate.busyRatio
		rate.mu.Unlock()
	}
	if err := json.NewEncoder(m.Stats).Encode(stats); err != nil {
		m.err = fmt.Errorf("write receiver metrics: %w", err)
		return m.err
	}
	m.last, m.previous = now, m.total
	return nil
}
