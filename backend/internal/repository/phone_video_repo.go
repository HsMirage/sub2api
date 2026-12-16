package repository

import (
	"context"

	"github.com/Wei-Shaw/sub2api/internal/service"
)

func (r *phoneRepository) BindVideo(ctx context.Context, uid, gid int64, b service.PhoneBinding, previous int64) error {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	if _, err = lockPhone(ctx, tx, uid); err != nil {
		return err
	}
	res, err := tx.ExecContext(ctx, `INSERT INTO phone_group_keys(user_id,group_id,api_key_id,sealed)
        SELECT $1,$2,id,$4 FROM api_keys WHERE id=$3 AND user_id=$1 AND group_id=$2 AND team_id IS NULL AND deleted_at IS NULL AND status='active'
        ON CONFLICT(user_id,group_id) DO UPDATE SET api_key_id=EXCLUDED.api_key_id,sealed=EXCLUDED.sealed
        WHERE phone_group_keys.api_key_id=$5`, uid, gid, b.KeyID, b.Sealed, previous)
	if err != nil {
		return err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if n != 1 {
		return service.ErrPhoneConflict
	}
	update := `UPDATE phone_accounts SET video_group_id=$2,
		video_model=CASE WHEN video_group_id=$2 THEN video_model ELSE '' END,
		last_seen_at=COALESCE($3::timestamptz,NOW()) WHERE user_id=$1`
	if _, err = tx.ExecContext(ctx, update, uid, gid, r.timeOverride()); err != nil {
		return err
	}
	return tx.Commit()
}

func (r *phoneRepository) VideoSettings(ctx context.Context, uid int64, settings service.PhoneVideoSettings) error {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	state, err := lockPhone(ctx, tx, uid)
	if err != nil {
		return err
	}
	if state.VideoGroupID != settings.GroupID {
		return service.ErrPhoneConflict
	}
	if _, err := tx.ExecContext(ctx, `UPDATE phone_accounts SET video_model=$2,last_seen_at=COALESCE($3::timestamptz,NOW()) WHERE user_id=$1`, uid, settings.Model, r.timeOverride()); err != nil {
		return err
	}
	return tx.Commit()
}
