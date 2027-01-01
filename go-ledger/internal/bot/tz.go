package bot

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/dayou0168/telegram-ledger-bot/go-ledger/internal/telegram"
)

func tzGroupBinding(text string) (string, bool) {
	fields := strings.Fields(text)
	if len(fields) == 0 || fields[0] != "绑定本群" {
		return "", false
	}
	return trimSingleLine(strings.Join(fields[1:], " "), 64), true
}

// TZ has no invitation event or leaveChat. Only a user who may invite the bot
// can register a chat. Reject other updates before saving identities or making
// the group a broadcast target. An empty update still advances the poll cursor.
func (b *Bot) prepareTZUpdate(ctx context.Context, update telegram.Update, titles map[int64]string) (telegram.Update, error) {
	skip := telegram.Update{UpdateID: update.UpdateID}
	msg := update.Message
	if cb := update.CallbackQuery; cb != nil {
		if cb.From.ID <= 0 || cb.From.IsBot || cb.Message == nil || cb.Message.EphemeralID != 0 {
			return skip, nil
		}
		if cb.Message.Chat.Type == "private" && cb.Message.Chat.ID == cb.From.ID {
			return update, nil
		}
		if cb.Message.Chat.Type == "supergroup" && strings.HasPrefix(cb.Data, "clear:") {
			_, ok, err := b.store.TZGroupTitle(ctx, cb.Message.Chat.ID)
			if err != nil || !ok {
				return skip, err
			}
			return update, nil
		}
		return skip, nil
	}
	if msg == nil || msg.MessageID <= 0 || msg.EphemeralID != 0 || msg.From == nil || msg.From.ID <= 0 || msg.From.IsBot {
		return skip, nil
	}
	if msg.Chat.Type == "private" && msg.Chat.ID == msg.From.ID {
		return update, nil
	}
	if msg.Chat.Type != "supergroup" || msg.Chat.ID >= -1000000000000 {
		return skip, nil
	}
	chatID := msg.Chat.ID
	title, cached := titles[chatID]
	if !cached {
		existing, _, err := b.store.TZGroupTitle(ctx, chatID)
		if err != nil {
			return skip, err
		}
		title = existing
		titles[chatID] = title
	}
	text := strings.TrimSpace(msg.TextOrCaption())
	alias, bind := tzGroupBinding(text)
	if title == "" || bind {
		if !bind && text != "开始" {
			return skip, nil
		}
		ok, err := b.canInvite(ctx, msg.From.ID)
		if err != nil || !ok {
			return skip, err
		}
		if alias != "" {
			title = alias
		}
		if title == "" {
			title = strings.TrimSpace(msg.Chat.Title)
		}
		if title == "" {
			title = fmt.Sprintf("TZ 群 %d", chatID)
		}
		titles[chatID] = title
	}
	msg.Chat.Title = title
	return update, nil
}

func (b *Bot) tzSource(ctx context.Context, chatID, messageID int64) (*telegram.Message, error) {
	raw, err := b.store.TZInboxMessage(ctx, b.telegramInboxStreamKey(), chatID, messageID)
	if err != nil || len(raw) == 0 {
		return nil, err
	}
	var source telegram.Message
	if err := json.Unmarshal(raw, &source); err != nil {
		return nil, err
	}
	if source.Chat.ID != chatID || source.MessageID != messageID || source.EphemeralID != 0 ||
		source.From == nil || source.From.IsBot || source.From.ID <= 0 {
		return nil, nil
	}
	return &source, nil
}

// Only attach a recovered identity to the operation that needs it. Replaying
// the old profile as a newly observed user could resurrect a stale username.
func (b *Bot) resolveTZSubject(ctx context.Context, msg *telegram.Message) (bool, error) {
	reply := msg.ReplyTo
	if !b.cfg.TZServer || reply == nil {
		return true, nil
	}
	if reply.Chat.ID != msg.Chat.ID || reply.MessageID <= 0 || reply.MessageID >= msg.MessageID || reply.EphemeralID != 0 {
		return false, nil
	}
	if reply.From != nil {
		return reply.From.ID > 0 && !reply.From.IsBot, nil
	}
	source, err := b.tzSource(ctx, msg.Chat.ID, reply.MessageID)
	if err != nil || source == nil {
		return false, err
	}
	msg.ReplyTo = source
	return true, nil
}

const tzUnknownSubject = "未能核对被回复消息的发送人，本次未执行。请让对方在本群重新发言，再回复新消息操作。"

const tzPrivateHelp = `TZ 群记账
邀请机器人进超级群，由宿主或授权人员发送“开始”。
绑定本群 一组  设置账本中的群名
设置汇率7.1  设置费率3  设置日切6
+710  入款人民币
+100U  入款 U
下发20U  下发 U
+0 或 显示账单  查看账单
回复原记账消息或回执发送“撤销”
回复群成员近期发言发送“添加操作员”
停止  暂停记账

私聊发送“我的ID”查询 TZ 用户编号。广播支持纯文字、图片和文件。群禁言请在 TZ 客户端操作。`
