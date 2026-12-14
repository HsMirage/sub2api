package repository

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"fmt"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/shopspring/decimal"
)

func insertBalanceLedgerRowTx(
	ctx context.Context,
	tx *sql.Tx,
	userID int64,
	ledgerType string,
	delta decimal.Decimal,
	sourceRef string,
	notes string,
) error {
	rawCode, err := service.GenerateRedeemCode()
	if err != nil {
		return fmt.Errorf("generate balance ledger code: %w", err)
	}
	sum := sha256.Sum256([]byte(rawCode))
	codeHash := hex.EncodeToString(sum[:])
	codePrefix := rawCode
	if len(codePrefix) > 8 {
		codePrefix = codePrefix[:8]
	}
	now := time.Now()
	var redeemID int64
	if err := tx.QueryRowContext(ctx, `
		INSERT INTO redeem_codes (
			code, code_hash, code_prefix, type, value, status,
			used_by, used_at, notes, source_ref, validity_days, created_at
		) VALUES (
			NULL, $1, $2, $3, $4, $5,
			$6, $7, $8, $9, 0, $7
		)
		RETURNING id
	`,
		codeHash,
		codePrefix,
		ledgerType,
		delta.StringFixed(8),
		service.StatusUsed,
		userID,
		now,
		notes,
		sourceRef,
	).Scan(&redeemID); err != nil {
		return fmt.Errorf("insert balance ledger row: %w", err)
	}
	if _, err := tx.ExecContext(ctx, upsertRedeemCodeHashSQL, redeemID, codeHash, codePrefix, now); err != nil {
		return fmt.Errorf("upsert balance ledger hash: %w", err)
	}
	return nil
}
