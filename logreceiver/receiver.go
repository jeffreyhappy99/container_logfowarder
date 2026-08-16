package main

import (
	"bufio"
	"context"
	"flag"
	"fmt"
	"io"
	"net"
	"os"
	"os/signal"
	"sync"
	"time"
)

type Receiver struct {
	Address     string
	Output      io.Writer
	RateLimiter *RateLimiter

	mu sync.Mutex
}

func main() {
	address := flag.String("addr", ":9000", "TCP address to listen on")
	rateAddress := flag.String("rate-addr", ":8080", "HTTP address to serve rate config")
	rateWindow := flag.Duration("rate-window", 5*time.Second, "interval used to sample receiver throughput")
	initialRate := flag.Int("initial-rate", 250, "initial rate returned by the rate API")
	minRate := flag.Int("min-rate", 1, "minimum rate returned by the rate API")
	maxRate := flag.Int("max-rate", 10000, "maximum rate returned by the rate API")
	flag.Parse()

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()

	rateLimiter := NewRateLimiter(RateLimiterConfig{
		InitialRate: *initialRate,
		MinRate:     *minRate,
		MaxRate:     *maxRate,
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
		Address:     *address,
		Output:      os.Stdout,
		RateLimiter: rateLimiter,
	}
	if err := receiver.Run(ctx); err != nil {
		fmt.Fprintf(os.Stderr, "log receiver error: %v\n", err)
		os.Exit(1)
	}
}

func (r *Receiver) Run(ctx context.Context) error {
	address := r.Address
	if address == "" {
		address = ":9000"
	}

	listener, err := (&net.ListenConfig{}).Listen(ctx, "tcp", address)
	if err != nil {
		return fmt.Errorf("listen for log sender: %w", err)
	}
	defer listener.Close()

	go func() {
		<-ctx.Done()
		_ = listener.Close()
	}()

	var wg sync.WaitGroup
	defer wg.Wait()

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
		r.writeLine(scanner.Text())
		if r.RateLimiter != nil {
			r.RateLimiter.RecordProcessed(1)
		}
	}
	if err := scanner.Err(); err != nil && ctx.Err() == nil {
		return err
	}
	return nil
}

func (r *Receiver) writeLine(line string) {
	output := r.Output
	if output == nil {
		output = os.Stdout
	}

	r.mu.Lock()
	defer r.mu.Unlock()
	fmt.Fprintln(output, line)
}
