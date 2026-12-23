package main

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/containerd/containerd/v2/core/runtime/v2/logging"
)

func main() {
	logging.Run(run)
}

func run(
	ctx context.Context,
	config *logging.Config,
	ready func() error,
) error {
	fmt.Fprintf(
		os.Stderr,
		"logreader started: namespace=%s container=%s\n",
		config.Namespace,
		config.ID,
	)

	outputPath := os.Getenv("LOGREADER_OUTPUT_PATH")
	if outputPath == "" {
		outputPath = "/tmp/logreader-output.log"
	}

	output, err := os.OpenFile(outputPath, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0644)
	if err != nil {
		return fmt.Errorf("open output log: %w", err)
	}
	defer output.Close()

	var outputMu sync.Mutex
	queue := NewLogQueue(1000)
	monitor := NewQueueMonitor(queue)

	appConfig, err := LoadAppConfig(DefaultConfigPath)
	if err != nil {
		return err
	}

	strategyEngine := NewStrategyEngine(appConfig.Policy)
	senderConfig := appConfig.SenderConfig()

	var senderCancel context.CancelFunc
	var senderDone chan error
	var ratePollDone chan error
	sender, err := NewSender(queue, senderConfig)
	if err != nil {
		return err
	}
	senderCtx, cancel := context.WithCancel(ctx)
	senderCancel = cancel
	defer senderCancel()
	senderDone = make(chan error, 1)
	go func() { senderDone <- sender.Run(senderCtx) }()

	if appConfig.RateAPI.URL != "" {
		rateAPI := NewConfigAPIClient(appConfig.RateAPI.URL)
		ratePollDone = make(chan error, 1)
		go func() {
			ratePollDone <- PollRateConfig(
				senderCtx,
				rateAPI,
				appConfig.RateAPI.PollInterval.Duration,
				func(rate int) {
					previousRate := sender.RatePerSecond()
					sender.UpdateRate(rate)
					currentRate := sender.RatePerSecond()
					outputMu.Lock()
					fmt.Fprintf(output,
						"sender_rate_applied time=%s source=api requested_rate=%d previous_rate=%d current_rate=%d changed=%t\n",
						time.Now().Format(time.RFC3339), rate, previousRate, currentRate, previousRate != currentRate,
					)
					outputMu.Unlock()
				},
			)
		}()
	}

	var wg sync.WaitGroup
	wg.Add(2)

	go readStream(
		&wg,
		config.Stdout,
		config.ID,
		"stdout",
		output,
		&outputMu,
		queue,
		monitor,
		strategyEngine,
	)

	go readStream(
		&wg,
		config.Stderr,
		config.ID,
		"stderr",
		output,
		&outputMu,
		queue,
		monitor,
		strategyEngine,
	)

	// binary-v2 必須通知 containerd：
	// LogReader 已準備好，容器可以開始執行。
	if err := ready(); err != nil {
		return fmt.Errorf("signal ready: %w", err)
	}

	wg.Wait()
	waitRatePoll := func() error {
		if ratePollDone == nil {
			return nil
		}
		return <-ratePollDone
	}

	// Give already accepted logs a bounded opportunity to leave the queue.
	// If the receiver is unavailable, they remain queued until shutdown.
	deadline := time.NewTimer(5 * time.Second)
	poll := time.NewTicker(10 * time.Millisecond)
	for queue.Len() > 0 {
		select {
		case senderErr := <-senderDone:
			poll.Stop()
			deadline.Stop()
			senderCancel()
			if rateErr := waitRatePoll(); rateErr != nil {
				return rateErr
			}
			return senderErr
		case <-ctx.Done():
			poll.Stop()
			deadline.Stop()
			senderCancel()
			<-senderDone
			if rateErr := waitRatePoll(); rateErr != nil {
				return rateErr
			}
			return ctx.Err()
		case <-deadline.C:
			poll.Stop()
			senderCancel()
			<-senderDone
			if rateErr := waitRatePoll(); rateErr != nil {
				return rateErr
			}
			return fmt.Errorf("sender drain timeout with %d queued logs", queue.Len())
		case <-poll.C:
		}
	}
	poll.Stop()
	deadline.Stop()
	senderCancel()
	senderErr := <-senderDone
	if rateErr := waitRatePoll(); rateErr != nil {
		return rateErr
	}
	if senderErr != nil {
		return senderErr
	}
	return nil
}

func readStream(
	wg *sync.WaitGroup,
	reader io.Reader,
	containerID string,
	stream string,
	output io.Writer,
	outputMu *sync.Mutex,
	queue *LogQueue,
	monitor *QueueMonitor,
	strategyEngine *StrategyEngine,
) {
	defer wg.Done()

	scanner := bufio.NewScanner(reader)

	// 預設 Scanner 最長約 64 KB。
	// 避免單行 log 太長導致停止讀取。
	buffer := make([]byte, 64*1024)
	scanner.Buffer(buffer, 1024*1024)

	for scanner.Scan() {
		entry := NewLogEntry(scanner.Text())

		metrics := monitor.Snapshot()
		strategyEngine.HandleQueueMetrics(metrics)
		decision := strategyEngine.Evaluate(entry)

		var queueErr error
		queued := false
		if decision.Accept {
			queueErr = queue.Enqueue(entry)
			queued = queueErr == nil
		}

		metrics = monitor.Snapshot()

		outputMu.Lock()
		fmt.Fprintf(
			output,
			"accepted=%t queued=%t reasons=%q strategies=%q queue_len=%d queue_capacity=%d queue_usage=%.2f stream=%s time=%s level=%s message=%s raw=%q\n",
			decision.Accept,
			queued,
			strings.Join(decision.Reasons, ","),
			strategyNames(decision.Strategy),
			metrics.Length,
			metrics.Capacity,
			metrics.Usage,
			stream,
			entry.Timestamp.Format(time.RFC3339),
			entry.Level,
			entry.Message,
			entry.Raw,
		)
		if queueErr != nil {
			fmt.Fprintf(output, "queue_error=%q raw=%q\n", queueErr.Error(), entry.Raw)
		}
		outputMu.Unlock()

		// 後續可以改成：
		// strategyEngine.Process(LogEntry{...})
		// queue.Push(LogEntry{...})
	}

	if err := scanner.Err(); err != nil {
		fmt.Fprintf(
			os.Stderr,
			"container=%s stream=%s read error: %v\n",
			containerID,
			stream,
			err,
		)
	}
}

func strategyNames(strategies []StrategyName) string {
	names := make([]string, 0, len(strategies))
	for _, strategy := range strategies {
		names = append(names, string(strategy))
	}

	return strings.Join(names, ",")
}
