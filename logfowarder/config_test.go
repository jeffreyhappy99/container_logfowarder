package main

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestLoadAppConfig(t *testing.T) {
	path := writeConfigFile(t, `{
  "sender": {
    "address": "receiver.example:9000",
    "rate_per_second": 250
  },
  "policy": {
    "ranges": [
      {"min_usage": 0, "max_usage": 1.1, "strategies": ["drop_by_level"]}
    ],
    "drop_levels": ["debug"],
    "ttl": "2m",
    "duplicate_window": "30s",
    "semantic_similarity_threshold": 0.95,
    "semantic_history_size": 50
  },
  "rate_api": {
    "url": "http://client.example:8080/log-rate",
    "poll_interval": "250ms"
  }
}`)

	config, err := LoadAppConfig(path)
	if err != nil {
		t.Fatalf("load app config: %v", err)
	}

	senderConfig := config.SenderConfig()
	if senderConfig.Address != "receiver.example:9000" {
		t.Fatalf("sender address = %q", senderConfig.Address)
	}
	if senderConfig.RatePerSecond != 250 {
		t.Fatalf("sender rate = %d, want 250", senderConfig.RatePerSecond)
	}
	if len(config.Policy.Ranges) != 1 || config.Policy.Ranges[0].Strategies[0] != StrategyDropByLevel {
		t.Fatalf("policy ranges = %#v", config.Policy.Ranges)
	}
	if config.Policy.TTL.Duration != 2*time.Minute {
		t.Fatalf("ttl = %s, want 2m", config.Policy.TTL.Duration)
	}
	if config.RateAPI.PollInterval.Duration != 250*time.Millisecond {
		t.Fatalf("poll interval = %s, want 250ms", config.RateAPI.PollInterval.Duration)
	}
}

func TestLoadAppConfigUsesDefaultRatePollInterval(t *testing.T) {
	path := writeConfigFile(t, `{
  "sender": {
    "address": "receiver.example:9000",
    "rate_per_second": 250
  },
  "rate_api": {
    "url": "http://client.example:8080/log-rate"
  }
}`)

	config, err := LoadAppConfig(path)
	if err != nil {
		t.Fatalf("load app config: %v", err)
	}
	if config.RateAPI.PollInterval.Duration != 5*time.Second {
		t.Fatalf("poll interval = %s, want 5s", config.RateAPI.PollInterval.Duration)
	}
}

func TestLoadAppConfigRejectsInvalidSender(t *testing.T) {
	path := writeConfigFile(t, `{
  "sender": {
    "address": "receiver.example",
    "rate_per_second": 0
  }
}`)

	_, err := LoadAppConfig(path)
	if err == nil {
		t.Fatal("expected invalid sender config error")
	}
}

func writeConfigFile(t *testing.T, content string) string {
	t.Helper()

	path := filepath.Join(t.TempDir(), "config.json")
	if err := os.WriteFile(path, []byte(content), 0644); err != nil {
		t.Fatalf("write config: %v", err)
	}
	return path
}
