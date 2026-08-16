package main

import (
	"encoding/json"
	"fmt"
	"net"
	"os"
	"time"
)

const DefaultConfigPath = "/etc/logreader/config.json"

type AppConfig struct {
	Sender  SenderFileConfig `json:"sender"`
	Policy  StrategyPolicy   `json:"policy"`
	RateAPI RateAPIConfig    `json:"rate_api"`
}

type SenderFileConfig struct {
	Address       string `json:"address"`
	RatePerSecond int    `json:"rate_per_second"`
}

type RateAPIConfig struct {
	URL          string   `json:"url"`
	PollInterval Duration `json:"poll_interval"`
}

func LoadAppConfig(path string) (AppConfig, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return AppConfig{}, fmt.Errorf("read app config: %w", err)
	}

	config := AppConfig{
		Policy: DefaultStrategyPolicy(),
		RateAPI: RateAPIConfig{
			PollInterval: Duration{Duration: 5 * time.Second},
		},
	}
	if err := json.Unmarshal(data, &config); err != nil {
		return AppConfig{}, fmt.Errorf("parse app config: %w", err)
	}
	if err := validateAppConfig(config); err != nil {
		return AppConfig{}, err
	}

	config.Policy = normalizeStrategyPolicy(config.Policy)
	if config.RateAPI.PollInterval.Duration == 0 {
		config.RateAPI.PollInterval = Duration{Duration: 5 * time.Second}
	}

	return config, nil
}

func (c AppConfig) SenderConfig() SenderConfig {
	return SenderConfig{
		Address:       c.Sender.Address,
		RatePerSecond: c.Sender.RatePerSecond,
	}
}

func validateAppConfig(config AppConfig) error {
	if _, _, err := net.SplitHostPort(config.Sender.Address); err != nil {
		return fmt.Errorf("sender.address must be host:port, got %q: %w", config.Sender.Address, err)
	}
	if config.Sender.RatePerSecond <= 0 {
		return fmt.Errorf("sender.rate_per_second must be positive, got %d", config.Sender.RatePerSecond)
	}
	if config.RateAPI.PollInterval.Duration < 0 {
		return fmt.Errorf("rate_api.poll_interval must be positive")
	}
	return nil
}
