package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
)

var (
	ErrConversationNotFound = errors.New("conversation not found")
	ErrSkillNotFound        = errors.New("skill not found")
	ErrUnknownProvider      = errors.New("unknown provider")
)

// Sources of a conversation (decision 11): the GUI or llmhub chat.
const (
	SourceGUI = "gui"
	SourceCLI = "cli"
)

type Conversation struct {
	ID        int64
	Model     string // "<provider>/<model>"
	SkillID   *int64
	Title     string
	Source    string
	CreatedAt time.Time
	UpdatedAt time.Time
}

// StoredMessage is a message of a conversation. Message is the whole message in the
// OpenAI format (decision 10), with reasoning_details, tool_calls and fields the gateway
// does not know.
type StoredMessage struct {
	ID        int64
	Role      string
	Message   json.RawMessage
	CreatedAt time.Time
}

const conversationColumns = `c.id, p.code || '/' || m.model_name, c.skill_id, coalesce(c.title, ''),
	c.source, c.created_at, c.updated_at`

const conversationFrom = ` FROM conversation c JOIN model m ON m.id = c.model_id JOIN provider p ON p.id = m.provider_id`

func scanConversation(row interface{ Scan(...any) error }) (Conversation, error) {
	var c Conversation
	var created, updated int64
	err := row.Scan(&c.ID, &c.Model, &c.SkillID, &c.Title, &c.Source, &created, &updated)
	c.CreatedAt, c.UpdatedAt = time.UnixMilli(created), time.UnixMilli(updated)
	return c, err
}

func (d *DB) AddConversation(ctx context.Context, c Conversation) (Conversation, error) {
	err := d.inTx(ctx, func(tx *sql.Tx) error {
		modelID, err := modelID(ctx, tx, c.Model)
		if err != nil {
			return err
		}
		if err := checkSkill(ctx, tx, c.SkillID); err != nil {
			return err
		}
		now := time.Now().UnixMilli()
		return tx.QueryRowContext(ctx, `
			INSERT INTO conversation (model_id, skill_id, title, source, created_at, updated_at)
			VALUES (?, ?, ?, ?, ?, ?) RETURNING id`,
			modelID, c.SkillID, nullString(c.Title), c.Source, now, now).Scan(&c.ID)
	})
	if err != nil {
		return Conversation{}, err
	}
	return d.Conversation(ctx, c.ID)
}

func (d *DB) Conversation(ctx context.Context, id int64) (Conversation, error) {
	c, err := scanConversation(d.db.QueryRowContext(ctx, `SELECT `+conversationColumns+conversationFrom+` WHERE c.id = ?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return Conversation{}, fmt.Errorf("conversation %d: %w", id, ErrConversationNotFound)
	}
	return c, err
}

// Conversations returns the most recently updated first. beforeID pages: only the
// conversations that come after it in this order; zero starts from the newest.
func (d *DB) Conversations(ctx context.Context, limit int, beforeID int64) ([]Conversation, error) {
	rows, err := d.db.QueryContext(ctx, `
		SELECT `+conversationColumns+conversationFrom+`
		WHERE ?1 = 0 OR (c.updated_at, c.id) < (SELECT updated_at, id FROM conversation WHERE id = ?1)
		ORDER BY c.updated_at DESC, c.id DESC
		LIMIT ?2`, beforeID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Conversation{}
	for rows.Next() {
		c, err := scanConversation(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

// ConversationPatch changes only the fields that are set. ClearSkill removes the skill.
type ConversationPatch struct {
	Title      *string
	Model      *string
	SkillID    *int64
	ClearSkill bool
}

func (d *DB) UpdateConversation(ctx context.Context, id int64, p ConversationPatch) (Conversation, error) {
	err := d.inTx(ctx, func(tx *sql.Tx) error {
		if err := conversationExists(ctx, tx, id); err != nil {
			return err
		}
		if p.Title != nil {
			if _, err := tx.ExecContext(ctx, `UPDATE conversation SET title = ? WHERE id = ?`, nullString(*p.Title), id); err != nil {
				return err
			}
		}
		if p.Model != nil {
			modelID, err := modelID(ctx, tx, *p.Model)
			if err != nil {
				return err
			}
			if _, err := tx.ExecContext(ctx, `UPDATE conversation SET model_id = ? WHERE id = ?`, modelID, id); err != nil {
				return err
			}
		}
		if p.SkillID != nil || p.ClearSkill {
			if err := checkSkill(ctx, tx, p.SkillID); err != nil {
				return err
			}
			if _, err := tx.ExecContext(ctx, `UPDATE conversation SET skill_id = ? WHERE id = ?`, p.SkillID, id); err != nil {
				return err
			}
		}
		_, err := tx.ExecContext(ctx, `UPDATE conversation SET updated_at = ? WHERE id = ?`, time.Now().UnixMilli(), id)
		return err
	})
	if err != nil {
		return Conversation{}, err
	}
	return d.Conversation(ctx, id)
}

// DeleteConversation deletes the conversation with its messages and tool calls
// (decision 12). Its request log entries stay, without the conversation.
func (d *DB) DeleteConversation(ctx context.Context, id int64) error {
	return d.inTx(ctx, func(tx *sql.Tx) error {
		if err := conversationExists(ctx, tx, id); err != nil {
			return err
		}
		for _, q := range []string{
			`DELETE FROM tool_call WHERE message_id IN (SELECT id FROM message WHERE conversation_id = ?)`,
			`DELETE FROM message WHERE conversation_id = ?`,
			`UPDATE request_log SET conversation_id = NULL WHERE conversation_id = ?`,
			`DELETE FROM conversation WHERE id = ?`,
		} {
			if _, err := tx.ExecContext(ctx, q, id); err != nil {
				return err
			}
		}
		return nil
	})
}

func (d *DB) Messages(ctx context.Context, conversationID int64) ([]StoredMessage, error) {
	rows, err := d.db.QueryContext(ctx, `
		SELECT id, role, coalesce(content, 'null'), created_at FROM message
		WHERE conversation_id = ? ORDER BY id`, conversationID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []StoredMessage{}
	for rows.Next() {
		var m StoredMessage
		var content string
		var ms int64
		if err := rows.Scan(&m.ID, &m.Role, &content, &ms); err != nil {
			return nil, err
		}
		m.Message, m.CreatedAt = json.RawMessage(content), time.UnixMilli(ms)
		out = append(out, m)
	}
	return out, rows.Err()
}

// AddMessage saves a message and marks the conversation as updated.
func (d *DB) AddMessage(ctx context.Context, conversationID int64, role string, message json.RawMessage) (int64, error) {
	var id int64
	err := d.inTx(ctx, func(tx *sql.Tx) error {
		now := time.Now().UnixMilli()
		err := tx.QueryRowContext(ctx, `
			INSERT INTO message (conversation_id, role, content, created_at) VALUES (?, ?, ?, ?) RETURNING id`,
			conversationID, role, string(message), now).Scan(&id)
		if err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, `UPDATE conversation SET updated_at = ? WHERE id = ?`, now, conversationID)
		return err
	})
	return id, err
}

func (d *DB) UpdateMessage(ctx context.Context, id int64, message json.RawMessage) error {
	_, err := d.db.ExecContext(ctx, `UPDATE message SET content = ? WHERE id = ?`, string(message), id)
	return err
}

// DeleteMessage removes a message that has no tool calls yet: an answer that failed
// before any of it arrived.
func (d *DB) DeleteMessage(ctx context.Context, id int64) error {
	_, err := d.db.ExecContext(ctx, `DELETE FROM message WHERE id = ?`, id)
	return err
}

// ModelToolCall says whether the catalog knows the model can call tools. Unknown is false.
func (d *DB) ModelToolCall(ctx context.Context, model string) (bool, error) {
	code, name, _ := strings.Cut(model, "/")
	var ok bool
	err := d.db.QueryRowContext(ctx, `
		SELECT coalesce(m.tool_call, 0) FROM model m JOIN provider p ON p.id = m.provider_id
		WHERE p.code = ? AND m.model_name = ?`, code, name).Scan(&ok)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	return ok, err
}

// modelID finds the model of "<provider>/<model>". A model the provider has not listed
// yet (no models sync, a local model) gets a row marked unavailable: the conversation
// needs one, and a later sync fills it in.
func modelID(ctx context.Context, tx *sql.Tx, model string) (int64, error) {
	code, name, _ := strings.Cut(model, "/")
	var providerID int64
	err := tx.QueryRowContext(ctx, `SELECT id FROM provider WHERE code = ?`, code).Scan(&providerID)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, fmt.Errorf("%w: %s", ErrUnknownProvider, code)
	}
	if err != nil {
		return 0, err
	}
	var id int64
	err = tx.QueryRowContext(ctx, `
		INSERT INTO model (provider_id, model_name, available) VALUES (?, ?, 0)
		ON CONFLICT (provider_id, model_name) DO UPDATE SET model_name = excluded.model_name
		RETURNING id`, providerID, name).Scan(&id)
	return id, err
}

func checkSkill(ctx context.Context, tx *sql.Tx, id *int64) error {
	if id == nil {
		return nil
	}
	var ok bool
	if err := tx.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM skill WHERE id = ?)`, *id).Scan(&ok); err != nil {
		return err
	}
	if !ok {
		return fmt.Errorf("skill %d: %w", *id, ErrSkillNotFound)
	}
	return nil
}

func conversationExists(ctx context.Context, tx *sql.Tx, id int64) error {
	var ok bool
	if err := tx.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM conversation WHERE id = ?)`, id).Scan(&ok); err != nil {
		return err
	}
	if !ok {
		return fmt.Errorf("conversation %d: %w", id, ErrConversationNotFound)
	}
	return nil
}
