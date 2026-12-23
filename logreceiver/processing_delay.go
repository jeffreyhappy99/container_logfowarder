package main

import (
	"fmt"
	"strings"
	"time"
)

type delayStep struct {
	after time.Duration
	delay time.Duration
}

// delaySchedule is immutable after receiver startup.
type delaySchedule []delayStep

func parseDelaySchedule(spec string) (delaySchedule, error) {
	if strings.TrimSpace(spec) == "" {
		return nil, nil
	}
	var schedule delaySchedule
	for i, part := range strings.Split(spec, ",") {
		pieces := strings.Split(part, ":")
		if len(pieces) != 2 {
			return nil, fmt.Errorf("entry %q must be elapsed:delay", part)
		}
		after, err := time.ParseDuration(strings.TrimSpace(pieces[0]))
		if err != nil || after < 0 {
			return nil, fmt.Errorf("invalid elapsed time in %q", part)
		}
		delay, err := time.ParseDuration(strings.TrimSpace(pieces[1]))
		if err != nil || delay < 0 {
			return nil, fmt.Errorf("invalid delay in %q", part)
		}
		if i == 0 && after != 0 {
			return nil, fmt.Errorf("first entry must start at 0s")
		}
		if i > 0 && after <= schedule[i-1].after {
			return nil, fmt.Errorf("elapsed times must be strictly increasing")
		}
		schedule = append(schedule, delayStep{after: after, delay: delay})
	}
	return schedule, nil
}

func (s delaySchedule) at(elapsed time.Duration) time.Duration {
	var delay time.Duration
	for _, step := range s {
		if elapsed < step.after {
			break
		}
		delay = step.delay
	}
	return delay
}
