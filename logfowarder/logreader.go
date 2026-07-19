package main

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"os"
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

	var wg sync.WaitGroup
	wg.Add(2)

	go readStream(
		&wg,
		config.Stdout,
		config.ID,
		"stdout",
	)

	go readStream(
		&wg,
		config.Stderr,
		config.ID,
		"stderr",
	)

	// binary-v2 必須通知 containerd：
	// LogReader 已準備好，容器可以開始執行。
	if err := ready(); err != nil {
		return fmt.Errorf("signal ready: %w", err)
	}

	wg.Wait()
	return nil
}

func readStream(
	wg *sync.WaitGroup,
	reader io.Reader,
	containerID string,
	stream string,
) {
	defer wg.Done()

	scanner := bufio.NewScanner(reader)

	// 預設 Scanner 最長約 64 KB。
	// 避免單行 log 太長導致停止讀取。
	buffer := make([]byte, 64*1024)
	scanner.Buffer(buffer, 1024*1024)

	for scanner.Scan() {
		entry := NewLogEntry(scanner.Text())

		// 這裡就是你取得的 container log
		fmt.Printf(
			"time=%s level=%s message=%s raw=%q\n",
			entry.Timestamp.Format(time.RFC3339),
			entry.Level,
			entry.Message,
			entry.Raw,
		)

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
