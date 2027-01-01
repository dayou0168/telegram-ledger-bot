package bot

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/dayou0168/telegram-ledger-bot/go-ledger/internal/config"
	"github.com/dayou0168/telegram-ledger-bot/go-ledger/internal/storage"
	"github.com/dayou0168/telegram-ledger-bot/go-ledger/internal/telegram"
)

func TestTZBillButtonURL(t *testing.T) {
	b := &Bot{cfg: config.Config{TZServer: true}}
	for _, base := range []string{"", "http://bill.example.org", "bill.example.org", "https://", "https://a:b@bill.example.org", "https://bill.example.org/?bad=1", "https://bill.example.org/#x", "https://bill.example.org/" + strings.Repeat("a", 500)} {
		b.cfg.PublicBillBaseURL = base
		if got := b.publicBillURL(-1001, "2027-01-01"); got != "" {
			t.Errorf("invalid button retained: %q", got)
		}
	}
	b.cfg.PublicBillBaseURL = "https://bill.example.org"
	if got := b.publicBillURL(-1001, "2027-01-01"); got != "https://bill.example.org/b/-1001/20270101" {
		t.Fatal(got)
	}
	b.cfg.TZServer = false
	b.cfg.PublicBillBaseURL = "http://bill.example.org"
	if got := b.publicBillURL(-1001, "2027-01-01"); got != "http://bill.example.org/b/-1001/20270101" {
		t.Fatal(got)
	}
}

func TestTZBillButtonRejection(t *testing.T) {
	for _, tc := range []struct {
		name, kind, reason     string
		tz, button, failSecond bool
		want                   int32
	}{
		{"bill", "ledger_bill", "BUTTON_URL_INVALID", true, true, false, 2},
		{"retryFails", "ledger_bill", "BUTTON_URL_INVALID", true, true, true, 2},
		{"noButton", "ledger_bill", "BUTTON_URL_INVALID", true, false, false, 1},
		{"otherError", "ledger_bill", "CHAT_ID_INVALID", true, true, false, 1},
		{"otherMessage", "admin_entry", "BUTTON_URL_INVALID", true, true, false, 1},
		{"telegram", "ledger_bill", "BUTTON_URL_INVALID", false, true, false, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var calls atomic.Int32
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				n := calls.Add(1)
				var payload map[string]any
				if err := json.NewDecoder(r.Body).Decode(&payload); err != nil {
					t.Error(err)
				}
				if payload["chat_id"] != float64(-1001) || payload["text"] != "<b>余额：0U</b>" || payload["parse_mode"] != "HTML" || payload["disable_web_page_preview"] != true {
					t.Error("bill content changed")
				}
				if _, present := payload["reply_markup"]; present != (n == 1 && tc.button) {
					t.Errorf("button on call %d: %v", n, present)
				}
				if n == 1 || tc.failSecond {
					w.WriteHeader(400)
					fmt.Fprintf(w, `{"ok":false,"error_code":400,"description":%q}`, tc.reason)
					return
				}
				fmt.Fprint(w, `{"ok":true,"result":{"message_id":91,"chat":{"id":-1001,"type":"supergroup"}}}`)
			}))
			defer srv.Close()
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			client := telegram.NewClient(srv.URL, "101:test", time.Second)
			if tc.tz {
				var err error
				client, err = telegram.NewTZClient(srv.URL, "101:test", time.Second)
				if err != nil {
					t.Fatal(err)
				}
			}
			b := &Bot{cfg: config.Config{TZServer: tc.tz}, sendGateway: newTelegramSendGateway(client, nil, 3, 8)}
			b.sendGateway.Start(ctx)
			item := storage.NotificationOutbox{Kind: tc.kind, ChatID: -1001, ParseMode: "HTML", DisablePreview: true}
			if tc.button {
				item.ReplyMarkupJSON = `{"inline_keyboard":[[{"text":"完整账单","url":"https://bill.example.org/"}]]}`
			}
			opts := notificationOptions(item)
			msg, err, _ := b.sendOutboxPayload(ctx, sendPriorityHigh, item, "<b>余额：0U</b>", opts)
			if calls.Load() != tc.want {
				t.Fatalf("calls=%d err=%v", calls.Load(), err)
			}
			if tc.button && opts["reply_markup"] == nil {
				t.Error("caller options mutated")
			}
			if tc.want == 2 && !tc.failSecond {
				if err != nil || msg.MessageID != 91 {
					t.Fatalf("message=%v err=%v", msg, err)
				}
			} else if err == nil {
				t.Fatal("lost original failure")
			}
		})
	}
}
