package main

import (
	"errors"
	"testing"
)

func TestLogQueueEnqueueDequeue(t *testing.T) {
	queue := NewLogQueue(2)

	first := NewLogEntry("[Mon Dec 05 18:27:37 2005] [notice] first")
	second := NewLogEntry("[Mon Dec 05 18:27:38 2005] [error] second")

	if err := queue.Enqueue(first); err != nil {
		t.Fatalf("enqueue first: %v", err)
	}
	if err := queue.Enqueue(second); err != nil {
		t.Fatalf("enqueue second: %v", err)
	}

	if queue.Len() != 2 {
		t.Fatalf("queue length = %d, want 2", queue.Len())
	}

	got, ok := queue.Dequeue()
	if !ok {
		t.Fatal("dequeue first returned ok=false")
	}
	if got.Raw != first.Raw {
		t.Fatalf("first raw = %q, want %q", got.Raw, first.Raw)
	}

	got, ok = queue.Dequeue()
	if !ok {
		t.Fatal("dequeue second returned ok=false")
	}
	if got.Raw != second.Raw {
		t.Fatalf("second raw = %q, want %q", got.Raw, second.Raw)
	}

	if _, ok := queue.Dequeue(); ok {
		t.Fatal("dequeue empty queue returned ok=true")
	}
}

func TestLogQueueFull(t *testing.T) {
	queue := NewLogQueue(1)

	if err := queue.Enqueue(NewLogEntry("first")); err != nil {
		t.Fatalf("enqueue first: %v", err)
	}

	err := queue.Enqueue(NewLogEntry("second"))
	if !errors.Is(err, ErrQueueFull) {
		t.Fatalf("enqueue full queue error = %v, want %v", err, ErrQueueFull)
	}
}

func TestLogQueueMinimumCapacity(t *testing.T) {
	queue := NewLogQueue(0)

	if queue.Capacity() != 1 {
		t.Fatalf("capacity = %d, want 1", queue.Capacity())
	}
}
