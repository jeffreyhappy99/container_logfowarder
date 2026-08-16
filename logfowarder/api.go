package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"time"
)

type RateConfig struct {
	RatePerSecond int `json:"rate_per_second"`
}

type ConfigAPIClient struct {
	URL        string
	HTTPClient *http.Client
}

func NewConfigAPIClient(url string) *ConfigAPIClient {
	return &ConfigAPIClient{
		URL:        url,
		HTTPClient: &http.Client{Timeout: 5 * time.Second},
	}
}

func (c *ConfigAPIClient) FetchRate(ctx context.Context) (RateConfig, error) {
	if c.URL == "" {
		return RateConfig{}, fmt.Errorf("rate config url is required")
	}

	client := c.HTTPClient
	if client == nil {
		client = http.DefaultClient
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.URL, nil)
	if err != nil {
		return RateConfig{}, fmt.Errorf("create rate config request: %w", err)
	}

	resp, err := client.Do(req)
	if err != nil {
		return RateConfig{}, fmt.Errorf("fetch rate config: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return RateConfig{}, fmt.Errorf("fetch rate config: unexpected status %s", resp.Status)
	}

	var config RateConfig
	decoder := json.NewDecoder(resp.Body)
	if err := decoder.Decode(&config); err != nil {
		return RateConfig{}, fmt.Errorf("decode rate config: %w", err)
	}

	return config, nil
}

func PollRateConfig(
	ctx context.Context,
	client *ConfigAPIClient,
	interval time.Duration,
	updateRate func(int),
) error {
	if client == nil {
		return fmt.Errorf("client config api is nil")
	}
	if interval <= 0 {
		return fmt.Errorf("rate poll interval must be positive")
	}
	if updateRate == nil {
		return fmt.Errorf("rate update callback is required")
	}

	ticker := time.NewTicker(interval)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return nil
		case <-ticker.C:
			config, err := client.FetchRate(ctx)
			if err != nil || config.RatePerSecond <= 0 {
				continue
			}
			updateRate(config.RatePerSecond)
		}
	}
}
