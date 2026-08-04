package main

import (
	"encoding/json"
	"fmt"
	"math"
	"os"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode"
)

type StrategyName string

const (
	StrategyAcceptAll         StrategyName = "accept_all"
	StrategyDeduplicate       StrategyName = "deduplicate"
	StrategyDropByLevel       StrategyName = "drop_by_level"
	StrategySemanticDuplicate StrategyName = "semantic_duplicate"
	StrategyTTL               StrategyName = "ttl"
)

type StrategyPolicy struct {
	Ranges                      []StrategyRange `json:"ranges"`
	DropLevels                  []string        `json:"drop_levels"`
	TTL                         Duration        `json:"ttl"`
	DuplicateWindow             Duration        `json:"duplicate_window"`
	SemanticSimilarityThreshold float64         `json:"semantic_similarity_threshold"`
	SemanticHistorySize         int             `json:"semantic_history_size"`
}

type StrategyRange struct {
	MinUsage   float64        `json:"min_usage"`
	MaxUsage   float64        `json:"max_usage"`
	Strategies []StrategyName `json:"strategies"`
}

type Duration struct {
	time.Duration
}

type StrategyDecision struct {
	Accept   bool
	Reasons  []string
	Metrics  QueueMetrics
	Strategy []StrategyName
}

type StrategyEngine struct {
	mu sync.Mutex

	policy  StrategyPolicy
	metrics QueueMetrics

	seenLogs        map[string]time.Time
	semanticHistory []semanticRecord
	embedder        Embedder
	clock           func() time.Time
}

type Embedder interface {
	Embed(text string) map[string]float64
}

type TokenEmbedder struct{}

type semanticRecord struct {
	message string
	vector  map[string]float64
	seenAt  time.Time
}

func NewStrategyEngine(policy StrategyPolicy) *StrategyEngine {
	policy = normalizeStrategyPolicy(policy)

	return &StrategyEngine{
		policy:   policy,
		seenLogs: make(map[string]time.Time),
		embedder: TokenEmbedder{},
		clock:    time.Now,
	}
}

func NewDefaultStrategyEngine() *StrategyEngine {
	return NewStrategyEngine(DefaultStrategyPolicy())
}

func DefaultStrategyPolicy() StrategyPolicy {
	return StrategyPolicy{
		Ranges: []StrategyRange{
			{
				MinUsage:   0,
				MaxUsage:   0.5,
				Strategies: []StrategyName{StrategyAcceptAll},
			},
			{
				MinUsage:   0.5,
				MaxUsage:   0.7,
				Strategies: []StrategyName{StrategyDeduplicate},
			},
			{
				MinUsage: 0.7,
				MaxUsage: 1.1,
				Strategies: []StrategyName{
					StrategyDropByLevel,
					StrategyTTL,
					StrategySemanticDuplicate,
				},
			},
		},
		DropLevels:                  []string{"debug", "info"},
		TTL:                         Duration{Duration: 5 * time.Minute},
		DuplicateWindow:             Duration{Duration: 10 * time.Minute},
		SemanticSimilarityThreshold: 0.92,
		SemanticHistorySize:         100,
	}
}

func LoadStrategyPolicy(path string) (StrategyPolicy, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return StrategyPolicy{}, fmt.Errorf("read strategy policy: %w", err)
	}

	policy := DefaultStrategyPolicy()
	if err := json.Unmarshal(data, &policy); err != nil {
		return StrategyPolicy{}, fmt.Errorf("parse strategy policy: %w", err)
	}

	return normalizeStrategyPolicy(policy), nil
}

func (e *StrategyEngine) HandleQueueMetrics(metrics QueueMetrics) {
	e.mu.Lock()
	defer e.mu.Unlock()

	e.metrics = metrics
}

func (e *StrategyEngine) Evaluate(entry LogEntry) StrategyDecision {
	e.mu.Lock()
	defer e.mu.Unlock()

	now := e.clock()
	e.cleanup(now)

	activeStrategies := e.activeStrategies()
	decision := StrategyDecision{
		Accept:   true,
		Metrics:  e.metrics,
		Strategy: activeStrategies,
	}

	for _, strategy := range activeStrategies {
		switch strategy {
		case StrategyAcceptAll:
			continue
		case StrategyDeduplicate:
			if e.isDuplicate(entry, now) {
				decision.Accept = false
				decision.Reasons = append(decision.Reasons, "duplicate")
			}
		case StrategyDropByLevel:
			if e.shouldDropLevel(entry.Level) {
				decision.Accept = false
				decision.Reasons = append(decision.Reasons, "drop_level:"+entry.Level)
			}
		case StrategySemanticDuplicate:
			if e.isSemanticDuplicate(entry, now) {
				decision.Accept = false
				decision.Reasons = append(decision.Reasons, "semantic_duplicate")
			}
		case StrategyTTL:
			if e.isExpired(entry, now) {
				decision.Accept = false
				decision.Reasons = append(decision.Reasons, "ttl_expired")
			}
		}
	}

	if decision.Accept {
		e.remember(entry, now)
	}

	return decision
}

func (e *StrategyEngine) activeStrategies() []StrategyName {
	usage := e.metrics.Usage

	for _, r := range e.policy.Ranges {
		if usage >= r.MinUsage && usage < r.MaxUsage {
			return append([]StrategyName(nil), r.Strategies...)
		}
	}

	return []StrategyName{StrategyAcceptAll}
}

func (e *StrategyEngine) isDuplicate(entry LogEntry, now time.Time) bool {
	key := entry.Message
	seenAt, ok := e.seenLogs[key]
	if !ok {
		return false
	}

	return now.Sub(seenAt) <= e.policy.DuplicateWindow.Duration
}

func (e *StrategyEngine) shouldDropLevel(level string) bool {
	level = normalizeLogLevel(level)

	for _, dropLevel := range e.policy.DropLevels {
		if level == normalizeLogLevel(dropLevel) {
			return true
		}
	}

	return false
}

func (e *StrategyEngine) isExpired(entry LogEntry, now time.Time) bool {
	if e.policy.TTL.Duration <= 0 || entry.Timestamp.IsZero() {
		return false
	}

	return now.Sub(entry.Timestamp) > e.policy.TTL.Duration
}

func (e *StrategyEngine) isSemanticDuplicate(entry LogEntry, now time.Time) bool {
	threshold := e.policy.SemanticSimilarityThreshold
	if threshold <= 0 {
		return false
	}

	vector := e.embedder.Embed(entry.Message)
	for _, record := range e.semanticHistory {
		if cosineSimilarity(vector, record.vector) >= threshold {
			return true
		}
	}

	_ = now
	return false
}

func (e *StrategyEngine) remember(entry LogEntry, now time.Time) {
	// isDuplicate uses the parsed message as its key, so store the same key.
	e.seenLogs[entry.Message] = now

	historySize := e.policy.SemanticHistorySize
	if historySize <= 0 {
		return
	}

	e.semanticHistory = append(e.semanticHistory, semanticRecord{
		message: entry.Message,
		vector:  e.embedder.Embed(entry.Message),
		seenAt:  now,
	})

	if len(e.semanticHistory) > historySize {
		e.semanticHistory = e.semanticHistory[len(e.semanticHistory)-historySize:]
	}
}

func (e *StrategyEngine) cleanup(now time.Time) {
	window := e.policy.DuplicateWindow.Duration
	if window <= 0 {
		return
	}

	for key, seenAt := range e.seenLogs {
		if now.Sub(seenAt) > window {
			delete(e.seenLogs, key)
		}
	}
}

func normalizeStrategyPolicy(policy StrategyPolicy) StrategyPolicy {
	defaultPolicy := DefaultStrategyPolicy()

	if len(policy.Ranges) == 0 {
		policy.Ranges = defaultPolicy.Ranges
	}
	if len(policy.DropLevels) == 0 {
		policy.DropLevels = defaultPolicy.DropLevels
	}
	if policy.TTL.Duration == 0 {
		policy.TTL = defaultPolicy.TTL
	}
	if policy.DuplicateWindow.Duration == 0 {
		policy.DuplicateWindow = defaultPolicy.DuplicateWindow
	}
	if policy.SemanticSimilarityThreshold == 0 {
		policy.SemanticSimilarityThreshold = defaultPolicy.SemanticSimilarityThreshold
	}
	if policy.SemanticHistorySize == 0 {
		policy.SemanticHistorySize = defaultPolicy.SemanticHistorySize
	}

	sort.Slice(policy.Ranges, func(i, j int) bool {
		return policy.Ranges[i].MinUsage < policy.Ranges[j].MinUsage
	})

	return policy
}

func (d *Duration) UnmarshalJSON(data []byte) error {
	var raw string
	if err := json.Unmarshal(data, &raw); err == nil {
		duration, err := time.ParseDuration(raw)
		if err != nil {
			return err
		}
		d.Duration = duration
		return nil
	}

	var seconds float64
	if err := json.Unmarshal(data, &seconds); err != nil {
		return err
	}
	d.Duration = time.Duration(seconds * float64(time.Second))
	return nil
}

func (d Duration) MarshalJSON() ([]byte, error) {
	return json.Marshal(d.Duration.String())
}

func (TokenEmbedder) Embed(text string) map[string]float64 {
	vector := make(map[string]float64)
	for _, token := range strings.FieldsFunc(strings.ToLower(text), func(r rune) bool {
		return !unicode.IsLetter(r) && !unicode.IsDigit(r)
	}) {
		if token == "" {
			continue
		}
		vector[token]++
	}

	return vector
}

func cosineSimilarity(a, b map[string]float64) float64 {
	if len(a) == 0 || len(b) == 0 {
		return 0
	}

	var dot, aMagnitude, bMagnitude float64
	for token, aValue := range a {
		dot += aValue * b[token]
		aMagnitude += aValue * aValue
	}
	for _, bValue := range b {
		bMagnitude += bValue * bValue
	}

	if aMagnitude == 0 || bMagnitude == 0 {
		return 0
	}

	return dot / (math.Sqrt(aMagnitude) * math.Sqrt(bMagnitude))
}
