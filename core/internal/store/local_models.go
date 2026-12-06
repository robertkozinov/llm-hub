package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
)

// Local model statuses, as the integrations service reports them.
const (
	LocalDownloading = "downloading"
	LocalReady       = "ready"
	LocalError       = "error"
)

// OllamaProvider is the provider that runs the models the integrations service pulls.
const OllamaProvider = "ollama"

type LocalModel struct {
	ID           int64
	HFRepo       string
	Quantization string // empty: the repository's default
	OllamaName   string // the model's name in Ollama; the gateway knows it as ollama/<name>
	Status       string
	Progress     *float64 // 0..1
	SizeBytes    *int64
	Error        string
}

// ReportLocalModel records a status from the integrations service: it updates the
// local model by (hf_repo, quantization) and upserts the model row of the Ollama
// provider it points at. The model row is available only once the download is ready.
// An unknown local model is ErrNotFound.
func (d *DB) ReportLocalModel(ctx context.Context, m LocalModel) error {
	if m.Status != LocalError {
		m.Error = ""
	}
	return d.inTx(ctx, func(tx *sql.Tx) error {
		// The row is made by StartLocalModel; none means the user deleted the model
		// while it was downloading, and a late report must not bring it back.
		id, err := localModelID(ctx, tx, m.HFRepo, m.Quantization)
		if errors.Is(err, sql.ErrNoRows) {
			return fmt.Errorf("local model %s: %w", m.HFRepo, ErrNotFound)
		}
		if err != nil {
			return err
		}
		modelID, err := upsertOllamaModel(ctx, tx, m.OllamaName, m.Status == LocalReady)
		if err != nil {
			return err
		}
		// A report without size or progress keeps what the last one said.
		_, err = tx.ExecContext(ctx, `UPDATE local_model SET model_id = ?, status = ?,
				size_bytes = coalesce(?, size_bytes), progress = coalesce(?, progress), error = ?
			WHERE id = ?`, modelID, m.Status, m.SizeBytes, m.Progress, nullString(m.Error), id)
		return err
	})
}

// StartLocalModel records a download the user asked for, before the service reports
// anything: the Ollama name is known in advance, so the model row is there at once,
// unavailable until the download is ready. started is false when the model is already
// there and not in error: nothing is to be pulled again.
func (d *DB) StartLocalModel(ctx context.Context, hfRepo, quantization, ollamaName string) (m LocalModel, started bool, err error) {
	err = d.inTx(ctx, func(tx *sql.Tx) error {
		id, err := localModelID(ctx, tx, hfRepo, quantization)
		switch {
		case errors.Is(err, sql.ErrNoRows):
			modelID, err := upsertOllamaModel(ctx, tx, ollamaName, false)
			if err != nil {
				return err
			}
			id, err = insertLocalModel(ctx, tx, modelID, LocalModel{HFRepo: hfRepo, Quantization: quantization, Status: LocalDownloading})
			if err != nil {
				return err
			}
			started = true
		case err != nil:
			return err
		default:
			res, err := tx.ExecContext(ctx, `UPDATE local_model SET status = ?, progress = NULL, error = NULL
				WHERE id = ? AND status = ?`, LocalDownloading, id, LocalError)
			if err != nil {
				return err
			}
			n, err := res.RowsAffected()
			if err != nil {
				return err
			}
			started = n == 1
		}
		m, err = scanLocalModel(tx.QueryRowContext(ctx, localModelQuery+` WHERE l.id = ?`, id))
		return err
	})
	return m, started, err
}

// upsertOllamaModel returns the model row of the Ollama provider for a local model.
func upsertOllamaModel(ctx context.Context, tx *sql.Tx, ollamaName string, available bool) (int64, error) {
	var providerID int64
	if err := tx.QueryRowContext(ctx, `SELECT id FROM provider WHERE code = ?`, OllamaProvider).Scan(&providerID); err != nil {
		return 0, providerErr(OllamaProvider, err)
	}
	var modelID int64
	err := tx.QueryRowContext(ctx, `
		INSERT INTO model (provider_id, model_name, kind, available) VALUES (?, ?, 'chat', ?)
		ON CONFLICT (provider_id, model_name) DO UPDATE SET available = excluded.available
		RETURNING id`, providerID, ollamaName, available).Scan(&modelID)
	return modelID, err
}

func localModelID(ctx context.Context, tx *sql.Tx, hfRepo, quantization string) (int64, error) {
	var id int64
	err := tx.QueryRowContext(ctx, `SELECT id FROM local_model WHERE hf_repo = ? AND coalesce(quantization, '') = ?`,
		hfRepo, quantization).Scan(&id)
	return id, err
}

func insertLocalModel(ctx context.Context, tx *sql.Tx, modelID int64, m LocalModel) (int64, error) {
	// A model row is linked to one local model: an older row that pointed at the
	// same Ollama name (another quantization pulled under it) lets go of it.
	if _, err := tx.ExecContext(ctx, `DELETE FROM local_model WHERE model_id = ?`, modelID); err != nil {
		return 0, err
	}
	var id int64
	err := tx.QueryRowContext(ctx, `INSERT INTO local_model (model_id, hf_repo, quantization, size_bytes, status, progress, error)
		VALUES (?, ?, ?, ?, ?, ?, ?) RETURNING id`,
		modelID, m.HFRepo, nullString(m.Quantization), m.SizeBytes, m.Status, m.Progress, nullString(m.Error)).Scan(&id)
	return id, err
}

const localModelQuery = `
	SELECT l.id, l.hf_repo, coalesce(l.quantization, ''), m.model_name, l.status, l.progress, l.size_bytes, coalesce(l.error, '')
	FROM local_model l JOIN model m ON m.id = l.model_id`

func scanLocalModel(row interface{ Scan(...any) error }) (LocalModel, error) {
	var m LocalModel
	err := row.Scan(&m.ID, &m.HFRepo, &m.Quantization, &m.OllamaName, &m.Status, &m.Progress, &m.SizeBytes, &m.Error)
	return m, err
}

func (d *DB) LocalModels(ctx context.Context) ([]LocalModel, error) {
	rows, err := d.db.QueryContext(ctx, localModelQuery+` ORDER BY l.hf_repo, l.quantization`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []LocalModel
	for rows.Next() {
		m, err := scanLocalModel(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, m)
	}
	return out, rows.Err()
}

func (d *DB) LocalModel(ctx context.Context, id int64) (LocalModel, error) {
	m, err := scanLocalModel(d.db.QueryRowContext(ctx, localModelQuery+` WHERE l.id = ?`, id))
	if err != nil {
		return m, fmt.Errorf("local model %d: %w", id, notFound(err))
	}
	return m, nil
}

// RemoveLocalModel deletes the local model; its model row stays, unavailable, for the
// history (ADR 11).
func (d *DB) RemoveLocalModel(ctx context.Context, id int64) error {
	return d.inTx(ctx, func(tx *sql.Tx) error {
		var modelID int64
		err := tx.QueryRowContext(ctx, `DELETE FROM local_model WHERE id = ? RETURNING model_id`, id).Scan(&modelID)
		if err != nil {
			return fmt.Errorf("local model %d: %w", id, notFound(err))
		}
		_, err = tx.ExecContext(ctx, `UPDATE model SET available = 0 WHERE id = ?`, modelID)
		return err
	})
}
