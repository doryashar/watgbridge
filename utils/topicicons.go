package utils

import (
	"fmt"
	"strings"
	"sync"

	"watgbridge/state"

	"github.com/PaulSonOfLars/gotgbot/v2"
	waTypes "go.mau.fi/whatsmeow/types"
	"go.uber.org/zap"
)

// Topic icon emojis by WhatsApp chat type, in order of preference. Telegram
// only accepts emojis from getForumTopicIconStickers, which currently has none
// of 👤, 👥 and 📢, so each one is followed by its closest allowed equivalent.
// Keep in sync with backfill_topic_icons.py.
var (
	topicIconsPrivate   = []string{"👤", "🗣"}
	topicIconsGroup     = []string{"👥", "👨‍👩‍👧‍👦"}
	topicIconsBroadcast = []string{"📢", "📣"}
)

var (
	topicIconStickersMutex sync.Mutex
	topicIconStickers      []gotgbot.Sticker
)

// tgGetTopicIconStickers returns the custom emojis allowed as topic icons.
// They are fetched once; a failed fetch is not cached, so it is retried when
// the next topic is created.
func tgGetTopicIconStickers(tgBot *gotgbot.Bot) ([]gotgbot.Sticker, error) {
	topicIconStickersMutex.Lock()
	defer topicIconStickersMutex.Unlock()

	if len(topicIconStickers) > 0 {
		return topicIconStickers, nil
	}

	stickers, err := tgBot.GetForumTopicIconStickers(nil)
	if err != nil {
		return nil, err
	}
	if len(stickers) == 0 {
		return nil, fmt.Errorf("telegram returned no topic icon stickers")
	}
	topicIconStickers = stickers
	return topicIconStickers, nil
}

// TgApplyTopicIcon sets the icon of a private or group chat's topic.
func TgApplyTopicIcon(tgBot *gotgbot.Bot, chatId, threadId int64, isGroup bool) error {
	if isGroup {
		return tgApplyTopicIconEmoji(tgBot, chatId, threadId, topicIconsGroup)
	}
	return tgApplyTopicIconEmoji(tgBot, chatId, threadId, topicIconsPrivate)
}

// tgApplyTopicIconByWaChatId sets the topic icon matching the type of the
// WhatsApp chat. Statuses, broadcast lists and channels count as broadcasts.
func tgApplyTopicIconByWaChatId(tgBot *gotgbot.Bot, chatId, threadId int64, waChatId string) error {
	if strings.HasSuffix(waChatId, "@"+waTypes.BroadcastServer) || strings.HasSuffix(waChatId, "@"+waTypes.NewsletterServer) {
		return tgApplyTopicIconEmoji(tgBot, chatId, threadId, topicIconsBroadcast)
	}
	return TgApplyTopicIcon(tgBot, chatId, threadId, strings.HasSuffix(waChatId, "@"+waTypes.GroupServer))
}

func tgApplyTopicIconEmoji(tgBot *gotgbot.Bot, chatId, threadId int64, emojis []string) error {
	cfg := state.State.Config
	if cfg.TopicIcons != nil && !*cfg.TopicIcons {
		return nil
	}

	stickers, err := tgGetTopicIconStickers(tgBot)
	if err != nil {
		return err
	}

	emojiId, found := tgFindTopicIcon(stickers, emojis)
	if !found {
		emojiId = stickers[0].CustomEmojiId
		state.State.Logger.Warn("no matching topic icon is allowed by Telegram, using the first allowed one",
			zap.Strings("wanted", emojis),
			zap.String("used", stickers[0].Emoji),
		)
	}

	_, err = tgBot.EditForumTopic(chatId, threadId, &gotgbot.EditForumTopicOpts{IconCustomEmojiId: &emojiId})
	if err != nil && !TgTopicEditIsNoop(err) {
		return err
	}
	return nil
}

func tgFindTopicIcon(stickers []gotgbot.Sticker, emojis []string) (string, bool) {
	for _, emoji := range emojis {
		for _, sticker := range stickers {
			// Telegram is not consistent about the emoji variation selector.
			if strings.TrimSuffix(sticker.Emoji, "\ufe0f") == emoji {
				return sticker.CustomEmojiId, true
			}
		}
	}
	return "", false
}

// TgTopicEditIsNoop reports whether Telegram rejected the edit only because
// the topic already has that name or icon, which is a successful edit.
func TgTopicEditIsNoop(err error) bool {
	msg := strings.ToLower(err.Error())
	return strings.Contains(msg, "not modified") || strings.Contains(msg, "topic_not_modified")
}
