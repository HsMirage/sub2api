package service

import (
	"context"
	"errors"
	"fmt"
	"math"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"

	infraerrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
	"github.com/google/uuid"
)

const (
	PhoneGB                int64 = 1_000_000_000
	PhoneMaxRecord               = 4 << 20
	PhoneMaxBatch                = 8 << 20
	PhoneMaxItems                = 200
	RedeemTypePhoneStorage       = "phone_storage"
)

var (
	ErrPhoneInvalid  = infraerrors.BadRequest("PHONE_INVALID", "幻境空间请求格式不正确")
	ErrPhoneConflict = infraerrors.Conflict("PHONE_CONFLICT", "其他设备已更新，重新同步后再试")
	ErrPhoneQuota    = infraerrors.Conflict("PHONE_QUOTA", "云空间不足，请清理数据或升级容量。已有数据仍可读取。")
	ErrPhoneKey      = infraerrors.Conflict("PHONE_KEY_UNAVAILABLE", "分组密钥不可用，请在密钥管理中检查后重新选择分组")
	ErrPhoneBalance  = infraerrors.BadRequest("PHONE_BALANCE", "站内可用余额不足，请先充值")
	phoneName        = regexp.MustCompile(`^[0-9a-f]{64}$`)
)

type PhonePlan struct {
	GB    int `json:"gb"`
	Cents int `json:"cents"`
}

// CNY fen per calendar month. One site balance unit pays for one yuan.
func PhonePlans() []PhonePlan {
	return []PhonePlan{{1, 0}, {5, 1000}, {10, 2000}, {100, 18800}}
}

type PhoneState struct {
	PhoneImageState
	PhoneVideoState
	Written     map[string]int64 `json:"written,omitempty"`
	Revision    int64            `json:"revision"`
	UsedBytes   int64            `json:"used_bytes"`
	PlanGB      int              `json:"plan_gb"`
	PaidUntil   *time.Time       `json:"paid_until"`
	PlanVersion int64            `json:"plan_version"`
	GroupID     int64            `json:"group_id"`
	Model       string           `json:"model"`
	Temperature float64          `json:"temperature"`
}

type PhonePurchase struct {
	ID      string `json:"order_id"`
	GB      int    `json:"gb"`
	Cents   int    `json:"cents"`
	Version int64  `json:"plan_version"`
}

// Each tier can be purchased once per billing period. The period is anchored
// to the first purchase. An upgrade replaces the quota and charges only the
// difference, so the total paid never exceeds the advertised monthly price.
func (s PhoneState) Quote(gb int, now time.Time) int {
	var current, next int
	for _, plan := range PhonePlans() {
		if plan.GB == gb {
			next = plan.Cents
		}
		if plan.GB == s.PlanGB && s.PaidUntil != nil && s.PaidUntil.After(now) {
			current = plan.Cents
		}
	}
	if next <= current {
		return 0
	}
	return next - current
}

type PhoneEntry struct {
	Name     string  `json:"name"`
	Revision int64   `json:"revision"`
	Size     int     `json:"size"`
	Value    *string `json:"value,omitempty"`
}

type PhoneBinding struct {
	KeyID  int64
	Sealed string
}

type PhoneRepository interface {
	State(ctx context.Context, userID int64) (PhoneState, error)
	Manifest(ctx context.Context, userID, after int64) ([]PhoneEntry, error)
	Read(ctx context.Context, userID int64, names []string) ([]PhoneEntry, error)
	Save(ctx context.Context, userID int64, changes []PhoneEntry) (PhoneState, error)
	// Purchase returns the post-charge spendable balance, or nil for a replay.
	Purchase(ctx context.Context, userID int64, order PhonePurchase) (*float64, error)
	Binding(ctx context.Context, userID, groupID int64) (PhoneBinding, error)
	Bind(ctx context.Context, userID, groupID int64, binding PhoneBinding, previousID int64, image bool) error
	BindVideo(ctx context.Context, userID, groupID int64, binding PhoneBinding, previousID int64) error
	Model(ctx context.Context, userID, groupID int64, model string, temperature float64) error
	ImageSettings(ctx context.Context, uid int64, settings PhoneImageSettings) error
	VideoSettings(ctx context.Context, uid int64, settings PhoneVideoSettings) error
	SubmitImage(ctx context.Context, uid int64, request PhoneImageRequest) error
	ReleaseImage(ctx context.Context, uid int64, requestID string) error
	AdminOverview(ctx context.Context, query PhoneAnalyticsQuery) (PhoneAdminOverview, error)
	AdminUsers(ctx context.Context, query PhoneAdminUsersQuery) (PhoneAdminUsersResult, error)
}

type PhoneService struct {
	repo    PhoneRepository
	keys    *APIKeyService
	seal    SecretEncryptor
	billing *BillingCacheService
}

func NewPhoneService(repo PhoneRepository, keys *APIKeyService, seal SecretEncryptor, billing *BillingCacheService) *PhoneService {
	return &PhoneService{repo: repo, keys: keys, seal: seal, billing: billing}
}

func (s *PhoneService) State(ctx context.Context, uid int64) (PhoneState, error) {
	return s.repo.State(ctx, uid)
}
func (s *PhoneService) Manifest(ctx context.Context, uid, after int64) ([]PhoneEntry, error) {
	if after < 0 {
		return nil, ErrPhoneInvalid
	}
	return s.repo.Manifest(ctx, uid, after)
}
func (s *PhoneService) Read(ctx context.Context, uid int64, names []string) ([]PhoneEntry, error) {
	if len(names) == 0 || len(names) > PhoneMaxItems {
		return nil, ErrPhoneInvalid
	}
	for _, name := range names {
		if !phoneName.MatchString(name) {
			return nil, ErrPhoneInvalid
		}
	}
	return s.repo.Read(ctx, uid, names)
}
func (s *PhoneService) Save(ctx context.Context, uid int64, changes []PhoneEntry) (PhoneState, error) {
	if len(changes) == 0 || len(changes) > PhoneMaxItems {
		return PhoneState{}, ErrPhoneInvalid
	}
	seen := make(map[string]bool, len(changes))
	n := 0
	for _, change := range changes {
		if change.Revision < 0 || seen[change.Name] || !phoneName.MatchString(change.Name) {
			return PhoneState{}, ErrPhoneInvalid
		}
		seen[change.Name] = true
		if change.Value != nil {
			size := len(*change.Value)
			n += size
			if size == 0 || size > PhoneMaxRecord || n > PhoneMaxBatch {
				return PhoneState{}, ErrPhoneInvalid
			}
		}
	}
	return s.repo.Save(ctx, uid, changes)
}

func (s *PhoneService) Purchase(ctx context.Context, uid int64, order PhonePurchase) (PhoneState, error) {
	id, err := uuid.Parse(order.ID)
	if err != nil || id == uuid.Nil || order.Version < 0 || order.Cents < 1 || order.GB <= 1 {
		return PhoneState{}, ErrPhoneInvalid
	}
	order.ID = id.String()
	spendable, err := s.repo.Purchase(ctx, uid, order)
	if err != nil {
		return PhoneState{}, err
	}
	if spendable != nil {
		eventID := fmt.Sprintf("phone:%d:%s", uid, order.ID)
		delta := -float64(order.Cents) / 100
		if s.billing.mergeSettlementEnabled() {
			// A concurrent cache fill can already include this debit. The
			// transaction's spendable balance also excludes unsettled usage.
			syncCommittedLiveBalanceAdjustmentWith(func(syncCtx context.Context) error {
				return s.billing.SetBalanceCacheAtMost(syncCtx, uid, *spendable)
			}, uid, eventID, delta)
		} else {
			syncCommittedLiveBalanceAdjustment(s.billing, uid, eventID, delta)
		}
		s.keys.InvalidateAuthCacheByUserID(context.WithoutCancel(ctx), uid)
	}
	return s.State(ctx, uid)
}

func (s *PhoneService) SetModel(ctx context.Context, uid, gid int64, model string, temp float64) error {
	model = strings.TrimSpace(model)
	if gid <= 0 || !s.ChatModelAllowed(model) || temp < 0 || temp > 2 || math.IsNaN(temp) {
		return ErrPhoneInvalid
	}
	return s.repo.Model(ctx, uid, gid, model, temp)
}

// Dedicated media models must not be selected as a chat model. Image
// generation has its own user consent, daily limit and billing flow.
func (s *PhoneService) ChatModelAllowed(model string) bool {
	return strings.TrimSpace(model) != "" && utf8.RuneCountInString(model) <= 200 &&
		!strings.ContainsAny(model, "\x00\r\n") && !IsChatUnsupportedMediaModel(model) &&
		!isChatCompletionsImageModel(model) && !s.extraImageModel(model)
}

type phoneBindTarget int

const (
	phoneBindChat phoneBindTarget = iota
	phoneBindImage
	phoneBindVideo
)

// SelectGroup reuses a per-user, per-group key across devices. Only newly
// created keys require the normal creation challenge. No key reaches the UI.
func (s *PhoneService) SelectGroup(ctx context.Context, uid, gid int64, verify func() error) error {
	return s.selectGroupTarget(ctx, uid, gid, verify, phoneBindChat)
}

func (s *PhoneService) selectGroup(ctx context.Context, uid, gid int64, verify func() error, image bool) error {
	target := phoneBindChat
	if image {
		target = phoneBindImage
	}
	return s.selectGroupTarget(ctx, uid, gid, verify, target)
}

func (s *PhoneService) bindGroupTarget(ctx context.Context, uid, gid int64, binding PhoneBinding, previous int64, target phoneBindTarget) error {
	if target == phoneBindVideo {
		return s.repo.BindVideo(ctx, uid, gid, binding, previous)
	}
	return s.repo.Bind(ctx, uid, gid, binding, previous, target == phoneBindImage)
}

func (s *PhoneService) selectGroupTarget(ctx context.Context, uid, gid int64, verify func() error, target phoneBindTarget) error {
	if gid <= 0 {
		return ErrPhoneInvalid
	}
	groups, err := s.keys.GetAvailableGroups(ctx, uid)
	if err != nil {
		return err
	}
	allowed := false
	for _, g := range groups {
		if g.ID == gid {
			if target == phoneBindImage && !phoneImageGroup(&g) {
				return ErrPhoneImageModel
			}
			if target == phoneBindVideo && !phoneVideoGroup(&g) {
				return ErrPhoneVideoModel
			}
			allowed = true
			break
		}
	}
	if !allowed {
		return ErrGroupNotAllowed
	}
	binding, err := s.repo.Binding(ctx, uid, gid)
	if err != nil {
		return err
	}
	previous := binding.KeyID
	if previous != 0 {
		key, err := s.keys.GetByID(ctx, previous)
		if err != nil && !errors.Is(err, ErrAPIKeyNotFound) {
			return err
		}
		if err == nil && key != nil {
			if (!key.IsActive() && key.Status != StatusAPIKeyExpired) || key.IsQuotaExhausted() {
				return ErrPhoneKey
			}
			if _, err := s.unseal(uid, gid, binding, key); err != nil {
				return infraerrors.Conflict("PHONE_KEY_CHANGED", "原密钥已变更并保留，请在密钥管理中确认分组，或删除不再需要的密钥后重选分组")
			}
			if !key.IsExpired() && key.Status != StatusAPIKeyExpired {
				return s.bindGroupTarget(ctx, uid, gid, binding, previous, target)
			}
		}
	}
	if err := verify(); err != nil {
		return err
	}
	key, err := s.keys.Create(ctx, uid, CreateAPIKeyRequest{Name: fmt.Sprintf("幻境空间 · %d", gid), GroupID: &gid})
	if err != nil {
		return err
	}
	sealed, err := s.seal.Encrypt(key.Key)
	if err == nil {
		err = s.bindGroupTarget(ctx, uid, gid, PhoneBinding{KeyID: key.ID, Sealed: sealed}, previous, target)
	}
	if err != nil {
		// Another device may have won the race. Never delete a row that was
		// committed successfully when the connection failed during COMMIT.
		cleanup, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
		defer cancel()
		current, checkErr := s.repo.Binding(cleanup, uid, gid)
		if checkErr == nil && current.KeyID != key.ID {
			if delErr := s.keys.Delete(cleanup, key.ID, uid); delErr != nil {
				return errors.Join(err, delErr)
			}
			if errors.Is(err, ErrPhoneConflict) && current.KeyID != 0 {
				return s.bindGroupTarget(cleanup, uid, gid, current, current.KeyID, target)
			}
		}
		return err
	}
	return nil
}

func phoneKeyUsable(key *APIKey) bool {
	return key != nil && key.IsActive() && !key.IsExpired() && !key.IsQuotaExhausted()
}

func (s *PhoneService) unseal(uid, gid int64, b PhoneBinding, key *APIKey) (string, error) {
	if key == nil || b.KeyID == 0 || key.ID != b.KeyID || key.UserID != uid || key.GroupID == nil || *key.GroupID != gid || key.TeamID != nil {
		return "", ErrPhoneKey
	}
	if routes := key.RouteGroupIDs; len(routes) > 1 || (len(routes) == 1 && routes[0] != gid) {
		return "", ErrPhoneKey
	}
	raw, err := s.seal.Decrypt(b.Sealed)
	if err != nil || raw == "" || HashAPIKey(raw) != key.KeyHash {
		return "", ErrPhoneKey
	}
	return raw, nil
}

func (s *PhoneService) GatewayKey(ctx context.Context, uid, gid int64) (string, error) {
	if gid <= 0 {
		return "", ErrPhoneKey
	}
	binding, err := s.repo.Binding(ctx, uid, gid)
	if err != nil {
		return "", err
	}
	if binding.KeyID == 0 {
		return "", ErrPhoneKey
	}
	key, err := s.keys.GetByID(ctx, binding.KeyID)
	if err != nil || !phoneKeyUsable(key) {
		return "", ErrPhoneKey
	}
	return s.unseal(uid, gid, binding, key)
}
