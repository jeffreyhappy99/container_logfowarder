package main

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"sort"
	"strings"
	"time"
	"unicode"
)

type comparisonPair struct {
	TextA   string `json:"text_a"`
	TextB   string `json:"text_b"`
	Similar *bool  `json:"similar"`
}

type comparisonResult struct {
	Type                string  `json:"type"`
	TextA               string  `json:"text_a"`
	TextB               string  `json:"text_b"`
	ExpectedSimilar     bool    `json:"expected_similar"`
	TokenScore          float64 `json:"token_score"`
	TokenPrediction     bool    `json:"token_prediction"`
	TokenElapsedMicros  float64 `json:"token_elapsed_us"`
	OllamaScore         float64 `json:"ollama_score"`
	OllamaPrediction    bool    `json:"ollama_prediction"`
	OllamaElapsedMillis float64 `json:"ollama_elapsed_ms"`
}

type metricCounter struct {
	TP int `json:"true_positive"`
	TN int `json:"true_negative"`
	FP int `json:"false_positive"`
	FN int `json:"false_negative"`
}

type metricSummary struct {
	Counts    metricCounter `json:"counts"`
	Accuracy  float64       `json:"accuracy"`
	Precision float64       `json:"precision"`
	Recall    float64       `json:"recall"`
	F1        float64       `json:"f1"`
}

type comparisonSummary struct {
	Type        string         `json:"type"`
	Pairs       int            `json:"pairs"`
	Token       metricSummary  `json:"token_strategy"`
	Ollama      metricSummary  `json:"ollama_embedding"`
	TokenSpeed  latencySummary `json:"token_speed"`
	OllamaSpeed latencySummary `json:"ollama_speed"`
	Winner      string         `json:"winner_by_f1"`
}

type latencySummary struct {
	Samples        int     `json:"samples"`
	ColdStartMS    float64 `json:"cold_start_ms,omitempty"`
	TotalMS        float64 `json:"total_ms"`
	AverageMS      float64 `json:"average_ms"`
	P50MS          float64 `json:"p50_ms"`
	P95MS          float64 `json:"p95_ms"`
	P99MS          float64 `json:"p99_ms"`
	PairsPerSecond float64 `json:"pairs_per_second"`
}

func compare(input io.Reader, output io.Writer, client *ollamaClient, cfg config) error {
	scanner := bufio.NewScanner(input)
	scanner.Buffer(make([]byte, 64*1024), 1024*1024)
	encoder := json.NewEncoder(output)
	var tokenCounts, ollamaCounts metricCounter
	var tokenDurations, ollamaDurations []time.Duration
	pairs := 0

	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" {
			continue
		}
		var pair comparisonPair
		if err := json.Unmarshal([]byte(line), &pair); err != nil {
			return fmt.Errorf("parse pair on line %d: %w", pairs+1, err)
		}
		if pair.Similar == nil || pair.TextA == "" || pair.TextB == "" {
			return fmt.Errorf("line %d requires text_a, text_b, and boolean similar", pairs+1)
		}

		ollamaStarted := time.Now()
		embeddingA, err := client.embed(pair.TextA)
		if err != nil {
			return fmt.Errorf("embed text_a on line %d: %w", pairs+1, err)
		}
		embeddingB, err := client.embed(pair.TextB)
		if err != nil {
			return fmt.Errorf("embed text_b on line %d: %w", pairs+1, err)
		}

		ollamaScore := cosineSimilarity(embeddingA, embeddingB)
		ollamaElapsed := time.Since(ollamaStarted)

		tokenStarted := time.Now()
		tokenScore := tokenCosine(pair.TextA, pair.TextB)
		tokenElapsed := time.Since(tokenStarted)
		tokenDurations = append(tokenDurations, tokenElapsed)
		ollamaDurations = append(ollamaDurations, ollamaElapsed)
		tokenPrediction := tokenScore >= cfg.tokenThreshold
		ollamaPrediction := ollamaScore >= cfg.threshold
		updateMetrics(&tokenCounts, tokenPrediction, *pair.Similar)
		updateMetrics(&ollamaCounts, ollamaPrediction, *pair.Similar)
		pairs++

		if err := encoder.Encode(comparisonResult{
			Type: "pair", TextA: pair.TextA, TextB: pair.TextB,
			ExpectedSimilar: *pair.Similar,
			TokenScore:      tokenScore, TokenPrediction: tokenPrediction,
			TokenElapsedMicros: durationMicros(tokenElapsed),
			OllamaScore:        ollamaScore, OllamaPrediction: ollamaPrediction,
			OllamaElapsedMillis: durationMillis(ollamaElapsed),
		}); err != nil {
			return fmt.Errorf("write comparison: %w", err)
		}
	}
	if err := scanner.Err(); err != nil {
		return fmt.Errorf("read pairs: %w", err)
	}
	if pairs == 0 {
		return fmt.Errorf("no comparison pairs provided")
	}

	tokenSummary := summarize(tokenCounts)
	ollamaSummary := summarize(ollamaCounts)
	winner := "tie"
	if tokenSummary.F1 > ollamaSummary.F1 {
		winner = "token_strategy"
	} else if ollamaSummary.F1 > tokenSummary.F1 {
		winner = "ollama_embedding"
	}
	return encoder.Encode(comparisonSummary{
		Type: "summary", Pairs: pairs, Token: tokenSummary, Ollama: ollamaSummary,
		TokenSpeed:  summarizeLatency(tokenDurations, false),
		OllamaSpeed: summarizeLatency(ollamaDurations, true), Winner: winner,
	})
}

func summarizeLatency(durations []time.Duration, separateColdStart bool) latencySummary {
	if len(durations) == 0 {
		return latencySummary{}
	}
	result := latencySummary{Samples: len(durations)}
	steady := append([]time.Duration(nil), durations...)
	if separateColdStart && len(durations) > 1 {
		result.ColdStartMS = durationMillis(durations[0])
		steady = append([]time.Duration(nil), durations[1:]...)
		result.Samples = len(steady)
	}
	sort.Slice(steady, func(i, j int) bool { return steady[i] < steady[j] })
	var total time.Duration
	for _, duration := range steady {
		total += duration
	}
	result.TotalMS = durationMillis(total)
	result.AverageMS = result.TotalMS / float64(len(steady))
	result.P50MS = durationMillis(percentile(steady, 0.50))
	result.P95MS = durationMillis(percentile(steady, 0.95))
	result.P99MS = durationMillis(percentile(steady, 0.99))
	if total > 0 {
		result.PairsPerSecond = float64(len(steady)) / total.Seconds()
	}
	return result
}

func percentile(sorted []time.Duration, quantile float64) time.Duration {
	index := int(math.Ceil(quantile*float64(len(sorted)))) - 1
	if index < 0 {
		index = 0
	}
	return sorted[index]
}

func durationMillis(duration time.Duration) float64 {
	return float64(duration.Nanoseconds()) / float64(time.Millisecond)
}

func durationMicros(duration time.Duration) float64 {
	return float64(duration.Nanoseconds()) / float64(time.Microsecond)
}

// tokenCosine intentionally mirrors logfowarder/strategy.go's TokenEmbedder.
func tokenCosine(a, b string) float64 {
	return sparseCosine(tokenVector(a), tokenVector(b))
}

func tokenVector(text string) map[string]float64 {
	vector := make(map[string]float64)
	for _, token := range strings.FieldsFunc(strings.ToLower(text), func(r rune) bool {
		return !unicode.IsLetter(r) && !unicode.IsDigit(r)
	}) {
		if token != "" {
			vector[token]++
		}
	}
	return vector
}

func sparseCosine(a, b map[string]float64) float64 {
	if len(a) == 0 || len(b) == 0 {
		return 0
	}
	var dot, magnitudeA, magnitudeB float64
	for token, value := range a {
		dot += value * b[token]
		magnitudeA += value * value
	}
	for _, value := range b {
		magnitudeB += value * value
	}
	if magnitudeA == 0 || magnitudeB == 0 {
		return 0
	}
	return dot / (math.Sqrt(magnitudeA) * math.Sqrt(magnitudeB))
}

func updateMetrics(counter *metricCounter, prediction, expected bool) {
	// "Dissimilar" is the positive class. prediction and expected use true to
	// represent similar, so their values are inverted when mapping the matrix:
	// TP = correctly predicted dissimilar; TN = correctly predicted similar.
	switch {
	case !prediction && !expected:
		counter.TP++
	case !prediction && expected:
		counter.FP++
	case prediction && !expected:
		counter.FN++
	default:
		counter.TN++
	}
}

func summarize(counts metricCounter) metricSummary {
	total := counts.TP + counts.TN + counts.FP + counts.FN
	accuracy := safeDivide(counts.TP+counts.TN, total)
	precision := safeDivide(counts.TP, counts.TP+counts.FP)
	recall := safeDivide(counts.TP, counts.TP+counts.FN)
	f1 := 0.0
	if precision+recall > 0 {
		f1 = 2 * precision * recall / (precision + recall)
	}
	return metricSummary{Counts: counts, Accuracy: accuracy, Precision: precision, Recall: recall, F1: f1}
}

func safeDivide(numerator, denominator int) float64 {
	if denominator == 0 {
		return 0
	}
	return float64(numerator) / float64(denominator)
}
