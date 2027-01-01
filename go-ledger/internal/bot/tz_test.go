package bot

import (
	"context"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/dayou0168/telegram-ledger-bot/go-ledger/internal/config"
	"github.com/dayou0168/telegram-ledger-bot/go-ledger/internal/storage"
	"github.com/dayou0168/telegram-ledger-bot/go-ledger/internal/telegram"
)

func TestTZReplyScopeAndStream(t *testing.T) {
	b := &Bot{cfg: config.Config{TZServer: true, TelegramBotToken: "123:test-one"}}
	first := b.telegramInboxStreamKey()
	b.cfg.TelegramBotToken = "123:test-two"
	if first != b.telegramInboxStreamKey() || first != "tz:bot:123" {
		t.Fatal("rotation changed TZ stream")
	}
	for _, reply := range []telegram.Message{
		{MessageID: 4, Chat: telegram.Chat{ID: -2}},
		{MessageID: 5, Chat: telegram.Chat{ID: -1}},
		{MessageID: 3, Chat: telegram.Chat{ID: -1}, From: &telegram.User{ID: 23, IsBot: true}},
		{MessageID: 3, Chat: telegram.Chat{ID: -1}, EphemeralID: 9},
	} {
		msg := telegram.Message{MessageID: 5, Chat: telegram.Chat{ID: -1}, ReplyTo: &reply}
		if ok, err := b.resolveTZSubject(context.Background(), &msg); err != nil || ok {
			t.Fatalf("unsafe subject accepted: %+v", reply)
		}
	}
	b.cfg.TZServer = false
	if b.telegramInboxStreamKey() == first {
		t.Fatal("platform stream collision")
	}
}

func TestTZFiltersUntrustedUpdates(t *testing.T) {
	b := &Bot{}
	for _, u := range []telegram.Update{
		{Message: &telegram.Message{MessageID: 1, Chat: telegram.Chat{Type: "private", ID: 10}, From: &telegram.User{ID: 9}}},
		{Message: &telegram.Message{MessageID: 1, Chat: telegram.Chat{Type: "private", ID: 10}, From: &telegram.User{ID: 10, IsBot: true}}},
		{Message: &telegram.Message{MessageID: 1, EphemeralID: 17, Chat: telegram.Chat{Type: "private", ID: 10}, From: &telegram.User{ID: 10}}},
		{CallbackQuery: &telegram.CallbackQuery{From: telegram.User{ID: 10}, Message: &telegram.Message{Chat: telegram.Chat{Type: "private", ID: 9}}}},
	} {
		u.UpdateID = 42
		got, err := b.prepareTZUpdate(context.Background(), u, map[int64]string{})
		if err != nil || got.UpdateID != 42 || got.Message != nil || got.CallbackQuery != nil {
			t.Fatalf("invalid update not dropped %+v %v", got, err)
		}
	}
}

// Use a separate, disposable database, never the deployed bot database.
func TestTZLedgerWithPostgres(t *testing.T) {
	dsn := os.Getenv("TEST_TZ_DATABASE_URL")
	if dsn == "" {
		t.Skip("TEST_TZ_DATABASE_URL is not set")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()
	store, err := storage.OpenTZ(ctx, dsn, 1001)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	cfg := telegramInboxIntegrationConfig("1001:local-test")
	cfg.HostUserID = 2001
	cfg.TZServer = true
	cfg.LedgerSummaryWriteMode = "shadow"
	cfg.LedgerSummaryReadMode = "safe"
	b := New(cfg, store, nil, nil, nil)
	base := time.Now().UnixNano()
	owner := base%1000000000 + 10000
	for i, command := range []string{"地址监听", "添加监听地址 TJRabPrwbZy45sbavfcjinPJC18kjpRTv8", "取消监听 TJRabPrwbZy45sbavfcjinPJC18kjpRTv8"} {
		now := time.Now()
		msg := telegram.Message{MessageID: int64(i + 1), Date: now.Unix(), Chat: telegram.Chat{ID: owner, Type: "private"}, From: &telegram.User{ID: owner}, Text: command}
		if err := b.handlePrivateMessage(ctx, msg, storage.User{ID: owner}, command, now, now); err != nil {
			t.Fatal(err)
		}
		if targets, err := store.ListWatchTargetsForOwner(ctx, owner); err != nil || len(targets) != 0 {
			t.Fatalf("watch command %q created targets: %v %v", command, targets, err)
		}
	}
	group := -1000000000001 - base%1000000000
	actor, member := int64(2001), int64(2002)
	var seq int64
	event := func(chat, id, user int64, text string, reply int64) telegram.Update {
		seq++
		m := &telegram.Message{MessageID: id, Date: time.Now().Unix(), Chat: telegram.Chat{ID: chat, Type: "supergroup"},
			From: &telegram.User{ID: user, FirstName: formatID(user)}, Text: text}
		if reply > 0 {
			m.ReplyTo = &telegram.Message{MessageID: reply, Chat: m.Chat}
		}
		return telegram.Update{UpdateID: base + seq, Message: m}
	}
	untrusted := event(group, 1, member, "开始", 0)
	if _, err := b.persistTelegramUpdateBatch(ctx, []telegram.Update{untrusted}); err != nil {
		t.Fatal(err)
	}
	if _, found, err := store.TZGroupTitle(ctx, group); err != nil || found {
		t.Fatalf("unsolicited chat registered: %v %v", found, err)
	}
	events := []telegram.Update{
		event(group, 2, actor, "绑定本群 测试群", 0),
		event(group, 3, actor, "开始", 0),
		event(group, 4, actor, "设置汇率7.1", 0),
		event(group, 5, member, "原消息", 0),
		event(group-1, 2, actor, "绑定本群 另一群", 0),
		event(group-1, 5, 3003, "same message ID", 0),
		event(group, 6, actor, "+710", 5),
		event(group, 7, actor, "下发20U", 0),
		event(group, 8, actor, "+888", 1),
		event(group, 9, member, "+999", 0),
		event(group, 10, actor, "+0", 0),
	}
	offset, err := b.persistTelegramUpdateBatch(ctx, events)
	if err != nil || offset != base+seq+1 {
		t.Fatalf("first poll: %d %v", offset, err)
	}
	stats, err := store.TelegramInboxStats(ctx, b.telegramInboxStreamKey(), time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if next, err := b.persistTelegramUpdateBatch(ctx, events); err != nil || next != offset {
		t.Fatalf("second poll: %d %v", next, err)
	}
	again, err := store.TelegramInboxStats(ctx, b.telegramInboxStreamKey(), time.Now())
	if err != nil || again.Pending != stats.Pending {
		t.Fatalf("replay added work: %v %v %v", stats, again, err)
	}
	for _, u := range events {
		if err := b.executeUpdate(ctx, u); err != nil {
			t.Fatalf("handle %q: %v", u.Message.Text, err)
		}
	}
	if title, ok, err := store.TZGroupTitle(ctx, group); err != nil || !ok || title != "测试群" {
		t.Fatalf("group %q %v %v", title, ok, err)
	}
	record, ok, err := store.FindRecordByMessage(ctx, group, 6)
	if err != nil || !ok || record.SubjectUserID != member || record.ActorUserID != actor {
		t.Fatalf("wrong ledger subject %+v %v", record, err)
	}
	for _, id := range []int64{8, 9} {
		if _, found, err := store.FindRecordByMessage(ctx, group, id); err != nil || found {
			t.Fatalf("unsafe entry %d: %v", id, err)
		}
	}
	text, _, err := b.renderBillMessageForTime(ctx, group, time.Now().In(b.loc), "")
	if err != nil || strings.Contains(text, "t.me/") || !strings.Contains(text, "余额：80U") {
		t.Fatalf("TZ bill %q %v", text, err)
	}
	for _, u := range []telegram.Update{event(group, 11, actor, "添加操作员", 5), event(group, 12, actor, "撤销", 6)} {
		if _, err := b.persistTelegramUpdateBatch(ctx, []telegram.Update{u}); err != nil {
			t.Fatal(err)
		}
		if err := b.executeUpdate(ctx, u); err != nil {
			t.Fatal(err)
		}
	}
	if ok, err := store.IsOperator(ctx, group, member); err != nil || !ok {
		t.Fatalf("operator %v %v", ok, err)
	}
	if _, found, err := store.FindRecordByMessage(ctx, group, 6); err != nil || found {
		t.Fatalf("undo failed: %v", err)
	}
}

func TestTZMenuWithoutAddressWatch(t *testing.T) {
	cfg := telegramInboxIntegrationConfig("1001:local-test")
	cfg.TZServer = true
	cfg.ChainWatcherURL, cfg.ChainWatcherBotID, cfg.ChainWatcherSecret = "https://watch.example.com", "old", "secret"
	b := New(cfg, nil, nil, nil, nil)
	if cfg.ChainWatcherEnabled() || b.watcher != nil || b.fallbackTron != nil || b.watcherFallback != nil {
		t.Fatal("TZ initialized watcher components")
	}
	var buttons []string
	for _, row := range b.privateMenuKeyboard().Keyboard {
		for _, button := range row {
			buttons = append(buttons, button.Text)
		}
	}
	if strings.Join(buttons, "/") != "✍开始记账/📃详细说明/📡群发广播/🔎查询UID/⚙后台管理" {
		t.Fatalf("unexpected TZ menu %v", buttons)
	}
}
