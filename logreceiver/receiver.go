package main

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net"
	"os"
	"os/signal"
	"sync"
	"syscall"
	"time"
)

type Receiver struct {
	Address                 string
	Output                  io.Writer
	RateLimiter             *RateLimiter
	ProcessingDelaySchedule delaySchedule
	Metrics                 *ReceiverMetrics
	MetricsInterval         time.Duration

	mu                sync.Mutex
	processingStarted time.Time
}

func main() {
	address := flag.String("addr", ":9000", "TCP address to listen on")
	rateAddress := flag.String("rate-addr", ":8080", "HTTP address to serve rate config")
	rateWindow := flag.Duration("rate-window", 5*time.Second, "interval used to sample receiver throughput")
	rateCooldown := flag.Duration("rate-cooldown", 10*time.Second, "settling time after rate changes; allow for sender polling and a full sample window")
	initialRate := flag.Int("initial-rate", 250, "initial rate returned by the rate API")
	minRate := flag.Int("min-rate", 1, "minimum rate returned by the rate API")
	maxRate := flag.Int("max-rate", 10000, "maximum rate returned by the rate API")
	delaySpec := flag.String("processing-delay-schedule", "", "per-log delay by elapsed receiver time, e.g. 0s:3ms,60s:10ms,180s:3ms")
	metricsPath := flag.String("metrics-file", "", "new JSONL file for periodic receiver statistics")
	completionPath := flag.String("completion-file", "", "new JSONL file for per-log completion records")
	metricsInterval := flag.Duration("metrics-interval", time.Second, "receiver statistics interval")
	flag.Parse()
	if *metricsInterval <= 0 {
		fmt.Fprintln(os.Stderr, "metrics-interval must be positive")
		os.Exit(2)
	}
	var metrics *ReceiverMetrics
	if *metricsPath != "" || *completionPath != "" {
		metrics = &ReceiverMetrics{}
		for _, target := range []struct {
			path   string
			writer *io.Writer
		}{
			{*metricsPath, &metrics.Stats}, {*completionPath, &metrics.Completions},
		} {
			if target.path == "" {
				continue
			}
			file, err := os.OpenFile(target.path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0644)
			if err != nil {
				fmt.Fprintf(os.Stderr, "open metrics file: %v\n", err)
				os.Exit(2)
			}
			defer file.Close()
			*target.writer = file
		}
	}
	schedule, err := parseDelaySchedule(*delaySpec)
	if err != nil {
		fmt.Fprintf(os.Stderr, "invalid processing-delay-schedule: %v\n", err)
		os.Exit(2)
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	rateLimiter := NewRateLimiter(RateLimiterConfig{
		InitialRate: *initialRate,
		MinRate:     *minRate,
		MaxRate:     *maxRate,
		Cooldown:    *rateCooldown,
	})
	go func() {
		if err := rateLimiter.Run(ctx, *rateWindow); err != nil {
			fmt.Fprintf(os.Stderr, "rate limiter error: %v\n", err)
			stop()
		}
	}()
	go func() {
		if err := rateLimiter.RunAPI(ctx, *rateAddress); err != nil {
			fmt.Fprintf(os.Stderr, "rate api error: %v\n", err)
			stop()
		}
	}()

	receiver := &Receiver{
		Address:                 *address,
		Output:                  os.Stdout,
		RateLimiter:             rateLimiter,
		ProcessingDelaySchedule: schedule,
		Metrics:                 metrics,
		MetricsInterval:         *metricsInterval,
	}
	if err := receiver.Run(ctx); err != nil {
		fmt.Fprintf(os.Stderr, "log receiver error: %v\n", err)
		os.Exit(1)
	}
}

func (r *Receiver) Run(ctx context.Context) (runErr error) {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	address := r.Address
	if address == "" {
		address = ":9000"
	}

	listener, err := (&net.ListenConfig{}).Listen(ctx, "tcp", address)
	if err != nil {
		return fmt.Errorf("listen for log sender: %w", err)
	}
	defer listener.Close()
	r.mu.Lock()
	r.processingStarted = time.Now()
	r.mu.Unlock()
	if r.Metrics != nil {
		r.Metrics.start(r.processingStarted)
		interval := r.MetricsInterval
		if interval <= 0 {
			interval = time.Second
		}
		metricsCtx, stopMetrics := context.WithCancel(ctx)
		done := make(chan error, 1)
		go func() {
			ticker := time.NewTicker(interval)
			defer ticker.Stop()
			for {
				select {
				case <-metricsCtx.Done():
					done <- nil
					return
				case <-ticker.C:
					if err := r.Metrics.sample(time.Now(), r.RateLimiter, false); err != nil {
						cancel()
						done <- err
						return
					}
				}
			}
		}()
		// Registered before wg.Wait: final statistics include all finished handlers.
		defer func() {
			stopMetrics()
			sampleErr := <-done
			finalErr := r.Metrics.sample(time.Now(), r.RateLimiter, true)
			runErr = errors.Join(runErr, sampleErr, finalErr)
		}()
	}

	go func() {
		<-ctx.Done()
		_ = listener.Close()
	}()

	var wg sync.WaitGroup
	defer func() { cancel(); wg.Wait() }()

	for {
		conn, err := listener.Accept()
		if err != nil {
			if ctx.Err() != nil {
				return nil
			}
			return fmt.Errorf("accept log sender connection: %w", err)
		}

		wg.Add(1)
		go func() {
			defer wg.Done()
			if err := r.HandleConnection(ctx, conn); err != nil {
				fmt.Fprintf(os.Stderr, "read log sender connection: %v\n", err)
			}
		}()
	}
}

func (r *Receiver) HandleConnection(ctx context.Context, conn net.Conn) error {
	defer conn.Close()

	done := make(chan struct{})
	go func() {
		select {
		case <-ctx.Done():
			_ = conn.Close()
		case <-done:
		}
	}()
	defer close(done)

	scanner := bufio.NewScanner(conn)
	buffer := make([]byte, 64*1024)
	scanner.Buffer(buffer, 1024*1024)

	for scanner.Scan() {
		line := scanner.Text()
		if err := r.writeLine(ctx, line); err != nil {
			if ctx.Err() != nil {
				return nil
			}
			return fmt.Errorf("output log: %w", err)
		}
		if r.RateLimiter != nil {
			r.RateLimiter.RecordProcessed(1)
		}
		// Only explicitly opted-in benchmark messages receive an ACK.
		var request struct {
			Ack      bool   `json:"ack"`
			RunID    string `json:"run_id"`
			Sequence int64  `json:"sequence"`
		}
		if json.Unmarshal([]byte(line), &request) == nil && request.Ack && request.RunID != "" && request.Sequence > 0 {
			if err := conn.SetWriteDeadline(time.Now().Add(5 * time.Second)); err != nil {
				return err
			}
			if err := json.NewEncoder(conn).Encode(struct {
				Type     string `json:"type"`
				RunID    string `json:"run_id"`
				Sequence int64  `json:"sequence"`
			}{"ack", request.RunID, request.Sequence}); err != nil {
				return fmt.Errorf("write completion ack: %w", err)
			}
		}
	}
	if err := scanner.Err(); err != nil && ctx.Err() == nil {
		return err
	}
	return nil
}

func (r *Receiver) writeLine(ctx context.Context, line string) error {
	output := r.Output
	if output == nil {
		output = os.Stdout
	}

	r.mu.Lock()
	defer r.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return err
	}
	if r.RateLimiter != nil {
		r.RateLimiter.BeginProcessing()
		defer r.RateLimiter.EndProcessing()
	}
	// Direct HandleConnection users share an epoch starting at the first log.
	if r.processingStarted.IsZero() {
		r.processingStarted = time.Now()
	}
	// Hold the output lock during processing: this is a receiver-wide limit.
	delay := r.ProcessingDelaySchedule.at(time.Since(r.processingStarted))
	if delay > 0 {
		timer := time.NewTimer(delay)
		defer timer.Stop()
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-timer.C:
		}
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	_, err := fmt.Fprintln(output, line)
	if err != nil {
		return err
	}
	if r.Metrics != nil {
		return r.Metrics.record(line, time.Now())
	}
	return nil
}
