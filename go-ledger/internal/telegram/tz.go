package telegram

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"
)

var tzTokenPattern = regexp.MustCompile(`^[1-9][0-9]*:[A-Za-z0-9_-]+$`)

// NewTZClient accepts an SSH loopback forward or an HTTPS gateway. Never
// redirect a request carrying the bot token, including multipart uploads.
func NewTZClient(baseURL, token string, timeout time.Duration) (*Client, error) {
	baseURL = strings.TrimRight(strings.TrimSpace(baseURL), "/")
	u, err := url.Parse(baseURL)
	if err != nil || u.Hostname() == "" || u.User != nil || u.RawQuery != "" || u.ForceQuery ||
		u.Fragment != "" || u.Path != "" || strings.Contains(baseURL, "#") {
		return nil, errors.New("TELEGRAM_API_BASE must be the TZ Bot API origin, without /bot, a token or a method")
	}
	host := strings.TrimSuffix(strings.ToLower(u.Hostname()), ".")
	if host == "telegram.org" || strings.HasSuffix(host, ".telegram.org") {
		return nil, errors.New("tz-server cannot use the public Telegram API")
	}
	if u.Scheme != "https" && !(u.Scheme == "http" && (host == "localhost" || net.ParseIP(host).IsLoopback())) {
		return nil, errors.New("use HTTPS or forward the TZ Bot API to http://127.0.0.1 via SSH")
	}
	if !tzTokenPattern.MatchString(token) {
		return nil, errors.New("invalid TZ BotFather token format")
	}
	c := NewClient(baseURL, token, timeout)
	c.tz = true
	c.http.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	return c, nil
}

// CheckTZ is read-only. It deliberately never polls the queue or deletes a webhook.
func (c *Client) CheckTZ(ctx context.Context, username string) (User, error) {
	var me User
	if !c.tz {
		return me, errors.New("not a TZ client")
	}
	if err := c.call(ctx, http.MethodGet, "getMe", nil, nil, &me); err != nil {
		return User{}, fmt.Errorf("getMe: %w", err)
	}
	id, _, _ := strings.Cut(c.token, ":")
	if !me.IsBot || me.ID <= 0 || strconv.FormatInt(me.ID, 10) != id ||
		(username != "" && !strings.EqualFold(me.Username, strings.TrimPrefix(username, "@"))) {
		return User{}, errors.New("getMe returned a different bot, verify the TZ token and username")
	}
	var info struct {
		URL *string `json:"url"`
	}
	if err := c.call(ctx, http.MethodGet, "getWebhookInfo", nil, nil, &info); err != nil {
		return User{}, fmt.Errorf("getWebhookInfo: %w", err)
	}
	if info.URL == nil || *info.URL != "" {
		return User{}, errors.New("long polling requires an inactive webhook, check this TZ bot's settings")
	}
	return me, nil
}

// http.Client includes the request URL (and therefore the bot token) in
// transport errors. Do not pass those URLs to the log or retry queues.
func (c *Client) do(req *http.Request) (*http.Response, error) {
	resp, err := c.http.Do(req)
	if !c.tz || err == nil {
		return resp, err
	}
	var ue *url.Error
	if errors.As(err, &ue) {
		err = ue.Err
	}
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return nil, err
	}
	return nil, fmt.Errorf("TZ Bot API connection failed: %s", c.redact(err.Error()))
}

func (c *Client) redact(s string) string {
	if !c.tz || c.token == "" {
		return s
	}
	return strings.ReplaceAll(s, c.token, "[redacted]")
}

// TZ 1.0.8 has no copyMessage. Use only the original private incoming message,
// after the existing broadcast/quick-reply permission checks.
func (c *Client) SendTZCopy(ctx context.Context, target int64, source Message, opts map[string]any) (Message, error) {
	if !c.tz || source.Chat.Type != "private" || source.From == nil || source.From.IsBot ||
		source.From.ID <= 0 || source.From.ID != source.Chat.ID || source.MessageID <= 0 {
		return Message{}, &Error{Endpoint: "copyMessage", ErrorCode: 400, Description: "invalid TZ source"}
	}
	if n := len(source.Photo); n > 0 && source.Photo[n-1].FileID != "" {
		return c.SendPhoto(ctx, target, source.Photo[n-1].FileID, source.Caption, opts)
	}
	if source.Document != nil && source.Document.FileID != "" {
		payload := map[string]any{"chat_id": target, "document": source.Document.FileID, "caption": source.Caption}
		for k, v := range opts {
			payload[k] = v
		}
		var msg Message
		err := c.call(ctx, http.MethodPost, "sendDocument", nil, payload, &msg)
		return msg, err
	}
	if source.Text != "" && source.Document == nil && len(source.Photo) == 0 {
		return c.SendMessage(ctx, target, source.Text, opts)
	}
	return Message{}, &Error{Endpoint: "copyMessage", ErrorCode: 400, Description: "TZ supports text, photo and document copies only"}
}
