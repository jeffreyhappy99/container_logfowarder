package main

import (
	"context"
	"errors"
	"fmt"
	"net"
	"strings"
	"sync/atomic"
	"time"
)

type SenderConfig struct {
	Address       string
	RatePerSecond int
	DialTimeout   time.Duration
	WriteTimeout  time.Duration
	RetryInitial  time.Duration
	RetryMax      time.Duration
	IdleInterval  time.Duration
}

type dialContextFunc func(context.Context, string, string) (net.Conn, error)

type Sender struct {
	queue       *LogQueue
	config      SenderConfig
	dialContext dialContextFunc
	conn        net.Conn
	rate        atomic.Int64
}

func NewSender(queue *LogQueue, config SenderConfig) (*Sender, error) {
	if queue == nil {
		return nil, errors.New("sender queue is nil")
	}
	if _, _, err := net.SplitHostPort(config.Address); err != nil {
		return nil, fmt.Errorf("invalid sender address %q: %w", config.Address, err)
	}
	if config.RatePerSecond <= 0 {
		config.RatePerSecond = 250
	}
	if config.DialTimeout <= 0 {
		config.DialTimeout = 5 * time.Second
	}
	if config.WriteTimeout <= 0 {
		config.WriteTimeout = 5 * time.Second
	}
	if config.RetryInitial <= 0 {
		config.RetryInitial = 100 * time.Millisecond
	}
	if config.RetryMax <= 0 {
		config.RetryMax = 5 * time.Second
	}
	if config.RetryMax < config.RetryInitial {
		config.RetryMax = config.RetryInitial
	}
	if config.IdleInterval <= 0 {
		config.IdleInterval = 20 * time.Millisecond
	}

	sender := &Sender{
		queue:       queue,
		config:      config,
		dialContext: (&net.Dialer{Timeout: config.DialTimeout, KeepAlive: 30 * time.Second}).DialContext,
	}
	sender.UpdateRate(config.RatePerSecond)
	return sender, nil
}

// Run sends queue entries in FIFO order over one persistent TCP connection.
// Each entry is framed by a trailing newline and removed after a successful
// socket write. A failed write keeps the entry and reconnects before retrying.
func (s *Sender) Run(ctx context.Context) error {
	defer s.closeConnection()

	retryDelay := s.config.RetryInitial
	for {
		entry, ok := s.queue.Peek()
		if !ok {
			if err := waitFor(ctx, s.config.IdleInterval); err != nil {
				return nil
			}
			continue
		}

		if err := waitFor(ctx, s.rateInterval()); err != nil {
			return nil
		}

		if err := s.Send(ctx, entry); err != nil {
			s.closeConnection()
			if ctx.Err() != nil {
				return nil
			}
			if err := waitFor(ctx, retryDelay); err != nil {
				return nil
			}
			retryDelay = min(retryDelay*2, s.config.RetryMax)
			continue
		}

		if !s.queue.Acknowledge(entry) {
			return errors.New("queue front changed before sender acknowledgement")
		}
		retryDelay = s.config.RetryInitial
	}
}

func (s *Sender) Send(ctx context.Context, entry LogEntry) error {
	if s.conn == nil {
		conn, err := s.dialContext(ctx, "tcp", s.config.Address)
		if err != nil {
			return fmt.Errorf("connect to log receiver: %w", err)
		}
		s.conn = conn
	}

	if err := s.conn.SetWriteDeadline(time.Now().Add(s.config.WriteTimeout)); err != nil {
		return fmt.Errorf("set socket write deadline: %w", err)
	}
	payload := strings.TrimSuffix(entry.Raw, "\n") + "\n"
	for len(payload) > 0 {
		written, err := s.conn.Write([]byte(payload))
		if err != nil {
			return fmt.Errorf("write log to socket: %w", err)
		}
		if written == 0 {
			return errors.New("write log to socket: zero bytes written")
		}
		payload = payload[written:]
	}
	return nil
}

func (s *Sender) UpdateRate(rate int) {
	if rate > 0 {
		s.rate.Store(int64(rate))
	}
}

func (s *Sender) RatePerSecond() int {
	rate := s.rate.Load()
	if rate <= 0 {
		return 1
	}
	return int(rate)
}

func (s *Sender) rateInterval() time.Duration {
	interval := time.Second / time.Duration(s.RatePerSecond())
	if interval <= 0 {
		return time.Nanosecond
	}
	return interval
}

func (s *Sender) closeConnection() {
	if s.conn != nil {
		_ = s.conn.Close()
		s.conn = nil
	}
}

func waitFor(ctx context.Context, duration time.Duration) error {
	timer := time.NewTimer(duration)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}
