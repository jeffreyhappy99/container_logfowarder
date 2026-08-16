package main

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"net"
	"net/http"
	"sync"
	"time"
)

type RateConfig struct {
	RatePerSecond int `json:"rate_per_second"`
}

type RateLimiterConfig struct {
	InitialRate int
	MinRate     int
	MaxRate     int
	Smoothing   float64
}

type RateLimiter struct {
	mu sync.Mutex

	currentRate        int
	processedSinceLast int
	minRate            int
	maxRate            int
	smoothing          float64
}

func NewRateLimiter(config RateLimiterConfig) *RateLimiter {
	if config.InitialRate <= 0 {
		config.InitialRate = 250
	}
	if config.MinRate <= 0 {
		config.MinRate = 1
	}
	if config.MaxRate <= 0 {
		config.MaxRate = 10000
	}
	if config.MaxRate < config.MinRate {
		config.MaxRate = config.MinRate
	}
	if config.Smoothing <= 0 || config.Smoothing > 1 {
		config.Smoothing = 0.2
	}

	return &RateLimiter{
		currentRate: clamp(config.InitialRate, config.MinRate, config.MaxRate),
		minRate:     config.MinRate,
		maxRate:     config.MaxRate,
		smoothing:   config.Smoothing,
	}
}

func (l *RateLimiter) RecordProcessed(count int) {
	if count <= 0 {
		return
	}

	l.mu.Lock()
	defer l.mu.Unlock()
	l.processedSinceLast += count
}

func (l *RateLimiter) CurrentRate() int {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.currentRate
}

func (l *RateLimiter) Sample(interval time.Duration) int {
	if interval <= 0 {
		return l.CurrentRate()
	}

	l.mu.Lock()
	defer l.mu.Unlock()

	processed := l.processedSinceLast
	l.processedSinceLast = 0
	if processed == 0 {
		return l.currentRate
	}

	measuredRate := float64(processed) / interval.Seconds()
	nextRate := (1-l.smoothing)*float64(l.currentRate) + l.smoothing*measuredRate
	l.currentRate = clamp(int(math.Round(nextRate)), l.minRate, l.maxRate)
	return l.currentRate
}

func (l *RateLimiter) Run(ctx context.Context, interval time.Duration) error {
	if interval <= 0 {
		return fmt.Errorf("rate limiter interval must be positive")
	}

	ticker := time.NewTicker(interval)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return nil
		case <-ticker.C:
			l.Sample(interval)
		}
	}
}

func (l *RateLimiter) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}

	w.Header().Set("Content-Type", "application/json")
	if err := json.NewEncoder(w).Encode(RateConfig{RatePerSecond: l.CurrentRate()}); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
	}
}

func (l *RateLimiter) RunAPI(ctx context.Context, address string) error {
	if address == "" {
		address = ":8080"
	}

	server := &http.Server{
		Addr:              address,
		Handler:           l,
		ReadHeaderTimeout: 5 * time.Second,
	}

	listener, err := (&net.ListenConfig{}).Listen(ctx, "tcp", address)
	if err != nil {
		return fmt.Errorf("listen for rate api: %w", err)
	}

	errCh := make(chan error, 1)
	go func() {
		errCh <- server.Serve(listener)
	}()

	select {
	case <-ctx.Done():
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if err := server.Shutdown(shutdownCtx); err != nil {
			_ = server.Close()
			return fmt.Errorf("shutdown rate api: %w", err)
		}
		if err := <-errCh; err != nil && err != http.ErrServerClosed {
			return fmt.Errorf("serve rate api: %w", err)
		}
		return nil
	case err := <-errCh:
		if err == http.ErrServerClosed {
			return nil
		}
		return fmt.Errorf("serve rate api: %w", err)
	}
}

func clamp(value, minValue, maxValue int) int {
	if value < minValue {
		return minValue
	}
	if value > maxValue {
		return maxValue
	}
	return value
}
