package repository

import (
	"database/sql"
	"regexp"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/Wei-Shaw/sub2api/migrations"
	"github.com/stretchr/testify/require"
)

// 473_mirage_phone.sql 已随 HsMirage v2.4.65 在现网执行过。
// 同步上游 v2.5.2 后 473 号段被上游并发索引迁移占用，小手机迁移改名为 900_mirage_phone.sql（内容不变）。
// 这里固定住三种路径：
//   - 老库（已有 473_mirage_phone.sql 历史）→ 仅验历史 checksum 并跳过 900，正常执行上游 473；
//   - validate 检查（checkMigrationsFS）→ 老库有 473_mirage_phone.sql 与上游 473 历史时校验通过；
//   - 新库（无历史）→ 执行 900_mirage_phone.sql 并写入新文件名；
//   - 历史被篡改 → 直接报错，绝不静默跳过。
func TestMiragePhone473RenameKeepsHistoryAndAllowsUpstream473(t *testing.T) {
	const (
		current     = "900_mirage_phone.sql"
		previous    = "473_mirage_phone.sql"
		upstream473 = "473_cmv2_hist_rollup_global_bucket_covering_index_notx.sql"
		lookup      = "SELECT checksum FROM schema_migrations WHERE filename = $1"
		record      = "INSERT INTO schema_migrations (filename, checksum) VALUES ($1, $2)"
	)

	rename, ok := renamedMigrations[current]
	require.True(t, ok, "900_mirage_phone.sql 必须在 renamedMigrations 中登记")
	require.Equal(t, previous, rename.previousName)

	currentContent, err := migrations.FS.ReadFile(current)
	require.NoError(t, err)
	currentChecksum := migrationTestChecksum(strings.TrimSpace(string(currentContent)))
	require.Equal(t, currentChecksum, rename.checksum)

	upstreamContent, err := migrations.FS.ReadFile(upstream473)
	require.NoError(t, err)
	upstreamChecksum := migrationTestChecksum(strings.TrimSpace(string(upstreamContent)))

	fsys := fstest.MapFS{
		upstream473: {Data: upstreamContent},
		current:     {Data: currentContent},
	}

	t.Run("老库跳过 900 且仅执行上游 473", func(t *testing.T) {
		db, mock, err := sqlmock.New()
		require.NoError(t, err)
		defer func() { _ = db.Close() }()
		prepareMigrationsBootstrapExpectations(mock)

		mock.ExpectQuery(regexp.QuoteMeta(lookup)).WithArgs(upstream473).WillReturnError(sql.ErrNoRows)
		expectNonTransactionalTimeoutsDisabled(mock)
		mock.ExpectQuery("FROM pg_class idx").WithArgs(cmv2HistRollupGlobalBucketIndex).
			WillReturnRows(sqlmock.NewRows([]string{"exists"}).AddRow(false))
		mock.ExpectExec(regexp.QuoteMeta(strings.TrimSuffix(strings.TrimSpace(string(upstreamContent)), ";"))).WillReturnResult(sqlmock.NewResult(0, 0))
		expectNonTransactionalTimeoutsReset(mock)
		mock.ExpectExec(regexp.QuoteMeta(record)).WithArgs(upstream473, upstreamChecksum).WillReturnResult(sqlmock.NewResult(0, 1))

		mock.ExpectQuery(regexp.QuoteMeta(lookup)).WithArgs(current).WillReturnError(sql.ErrNoRows)
		mock.ExpectQuery(regexp.QuoteMeta(lookup)).WithArgs(previous).
			WillReturnRows(sqlmock.NewRows([]string{"checksum"}).AddRow(rename.checksum))

		mock.ExpectExec(regexp.QuoteMeta("SELECT pg_advisory_unlock($1)")).
			WithArgs(migrationsAdvisoryLockID).WillReturnResult(sqlmock.NewResult(0, 1))

		require.NoError(t, applyMigrationsFS(t.Context(), db, fsys))
		require.NoError(t, mock.ExpectationsWereMet())
	})

	t.Run("validate 模式接受老库历史记录", func(t *testing.T) {
		db, mock, err := sqlmock.New()
		require.NoError(t, err)
		defer func() { _ = db.Close() }()

		mock.ExpectQuery(regexp.QuoteMeta("SELECT filename, checksum FROM schema_migrations")).
			WillReturnRows(sqlmock.NewRows([]string{"filename", "checksum"}).
				AddRow(previous, rename.checksum).
				AddRow(upstream473, upstreamChecksum))

		require.NoError(t, checkMigrationsFS(t.Context(), db, fsys))
		require.NoError(t, mock.ExpectationsWereMet())
	})

	t.Run("新库正常执行 900_mirage_phone.sql", func(t *testing.T) {
		db, mock, err := sqlmock.New()
		require.NoError(t, err)
		defer func() { _ = db.Close() }()
		prepareMigrationsBootstrapExpectations(mock)

		phoneOnlyFS := fstest.MapFS{current: {Data: currentContent}}
		mock.ExpectQuery(regexp.QuoteMeta(lookup)).WithArgs(current).WillReturnError(sql.ErrNoRows)
		mock.ExpectQuery(regexp.QuoteMeta(lookup)).WithArgs(previous).WillReturnError(sql.ErrNoRows)
		mock.ExpectBegin()
		mock.ExpectExec(regexp.QuoteMeta(strings.TrimSpace(string(currentContent)))).WillReturnResult(sqlmock.NewResult(0, 0))
		mock.ExpectExec(regexp.QuoteMeta(record)).WithArgs(current, currentChecksum).WillReturnResult(sqlmock.NewResult(0, 1))
		mock.ExpectCommit()

		mock.ExpectExec(regexp.QuoteMeta("SELECT pg_advisory_unlock($1)")).
			WithArgs(migrationsAdvisoryLockID).WillReturnResult(sqlmock.NewResult(0, 1))

		require.NoError(t, applyMigrationsFS(t.Context(), db, phoneOnlyFS))
		require.NoError(t, mock.ExpectationsWereMet())
	})

	t.Run("历史被篡改必须报错", func(t *testing.T) {
		db, mock, err := sqlmock.New()
		require.NoError(t, err)
		defer func() { _ = db.Close() }()
		prepareMigrationsBootstrapExpectations(mock)

		phoneOnlyFS := fstest.MapFS{current: {Data: currentContent}}
		mock.ExpectQuery(regexp.QuoteMeta(lookup)).WithArgs(current).WillReturnError(sql.ErrNoRows)
		mock.ExpectQuery(regexp.QuoteMeta(lookup)).WithArgs(previous).
			WillReturnRows(sqlmock.NewRows([]string{"checksum"}).AddRow("tampered"))

		mock.ExpectExec(regexp.QuoteMeta("SELECT pg_advisory_unlock($1)")).
			WithArgs(migrationsAdvisoryLockID).WillReturnResult(sqlmock.NewResult(0, 1))

		err = applyMigrationsFS(t.Context(), db, phoneOnlyFS)
		require.ErrorContains(t, err, "checksum mismatch for previous name")
		require.NoError(t, mock.ExpectationsWereMet())
	})
}
