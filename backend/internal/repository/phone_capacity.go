package repository

import (
	"context"
	"database/sql"
	"os"
	"strings"
	"time"

	infraerrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/shirou/gopsutil/v4/disk"
)

const phoneDiskReserve = 10 << 30

var errPhoneCapacity = infraerrors.ServiceUnavailable("PHONE_CAPACITY", "服务器可用空间不足，暂时无法新增数据、生图或购买空间。已有数据可读取和清理。")

type phoneRepository struct {
	db        *sql.DB
	freeBytes func(context.Context) (uint64, error)
	now       func() time.Time
}

func (r *phoneRepository) timeOverride() any {
	if r.now != nil {
		return r.now()
	}
	return nil
}

func NewPhoneRepository(db *sql.DB) service.PhoneRepository {
	r := &phoneRepository{db: db}
	// Opt in only when the operator knows this mount shares PostgreSQL's volume.
	if volume := strings.TrimSpace(os.Getenv("PHONE_STORAGE_VOLUME")); volume != "" {
		r.freeBytes = func(ctx context.Context) (uint64, error) {
			usage, err := disk.UsageWithContext(ctx, volume)
			if err != nil {
				return 0, err
			}
			return usage.Free, nil
		}
	}
	return r
}

// A plan raises the per-account limit without reserving physical disk space.
// Only actual incoming data counts towards the shared filesystem safety margin.
func (r *phoneRepository) checkCapacity(ctx context.Context, tx *sql.Tx, incoming uint64) error {
	if r.freeBytes == nil {
		return nil
	}
	// Serialize probe and writes across all instances using this database.
	// PostgreSQL releases the lock on either commit or rollback.
	if _, err := tx.ExecContext(ctx, `SELECT pg_advisory_xact_lock(hashtextextended('phone_storage_volume',0))`); err != nil {
		return err
	}
	free, err := r.freeBytes(ctx)
	if err != nil {
		return errPhoneCapacity.WithCause(err)
	}
	if free <= phoneDiskReserve || free-phoneDiskReserve < incoming {
		return errPhoneCapacity
	}
	return nil
}
