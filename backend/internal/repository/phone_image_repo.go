package repository

import (
	"context"

	"github.com/Wei-Shaw/sub2api/internal/service"
)

func (r *phoneRepository) ImageSettings(ctx context.Context, uid int64, settings service.PhoneImageSettings) error {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	state, err := lockPhone(ctx, tx, uid)
	if err != nil {
		return err
	}
	if state.ImageGroupID != settings.GroupID {
		return service.ErrPhoneConflict
	}
	if _, err := tx.ExecContext(ctx, `UPDATE phone_accounts SET image_model=$2,image_mode=$3,image_daily_limit=$4,last_seen_at=COALESCE($5::timestamptz,NOW())
		WHERE user_id=$1`, uid, settings.Model, settings.Mode, settings.DailyLimit, r.timeOverride()); err != nil {
		return err
	}
	return tx.Commit()
}

func (r *phoneRepository) SubmitImage(ctx context.Context, uid int64, request service.PhoneImageRequest) error {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	var state service.PhoneImageState
	var remaining int64
	err = tx.QueryRowContext(ctx, `SELECT COALESCE(image_group_id,0),image_model,image_mode,image_daily_limit
		FROM phone_accounts WHERE user_id=$1 FOR UPDATE`, uid).
		Scan(&state.ImageGroupID, &state.ImageModel, &state.ImageMode, &state.ImageDailyLimit)
	if err != nil {
		return err
	}
	if err := state.Allows(request); err != nil {
		return err
	}
	// Allow for the maximum accepted gateway JSON before incurring a charge.
	if err := r.checkCapacity(ctx, tx, 32<<20); err != nil {
		return err
	}
	// Sample after both the account and volume locks. Use
	// the same Beijing date for counting and recording, even around midnight.
	var duplicate bool
	var day string
	err = tx.QueryRowContext(ctx, `SELECT
		EXISTS (SELECT 1 FROM phone_image_requests WHERE user_id=$1 AND request_id=$2),
		d::text,(SELECT count(*) FROM phone_image_requests WHERE user_id=$1 AND used_on=d),
		(CASE WHEN paid_until > instant THEN plan_gb ELSE 1 END) * $3::bigint - used_bytes
		FROM phone_accounts CROSS JOIN (SELECT COALESCE($4::timestamptz,statement_timestamp()) AS instant) clock
		CROSS JOIN LATERAL (SELECT (instant AT TIME ZONE 'Asia/Shanghai')::date AS d) today WHERE user_id=$1`,
		uid, request.RequestID, service.PhoneGB, r.timeOverride()).Scan(&duplicate, &day, &state.ImageUsedToday, &remaining)
	if err != nil {
		return err
	}
	if duplicate {
		return service.ErrPhoneImageDuplicate
	}
	if remaining <= 0 {
		return service.ErrPhoneQuota
	}
	if state.ImageUsedToday >= state.ImageDailyLimit {
		return service.ErrPhoneImageLimit
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO phone_image_requests(user_id,request_id,used_on) VALUES($1,$2,$3)`,
		uid, request.RequestID, day)
	if err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, `UPDATE phone_accounts SET last_seen_at=COALESCE($2::timestamptz,NOW()) WHERE user_id=$1`, uid, r.timeOverride()); err != nil {
		return err
	}
	return tx.Commit()
}

func (r *phoneRepository) ReleaseImage(ctx context.Context, uid int64, requestID string) error {
	_, err := r.db.ExecContext(ctx, `DELETE FROM phone_image_requests WHERE user_id=$1 AND request_id=$2`, uid, requestID)
	return err
}
