package main

import (
	"bufio"
	"bytes"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"math"
	"net/http"
	"os"
	"strings"
	"time"
)

type config struct {
	ollamaURL      string
	model          string
	mode           string
	threshold      float64
	tokenThreshold float64
	historySize    int
}

type ollamaClient struct {
	url    string
	model  string
	client *http.Client
}

type record struct {
	message   string
	embedding []float64
}

type result struct {
	Message    string  `json:"message"`
	Duplicate  bool    `json:"semantic_duplicate"`
	Similarity float64 `json:"similarity"`
	Matched    string  `json:"matched_message,omitempty"`
	Error      string  `json:"error,omitempty"`
}

func main() {
	cfg := config{}
	flag.StringVar(&cfg.ollamaURL, "ollama-url", envOrDefault("OLLAMA_HOST", "http://127.0.0.1:11434"), "Ollama server URL")
	flag.StringVar(&cfg.model, "model", envOrDefault("OLLAMA_EMBED_MODEL", "nomic-embed-text"), "Ollama embedding model")
	flag.StringVar(&cfg.mode, "mode", "monitor", "monitor or compare")
	flag.Float64Var(&cfg.threshold, "threshold", 0.92, "Ollama cosine similarity threshold")
	flag.Float64Var(&cfg.tokenThreshold, "token-threshold", 0.92, "strategy token cosine threshold in compare mode")
	flag.IntVar(&cfg.historySize, "history-size", 100, "number of accepted messages retained")
	flag.Parse()

	if cfg.threshold < -1 || cfg.threshold > 1 || cfg.tokenThreshold < -1 || cfg.tokenThreshold > 1 || cfg.historySize <= 0 {
		fmt.Fprintln(os.Stderr, "thresholds must be between -1 and 1 and history-size must be positive")
		os.Exit(2)
	}

	client := &ollamaClient{
		url:    strings.TrimRight(cfg.ollamaURL, "/"),
		model:  cfg.model,
		client: &http.Client{Timeout: 15 * time.Second},
	}
	var err error
	switch cfg.mode {
	case "monitor":
		err = monitor(os.Stdin, os.Stdout, client, cfg)
	case "compare":
		err = compare(os.Stdin, os.Stdout, client, cfg)
	default:
		err = fmt.Errorf("unknown mode %q (want monitor or compare)", cfg.mode)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func monitor(input io.Reader, output io.Writer, client *ollamaClient, cfg config) error {
	scanner := bufio.NewScanner(input)
	scanner.Buffer(make([]byte, 64*1024), 1024*1024)
	encoder := json.NewEncoder(output)
	history := make([]record, 0, cfg.historySize)

	for scanner.Scan() {
		message := strings.TrimSpace(scanner.Text())
		if message == "" {
			continue
		}

		embedding, err := client.embed(message)
		if err != nil {
			if encodeErr := encoder.Encode(result{Message: message, Error: err.Error()}); encodeErr != nil {
				return fmt.Errorf("write result: %w", encodeErr)
			}
			continue
		}

		bestScore, matched := bestMatch(embedding, history)
		duplicate := matched != "" && bestScore >= cfg.threshold
		if err := encoder.Encode(result{
			Message: message, Duplicate: duplicate, Similarity: bestScore, Matched: matched,
		}); err != nil {
			return fmt.Errorf("write result: %w", err)
		}

		if !duplicate {
			history = append(history, record{message: message, embedding: embedding})
			if len(history) > cfg.historySize {
				history = history[len(history)-cfg.historySize:]
			}
		}
	}
	if err := scanner.Err(); err != nil {
		return fmt.Errorf("read logs: %w", err)
	}
	return nil
}

func (c *ollamaClient) embed(text string) ([]float64, error) {
	payload, err := json.Marshal(map[string]any{"model": c.model, "input": text})
	if err != nil {
		return nil, fmt.Errorf("encode request: %w", err)
	}
	response, err := c.client.Post(c.url+"/api/embed", "application/json", bytes.NewReader(payload))
	if err != nil {
		return nil, fmt.Errorf("call Ollama: %w", err)
	}
	defer response.Body.Close()
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		body, _ := io.ReadAll(io.LimitReader(response.Body, 4096))
		return nil, fmt.Errorf("Ollama returned %s: %s", response.Status, strings.TrimSpace(string(body)))
	}

	var decoded struct {
		Embeddings [][]float64 `json:"embeddings"`
	}
	if err := json.NewDecoder(response.Body).Decode(&decoded); err != nil {
		return nil, fmt.Errorf("decode response: %w", err)
	}
	if len(decoded.Embeddings) != 1 || len(decoded.Embeddings[0]) == 0 {
		return nil, fmt.Errorf("Ollama returned no embedding")
	}
	return decoded.Embeddings[0], nil
}

func bestMatch(vector []float64, history []record) (float64, string) {
	bestScore, matched := 0.0, ""
	for _, candidate := range history {
		score := cosineSimilarity(vector, candidate.embedding)
		if matched == "" || score > bestScore {
			bestScore, matched = score, candidate.message
		}
	}
	return bestScore, matched
}

func cosineSimilarity(a, b []float64) float64 {
	if len(a) == 0 || len(a) != len(b) {
		return 0
	}
	var dot, magnitudeA, magnitudeB float64
	for index := range a {
		dot += a[index] * b[index]
		magnitudeA += a[index] * a[index]
		magnitudeB += b[index] * b[index]
	}
	if magnitudeA == 0 || magnitudeB == 0 {
		return 0
	}
	return dot / (math.Sqrt(magnitudeA) * math.Sqrt(magnitudeB))
}

func envOrDefault(name, fallback string) string {
	if value := strings.TrimSpace(os.Getenv(name)); value != "" {
		return value
	}
	return fallback
}
