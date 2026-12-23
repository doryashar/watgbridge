#!/usr/bin/env python3
"""One-shot backfill: set the chat-type icon on every existing forum topic.

Reads chat_thread_pairs from gobot.sqlite.db (read-only), picks the same icon the
Go bridge applies to new topics (utils/topicicons.go) and edits each topic via the
Bot API. 429 backoff; already-correct icons are skipped, so it is safe to re-run.
"""
import json
import re
import sqlite3
import time
import urllib.error
import urllib.request

GBOT = "/home/ubuntu/apps/watgbridge/gobot.sqlite.db"
CONFIG = "/home/ubuntu/apps/watgbridge/config.yaml"

# In order of preference: Telegram's allowed set currently has none of the first
# choices. Keep in sync with utils/topicicons.go.
ICONS = {
    "private": ["👤", "🗣"],
    "group": ["👥", "👨‍👩‍👧‍👦"],
    "broadcast": ["📢", "📣"],
}

BENIGN = ("not modified", "topic_not_modified")


def read_token(path=CONFIG):
    with open(path, encoding="utf-8") as f:
        m = re.search(r'bot_token:\s*["\']?(\d+:[A-Za-z0-9_-]+)', f.read())
    if not m:
        raise SystemExit("bot_token not found in config.yaml")
    return m.group(1)


def read_pairs(path=GBOT):
    """Returns (wa_chat_id, tg_chat_id, tg_thread_id) rows; the WhatsApp chat id column is `id`."""
    db = sqlite3.connect(f"file:{path}?mode=ro", uri=True)
    try:
        return db.execute(
            "SELECT id, tg_chat_id, tg_thread_id FROM chat_thread_pairs"
            " WHERE tg_thread_id != 0 ORDER BY tg_thread_id"
        ).fetchall()
    finally:
        db.close()


def chat_type(wa_chat):
    if wa_chat.endswith("@g.us"):
        return "group"
    if wa_chat.endswith(("@broadcast", "@newsletter")):
        return "broadcast"
    return "private"


def call(token, method, payload):
    """Returns (result, error description); waits out 429s."""
    req = urllib.request.Request(
        f"https://api.telegram.org/bot{token}/{method}",
        data=json.dumps(payload).encode(),
        headers={"Content-Type": "application/json"},
    )
    while True:
        try:
            with urllib.request.urlopen(req, timeout=20) as r:
                return json.loads(r.read())["result"], None
        except urllib.error.HTTPError as e:
            body = e.read().decode("utf-8", "replace")
            if e.code == 429:
                m = re.search(r'"retry_after":\s*(\d+)', body)
                time.sleep((float(m.group(1)) if m else 5.0) + 1)
                continue
            return None, body[:160]
        except Exception as e:
            return None, str(e)


def pick_icons(stickers):
    """Maps each chat type to a custom emoji id."""
    ids = {}
    for s in stickers:
        ids.setdefault(s.get("emoji", "").removesuffix("\ufe0f"), s["custom_emoji_id"])
    icons = {}
    for kind, emojis in ICONS.items():
        match = next((e for e in emojis if e in ids), None)
        if match is None:
            print(f"WARN no allowed icon for {kind}, using the first allowed one", flush=True)
        icons[kind] = ids[match] if match else stickers[0]["custom_emoji_id"]
    return icons


def main():
    token = read_token()
    pairs = read_pairs()
    stickers, err = call(token, "getForumTopicIconStickers", {})
    if not stickers:
        raise SystemExit(f"could not fetch topic icon stickers: {err}")
    icons = pick_icons(stickers)

    done = skipped = failed = 0
    t0 = time.time()
    print(f"--- {len(pairs)} topics ---", flush=True)
    for i, (wa_chat, tg_chat, tg_thread) in enumerate(pairs, 1):
        _, err = call(token, "editForumTopic", {
            "chat_id": tg_chat,
            "message_thread_id": tg_thread,
            "icon_custom_emoji_id": icons[chat_type(wa_chat)],
        })
        if err is None:
            done += 1
        elif any(b in err.lower() for b in BENIGN):
            skipped += 1
        else:
            failed += 1
            print(f"FAIL {tg_chat}/{tg_thread}: {err}", flush=True)
        if i % 25 == 0:
            print(f"[{i}/{len(pairs)}] ok={done} skip={skipped} fail={failed}", flush=True)
        time.sleep(1.0)

    print(f"DONE ok={done} skip={skipped} fail={failed} elapsed={time.time()-t0:.0f}s", flush=True)


if __name__ == "__main__":
    main()
