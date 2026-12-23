package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"sync"
	"testing"
	"time"
)

func TestMetricsWindowsAndMetadata(t *testing.T) {
	var stats, completions bytes.Buffer
	m := &ReceiverMetrics{Stats: &stats, Completions: &completions}
	start := time.Now()
	m.start(start)
	limiter := NewRateLimiter(RateLimiterConfig{InitialRate: 250})
	limiter.RecordProcessed(7)
	for _, line := range []string{`{"run_id":"D","sequence":12,"log_id":"log12","event_id":"fault3"}`, "plain log"} {
		if err := m.record(line, start.Add(time.Second)); err != nil {
			t.Fatal(err)
		}
	}
	if err := m.sample(start.Add(2*time.Second), limiter, false); err != nil {
		t.Fatal(err)
	}
	if err := m.sample(start.Add(3*time.Second), limiter, true); err != nil {
		t.Fatal(err)
	}
	decoder := json.NewDecoder(&stats)
	var first, last receiverStats
	if err := decoder.Decode(&first); err != nil {
		t.Fatal(err)
	}
	if err := decoder.Decode(&last); err != nil {
		t.Fatal(err)
	}
	if first.CompletedCount != 2 || first.CompletedTotal != 2 || first.CompletionRate != 1 || first.WindowSeconds != 2 || first.RatePerSecond != 250 {
		t.Fatalf("first: %+v", first)
	}
	if last.CompletedCount != 0 || last.CompletedTotal != 2 || last.CompletionRate != 0 || !last.Final {
		t.Fatalf("last: %+v", last)
	}
	if limiter.processedSinceLast != 7 {
		t.Fatal("metrics consumed rate-control counter")
	}
	decoder = json.NewDecoder(&completions)
	var record completionRecord
	if err := decoder.Decode(&record); err != nil {
		t.Fatal(err)
	}
	if record.RunID != "D" || record.Sequence != 12 || record.LogID != "log12" || record.EventID != "fault3" || record.CompletionIndex != 1 || !record.CompletedAt.Equal(start.Add(time.Second)) {
		t.Fatalf("record: %+v", record)
	}
	record = completionRecord{}
	if err := decoder.Decode(&record); err != nil {
		t.Fatal(err)
	}
	if record.Raw != "plain log" || record.RunID != "" || record.CompletionIndex != 2 {
		t.Fatalf("plain: %+v", record)
	}
}

type failedMetricsWriter struct{}

func (failedMetricsWriter) Write([]byte) (int, error) { return 0, errors.New("disk full") }

func TestMetricsCountOnlySuccessfulOutput(t *testing.T) {
	for _, fail := range []bool{false, true} {
		m := &ReceiverMetrics{}
		var output io.Writer = io.Discard
		if fail {
			output = failedMetricsWriter{}
		}
		r := &Receiver{Output: output, Metrics: m}
		err := r.writeLine(context.Background(), "log")
		if (err != nil) != fail {
			t.Fatalf("error: %v", err)
		}
		expected := uint64(1)
		if fail {
			expected = 0
		}
		if m.total != expected {
			t.Fatalf("total: %d", m.total)
		}
	}
}

func TestMetricsConcurrentCompletionAndSampling(t *testing.T) {
	var stats, completions bytes.Buffer
	m := &ReceiverMetrics{Stats: &stats, Completions: &completions}
	m.start(time.Now())
	var wg sync.WaitGroup
	for i := 0; i < 4; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := 0; j < 50; j++ {
				if err := m.record("log", time.Now()); err != nil {
					t.Error(err)
				}
				if err := m.sample(time.Now(), nil, false); err != nil {
					t.Error(err)
				}
			}
		}()
	}
	wg.Wait()
	if m.total != 200 {
		t.Fatalf("total %d", m.total)
	}
}

func TestReceiverMetricsShutdownAndWriteFailure(t *testing.T) {
	for _, fail := range []bool{false, true} {
		var stats bytes.Buffer
		var writer io.Writer = &stats
		if fail {
			writer = failedMetricsWriter{}
		}
		r := &Receiver{Address: "127.0.0.1:0", Metrics: &ReceiverMetrics{Stats: writer}, MetricsInterval: time.Millisecond}
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Millisecond)
		err := r.Run(ctx)
		cancel()
		if (err != nil) != fail {
			t.Fatalf("fail=%v, err=%v", fail, err)
		}
		if !fail {
			decoder := json.NewDecoder(&stats)
			var last receiverStats
			for {
				var row receiverStats
				err := decoder.Decode(&row)
				if err == io.EOF {
					break
				}
				if err != nil {
					t.Fatal(err)
				}
				last = row
			}
			if !last.Final || last.ElapsedSeconds <= 0 {
				t.Fatalf("last: %+v", last)
			}
		}
	}
}

func TestCompletionMetricsFailureIsReturned(t *testing.T) {
	m := &ReceiverMetrics{Completions: failedMetricsWriter{}}
	r := &Receiver{Output: io.Discard, Metrics: m}
	if err := r.writeLine(context.Background(), "written log"); err == nil {
		t.Fatal("missing completion file error")
	}
	if m.total != 1 {
		t.Fatal("successful output was not counted")
	}
	if err := m.sample(time.Now(), nil, true); err == nil {
		t.Fatal("missing final error")
	}
}

func TestCompletionMetricsWithConnection(t *testing.T) {
	var completions bytes.Buffer
	client, server := net.Pipe()
	r := &Receiver{Output: io.Discard, Metrics: &ReceiverMetrics{Completions: &completions}}
	done := make(chan error, 1)
	go func() { done <- r.HandleConnection(context.Background(), server) }()
	if _, err := io.WriteString(client, "one\ntwo\n"); err != nil {
		t.Fatal(err)
	}
	client.Close()
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if got := bytes.Count(completions.Bytes(), []byte("\n")); got != 2 {
		t.Fatalf("records=%d", got)
	}
}
