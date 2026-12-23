package main

import (
	"bytes"
	"context"
	"errors"
	"testing"
	"testing/synctest"
	"time"
)

func TestDelaySchedule(t *testing.T) {
	schedule, err := parseDelaySchedule("0s:3ms,60s:10ms,180s:3ms")
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ elapsed, want time.Duration }{
		{0, 3 * time.Millisecond}, {59 * time.Second, 3 * time.Millisecond},
		{60 * time.Second, 10 * time.Millisecond}, {179 * time.Second, 10 * time.Millisecond},
		{180 * time.Second, 3 * time.Millisecond}, {time.Hour, 3 * time.Millisecond},
	} {
		if got := schedule.at(tc.elapsed); got != tc.want {
			t.Fatalf("at %v: %v, want %v", tc.elapsed, got, tc.want)
		}
	}
	for _, valid := range []string{"", "  ", "0s:0s", " 0s : 3ms , 1m : 0s "} {
		if _, err := parseDelaySchedule(valid); err != nil {
			t.Fatalf("%q: %v", valid, err)
		}
	}
	for _, invalid := range []string{"3ms", "1s:3ms", "-1s:3ms", "0s:-3ms", "0s:bad", "bad:3ms", "0s:1ms,0s:2ms", "0s:1ms,2s:1ms,1s:1ms", "0s:3ms,", "0s:3ms:4ms"} {
		if _, err := parseDelaySchedule(invalid); err == nil {
			t.Fatalf("accepted %q", invalid)
		}
	}
}

func TestReceiverProcessingDelaySwitches(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		schedule, _ := parseDelaySchedule("0s:3ms,60s:10ms,180s:3ms")
		var output bytes.Buffer
		r := &Receiver{Output: &output, ProcessingDelaySchedule: schedule}
		start := time.Now()
		for _, tc := range []struct{ at, delay time.Duration }{
			{0, 3 * time.Millisecond}, {60 * time.Second, 10 * time.Millisecond}, {180 * time.Second, 3 * time.Millisecond},
		} {
			if remaining := tc.at - time.Since(start); remaining > 0 {
				time.Sleep(remaining)
			}
			before := time.Now()
			if err := r.writeLine(context.Background(), "log"); err != nil {
				t.Fatal(err)
			}
			if got := time.Since(before); got != tc.delay {
				t.Fatalf("delay = %v, want %v", got, tc.delay)
			}
		}
		if output.String() != "log\nlog\nlog\n" {
			t.Fatal(output.String())
		}
	})
}

func TestReceiverProcessingDelaySerializes(t *testing.T) {
	schedule, _ := parseDelaySchedule("0s:10ms")
	var output bytes.Buffer
	r := &Receiver{Output: &output, ProcessingDelaySchedule: schedule}
	done := make(chan error, 2)
	start := time.Now()
	for i := 0; i < 2; i++ {
		go func() { done <- r.writeLine(context.Background(), "log") }()
	}
	for i := 0; i < 2; i++ {
		select {
		case err := <-done:
			if err != nil {
				t.Fatal(err)
			}
		case <-time.After(2 * time.Second):
			t.Fatal("processing did not finish")
		}
	}
	if elapsed := time.Since(start); elapsed < 20*time.Millisecond {
		t.Fatalf("total delay = %v", elapsed)
	}
	if output.String() != "log\nlog\n" {
		t.Fatalf("unexpected output %q", output.String())
	}
}

func TestReceiverProcessingDelayCancels(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		schedule, _ := parseDelaySchedule("0s:1h")
		var output bytes.Buffer
		r := &Receiver{Output: &output, ProcessingDelaySchedule: schedule}
		done := make(chan error, 1)
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		go func() { done <- r.writeLine(ctx, "canceled") }()
		synctest.Wait()
		cancel()
		if err := <-done; !errors.Is(err, context.Canceled) {
			t.Fatalf("error = %v", err)
		}
		if output.Len() != 0 {
			t.Fatalf("unexpected output %q", output.String())
		}
	})
}

func TestProcessingDelayCountsAsBusyTime(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		schedule, _ := parseDelaySchedule("0s:3ms")
		var output bytes.Buffer
		limiter := NewRateLimiter(RateLimiterConfig{InitialRate: 147})
		r := &Receiver{Output: &output, RateLimiter: limiter, ProcessingDelaySchedule: schedule}
		if err := r.writeLine(context.Background(), "log"); err != nil {
			t.Fatal(err)
		}
		time.Sleep(7 * time.Millisecond)
		limiter.Sample(10 * time.Millisecond)
		if limiter.busyRatio != 0.3 {
			t.Fatalf("busy ratio = %v, want .3", limiter.busyRatio)
		}
		if !limiter.busySince.IsZero() {
			t.Fatal("processing interval left open")
		}
	})
}
