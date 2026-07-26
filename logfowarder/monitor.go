package main

import (
	"context"
	"time"
)

type QueueMetrics struct {
	Length      int
	Capacity    int
	Usage       float64
	CollectedAt time.Time
}

type QueueMetricsConsumer interface {
	HandleQueueMetrics(metrics QueueMetrics)
}

type QueueMonitor struct {
	queue *LogQueue
	clock func() time.Time
}

func NewQueueMonitor(queue *LogQueue) *QueueMonitor {
	return &QueueMonitor{
		queue: queue,
		clock: time.Now,
	}
}

func (m *QueueMonitor) Snapshot() QueueMetrics {
	length, capacity := m.queue.Stats()

	return QueueMetrics{
		Length:      length,
		Capacity:    capacity,
		Usage:       float64(length) / float64(capacity),
		CollectedAt: m.clock(),
	}
}

func (m *QueueMonitor) Report(consumer QueueMetricsConsumer) QueueMetrics {
	metrics := m.Snapshot()
	consumer.HandleQueueMetrics(metrics)
	return metrics
}

func (m *QueueMonitor) Start(
	ctx context.Context,
	interval time.Duration,
	consumer QueueMetricsConsumer,
) {
	if interval <= 0 {
		interval = time.Second
	}

	ticker := time.NewTicker(interval)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			m.Report(consumer)
		}
	}
}
