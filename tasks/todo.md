# `/chat` command and topic icons

- [x] `topic_icons` config flag (on by default)
- [x] Icon helper (`utils/topicicons.go`), applied when a topic is created
- [x] `/chat <number>` command
- [x] `backfill_topic_icons.py` for existing topics
- [x] Tests in `tests/`, docs in `README.md`, `commands.md`, `sample_config.yaml`
- [x] `docker build -t watgbridge:reactions .`
- [ ] Deploy, then run the backfill once

## Review

- Telegram's allowed icon set has none of 👤 👥 📢 (checked 2026-12-23), so
  🗣 👨‍👩‍👧‍👦 📣 are used until it does.
- Go tests need the build image: `docker build --target build -t watgbridge:test .`,
  then `docker run --rm watgbridge:test go test ./...`. That image contains
  `config.yaml` and the databases, so remove it afterwards and never push it.
- Backfill tests: `python3 -m unittest discover tests`.
