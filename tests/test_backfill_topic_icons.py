"""Run with: python3 -m unittest discover tests"""
import contextlib
import io
import os
import sqlite3
import sys
import tempfile
import unittest
from unittest import mock

sys.path.insert(0, os.path.dirname(os.path.dirname(os.path.abspath(__file__))))
import backfill_topic_icons as backfill

STICKERS = [
    {"emoji": "📰", "custom_emoji_id": "first"},
    {"emoji": "🗣\ufe0f", "custom_emoji_id": "person"},
    {"emoji": "👨‍👩‍👧‍👦", "custom_emoji_id": "group"},
    {"emoji": "📣", "custom_emoji_id": "broadcast"},
]


class BackfillTest(unittest.TestCase):
    def test_pick_icons(self):
        self.assertEqual(backfill.pick_icons(STICKERS),
                         {"private": "person", "group": "group", "broadcast": "broadcast"})
        with contextlib.redirect_stdout(io.StringIO()) as out:
            icons = backfill.pick_icons(STICKERS[:1])
        self.assertEqual(set(icons.values()), {"first"})
        self.assertIn("WARN", out.getvalue())

    def test_run(self):
        with tempfile.TemporaryDirectory() as tmp:
            path = os.path.join(tmp, "test.db")
            db = sqlite3.connect(path)
            db.execute("CREATE TABLE chat_thread_pairs (id text PRIMARY KEY, tg_chat_id integer, tg_thread_id integer)")
            db.executemany("INSERT INTO chat_thread_pairs VALUES (?, -100, ?)", [
                ("1@s.whatsapp.net", 1), ("2@g.us", 2), ("status@broadcast", 3),
                ("4@newsletter", 4), ("5@g.us", 5), ("unthreaded@g.us", 0),
            ])
            db.commit()
            db.close()
            pairs = backfill.read_pairs(path)

        edits = {}

        def fake_call(token, method, payload):
            if method == "getForumTopicIconStickers":
                return STICKERS, None
            thread = payload["message_thread_id"]
            edits[thread] = payload["icon_custom_emoji_id"]
            return {4: (None, "Bad Request: TOPIC_NOT_MODIFIED"),
                    5: (None, "Bad Request: not enough rights")}.get(thread, (True, None))

        with mock.patch.object(backfill, "read_token", return_value="t"), \
                mock.patch.object(backfill, "read_pairs", return_value=pairs), \
                mock.patch.object(backfill, "call", fake_call), \
                mock.patch.object(backfill.time, "sleep"), \
                contextlib.redirect_stdout(io.StringIO()) as out:
            backfill.main()

        self.assertEqual(edits, {1: "person", 2: "group", 3: "broadcast", 4: "broadcast", 5: "group"})
        self.assertIn("DONE ok=3 skip=1 fail=1", out.getvalue())


if __name__ == "__main__":
    unittest.main()
