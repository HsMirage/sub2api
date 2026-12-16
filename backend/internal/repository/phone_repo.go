package repository

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/lib/pq"
	"github.com/shopspring/decimal"
)

const phoneStateSQL = `SELECT revision, used_bytes,
    CASE WHEN paid_until > COALESCE($2::timestamptz,statement_timestamp()) THEN plan_gb ELSE 1 END,
    paid_until, plan_version, COALESCE(group_id,0), model, temperature,
    COALESCE(image_group_id,0), image_model, image_mode, image_daily_limit,
    (SELECT count(*) FROM phone_image_requests WHERE user_id=$1
     AND used_on=(COALESCE($2::timestamptz,statement_timestamp()) AT TIME ZONE 'Asia/Shanghai')::date),
    COALESCE(video_group_id,0), video_model
    FROM phone_accounts WHERE user_id=$1`

func phoneState(row *sql.Row) (service.PhoneState, error) {
	var s service.PhoneState
	err := row.Scan(&s.Revision, &s.UsedBytes, &s.PlanGB, &s.PaidUntil, &s.PlanVersion, &s.GroupID, &s.Model, &s.Temperature,
		&s.ImageGroupID, &s.ImageModel, &s.ImageMode, &s.ImageDailyLimit, &s.ImageUsedToday,
		&s.VideoGroupID, &s.VideoModel)
	return s, err
}
func (r *phoneRepository) State(ctx context.Context, uid int64) (service.PhoneState, error) {
	now := r.timeOverride()
	state, err := phoneState(r.db.QueryRowContext(ctx, phoneStateSQL, uid, now))
	if errors.Is(err, sql.ErrNoRows) {
		return service.PhoneState{PlanGB: 1, Temperature: 0.7, PhoneImageState: service.PhoneImageState{ImageMode: "off", ImageDailyLimit: 3}}, nil
	}
	if err == nil {
		// Throttled visit touch so passive opens reflect in admin analytics
		// without causing write amplification on every poll.
		_, _ = r.db.ExecContext(ctx, `UPDATE phone_accounts
			SET last_seen_at = COALESCE($2::timestamptz, NOW())
			WHERE user_id = $1 AND last_seen_at < COALESCE($2::timestamptz, NOW()) - INTERVAL '10 minutes'`, uid, now)
	}
	return state, err
}

// Serialize writes to one account so a pair of small uploads cannot pass a
// shared quota check and then collectively exceed the plan.
func lockPhone(ctx context.Context, tx *sql.Tx, uid int64) (service.PhoneState, error) {
	if _, err := tx.ExecContext(ctx, `INSERT INTO phone_accounts(user_id) VALUES($1) ON CONFLICT DO NOTHING`, uid); err != nil {
		return service.PhoneState{}, err
	}
	if _, err := tx.ExecContext(ctx, `SELECT user_id FROM phone_accounts WHERE user_id=$1 FOR UPDATE`, uid); err != nil {
		return service.PhoneState{}, err
	}
	return phoneState(tx.QueryRowContext(ctx, phoneStateSQL, uid, nil))
}
func (r *phoneRepository) Manifest(ctx context.Context, uid, after int64) ([]service.PhoneEntry, error) {
	rows, err := r.db.QueryContext(ctx, `SELECT name,revision,COALESCE(octet_length(payload),0) FROM phone_records WHERE user_id=$1 AND revision>$2 ORDER BY revision LIMIT 1000`, uid, after)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	entries := make([]service.PhoneEntry, 0)
	for rows.Next() {
		var entry service.PhoneEntry
		if err := rows.Scan(&entry.Name, &entry.Revision, &entry.Size); err != nil {
			return nil, err
		}
		entries = append(entries, entry)
	}
	return entries, rows.Err()
}
func (r *phoneRepository) Read(ctx context.Context, uid int64, names []string) ([]service.PhoneEntry, error) {
	// Enforce the aggregate byte budget in SQL before fetching any TOAST data.
	rows, err := r.db.QueryContext(ctx, `WITH requested AS (
        SELECT name,revision,payload,sum(octet_length(payload)) OVER () total
        FROM phone_records WHERE user_id=$1 AND name=ANY($2::bpchar[])
    ) SELECT name,revision,CASE WHEN total<=$3 THEN payload END FROM requested`, uid, pq.Array(names), service.PhoneMaxBatch)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	entries := make([]service.PhoneEntry, 0, len(names))
	for rows.Next() {
		var entry service.PhoneEntry
		var payload []byte
		if err := rows.Scan(&entry.Name, &entry.Revision, &payload); err != nil {
			return nil, err
		}
		if payload == nil {
			return nil, service.ErrPhoneConflict
		}
		value := string(payload)
		entry.Value = &value
		entries = append(entries, entry)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if len(entries) != len(names) {
		return nil, service.ErrPhoneConflict
	}
	return entries, nil
}

func (r *phoneRepository) Save(ctx context.Context, uid int64, changes []service.PhoneEntry) (service.PhoneState, error) {
	var empty service.PhoneState
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return empty, err
	}
	defer func() { _ = tx.Rollback() }()
	state, err := lockPhone(ctx, tx, uid)
	if err != nil {
		return empty, err
	}
	start := state.UsedBytes
	var incoming uint64
	state.Written = make(map[string]int64, len(changes))
	pending := make([]service.PhoneEntry, 0, len(changes))
	// Resolve retries and calculate net growth before writing any payloads.
	for _, change := range changes {
		var oldVersion, oldSize int64
		var same bool
		var payload []byte
		if change.Value != nil {
			payload = []byte(*change.Value)
		}
		err = tx.QueryRowContext(ctx, `SELECT revision,COALESCE(octet_length(payload),0),payload IS NOT DISTINCT FROM $3::bytea FROM phone_records WHERE user_id=$1 AND name=$2`, uid, change.Name, payload).Scan(&oldVersion, &oldSize, &same)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return empty, err
		}
		if same || (oldSize == 0 && change.Value == nil) {
			state.Written[change.Name] = oldVersion
			continue
		}
		if oldVersion != change.Revision {
			return empty, service.ErrPhoneConflict
		}
		pending = append(pending, change)
		state.Revision++
		state.Written[change.Name] = state.Revision
		if oldSize != 0 {
			state.UsedBytes -= oldSize + int64(len(change.Name))
		}
		if change.Value != nil {
			state.UsedBytes += int64(len(payload) + len(change.Name))
			incoming += uint64(len(payload) + len(change.Name))
		}
	}
	if incoming > 0 {
		if err = r.checkCapacity(ctx, tx, incoming); err != nil {
			return empty, err
		}
	}
	if state.PlanGB > 1 {
		if _, err = r.refreshPlan(ctx, tx, &state); err != nil {
			return empty, err
		}
	}
	if state.UsedBytes > start && state.UsedBytes > int64(state.PlanGB)*service.PhoneGB {
		return empty, service.ErrPhoneQuota
	}
	for _, change := range pending {
		if change.Value == nil {
			_, err = tx.ExecContext(ctx, `UPDATE phone_records SET revision=$3,payload=NULL WHERE user_id=$1 AND name=$2`, uid, change.Name, state.Written[change.Name])
		} else {
			_, err = tx.ExecContext(ctx, `INSERT INTO phone_records(user_id,name,revision,payload) VALUES($1,$2,$3,$4)
                ON CONFLICT(user_id,name) DO UPDATE SET revision=EXCLUDED.revision,payload=EXCLUDED.payload`, uid, change.Name, state.Written[change.Name], []byte(*change.Value))
		}
		if err != nil {
			return empty, err
		}
	}
	if _, err = tx.ExecContext(ctx, `UPDATE phone_accounts SET revision=$2,used_bytes=$3,last_seen_at=COALESCE($4::timestamptz,NOW()) WHERE user_id=$1`, uid, state.Revision, state.UsedBytes, r.timeOverride()); err != nil {
		return empty, err
	}
	if err = tx.Commit(); err != nil {
		return empty, err
	}
	return state, nil
}

func (r *phoneRepository) Binding(ctx context.Context, uid, gid int64) (service.PhoneBinding, error) {
	var binding service.PhoneBinding
	err := r.db.QueryRowContext(ctx, `SELECT api_key_id,sealed FROM phone_group_keys WHERE user_id=$1 AND group_id=$2`, uid, gid).Scan(&binding.KeyID, &binding.Sealed)
	if errors.Is(err, sql.ErrNoRows) {
		return binding, nil
	}
	return binding, err
}
func (r *phoneRepository) Bind(ctx context.Context, uid, gid int64, b service.PhoneBinding, previous int64, image bool) error {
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
	update := `UPDATE phone_accounts SET group_id=$2,model=CASE WHEN group_id=$2 THEN model ELSE '' END,last_seen_at=COALESCE($3::timestamptz,NOW()) WHERE user_id=$1`
	if image {
		update = `UPDATE phone_accounts SET image_group_id=$2,
			image_model=CASE WHEN image_group_id=$2 THEN image_model ELSE '' END,
			image_mode=CASE WHEN image_group_id=$2 THEN image_mode ELSE 'off' END,
			last_seen_at=COALESCE($3::timestamptz,NOW()) WHERE user_id=$1`
	}
	if _, err = tx.ExecContext(ctx, update, uid, gid, r.timeOverride()); err != nil {
		return err
	}
	return tx.Commit()
}
func (r *phoneRepository) Model(ctx context.Context, uid, gid int64, model string, temp float64) error {
	res, err := r.db.ExecContext(ctx, `UPDATE phone_accounts SET model=$3,temperature=$4,last_seen_at=COALESCE($5::timestamptz,NOW()) WHERE user_id=$1 AND group_id=$2`, uid, gid, model, temp, r.timeOverride())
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
	return nil
}

// Sample database time after the last potentially blocking capacity check.
func (r *phoneRepository) refreshPlan(ctx context.Context, tx *sql.Tx, state *service.PhoneState) (time.Time, error) {
	var now time.Time
	if err := tx.QueryRowContext(ctx, `SELECT COALESCE($1::timestamptz,statement_timestamp())`, r.timeOverride()).Scan(&now); err != nil {
		return time.Time{}, err
	}
	if state.PaidUntil == nil || !state.PaidUntil.After(now) {
		state.PlanGB = 1
	}
	return now, nil
}

func (r *phoneRepository) Purchase(ctx context.Context, uid int64, order service.PhonePurchase) (*float64, error) {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()
	// Always acquire the phone row first. A new account's foreign key may
	// also need a key-share lock on users during its first save.
	state, err := lockPhone(ctx, tx, uid)
	if err != nil {
		return nil, err
	}
	var balance decimal.Decimal
	var disabled bool
	err = tx.QueryRowContext(ctx, `SELECT balance::text,balance_disabled FROM users WHERE id=$1 AND status='active' AND deleted_at IS NULL FOR UPDATE`, uid).Scan(&balance, &disabled)
	if err != nil {
		return nil, err
	}
	var gb, cents int
	err = tx.QueryRowContext(ctx, `SELECT plan_gb,amount_cents FROM phone_storage_orders WHERE user_id=$1 AND order_id=$2`, uid, order.ID).Scan(&gb, &cents)
	if err == nil {
		if gb != order.GB || cents != order.Cents {
			return nil, service.ErrPhoneConflict
		}
		return nil, nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return nil, err
	}
	if disabled {
		return nil, service.ErrBalanceDisabled
	}
	reserved, err := sumUnsettledPersonalSettlementsQuery(ctx, tx, uid)
	if err != nil {
		return nil, err
	}
	if err := r.checkCapacity(ctx, tx, 0); err != nil {
		return nil, err
	}
	now, err := r.refreshPlan(ctx, tx, &state)
	if err != nil {
		return nil, err
	}
	if state.PlanGB >= order.GB || state.PlanVersion != order.Version || order.Cents <= 0 || state.Quote(order.GB, now) != order.Cents {
		return nil, service.ErrPhoneConflict
	}
	amount := decimal.New(int64(order.Cents), -2)
	remaining := balance.Sub(reserved).Sub(amount)
	if remaining.IsNegative() {
		return nil, service.ErrPhoneBalance
	}
	if _, err = tx.ExecContext(ctx, `UPDATE users SET balance=balance-$2,updated_at=NOW() WHERE id=$1`, uid, amount.StringFixed(2)); err != nil {
		return nil, err
	}
	var expiry time.Time
	err = tx.QueryRowContext(ctx, `UPDATE phone_accounts SET plan_gb=$2, plan_version=plan_version+1,
        paid_until=CASE WHEN paid_until IS NULL OR paid_until<=$3 THEN $3::timestamptz+interval '1 month'
                        ELSE paid_until END,
        last_seen_at=$3
        WHERE user_id=$1 RETURNING paid_until`, uid, order.GB, now).Scan(&expiry)
	if err != nil {
		return nil, err
	}
	if _, err = tx.ExecContext(ctx, `INSERT INTO phone_storage_orders(user_id,order_id,plan_gb,amount_cents,paid_until,created_at) VALUES($1,$2,$3,$4,$5,$6)`, uid, order.ID, order.GB, order.Cents, expiry, now); err != nil {
		return nil, err
	}
	if err = insertBalanceLedgerRowTx(ctx, tx, uid, service.RedeemTypePhoneStorage, amount.Neg(), fmt.Sprintf("phone:%d:%s", uid, order.ID), fmt.Sprintf("幻境空间云空间 %d GB，有效期至 %s", order.GB, expiry.Format("2006-01-02"))); err != nil {
		return nil, err
	}
	if err = tx.Commit(); err != nil {
		return nil, err
	}
	spendable := remaining.InexactFloat64()
	return &spendable, nil
}
