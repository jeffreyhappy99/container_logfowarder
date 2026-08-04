package main

import (
	"bufio"
	"context"
	"errors"
	"net"
	"sync/atomic"
	"testing"
	"time"
)

func TestSenderWritesOneLogPerLineAndAcknowledges(t *testing.T) {
	queue := NewLogQueue(2)
	first := NewLogEntry("first log")
	second := NewLogEntry("second log")
	_ = queue.Enqueue(first)
	_ = queue.Enqueue(second)

	sender, err := NewSender(queue, SenderConfig{
		Address: "receiver.test:9000", RatePerSecond: 1000, IdleInterval: time.Millisecond,
	})
	if err != nil {
		t.Fatal(err)
	}
	clientConn, serverConn := net.Pipe()
	defer serverConn.Close()
	var dials atomic.Int32
	sender.dialContext = func(context.Context, string, string) (net.Conn, error) {
		dials.Add(1)
		return clientConn, nil
	}

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- sender.Run(ctx) }()

	reader := bufio.NewReader(serverConn)
	for _, want := range []string{"first log\n", "second log\n"} {
		got, err := reader.ReadString('\n')
		if err != nil {
			t.Fatal(err)
		}
		if got != want {
			t.Fatalf("received = %q, want %q", got, want)
		}
	}
	waitForQueueLength(t, queue, 0)
	if dials.Load() != 1 {
		t.Fatalf("socket connections = %d, want one persistent connection", dials.Load())
	}
	cancel()
	if err := <-done; err != nil {
		t.Fatal(err)
	}
}

func TestSenderReconnectsWithoutLosingEntry(t *testing.T) {
	queue := NewLogQueue(1)
	_ = queue.Enqueue(NewLogEntry("keep me"))
	sender, err := NewSender(queue, SenderConfig{
		Address: "receiver.test:9000", RatePerSecond: 1000,
		RetryInitial: time.Millisecond, RetryMax: time.Millisecond, IdleInterval: time.Millisecond,
	})
	if err != nil {
		t.Fatal(err)
	}
	clientConn, serverConn := net.Pipe()
	defer serverConn.Close()
	var dials atomic.Int32
	sender.dialContext = func(context.Context, string, string) (net.Conn, error) {
		if dials.Add(1) == 1 {
			return nil, errors.New("receiver unavailable")
		}
		return clientConn, nil
	}

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- sender.Run(ctx) }()
	got, err := bufio.NewReader(serverConn).ReadString('\n')
	if err != nil {
		t.Fatal(err)
	}
	if got != "keep me\n" {
		t.Fatalf("received = %q", got)
	}
	waitForQueueLength(t, queue, 0)
	if dials.Load() != 2 {
		t.Fatalf("socket connections = %d, want 2", dials.Load())
	}
	cancel()
	if err := <-done; err != nil {
		t.Fatal(err)
	}
}

func TestSenderConfigFromEnv(t *testing.T) {
	env := map[string]string{"LOG_SENDER_ADDRESS": "receiver.example:9000", "LOG_SENDER_RATE": "42"}
	config, enabled, err := SenderConfigFromEnv(func(key string) string { return env[key] })
	if err != nil {
		t.Fatal(err)
	}
	if !enabled || config.Address != env["LOG_SENDER_ADDRESS"] || config.RatePerSecond != 42 {
		t.Fatalf("config = %#v, enabled = %t", config, enabled)
	}
}

func waitForQueueLength(t *testing.T, queue *LogQueue, want int) {
	t.Helper()
	deadline := time.Now().Add(time.Second)
	for time.Now().Before(deadline) {
		if queue.Len() == want {
			return
		}
		time.Sleep(time.Millisecond)
	}
	t.Fatalf("queue length = %d, want %d", queue.Len(), want)
}
