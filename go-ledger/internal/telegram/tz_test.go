package telegram

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"
)

type tzTransport func(*http.Request) (*http.Response, error)

func (rt tzTransport) RoundTrip(req *http.Request) (*http.Response, error) { return rt(req) }

func tzJSON(raw string) *http.Response {
	return &http.Response{StatusCode: 200, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(raw))}
}

func TestTZRequiresLocalForwardOrHTTPS(t *testing.T) {
	for _, endpoint := range []string{"", "https://api.telegram.org", "https://API.TELEGRAM.ORG.", "http://tz.example.test", "http://127.0.0.1:8081/bot", "https://example.test/?token=x", "https://user@example.test"} {
		if _, err := NewTZClient(endpoint, "101:testing", time.Second); err == nil {
			t.Errorf("accepted %s", endpoint)
		}
	}
	if _, err := NewTZClient("https://tz.example.test", "101:bad/path", time.Second); err == nil {
		t.Fatal("invalid token")
	}
}

func TestTZPreflightAndPoll(t *testing.T) {
	c, err := NewTZClient("http://127.0.0.1:18081/", "101:test-secret", time.Second)
	if err != nil {
		t.Fatal(err)
	}
	webhook := false
	polls := 0
	c.http.Transport = tzTransport(func(r *http.Request) (*http.Response, error) {
		if r.Method != "GET" || r.URL.Host != "127.0.0.1:18081" {
			t.Fatalf("wrong request %s %s", r.Method, r.URL.Host)
		}
		switch r.URL.Path {
		case "/bot101:test-secret/getMe":
			return tzJSON(`{"ok":true,"result":{"id":101,"is_bot":true,"username":"tzbot"}}`), nil
		case "/bot101:test-secret/getWebhookInfo":
			if webhook {
				return tzJSON(`{"ok":true,"result":{"url":"https://example.test"}}`), nil
			}
			return tzJSON(`{"ok":true,"result":{"url":""}}`), nil
		case "/bot101:test-secret/getUpdates":
			polls++
			q := r.URL.Query()
			if q.Get("offset") != "51" || q.Get("timeout") != "30" || q.Get("allowed_updates") != `["message","callback_query"]` {
				t.Errorf("query: %v", q)
			}
			return tzJSON(`{"ok":true,"result":[{"update_id":52,"message":{"message_id":13,"chat":{"id":-1000000000044,"type":"supergroup"},"from":{"id":8,"first_name":"甲"},"text":"+710","reply_to_message":{"message_id":11,"date":0,"chat":{"id":-1000000000044,"type":"supergroup"}}}},{"update_id":53,"callback_query":{"id":"235","from":{"id":8},"data":"clear:cancel"}}]}`), nil
		default:
			t.Fatal("unexpected API call")
			return nil, nil
		}
	})
	ctx := context.Background()
	if _, err = c.CheckTZ(ctx, "@TZbot"); err != nil {
		t.Fatal(err)
	}
	if _, err = c.CheckTZ(ctx, "different_bot"); err == nil {
		t.Fatal("mismatched bot username")
	}
	webhook = true
	if _, err = c.CheckTZ(ctx, "tzbot"); err == nil || polls != 0 {
		t.Fatal("preflight must not poll or remove a webhook")
	}
	webhook = false
	updates, err := c.GetUpdates(ctx, 51, 30*time.Second)
	if err != nil || len(updates) != 2 || updates[0].Message.ReplyTo.MessageID != 11 || updates[0].Message.ReplyTo.From != nil || updates[1].CallbackQuery.Data != "clear:cancel" || polls != 1 {
		t.Fatalf("updates %+v %v", updates, err)
	}
}

func TestTZDoesNotRedirectOrLogToken(t *testing.T) {
	c, err := NewTZClient("https://api.example.test", "11:test-secret", time.Second)
	if err != nil {
		t.Fatal(err)
	}
	calls := 0
	c.http.Transport = tzTransport(func(r *http.Request) (*http.Response, error) {
		calls++
		if calls == 1 {
			res := tzJSON("redirect")
			res.StatusCode = 302
			res.Header.Set("Location", "https://example.test/redirected")
			return res, nil
		}
		return nil, errors.New("unreachable " + r.URL.String())
	})
	if _, err = c.CheckTZ(context.Background(), ""); err == nil || calls != 1 {
		t.Fatal("followed a redirect")
	}
	_, err = c.SendMessage(context.Background(), 12, "test", nil)
	if err == nil || strings.Contains(err.Error(), "test-secret") {
		t.Fatalf("unsafe connection error: %v", err)
	}
	_, err = c.SendPhotoBytes(context.Background(), 12, "x.png", []byte("x"), "", nil)
	if err == nil || strings.Contains(err.Error(), "test-secret") {
		t.Fatalf("unsafe upload error: %v", err)
	}
}

func TestTZCopyUsesLiveBotAPIMethods(t *testing.T) {
	c, err := NewTZClient("https://api.example.test", "11:test", time.Second)
	if err != nil {
		t.Fatal(err)
	}
	const group = int64(-1000000000034)
	original := Message{MessageID: 17, Chat: Chat{ID: 18, Type: "private"}, From: &User{ID: 18}}
	for _, tc := range []struct{ endpoint, key, value string }{
		{"sendMessage", "text", "<b>原文</b>"},
		{"sendPhoto", "photo", "cGhvdG86MTE6eA"},
		{"sendDocument", "document", "ZG9jOjEy"},
	} {
		source := original
		switch tc.key {
		case "text":
			source.Text = tc.value
		case "photo":
			source.Photo = []Photo{{FileID: "preview"}, {FileID: tc.value}}
			source.Caption = "说明"
		case "document":
			source.Document = &Document{FileID: tc.value}
			source.Caption = "说明"
		}
		c.http.Transport = tzTransport(func(r *http.Request) (*http.Response, error) {
			if r.Method != "POST" || r.URL.Path != "/bot11:test/"+tc.endpoint {
				t.Fatalf("wrong endpoint for %s", tc.key)
			}
			var payload map[string]any
			if err := json.NewDecoder(r.Body).Decode(&payload); err != nil {
				t.Fatal(err)
			}
			if payload[tc.key] != tc.value || payload["chat_id"] != float64(group) || payload["reply_to_message_id"] != float64(42) || payload["parse_mode"] != nil {
				t.Fatalf("payload %v", payload)
			}
			if tc.key != "text" && payload["caption"] != "说明" {
				t.Fatal("missing caption")
			}
			return tzJSON(`{"ok":true,"result":{"message_id":203}}`), nil
		})
		msg, err := c.SendTZCopy(context.Background(), group, source, map[string]any{"reply_to_message_id": 42})
		if err != nil || msg.MessageID != 203 {
			t.Fatalf("%+v %v", msg, err)
		}
	}
	if _, err := c.SendTZCopy(context.Background(), group, original, nil); err == nil {
		t.Fatal("empty source accepted")
	}
}
