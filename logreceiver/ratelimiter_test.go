package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestRateLimiterSamplesProcessedThroughput(t *testing.T) {
	limiter := NewRateLimiter(RateLimiterConfig{
		InitialRate: 100,
		MinRate:     1,
		MaxRate:     1000,
		Smoothing:   1,
	})

	limiter.RecordProcessed(500)
	if got := limiter.Sample(5 * time.Second); got != 100 {
		t.Fatalf("rate = %d, want 100", got)
	}
}

func TestRateLimiterKeepsRateWhenNoLogsWereProcessed(t *testing.T) {
	limiter := NewRateLimiter(RateLimiterConfig{InitialRate: 250})

	if got := limiter.Sample(5 * time.Second); got != 250 {
		t.Fatalf("rate = %d, want 250", got)
	}
}

func TestRateLimiterServeHTTPMatchesSenderAPIFormat(t *testing.T) {
	limiter := NewRateLimiter(RateLimiterConfig{InitialRate: 250})
	request := httptest.NewRequest(http.MethodGet, "/log-rate", nil)
	response := httptest.NewRecorder()

	limiter.ServeHTTP(response, request)

	if response.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", response.Code)
	}

	var config RateConfig
	if err := json.NewDecoder(response.Body).Decode(&config); err != nil {
		t.Fatal(err)
	}
	if config.RatePerSecond != 250 {
		t.Fatalf("rate = %d, want 250", config.RatePerSecond)
	}
}

func TestRateLimiterServeHTTPRejectsNonGET(t *testing.T) {
	limiter := NewRateLimiter(RateLimiterConfig{InitialRate: 250})
	request := httptest.NewRequest(http.MethodPost, "/log-rate", nil)
	response := httptest.NewRecorder()

	limiter.ServeHTTP(response, request)

	if response.Code != http.StatusMethodNotAllowed {
		t.Fatalf("status = %d, want 405", response.Code)
	}
}

func TestRateLimiterRecoveryAndCooldown(t *testing.T) {
	limiter := NewRateLimiter(RateLimiterConfig{InitialRate: 250})
	// Receiver slows to 100/s, then recovers. Settling windows must not
	// trigger another change, even when they contain stale high throughput.
	steps := []struct{ processed, want int }{
		{500, 100},
		{1250, 100},
		{1250, 100},
		{500, 100},
		{500, 120},
		{600, 120},
		{600, 120},
		{600, 120},
		{600, 144},
	}
	for i, step := range steps {
		if i == 0 {
			limiter.busyDuration = 5 * time.Second
		} else {
			limiter.busyDuration = 2 * time.Second
		}
		limiter.RecordProcessed(step.processed)
		if got := limiter.Sample(5 * time.Second); got != step.want {
			t.Fatalf("step %d: rate = %d, want %d", i, got, step.want)
		}
	}
}

func TestRateLimiterThresholdsAndBounds(t *testing.T) {
	for _, tc := range []struct {
		name                      string
		initial, minimum, maximum int
		counts                    []int
		busy                      time.Duration
		want                      int
	}{
		{"low utilization probes", 100, 1, 1000, []int{450, 450}, 2 * time.Second, 120},
		{"deadband holds", 100, 1, 1000, []int{400, 425}, 4 * time.Second, 100},
		{"deadband resets streak", 100, 1, 1000, []int{450, 425, 450}, 4 * time.Second, 100},
		{"idle resets streak", 100, 1, 1000, []int{450, 0, 450}, 2 * time.Second, 100},
		{"low throughput reduces", 100, 1, 1000, []int{395}, 5 * time.Second, 79},
		{"minimum", 100, 50, 1000, []int{5}, 5 * time.Second, 50},
		{"maximum", 100, 1, 105, []int{500, 500}, 2 * time.Second, 105},
		{"at maximum", 100, 1, 100, []int{500, 500, 500}, 2 * time.Second, 100},
		{"low rate progresses", 1, 1, 100, []int{5, 5}, time.Millisecond, 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			limiter := NewRateLimiter(RateLimiterConfig{InitialRate: tc.initial, MinRate: tc.minimum, MaxRate: tc.maximum})
			for _, count := range tc.counts {
				limiter.busyDuration = tc.busy
				limiter.RecordProcessed(count)
				limiter.Sample(5 * time.Second)
			}
			if got := limiter.CurrentRate(); got != tc.want {
				t.Fatalf("rate = %d, want %d", got, tc.want)
			}
		})
	}
}

func TestRateLimiterCooldownUsesElapsedTime(t *testing.T) {
	limiter := NewRateLimiter(RateLimiterConfig{InitialRate: 100, Cooldown: 7 * time.Second})
	limiter.busyDuration = time.Second
	limiter.RecordProcessed(50)
	if got := limiter.Sample(time.Second); got != 50 {
		t.Fatalf("rate = %d", got)
	}
	for _, elapsed := range []time.Duration{3 * time.Second, 4 * time.Second} {
		limiter.RecordProcessed(1000)
		if got := limiter.Sample(elapsed); got != 50 {
			t.Fatalf("cooldown rate = %d", got)
		}
	}
	for i := 0; i < 2; i++ {
		limiter.RecordProcessed(50)
		limiter.Sample(time.Second)
	}
	if got := limiter.CurrentRate(); got != 75 {
		t.Fatalf("rate = %d, want 75", got)
	}
}

func TestRateLimiterEscapesSenderUnderDelivery(t *testing.T) {
	limiter := NewRateLimiter(RateLimiterConfig{InitialRate: 147})
	for i := 0; i < 2; i++ {
		// Sender achieves only 121/s, but each log costs 3ms to process.
		limiter.RecordProcessed(605)
		limiter.busyDuration = 605 * 3 * time.Millisecond
		limiter.Sample(5 * time.Second)
	}
	if got := limiter.CurrentRate(); got != 220 {
		t.Fatalf("rate = %d, want 220", got)
	}
}

func TestRateLimiterBusyIntervalsSpanWindows(t *testing.T) {
	limiter := NewRateLimiter(RateLimiterConfig{InitialRate: 250})
	now := time.Now()
	limiter.clock = func() time.Time { return now }
	limiter.BeginProcessing()
	now = now.Add(5 * time.Second)
	limiter.Sample(5 * time.Second)
	if limiter.busyRatio != 1 {
		t.Fatalf("open write busy ratio = %v", limiter.busyRatio)
	}
	// No completed log means hold rate, but still report a fully busy receiver.
	if limiter.CurrentRate() != 250 {
		t.Fatal("changed rate without completed logs")
	}
	now = now.Add(2 * time.Second)
	limiter.EndProcessing()
	limiter.RecordProcessed(1)
	now = now.Add(3 * time.Second)
	limiter.Sample(5 * time.Second)
	if limiter.busyRatio != 0.4 {
		t.Fatalf("tail busy ratio = %v, want .4", limiter.busyRatio)
	}
	now = now.Add(5 * time.Second)
	limiter.Sample(5 * time.Second)
	if limiter.busyRatio != 0 {
		t.Fatalf("idle ratio = %v", limiter.busyRatio)
	}
}

func TestRateLimiterBusyThresholds(t *testing.T) {
	for _, tc := range []struct {
		name        string
		busy        time.Duration
		count, want int
	}{
		{"below forty probes quickly", 1999 * time.Millisecond, 300, 150},
		{"exactly forty probes moderately", 2 * time.Second, 300, 120},
		{"below seventy probes", 3499 * time.Millisecond, 300, 120},
		{"seventy holds", 3500 * time.Millisecond, 300, 100},
		{"ninety holds", 4500 * time.Millisecond, 300, 100},
		{"above ninety reduces", 4501 * time.Millisecond, 300, 60},
		{"saturated near target holds", 5 * time.Second, 450, 100},
		{"idle holds", 0, 0, 100},
	} {
		t.Run(tc.name, func(t *testing.T) {
			limiter := NewRateLimiter(RateLimiterConfig{InitialRate: 100})
			for i := 0; i < 2; i++ {
				limiter.busyDuration = tc.busy
				limiter.RecordProcessed(tc.count)
				limiter.Sample(5 * time.Second)
			}
			if got := limiter.CurrentRate(); got != tc.want {
				t.Fatalf("rate = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestRateLimiterBusyWindowResetsProbeStreak(t *testing.T) {
	limiter := NewRateLimiter(RateLimiterConfig{InitialRate: 100})
	for _, busy := range []time.Duration{time.Second, 4 * time.Second, time.Second} {
		limiter.busyDuration = busy
		limiter.RecordProcessed(400)
		limiter.Sample(5 * time.Second)
	}
	if limiter.CurrentRate() != 100 {
		t.Fatal("nonconsecutive low-pressure windows caused increase")
	}
}

func TestRateLimiterMixedHeadroomUsesSmallerStep(t *testing.T) {
	for _, windows := range [][2]time.Duration{
		{time.Second, 3 * time.Second},
		{3 * time.Second, time.Second},
	} {
		limiter := NewRateLimiter(RateLimiterConfig{InitialRate: 100})
		for _, busy := range windows {
			limiter.busyDuration = busy
			limiter.RecordProcessed(400)
			limiter.Sample(5 * time.Second)
		}
		if got := limiter.CurrentRate(); got != 120 {
			t.Fatalf("mixed windows rate = %d, want 120", got)
		}
	}
}

func TestRateLimiterFastRecoveryRespectsCooldownAndCap(t *testing.T) {
	limiter := NewRateLimiter(RateLimiterConfig{InitialRate: 49, MaxRate: 250})
	// Five-second windows: two healthy samples per increase, with two
	// settling windows after each adjustment. No 90%-of-target requirement.
	wants := []int{49, 73, 73, 73, 73, 109, 109, 109, 109, 163, 163, 163, 163, 244, 244, 244, 244, 250}
	for i, want := range wants {
		limiter.RecordProcessed(100)
		limiter.busyDuration = time.Second
		if got := limiter.Sample(5 * time.Second); got != want {
			t.Fatalf("window %d: rate = %d, want %d", i, got, want)
		}
	}
}
