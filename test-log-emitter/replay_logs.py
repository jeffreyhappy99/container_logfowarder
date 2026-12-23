#!/usr/bin/env python3
"""Replay a user-supplied log file once into the file followed by log-emitter."""

import argparse
from datetime import datetime, timezone
import json
import math
from pathlib import Path
import re
import signal
import sys
import time

LOG_PATTERN = re.compile(r"^(?:\[[^\]]+\]\s+)?\[([^\]]+)\]\s+(.*)$")
WEEKDAYS = ("Mon", "Tue", "Wed", "Thu", "Fri", "Sat", "Sun")
MONTHS = ("Jan", "Feb", "Mar", "Apr", "May", "Jun", "Jul", "Aug", "Sep", "Oct", "Nov", "Dec")


def positive_number(value):
    number = float(value)
    if not math.isfinite(number) or number <= 0:
        raise argparse.ArgumentTypeError("must be a finite number greater than zero")
    return number


def render_log(line, timestamp_mode, now=None):
    if timestamp_mode == "preserve":
        return line
    match = LOG_PATTERN.match(line)
    level, message = (match.group(1).lower(), match.group(2)) if match else ("info", line)
    now = now or datetime.now(timezone.utc)
    # Explicit English names: compatible with Go's parser regardless of locale.
    stamp = (f"{WEEKDAYS[now.weekday()]} {MONTHS[now.month - 1]} {now.day:02d} "
             f"{now:%H:%M:%S} {now.year:04d}")
    return f"[{stamp}] [{level}] {message}"


def replay(lines, output, rate, duration, timestamp_mode, stopped,
           clock=time.monotonic, sleep=time.sleep):
    start = clock()
    deadline = start + duration if duration is not None else math.inf
    next_write = start
    report_at = start + 1
    count = 0
    previous_count = 0
    previous_time = start
    while not stopped():
        now = clock()
        if now >= deadline or count >= len(lines):
            break
        if now < next_write:
            sleep(min(next_write - now, deadline - now, 0.1))
            continue
        output.write(render_log(lines[count], timestamp_mode) + "\n")
        output.flush()
        count += 1
        finished = clock()
        # Never catch up missed slots with a burst after a slow write or pause.
        next_write = max(now + 1 / rate, finished)
        if finished >= report_at:
            print(json.dumps({"type": "replay_stats", "elapsed_seconds": finished - start,
                              "written_total": count,
                              "actual_rate_per_second": (count - previous_count) / (finished - previous_time)}),
                  file=sys.stderr, flush=True)
            previous_count, previous_time = count, finished
            report_at = finished + 1
    elapsed = clock() - start
    print(json.dumps({"type": "replay_summary", "written_total": count,
                      "elapsed_seconds": elapsed, "target_rate_per_second": rate,
                      "average_rate_per_second": count / elapsed if elapsed > 0 else 0,
                      "interrupted": stopped()}), file=sys.stderr, flush=True)
    return count


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--source", type=Path, required=True, help="source log file, loaded once")
    parser.add_argument("--output", type=Path, default=Path("/tmp/logreader-test/app.log"))
    parser.add_argument("--rate", type=positive_number, default=200, help="target lines/second (default: 200)")
    parser.add_argument("--duration", type=positive_number, help="maximum seconds to run; otherwise replay the entire source once")
    parser.add_argument("--once", action="store_true", help="accepted for compatibility; replay always stops after one pass")
    parser.add_argument("--timestamp", choices=("now", "preserve"), default="now",
                        help="now: add or refresh timestamp in forwarder-compatible UTC format; preserve: verbatim")
    args = parser.parse_args()
    stopped = False

    def stop(_signum, _frame):
        nonlocal stopped
        stopped = True

    signal.signal(signal.SIGINT, stop)
    signal.signal(signal.SIGTERM, stop)
    try:
        if (args.source.resolve() == args.output.resolve()
                or (args.output.exists() and args.source.samefile(args.output))):
            parser.error("source and output must be different files")
        lines = args.source.read_text(encoding="utf-8").splitlines()
        if not lines:
            parser.error("source file is empty")
        # Append preserves the inode followed by tail and bind-mounted containers.
        with args.output.open("a", encoding="utf-8") as output:
            replay(lines, output, args.rate, args.duration,
                   args.timestamp, lambda: stopped)
    except (OSError, UnicodeError) as error:
        print(f"replay error: {error}", file=sys.stderr)
        return 1
    return 0


if __name__ == "__main__":
    sys.exit(main())
