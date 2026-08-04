package main

import (
	"errors"
	"sync"
)

var ErrQueueFull = errors.New("log queue is full")

type LogQueue struct {
	mu       sync.Mutex
	entries  []LogEntry
	capacity int
}

func NewLogQueue(capacity int) *LogQueue {
	if capacity <= 0 {
		capacity = 1
	}

	return &LogQueue{
		entries:  make([]LogEntry, 0, capacity),
		capacity: capacity,
	}
}

func (q *LogQueue) Enqueue(entry LogEntry) error {
	q.mu.Lock()
	defer q.mu.Unlock()

	if len(q.entries) >= q.capacity {
		return ErrQueueFull
	}

	q.entries = append(q.entries, entry)
	return nil
}

func (q *LogQueue) Dequeue() (LogEntry, bool) {
	q.mu.Lock()
	defer q.mu.Unlock()

	if len(q.entries) == 0 {
		return LogEntry{}, false
	}

	entry := q.entries[0]
	copy(q.entries, q.entries[1:])
	q.entries = q.entries[:len(q.entries)-1]

	return entry, true
}

// Peek returns the oldest entry without removing it. A sender can therefore
// keep an entry in the queue until the receiver has acknowledged it.
func (q *LogQueue) Peek() (LogEntry, bool) {
	q.mu.Lock()
	defer q.mu.Unlock()

	if len(q.entries) == 0 {
		return LogEntry{}, false
	}

	return q.entries[0], true
}

// Acknowledge removes expected only when it is still the oldest entry.
// It returns false if another consumer changed the front of the queue.
func (q *LogQueue) Acknowledge(expected LogEntry) bool {
	q.mu.Lock()
	defer q.mu.Unlock()

	if len(q.entries) == 0 || q.entries[0] != expected {
		return false
	}

	copy(q.entries, q.entries[1:])
	q.entries[len(q.entries)-1] = LogEntry{}
	q.entries = q.entries[:len(q.entries)-1]
	return true
}

func (q *LogQueue) Len() int {
	q.mu.Lock()
	defer q.mu.Unlock()

	return len(q.entries)
}

func (q *LogQueue) Capacity() int {
	q.mu.Lock()
	defer q.mu.Unlock()

	return q.capacity
}

func (q *LogQueue) Stats() (int, int) {
	q.mu.Lock()
	defer q.mu.Unlock()

	return len(q.entries), q.capacity
}

func (q *LogQueue) Usage() float64 {
	length, capacity := q.Stats()

	return float64(length) / float64(capacity)
}
