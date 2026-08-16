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
