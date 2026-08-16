package main

import (
	"bytes"
	"context"
	"net"
	"testing"
)

func TestReceiverPrintsOneLogPerLine(t *testing.T) {
	clientConn, serverConn := net.Pipe()
	defer clientConn.Close()

	var output bytes.Buffer
	receiver := &Receiver{Output: &output}

	done := make(chan error, 1)
	go func() {
		done <- receiver.HandleConnection(context.Background(), serverConn)
	}()

	if _, err := clientConn.Write([]byte("first log\nsecond log\n")); err != nil {
		t.Fatal(err)
	}
	if err := clientConn.Close(); err != nil {
		t.Fatal(err)
	}

	if err := <-done; err != nil {
		t.Fatal(err)
	}

	if got, want := output.String(), "first log\nsecond log\n"; got != want {
		t.Fatalf("output = %q, want %q", got, want)
	}
}

func TestReceiverStopsWhenContextIsCanceled(t *testing.T) {
	clientConn, serverConn := net.Pipe()
	defer clientConn.Close()

	ctx, cancel := context.WithCancel(context.Background())
	receiver := &Receiver{}

	done := make(chan error, 1)
	go func() {
		done <- receiver.HandleConnection(ctx, serverConn)
	}()

	cancel()
	if err := <-done; err != nil {
		t.Fatal(err)
	}
}
