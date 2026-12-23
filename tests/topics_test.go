package tests

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"watgbridge/database"
	"watgbridge/state"
	"watgbridge/telegram"
	"watgbridge/utils"

	"github.com/PaulSonOfLars/gotgbot/v2"
	"github.com/PaulSonOfLars/gotgbot/v2/ext"
	"go.mau.fi/whatsmeow"
	"go.mau.fi/whatsmeow/store"
	waTypes "go.mau.fi/whatsmeow/types"
	"go.uber.org/zap"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

const (
	ownerID      = int64(42)
	targetChatID = int64(-100123)
	newThreadID  = int64(777)
)

type tgCall struct {
	method string
	params map[string]any
}

// fakeTelegram records Bot API calls. Its icon set mirrors the real one, which
// has none of 👤, 👥 and 📢; it also lacks 📣, to reach the last fallback.
type fakeTelegram struct {
	calls   []tgCall
	editErr error
}

func (f *fakeTelegram) RequestWithContext(_ context.Context, _ string, method string, params map[string]any, _ *gotgbot.RequestOpts) (json.RawMessage, error) {
	f.calls = append(f.calls, tgCall{method, params})
	switch method {
	case "getForumTopicIconStickers":
		return json.RawMessage(`[
			{"emoji":"📰","custom_emoji_id":"first"},
			{"emoji":"🗣️","custom_emoji_id":"person"},
			{"emoji":"👨‍👩‍👧‍👦","custom_emoji_id":"group"}]`), nil
	case "createForumTopic":
		return json.RawMessage(`{"message_thread_id":777}`), nil
	case "editForumTopic":
		return json.RawMessage(`true`), f.editErr
	case "sendMessage":
		return json.RawMessage(`{"message_id":1}`), nil
	}
	return nil, errors.New("unexpected method " + method)
}

func (f *fakeTelegram) GetAPIURL(*gotgbot.RequestOpts) string               { return "" }
func (f *fakeTelegram) FileURL(string, string, *gotgbot.RequestOpts) string { return "" }

func (f *fakeTelegram) named(method string) (found []tgCall) {
	for _, call := range f.calls {
		if call.method == method {
			found = append(found, call)
		}
	}
	return found
}

func setup(t *testing.T) (*fakeTelegram, *gotgbot.Bot) {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	// Every connection to :memory: is a separate database.
	sqlDB, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	sqlDB.SetMaxOpenConns(1)
	t.Cleanup(func() { sqlDB.Close() })

	fake := &fakeTelegram{}
	bot := &gotgbot.Bot{Token: "test", BotClient: fake}
	self := waTypes.NewJID("15550000000", waTypes.DefaultUserServer)

	state.State.Database = db
	state.State.Logger = zap.NewNop()
	state.State.TelegramBot = bot
	state.State.Config = &state.Config{}
	state.State.Config.Telegram.OwnerID = ownerID
	state.State.Config.Telegram.TargetChatID = targetChatID
	// Not connected, so any attempt to send to WhatsApp would fail the test.
	state.State.WhatsAppClient = whatsmeow.NewClient(&store.Device{ID: &self, Contacts: &store.NoopStore{}}, nil)
	if err := database.AutoMigrate(); err != nil {
		t.Fatal(err)
	}
	return fake, bot
}

func runChat(t *testing.T, bot *gotgbot.Bot, userID int64, text string) {
	t.Helper()
	c := ext.NewContext(bot, &gotgbot.Update{Message: &gotgbot.Message{
		MessageId: 5,
		Text:      text,
		From:      &gotgbot.User{Id: userID},
		Chat:      gotgbot.Chat{Id: targetChatID, Type: "supergroup"},
	}}, nil)
	if err := telegram.ChatCommandHandler(bot, c); err != nil {
		t.Fatal(err)
	}
}

func iconOf(t *testing.T, call tgCall) string {
	t.Helper()
	icon, ok := call.params["icon_custom_emoji_id"].(*string)
	if !ok {
		t.Fatalf("no icon in %v", call.params)
	}
	return *icon
}

func TestChatCommandOpensLinkedTopic(t *testing.T) {
	fake, bot := setup(t)
	const waChatID = "911234567890@s.whatsapp.net"
	if err := database.ContactNameAddNew("911234567890", waTypes.DefaultUserServer, "", "A <b> C", "", ""); err != nil {
		t.Fatal(err)
	}

	runChat(t, bot, ownerID, "/chat +91 12345-67890")

	created := fake.named("createForumTopic")
	if len(created) != 1 || created[0].params["name"] != "A <b> C" {
		t.Fatalf("createForumTopic calls: %v", created)
	}
	if got, err := database.ChatThreadGetWaFromTg(targetChatID, newThreadID); err != nil || got != waChatID {
		t.Fatalf("topic linked to %q (%v)", got, err)
	}
	if edits := fake.named("editForumTopic"); len(edits) != 1 || iconOf(t, edits[0]) != "person" {
		t.Fatalf("editForumTopic calls: %v", edits)
	}
	sent := fake.named("sendMessage")
	if len(sent) != 1 || sent[0].params["message_thread_id"] != newThreadID {
		t.Fatalf("sendMessage calls: %v", sent)
	}
	text := sent[0].params["text"].(string)
	if !strings.Contains(text, "+911234567890") || !strings.Contains(text, "A &lt;b&gt; C") {
		t.Errorf("confirmation text: %s", text)
	}

	// The same number again must not create a second topic.
	runChat(t, bot, ownerID, "/chat 911234567890")
	if n := len(fake.named("createForumTopic")); n != 1 {
		t.Errorf("created %d topics", n)
	}
	sent = fake.named("sendMessage")
	if text := sent[len(sent)-1].params["text"].(string); !strings.Contains(text, "already exists") || !strings.Contains(text, "777") {
		t.Errorf("duplicate reply: %s", text)
	}
}

func TestChatCommandRejectsShortNumbers(t *testing.T) {
	for _, text := range []string{"/chat", "/chat 123456", "/chat@bot12345678 123", "/chat hello"} {
		fake, bot := setup(t)
		runChat(t, bot, ownerID, text)
		if len(fake.calls) != 1 || !strings.Contains(fake.calls[0].params["text"].(string), "Usage") {
			t.Errorf("%q: calls %v", text, fake.calls)
		}
	}
}

func TestChatCommandIgnoresOthers(t *testing.T) {
	fake, bot := setup(t)
	runChat(t, bot, ownerID+1, "/chat 911234567890")
	if len(fake.calls) != 0 {
		t.Errorf("calls: %v", fake.calls)
	}
}

func TestNewTopicIconByChatType(t *testing.T) {
	for waChatID, want := range map[string]string{
		"911234567890@s.whatsapp.net":   "person",
		"120363028394850000@g.us":       "group",
		"calls":                         "person",
		"status@broadcast":              "first", // nothing suitable in the fake set
		"120363028394850001@newsletter": "first",
	} {
		fake, _ := setup(t)
		for range 2 { // the second call reuses the topic
			if id, err := utils.TgGetOrMakeThreadFromWa_String(waChatID, targetChatID, "x"); err != nil || id != newThreadID {
				t.Fatalf("%s: thread %d, error %v", waChatID, id, err)
			}
		}
		if edits := fake.named("editForumTopic"); len(edits) != 1 || iconOf(t, edits[0]) != want {
			t.Errorf("%s: editForumTopic calls %v, want icon %q", waChatID, edits, want)
		}
	}
}

func TestTopicIconsCanBeDisabled(t *testing.T) {
	fake, _ := setup(t)
	disabled := false
	state.State.Config.TopicIcons = &disabled
	if _, err := utils.TgGetOrMakeThreadFromWa_String("1234567@s.whatsapp.net", targetChatID, "x"); err != nil {
		t.Fatal(err)
	}
	if len(fake.calls) != 1 {
		t.Errorf("calls: %v", fake.calls)
	}
}

func TestTopicIconErrors(t *testing.T) {
	fake, bot := setup(t)

	fake.editErr = errors.New("Bad Request: TOPIC_NOT_MODIFIED")
	if err := utils.TgApplyTopicIcon(bot, targetChatID, newThreadID, true); err != nil {
		t.Errorf("not modified should count as success: %v", err)
	}

	fake.editErr = errors.New("Bad Request: not enough rights")
	if err := utils.TgApplyTopicIcon(bot, targetChatID, newThreadID, true); err == nil {
		t.Error("expected an error")
	}
	// A failed icon must not stop messages from being bridged.
	if id, err := utils.TgGetOrMakeThreadFromWa_String("1234567@s.whatsapp.net", targetChatID, "x"); err != nil || id != newThreadID {
		t.Errorf("thread %d, error %v", id, err)
	}
}
