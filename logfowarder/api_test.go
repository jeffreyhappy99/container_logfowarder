package main

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestFetchRateConfig(t *testing.T) {
	client := newTestConfigClient(t, func(r *http.Request) string {
		if r.Method != http.MethodGet {
			t.Fatalf("method = %s, want GET", r.Method)
		}
		return `{"rate_per_second":500}`
	})

	config, err := client.FetchRate(context.Background())
	if err != nil {
		t.Fatalf("fetch rate config: %v", err)
	}
	if config.RatePerSecond != 500 {
		t.Fatalf("rate = %d, want 500", config.RatePerSecond)
	}
}

func TestPollRateConfigAppliesRate(t *testing.T) {
	var requestCount atomic.Int32
	rates := make(chan int, 2)
	client := newTestConfigClient(t, func(r *http.Request) string {
		count := requestCount.Add(1)
		rate := 100 + int(count)
		return fmt.Sprintf(`{"rate_per_second":%d}`, rate)
	})

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	done := make(chan error, 1)
	go func() {
		done <- PollRateConfig(ctx, client, time.Millisecond, func(rate int) {
			rates <- rate
			if len(rates) == 2 {
				cancel()
			}
		})
	}()

	first := <-rates
	second := <-rates
	if first <= 0 || second <= 0 || first == second {
		t.Fatalf("rates = %d, %d", first, second)
	}
	if err := <-done; err != nil {
		t.Fatal(err)
	}
}

func TestPollRateConfigIgnoresInvalidRate(t *testing.T) {
	var requestCount atomic.Int32
	rates := make(chan int, 1)
	client := newTestConfigClient(t, func(r *http.Request) string {
		count := requestCount.Add(1)
		if count == 1 {
			return `{"rate_per_second":0}`
		}
		return `{"rate_per_second":250}`
	})

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	done := make(chan error, 1)
	go func() {
		done <- PollRateConfig(ctx, client, time.Millisecond, func(rate int) {
			rates <- rate
			cancel()
		})
	}()

	if got := <-rates; got != 250 {
		t.Fatalf("rate = %d, want 250", got)
	}
	if err := <-done; err != nil {
		t.Fatal(err)
	}
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) {
	return f(r)
}

func newTestConfigClient(t *testing.T, body func(*http.Request) string) *ConfigAPIClient {
	t.Helper()

	return &ConfigAPIClient{
		URL: "http://client.test/log-config",
		HTTPClient: &http.Client{
			Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
				return &http.Response{
					StatusCode: http.StatusOK,
					Status:     "200 OK",
					Body:       io.NopCloser(strings.NewReader(body(r))),
					Header:     make(http.Header),
					Request:    r,
				}, nil
			}),
		},
	}
}
