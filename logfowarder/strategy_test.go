package main

import (
	"os"
	"testing"
	"time"
)

func TestDefaultStrategyRanges(t *testing.T) {
	engine := NewDefaultStrategyEngine()

	engine.HandleQueueMetrics(QueueMetrics{Usage: 0.4})
	if decision := engine.Evaluate(NewLogEntry("[Sun Dec 04 04:51:18 2005] [debug] first")); !decision.Accept {
		t.Fatalf("usage 0.4 accepted = false, reasons = %v", decision.Reasons)
	}

	engine.HandleQueueMetrics(QueueMetrics{Usage: 0.6})
	entry := NewLogEntry("[Sun Dec 04 04:51:19 2005] [error] repeated")
	if decision := engine.Evaluate(entry); !decision.Accept {
		t.Fatalf("first duplicate candidate accepted = false, reasons = %v", decision.Reasons)
	}
	if decision := engine.Evaluate(entry); decision.Accept {
		t.Fatalf("second duplicate candidate accepted = true, want false")
	}

	engine.HandleQueueMetrics(QueueMetrics{Usage: 0.8})
	if decision := engine.Evaluate(NewLogEntry("[Sun Dec 04 04:51:20 2005] [info] low priority")); decision.Accept {
		t.Fatalf("info log accepted at high usage, want false")
	}
}

func TestStrategyEngineTTL(t *testing.T) {
	engine := NewStrategyEngine(StrategyPolicy{
		Ranges: []StrategyRange{
			{
				MinUsage:   0,
				MaxUsage:   1.1,
				Strategies: []StrategyName{StrategyTTL},
			},
		},
		TTL: Duration{Duration: time.Minute},
	})
	engine.clock = func() time.Time {
		return time.Date(2005, 12, 4, 4, 53, 0, 0, time.UTC)
	}
	engine.HandleQueueMetrics(QueueMetrics{Usage: 0.9})

	decision := engine.Evaluate(NewLogEntry("[Sun Dec 04 04:51:18 2005] [error] old"))
	if decision.Accept {
		t.Fatal("expired log accepted = true, want false")
	}
}

func TestStrategyEngineSemanticDuplicate(t *testing.T) {
	engine := NewStrategyEngine(StrategyPolicy{
		Ranges: []StrategyRange{
			{
				MinUsage:   0,
				MaxUsage:   1.1,
				Strategies: []StrategyName{StrategySemanticDuplicate},
			},
		},
		SemanticSimilarityThreshold: 0.8,
		SemanticHistorySize:         10,
	})
	engine.HandleQueueMetrics(QueueMetrics{Usage: 0.9})

	first := NewLogEntry("[Sun Dec 04 04:51:18 2005] [error] mod_jk child workerEnv in error state")
	second := NewLogEntry("[Sun Dec 04 04:51:19 2005] [error] mod_jk child workerEnv in error state")

	if decision := engine.Evaluate(first); !decision.Accept {
		t.Fatalf("first semantic candidate accepted = false, reasons = %v", decision.Reasons)
	}
	if decision := engine.Evaluate(second); decision.Accept {
		t.Fatal("semantic duplicate accepted = true, want false")
	}
}

func TestLoadStrategyPolicy(t *testing.T) {
	file, err := os.CreateTemp(t.TempDir(), "policy-*.json")
	if err != nil {
		t.Fatalf("create temp policy: %v", err)
	}
	defer file.Close()

	_, err = file.WriteString(`{
  "ranges": [
    {"min_usage": 0, "max_usage": 0.6, "strategies": ["accept_all"]},
    {"min_usage": 0.6, "max_usage": 0.8, "strategies": ["deduplicate"]},
    {"min_usage": 0.8, "max_usage": 1.1, "strategies": ["drop_by_level", "ttl"]}
  ],
  "drop_levels": ["debug"],
  "ttl": "2m",
  "duplicate_window": "30s",
  "semantic_similarity_threshold": 0.95,
  "semantic_history_size": 50
}`)
	if err != nil {
		t.Fatalf("write temp policy: %v", err)
	}

	policy, err := LoadStrategyPolicy(file.Name())
	if err != nil {
		t.Fatalf("load strategy policy: %v", err)
	}

	if len(policy.Ranges) != 3 {
		t.Fatalf("range count = %d, want 3", len(policy.Ranges))
	}
	if policy.TTL.Duration != 2*time.Minute {
		t.Fatalf("ttl = %s, want 2m", policy.TTL.Duration)
	}
	if policy.DropLevels[0] != "debug" {
		t.Fatalf("drop level = %q, want debug", policy.DropLevels[0])
	}
}
