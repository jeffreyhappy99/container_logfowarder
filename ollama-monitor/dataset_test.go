package main

import (
	"bufio"
	"encoding/json"
	"os"
	"testing"
)

func TestExampleDataset(t *testing.T) {
	file, err := os.Open("pairs.example.jsonl")
	if err != nil {
		t.Fatalf("open dataset: %v", err)
	}
	defer file.Close()

	total, similar := 0, 0
	scanner := bufio.NewScanner(file)
	for scanner.Scan() {
		var item comparisonPair
		if err := json.Unmarshal(scanner.Bytes(), &item); err != nil {
			t.Fatalf("parse line %d: %v", total+1, err)
		}
		if item.Similar == nil || item.TextA == "" || item.TextB == "" {
			t.Fatalf("invalid pair on line %d", total+1)
		}
		if *item.Similar {
			similar++
		}
		total++
	}
	if err := scanner.Err(); err != nil {
		t.Fatalf("scan dataset: %v", err)
	}
	if total != 1000 || similar != 500 {
		t.Fatalf("dataset has total=%d similar=%d, want 1000 and 500", total, similar)
	}
}
