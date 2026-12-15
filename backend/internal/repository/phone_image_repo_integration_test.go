//go:build integration

package repository

import (
	"context"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
)

func TestPhoneIndependentImageGroup(t *testing.T) {
	ctx := context.Background()
	s := phoneService(t)
	var groups []int64
	for range 2 {
		group := mustCreateGroup(t, testEntClient(t), &service.Group{
			Name: "phone-" + uuid.NewString(), Platform: service.PlatformOpenAI, RateMultiplier: 1,
		})
		groups = append(groups, group.ID)
		t.Cleanup(func() {
			_, err := integrationDB.Exec(`DELETE FROM groups WHERE id=$1`, group.ID)
			require.NoError(t, err)
		})
		_, err := integrationDB.Exec(`UPDATE groups SET allow_image_generation=true WHERE id=$1`, group.ID)
		require.NoError(t, err)
	}
	uid := phoneUser(t, 0)
	calls := 0
	verify := func() error { calls++; return nil }
	require.NoError(t, s.SelectGroup(ctx, uid, groups[0], verify))
	require.ErrorIs(t, s.SetModel(ctx, uid, groups[0], "gpt-image-1", 0.6), service.ErrPhoneInvalid)
	require.ErrorIs(t, s.SetModel(ctx, uid, groups[0], "grok-imagine-video", 0.6), service.ErrPhoneInvalid)
	require.NoError(t, s.SetModel(ctx, uid, groups[0], "test-chat", 0.6))
	require.NoError(t, s.SelectImageGroup(ctx, uid, groups[0], verify))
	require.Equal(t, 1, calls)
	require.NoError(t, s.SelectImageGroup(ctx, uid, groups[1], verify))
	require.Equal(t, 2, calls)
	settings := service.PhoneImageSettings{GroupID: groups[1], Model: "gpt-image-1", Mode: "auto", DailyLimit: 10}
	require.NoError(t, s.SetImageSettings(ctx, uid, settings, []string{settings.Model}))
	require.NoError(t, s.SelectImageGroup(ctx, uid, groups[1], verify))
	state, err := s.State(ctx, uid)
	require.NoError(t, err)
	require.Equal(t, "auto", state.ImageMode)
	require.Equal(t, settings.Model, state.ImageModel)
	require.Equal(t, groups[1], state.ImageGroupID)
	key, _, err := s.ImageGateway(ctx, uid, groups[1])
	require.NoError(t, err)
	require.NotEmpty(t, key)
	_, err = integrationDB.Exec(`UPDATE groups SET allow_image_generation=false WHERE id=$1`, groups[1])
	require.NoError(t, err)
	_, _, err = s.ImageGateway(ctx, uid, groups[1])
	require.ErrorIs(t, err, service.ErrPhoneImageModel)
	require.ErrorIs(t, s.SelectImageGroup(ctx, uid, groups[1], verify), service.ErrPhoneImageModel)
	require.NoError(t, s.SelectImageGroup(ctx, uid, groups[0], verify))
	require.Equal(t, 2, calls)
	require.ErrorIs(t, s.SetImageSettings(ctx, uid, settings, []string{settings.Model}), service.ErrPhoneConflict)
	state, err = s.State(ctx, uid)
	require.NoError(t, err)
	require.Equal(t, groups[0], state.GroupID)
	require.Equal(t, "test-chat", state.Model)
	require.Equal(t, 0.6, state.Temperature)
	require.Equal(t, "off", state.ImageMode)
	require.Empty(t, state.ImageModel)
	require.Equal(t, 10, state.ImageDailyLimit)
}

func TestPhoneConcurrentImageBudget(t *testing.T) {
	ctx := context.Background()
	now := time.Date(2030, 1, 1, 15, 59, 59, 0, time.UTC)
	s := phoneServiceWithRepo(t, &phoneRepository{db: integrationDB, now: func() time.Time { return now }})
	group := mustCreateGroup(t, testEntClient(t), &service.Group{Name: "phone-" + uuid.NewString(), Platform: service.PlatformOpenAI, RateMultiplier: 1})
	t.Cleanup(func() {
		_, err := integrationDB.Exec(`DELETE FROM groups WHERE id=$1`, group.ID)
		require.NoError(t, err)
	})
	uid, other := phoneUser(t, 0), phoneUser(t, 0)
	models := []string{"gpt-image-1"}
	settings := service.PhoneImageSettings{GroupID: group.ID, Model: models[0], Mode: "request", DailyLimit: 3}
	for _, user := range []int64{uid, other} {
		_, err := integrationDB.Exec(`INSERT INTO phone_accounts(user_id,image_group_id) VALUES($1,$2)`, user, group.ID)
		require.NoError(t, err)
		require.NoError(t, s.SetImageSettings(ctx, user, settings, models))
	}
	request := service.PhoneImageRequest{GroupID: group.ID, Model: models[0], RequestID: uuid.NewString(), Trigger: "auto", Prompt: "test"}
	require.ErrorIs(t, s.SubmitImage(ctx, uid, request, models), service.ErrPhoneImageDisabled)
	request.Trigger = "request"
	require.ErrorIs(t, s.SubmitImage(ctx, uid, request, nil), service.ErrPhoneImageModel)
	// Another device may have filled the account since this tab loaded.
	_, err := integrationDB.Exec(`UPDATE phone_accounts SET used_bytes=$2 WHERE user_id=$1`, uid, service.PhoneGB)
	require.NoError(t, err)
	require.ErrorIs(t, s.SubmitImage(ctx, uid, request, models), service.ErrPhoneQuota)
	_, err = integrationDB.Exec(`UPDATE phone_accounts SET used_bytes=0 WHERE user_id=$1`, uid)
	require.NoError(t, err)
	submit := func(sameID bool, expected int, reject error) {
		t.Helper()
		start := make(chan struct{})
		results := make(chan error, 8)
		for range cap(results) {
			go func() {
				input := request
				if !sameID {
					input.RequestID = uuid.NewString()
				}
				<-start
				results <- s.SubmitImage(ctx, uid, input, models)
			}()
		}
		close(start)
		success := 0
		for range cap(results) {
			if err := <-results; err == nil {
				success++
			} else {
				require.ErrorIs(t, err, reject)
			}
		}
		require.Equal(t, expected, success)
	}
	submit(true, 1, service.ErrPhoneImageDuplicate)
	submit(false, 2, service.ErrPhoneImageLimit)
	require.NoError(t, s.SubmitImage(ctx, other, request, models))
	state, err := s.State(ctx, uid)
	require.NoError(t, err)
	require.Equal(t, 3, state.ImageUsedToday)
	now = now.Add(time.Second)
	state, err = s.State(ctx, uid)
	require.NoError(t, err)
	require.Zero(t, state.ImageUsedToday)
	require.ErrorIs(t, s.SubmitImage(ctx, uid, request, models), service.ErrPhoneImageDuplicate)
	request.RequestID = uuid.NewString()
	settings.Mode = "auto"
	require.NoError(t, s.SetImageSettings(ctx, uid, settings, models))
	request.Trigger = "auto"
	require.NoError(t, s.SubmitImage(ctx, uid, request, models))
	state, err = s.State(ctx, uid)
	require.NoError(t, err)
	require.Equal(t, 1, state.ImageUsedToday)
	require.NoError(t, s.ReleaseImage(ctx, uid, request.RequestID))
	state, err = s.State(ctx, uid)
	require.NoError(t, err)
	require.Zero(t, state.ImageUsedToday)
	require.NoError(t, s.SubmitImage(ctx, uid, request, models))
	settings.Mode, settings.Model = "off", ""
	require.NoError(t, s.SetImageSettings(ctx, uid, settings, nil))
	request.RequestID = uuid.NewString()
	require.ErrorIs(t, s.SubmitImage(ctx, uid, request, models), service.ErrPhoneImageDisabled)
	state, err = s.State(ctx, uid)
	require.NoError(t, err)
	require.Equal(t, 1, state.ImageUsedToday)
}
