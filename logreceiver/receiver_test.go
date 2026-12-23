package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"testing"
	"time"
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

// ACK must follow successful output, including when output is blocked or fails.
func TestCompletionACK(t *testing.T) {
	for _, fail := range []bool{false, true} {
		t.Run(fmt.Sprint(fail), func(t *testing.T) {
			client, server := net.Pipe()
			defer client.Close()
			output := &gatedOutput{entered: make(chan struct{}), release: make(chan struct{}), fail: fail}
			receiver := &Receiver{Output: output}
			done := make(chan error, 1)
			go func() { done <- receiver.HandleConnection(context.Background(), server) }()
			client.SetDeadline(time.Now().Add(2 * time.Second))
			_, err := client.Write([]byte(`{"ack":true,"run_id":"test","sequence":1}` + "\n"))
			if err != nil {
				t.Fatal(err)
			}
			<-output.entered
			client.SetReadDeadline(time.Now().Add(20 * time.Millisecond))
			var b [1]byte
			if _, err := client.Read(b[:]); err == nil {
				t.Fatal("ACK before output completed")
			}
			client.SetReadDeadline(time.Now().Add(time.Second))
			close(output.release)
			line, readErr := bufio.NewReader(client).ReadString('\n')
			if fail {
				if readErr == nil || line != "" {
					t.Fatalf("ACK on failed output: %q, %v", line, readErr)
				}
			} else {
				if readErr != nil {
					t.Fatal(readErr)
				}
				var ack map[string]any
				if err := json.Unmarshal([]byte(line), &ack); err != nil {
					t.Fatal(err)
				}
				if ack["type"] != "ack" || ack["run_id"] != "test" || ack["sequence"] != float64(1) {
					t.Fatalf("bad ACK: %v", ack)
				}
			}
			client.Close()
			err = <-done
			if (err != nil) != fail {
				t.Fatalf("receiver error = %v, fail=%v", err, fail)
			}
		})
	}
}

type gatedOutput struct {
	entered, release chan struct{}
	fail             bool
}

func (w *gatedOutput) Write(p []byte) (int, error) {
	close(w.entered)
	<-w.release
	if w.fail {
		return 0, errors.New("output failed")
	}
	return len(p), nil
}
