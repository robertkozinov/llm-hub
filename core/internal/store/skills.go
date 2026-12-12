package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"
)

var ErrSkillNameTaken = errors.New("skill name is taken")

// Skill is a system prompt a conversation may start with.
type Skill struct {
	ID          int64
	Name        string
	Description string
	Prompt      string
	UpdatedAt   time.Time
}

const skillColumns = `id, name, coalesce(description, ''), prompt, updated_at`

func scanSkill(row interface{ Scan(...any) error }) (Skill, error) {
	var s Skill
	var ms int64
	err := row.Scan(&s.ID, &s.Name, &s.Description, &s.Prompt, &ms)
	s.UpdatedAt = time.UnixMilli(ms)
	return s, err
}

func (d *DB) Skills(ctx context.Context) ([]Skill, error) {
	rows, err := d.db.QueryContext(ctx, `SELECT `+skillColumns+` FROM skill ORDER BY name`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Skill{}
	for rows.Next() {
		s, err := scanSkill(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, s)
	}
	return out, rows.Err()
}

func (d *DB) Skill(ctx context.Context, id int64) (Skill, error) {
	s, err := scanSkill(d.db.QueryRowContext(ctx, `SELECT `+skillColumns+` FROM skill WHERE id = ?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return Skill{}, fmt.Errorf("skill %d: %w", id, ErrSkillNotFound)
	}
	return s, err
}

func (d *DB) AddSkill(ctx context.Context, s Skill) (Skill, error) {
	err := d.inTx(ctx, func(tx *sql.Tx) error {
		if err := skillNameFree(ctx, tx, s.Name, 0); err != nil {
			return err
		}
		return tx.QueryRowContext(ctx, `
			INSERT INTO skill (name, description, prompt, updated_at) VALUES (?, ?, ?, ?) RETURNING id`,
			s.Name, nullString(s.Description), s.Prompt, time.Now().UnixMilli()).Scan(&s.ID)
	})
	if err != nil {
		return Skill{}, err
	}
	return d.Skill(ctx, s.ID)
}

type SkillPatch struct {
	Name        *string
	Description *string
	Prompt      *string
}

func (d *DB) UpdateSkill(ctx context.Context, id int64, p SkillPatch) (Skill, error) {
	err := d.inTx(ctx, func(tx *sql.Tx) error {
		cur, err := scanSkill(tx.QueryRowContext(ctx, `SELECT `+skillColumns+` FROM skill WHERE id = ?`, id))
		if errors.Is(err, sql.ErrNoRows) {
			return fmt.Errorf("skill %d: %w", id, ErrSkillNotFound)
		}
		if err != nil {
			return err
		}
		if p.Name != nil {
			if err := skillNameFree(ctx, tx, *p.Name, id); err != nil {
				return err
			}
			cur.Name = *p.Name
		}
		if p.Description != nil {
			cur.Description = *p.Description
		}
		if p.Prompt != nil {
			cur.Prompt = *p.Prompt
		}
		_, err = tx.ExecContext(ctx, `UPDATE skill SET name = ?, description = ?, prompt = ?, updated_at = ? WHERE id = ?`,
			cur.Name, nullString(cur.Description), cur.Prompt, time.Now().UnixMilli(), id)
		return err
	})
	if err != nil {
		return Skill{}, err
	}
	return d.Skill(ctx, id)
}

// DeleteSkill leaves the conversations that used the skill without one (decision 12).
func (d *DB) DeleteSkill(ctx context.Context, id int64) error {
	return d.inTx(ctx, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, `UPDATE conversation SET skill_id = NULL WHERE skill_id = ?`, id); err != nil {
			return err
		}
		res, err := tx.ExecContext(ctx, `DELETE FROM skill WHERE id = ?`, id)
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n == 0 {
			return fmt.Errorf("skill %d: %w", id, ErrSkillNotFound)
		}
		return nil
	})
}

func skillNameFree(ctx context.Context, tx *sql.Tx, name string, self int64) error {
	var taken bool
	err := tx.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM skill WHERE name = ? AND id != ?)`, name, self).Scan(&taken)
	if err != nil {
		return err
	}
	if taken {
		return fmt.Errorf("%w: %s", ErrSkillNameTaken, name)
	}
	return nil
}
