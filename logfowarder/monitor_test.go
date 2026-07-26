package main

import (
	"context"
	"sync"
	"testing"
	"time"
)

type recordingStrategyEngine struct {
	mu      sync.Mutex
	metrics []QueueMetrics
}

func (e *recordingStrategyEngine) HandleQueueMetrics(metrics QueueMetrics) {
	e.mu.Lock()
	defer e.mu.Unlock()

	e.metrics = append(e.metrics, metrics)
}

func (e *recordingStrategyEngine) Len() int {
	e.mu.Lock()
	defer e.mu.Unlock()

	return len(e.metrics)
}

func (e *recordingStrategyEngine) At(index int) QueueMetrics {
	e.mu.Lock()
	defer e.mu.Unlock()

	return e.metrics[index]
}

func TestQueueMonitorSnapshot(t *testing.T) {
	queue := NewLogQueue(4)
	if err := queue.Enqueue(NewLogEntry("[Sun Dec 04 04:51:18 2005] [error] first")); err != nil {
		t.Fatalf("enqueue first: %v", err)
	}
	if err := queue.Enqueue(NewLogEntry("[Sun Dec 04 04:51:19 2005] [error] second")); err != nil {
		t.Fatalf("enqueue second: %v", err)
	}

	monitor := NewQueueMonitor(queue)
	now := time.Date(2026, 7, 21, 10, 0, 0, 0, time.UTC)
	monitor.clock = func() time.Time {
		return now
	}

	metrics := monitor.Snapshot()

	if metrics.Length != 2 {
		t.Fatalf("length = %d, want 2", metrics.Length)
	}
	if metrics.Capacity != 4 {
		t.Fatalf("capacity = %d, want 4", metrics.Capacity)
	}
	if metrics.Usage != 0.5 {
		t.Fatalf("usage = %.2f, want 0.50", metrics.Usage)
	}
	if !metrics.CollectedAt.Equal(now) {
		t.Fatalf("collected at = %s, want %s", metrics.CollectedAt, now)
	}
}

func TestQueueMonitorReport(t *testing.T) {
	queue := NewLogQueue(2)
	if err := queue.Enqueue(NewLogEntry("[Sun Dec 04 04:51:18 2005] [error] first")); err != nil {
		t.Fatalf("enqueue first: %v", err)
	}

	monitor := NewQueueMonitor(queue)
	engine := &recordingStrategyEngine{}

	metrics := monitor.Report(engine)

	if engine.Len() != 1 {
		t.Fatalf("reported metrics count = %d, want 1", engine.Len())
	}
	if engine.At(0) != metrics {
		t.Fatalf("reported metrics = %+v, want %+v", engine.At(0), metrics)
	}
}

func TestQueueMonitorStart(t *testing.T) {
	queue := NewLogQueue(1)
	monitor := NewQueueMonitor(queue)
	engine := &recordingStrategyEngine{}

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})

	go func() {
		defer close(done)
		monitor.Start(ctx, time.Millisecond, engine)
	}()

	deadline := time.After(100 * time.Millisecond)
	for engine.Len() == 0 {
		select {
		case <-deadline:
			cancel()
			<-done
			t.Fatal("monitor did not report metrics before deadline")
		default:
			time.Sleep(time.Millisecond)
		}
	}

	cancel()
	<-done
}
