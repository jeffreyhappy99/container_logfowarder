import contextlib
from datetime import datetime, timezone
import io
import unittest
from unittest.mock import patch

from replay_logs import render_log, replay


class ReplayTests(unittest.TestCase):
    def test_timestamp_preserves_level_and_message(self):
        line = '[2026-10-03 22:06:39.000] [ERROR] database failed request_id=123'
        now = datetime(2026, 10, 3, 14, 0, 0, tzinfo=timezone.utc)
        self.assertEqual(render_log(line, 'now', now),
                         '[Sat Oct 03 14:00:00 2026] [error] database failed request_id=123')
        self.assertEqual(render_log(line, 'preserve'), line)

    def test_timestamp_added_to_level_and_message(self):
        now = datetime(2026, 10, 3, 16, 17, 8, tzinfo=timezone.utc)
        for level in ('error', 'ERROR', 'warn', 'info', 'debug'):
            with self.subTest(level=level):
                line = f'[{level}] Failed to connect to database'
                self.assertEqual(render_log(line, 'now', now),
                                 f'[Sat Oct 03 16:17:08 2026] [{level.lower()}] Failed to connect to database')
                self.assertEqual(render_log(line, 'preserve'), line)

    def test_plain_text_defaults_to_info(self):
        now = datetime(2026, 10, 3, 16, 17, 8, tzinfo=timezone.utc)
        self.assertEqual(render_log('Failed to connect to database', 'now', now),
                         '[Sat Oct 03 16:17:08 2026] [info] Failed to connect to database')

    def test_each_replay_uses_current_timestamp(self):
        now = [0.0]
        def sleep(seconds):
            now[0] += seconds
        output = io.StringIO()
        with patch('replay_logs.datetime') as wall_clock, contextlib.redirect_stderr(io.StringIO()):
            wall_clock.now.side_effect = [
                datetime(2026, 10, 3, 16, 17, 8, tzinfo=timezone.utc),
                datetime(2026, 10, 3, 16, 17, 9, tzinfo=timezone.utc),
            ]
            count = replay(['[error] Failed to connect to database', '[info] Retrying connection'],
                           output, 1, 2, 'now', lambda: False, lambda: now[0], sleep)
        self.assertEqual(count, 2)
        self.assertEqual(output.getvalue(),
                         '[Sat Oct 03 16:17:08 2026] [error] Failed to connect to database\n'
                         '[Sat Oct 03 16:17:09 2026] [info] Retrying connection\n')

    def test_replay_stops_after_one_pass(self):
        for duration in (None, 10):
            with self.subTest(duration=duration):
                now = [0.0]
                def sleep(seconds):
                    now[0] += seconds
                output = io.StringIO()
                with contextlib.redirect_stderr(io.StringIO()):
                    count = replay(['a', 'b'], output, 4, duration, 'preserve',
                                   lambda: False, lambda: now[0], sleep)
                self.assertEqual(count, 2)
                self.assertEqual(output.getvalue(), 'a\nb\n')
                self.assertEqual(now[0], 0.25)

    def test_pacing_stops_at_deadline(self):
        now = [0.0]
        def sleep(seconds):
            now[0] += seconds
        output = io.StringIO()
        with contextlib.redirect_stderr(io.StringIO()):
            count = replay(['a', 'b', 'c', 'd', 'e'], output, 4, 1, 'preserve',
                           lambda: False, lambda: now[0], sleep)
        self.assertEqual(count, 4)
        self.assertEqual(output.getvalue(), 'a\nb\nc\nd\n')

    def test_slow_write_does_not_catch_up(self):
        now = [0.0]
        starts = []
        class SlowOutput(io.StringIO):
            def write(self, text):
                starts.append(now[0])
                now[0] += 0.5
                return super().write(text)
        def sleep(seconds):
            now[0] += seconds
        with contextlib.redirect_stderr(io.StringIO()):
            count = replay(['a', 'b', 'c'], SlowOutput(), 10, None,
                           'preserve', lambda: False, lambda: now[0], sleep)
        self.assertEqual(count, 3)
        self.assertEqual(starts, [0, 0.5, 1.0])


if __name__ == '__main__':
    unittest.main()
