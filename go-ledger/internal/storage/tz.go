package storage

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"

	"github.com/jackc/pgx/v5"
)

// OpenTZ refuses an existing unmarked database before any ledger migrations
// or startup repairs. Rotating the token of the same bot keeps its ledger.
func OpenTZ(ctx context.Context, dsn string, botID int64) (*Store, error) {
	if botID <= 0 {
		return nil, errors.New("invalid TZ bot ID")
	}
	s, err := open(ctx, dsn, false)
	if err != nil {
		return nil, err
	}
	if err = s.bindTZDatabase(ctx, botID); err == nil {
		err = s.migrate(ctx)
	}
	if err == nil {
		_, err = s.pool.Exec(ctx, `CREATE INDEX IF NOT EXISTS idx_tz_message_source
			ON telegram_update_inbox (stream_key, (payload #>> '{update,message,chat,id}'),
				(payload #>> '{update,message,message_id}'), update_id DESC)`)
	}
	if err != nil {
		s.Close()
		return nil, fmt.Errorf("prepare TZ ledger: %w", err)
	}
	return s, nil
}

func (s *Store) bindTZDatabase(ctx context.Context, botID int64) error {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer rollback(ctx, tx)
	if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext(current_database()), $1)`, int32(0x545a4442)); err != nil {
		return err
	}
	var marked, occupied bool
	if err := tx.QueryRow(ctx, `SELECT to_regclass('tz_ledger_instance') IS NOT NULL,
		EXISTS (SELECT 1 FROM pg_tables WHERE schemaname = current_schema())`).Scan(&marked, &occupied); err != nil {
		return err
	}
	if !marked {
		if occupied {
			return errors.New("use a separate empty database for TZ, refusing to modify existing tables")
		}
		if _, err := tx.Exec(ctx, `CREATE TABLE tz_ledger_instance (
			singleton BOOLEAN PRIMARY KEY DEFAULT TRUE CHECK(singleton), bot_id BIGINT NOT NULL CHECK(bot_id>0))`); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `INSERT INTO tz_ledger_instance(bot_id) VALUES($1)`, botID); err != nil {
			return err
		}
	} else {
		var bound int64
		if err := tx.QueryRow(ctx, `SELECT bot_id FROM tz_ledger_instance WHERE singleton`).Scan(&bound); err != nil {
			return err
		}
		if bound != botID {
			return errors.New("this TZ database belongs to another bot")
		}
	}
	return tx.Commit(ctx)
}

// TZGroupTitle distinguishes registered groups from unsolicited invitations.
// The TZ gateway does not expose my_chat_member or the current group title.
func (s *Store) TZGroupTitle(ctx context.Context, chatID int64) (string, bool, error) {
	var title string
	err := s.pool.QueryRow(ctx, `SELECT title FROM groups WHERE chat_id=$1`, chatID).Scan(&title)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", false, nil
	}
	return title, err == nil, err
}

// TZInboxMessage reuses the durable, expiring inbox. Never resolve by message
// ID alone: different groups can have exactly the same local message numbers.
func (s *Store) TZInboxMessage(ctx context.Context, stream string, chatID, messageID int64) (json.RawMessage, error) {
	var raw json.RawMessage
	err := s.pool.QueryRow(ctx, `SELECT payload #> '{update,message}' FROM telegram_update_inbox
		WHERE stream_key=$1 AND payload #>> '{update,message,chat,id}'=$2
		AND payload #>> '{update,message,message_id}'=$3 ORDER BY update_id DESC LIMIT 1`,
		stream, strconv.FormatInt(chatID, 10), strconv.FormatInt(messageID, 10)).Scan(&raw)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	return raw, err
}
