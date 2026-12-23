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
	RatePerSecond int     `json:"rate_per_second"`
	BusyRatio     float64 `json:"busy_ratio"`
}

type RateLimiterConfig struct {
	InitialRate int
	MinRate     int
	MaxRate     int
	Smoothing   float64
	Cooldown    time.Duration
}

type RateLimiter struct {
	mu sync.Mutex

	currentRate        int
	processedSinceLast int
	minRate            int
	maxRate            int
	smoothing          float64
	cooldown           time.Duration
	cooldownRemaining  time.Duration
	healthyWindows     int
	healthyBusyPeak    float64
	busySince          time.Time
	busyDuration       time.Duration
	busyRatio          float64
	clock              func() time.Time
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
		config.Smoothing = 1
	}
	if config.Cooldown <= 0 {
		config.Cooldown = 10 * time.Second
	}

	return &RateLimiter{
		currentRate: clamp(config.InitialRate, config.MinRate, config.MaxRate),
		minRate:     config.MinRate,
		maxRate:     config.MaxRate,
		smoothing:   config.Smoothing,
		cooldown:    config.Cooldown,
		clock:       time.Now,
	}
}

// Processing is serialized by Receiver.mu. Keep an open interval so Sample
// accounts for slow writes even before they finish, without double counting.
func (l *RateLimiter) BeginProcessing() {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.busySince = l.clock()
}

func (l *RateLimiter) EndProcessing() {
	l.mu.Lock()
	defer l.mu.Unlock()
	if !l.busySince.IsZero() {
		l.busyDuration += l.clock().Sub(l.busySince)
		l.busySince = time.Time{}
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
	if !l.busySince.IsZero() {
		now := l.clock()
		l.busyDuration += now.Sub(l.busySince)
		l.busySince = now
	}
	l.busyRatio = min(1, max(0, float64(l.busyDuration)/float64(interval)))
	l.busyDuration = 0
	// Discard settling windows so decisions do not use pre-update traffic.
	if l.cooldownRemaining > 0 {
		l.cooldownRemaining = max(0, l.cooldownRemaining-interval)
		l.healthyWindows = 0
		return l.currentRate
	}
	if processed == 0 {
		l.healthyWindows = 0
		return l.currentRate
	}

	measuredRate := float64(processed) / interval.Seconds()
	nextRate := l.currentRate
	switch {
	case l.busyRatio < 0.7:
		if l.healthyWindows == 0 {
			l.healthyBusyPeak = l.busyRatio
		} else {
			l.healthyBusyPeak = max(l.healthyBusyPeak, l.busyRatio)
		}
		l.healthyWindows++
		if l.healthyWindows >= 2 {
			// Require both windows to have ample headroom for the larger step.
			divisor := 5 // 20% for moderate headroom.
			if l.healthyBusyPeak < 0.4 {
				divisor = 2 // 50% only when both windows are below 40% busy.
			}
			// Integer arithmetic ensures progress at low rates without overflow.
			increase := max(1, l.currentRate/divisor)
			nextRate += min(increase, l.maxRate-l.currentRate)
			l.healthyWindows = 0
		}
	case l.busyRatio > 0.9 && measuredRate < 0.8*float64(l.currentRate):
		l.healthyWindows = 0
		smoothed := (1-l.smoothing)*float64(l.currentRate) + l.smoothing*measuredRate
		nextRate = clamp(int(math.Round(smoothed)), l.minRate, l.maxRate)
	default:
		l.healthyWindows = 0
	}
	if nextRate != l.currentRate {
		l.currentRate = nextRate
		l.cooldownRemaining = l.cooldown
	}
	return l.currentRate
}

func (l *RateLimiter) Run(ctx context.Context, interval time.Duration) error {
	if interval <= 0 {
		return fmt.Errorf("rate limiter interval must be positive")
	}

	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	lastSample := time.Now()

	for {
		select {
		case <-ctx.Done():
			return nil
		case <-ticker.C:
			now := time.Now()
			l.Sample(now.Sub(lastSample))
			lastSample = now
		}
	}
}

func (l *RateLimiter) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}

	w.Header().Set("Content-Type", "application/json")
	l.mu.Lock()
	config := RateConfig{RatePerSecond: l.currentRate, BusyRatio: l.busyRatio}
	l.mu.Unlock()
	if err := json.NewEncoder(w).Encode(config); err != nil {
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
