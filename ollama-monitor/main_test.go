package main

import (
	"math"
	"testing"
	"time"
)

func TestCosineSimilarity(t *testing.T) {
	if got := cosineSimilarity([]float64{1, 0}, []float64{1, 0}); got != 1 {
		t.Fatalf("identical vectors similarity = %v, want 1", got)
	}
	if got := cosineSimilarity([]float64{1, 0}, []float64{0, 1}); got != 0 {
		t.Fatalf("orthogonal vectors similarity = %v, want 0", got)
	}
}

func TestBestMatch(t *testing.T) {
	history := []record{
		{message: "database timeout", embedding: []float64{1, 0}},
		{message: "user logged in", embedding: []float64{0, 1}},
	}
	score, matched := bestMatch([]float64{0.9, 0.1}, history)
	if matched != "database timeout" || score < 0.99 {
		t.Fatalf("matched = %q, score = %v", matched, score)
	}
}

func TestTokenCosineMatchesStrategyBehavior(t *testing.T) {
	identical := tokenCosine("database connection failed", "database connection failed")
	if math.Abs(identical-1) > 1e-12 {
		t.Fatalf("identical score = %v, want 1", identical)
	}

	paraphrase := tokenCosine("database connection failed", "cannot connect to database")
	if paraphrase >= 0.92 {
		t.Fatalf("paraphrase score = %v, want below strategy threshold", paraphrase)
	}
}

func TestSummarize(t *testing.T) {
	result := summarize(metricCounter{TP: 8, TN: 9, FP: 1, FN: 2})
	if result.Accuracy != 0.85 || result.Precision < 0.88 || result.Recall != 0.8 {
		t.Fatalf("summary = %+v", result)
	}
}

func TestUpdateMetricsTreatsDissimilarAsPositiveClass(t *testing.T) {
	tests := []struct {
		name                 string
		prediction, expected bool
		want                 metricCounter
	}{
		{"TP", false, false, metricCounter{TP: 1}},
		{"TN", true, true, metricCounter{TN: 1}},
		{"FP", false, true, metricCounter{FP: 1}},
		{"FN", true, false, metricCounter{FN: 1}},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			var counts metricCounter
			updateMetrics(&counts, test.prediction, test.expected)
			if counts != test.want {
				t.Fatalf("counts = %+v, want %+v", counts, test.want)
			}
		})
	}
}

func TestSummarizeLatencySeparatesColdStart(t *testing.T) {
	result := summarizeLatency([]time.Duration{
		500 * time.Millisecond,
		10 * time.Millisecond,
		20 * time.Millisecond,
		30 * time.Millisecond,
	}, true)
	if result.ColdStartMS != 500 || result.Samples != 3 || result.AverageMS != 20 {
		t.Fatalf("latency summary = %+v", result)
	}
	if result.P50MS != 20 || result.P95MS != 30 {
		t.Fatalf("latency percentiles = %+v", result)
	}
}
