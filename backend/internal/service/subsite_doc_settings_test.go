package service

import (
	"context"
	"strings"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/stretchr/testify/require"
)

func TestSanitizeSubsiteDocURL(t *testing.T) {
	validCases := []string{
		"",
		"   ",
		"https://docs.partner.example.org/guide",
		"https://docs.partner.example.org/api?lang=zh#start",
		"/docs?page=quick-start",
		"/docs?page=claude-code#install",
	}
	for _, tc := range validCases {
		got, err := SanitizeSubsiteDocURL(tc)
		require.NoError(t, err, "expected valid doc URL: %q", tc)
		require.Equal(t, strings.TrimSpace(tc), got)
	}

	invalidCases := []string{
		"http://docs.partner.example.org/insecure",
		"javascript:alert(1)",
		"java\tscript:alert(1)",
		"javascript&#58;alert(1)",
		"vbscript:msgbox(1)",
		"data:text/html,<script>alert(1)</script>",
		"//evil.example.org/docs",
		"/\\evil.example.org/docs",
		"/docs?next=javascript:alert(1)",
		"/docs\r\nSet-Cookie: a=b",
		"https://user:pass@docs.partner.example.org/guide",
		"https://127.0.0.1/docs",
		"https://docs.partner.example.org/logo.svg",
		"https://docs.partner.example.org/<script>",
		"https://docs.partner.example.org/" + strings.Repeat("a", SubsiteMaxDocURLBytes),
	}
	for _, tc := range invalidCases {
		got, err := SanitizeSubsiteDocURL(tc)
		require.ErrorIs(t, err, ErrSubsiteDocURLInvalid, "expected invalid doc URL: %q", tc)
		require.Empty(t, got)
	}
}

func TestSanitizeSubsiteDocURLForPublic(t *testing.T) {
	mainURLs := []string{"https://main.example.com", "https://api.main.example.com"}

	require.Equal(t, "", SanitizeSubsiteDocURLForPublic("https://docs.main.example.com/guide", mainURLs...))
	require.Equal(t, "", SanitizeSubsiteDocURLForPublic("https://main.example.com/docs", mainURLs...))
	require.Equal(t, "", SanitizeSubsiteDocURLForPublic("javascript:alert(1)", mainURLs...))
	require.Equal(t, "/docs?page=agent-setup", SanitizeSubsiteDocURLForPublic("/docs?page=agent-setup", mainURLs...))
	require.Equal(t, "https://docs.partner.example.org", SanitizeSubsiteDocURLForPublic("https://docs.partner.example.org", mainURLs...))
}

type subsiteDocSettingRepoStub struct {
	SettingRepository
	values map[string]string
}

func (r *subsiteDocSettingRepoStub) GetMultiple(_ context.Context, keys []string) (map[string]string, error) {
	out := make(map[string]string, len(keys))
	for _, k := range keys {
		if v, ok := r.values[k]; ok {
			out[k] = v
		}
	}
	return out, nil
}

func (r *subsiteDocSettingRepoStub) GetValue(_ context.Context, key string) (string, error) {
	if v, ok := r.values[key]; ok {
		return v, nil
	}
	return "", ErrSettingNotFound
}

func TestGetPublicSettings_SubsiteDocSettings(t *testing.T) {
	settingRepo := &subsiteDocSettingRepoStub{
		values: map[string]string{
			SettingKeySiteName:    "Main Platform",
			SettingKeyFrontendURL: "https://main.example.com",
			SettingKeyAPIBaseURL:  "https://api.main.example.com",
			SettingKeyDocURL:      "https://docs.main.example.com",
		},
	}
	settingSvc := NewSettingService(settingRepo, &config.Config{})

	// 1. Subsite without custom doc_url/doc_content must NOT inherit main-site doc_url.
	tenantEmpty := &SubsiteTenant{
		ID:           10,
		Status:       SubsiteStatusActive,
		Domain:       "sub.example.org",
		DomainStatus: SubsiteDomainStatusActive,
		SiteName:     "SubBrand",
	}
	pubEmpty, err := settingSvc.GetPublicSettings(WithSubsiteTenant(context.Background(), tenantEmpty))
	require.NoError(t, err)
	require.Empty(t, pubEmpty.DocURL)
	require.Empty(t, pubEmpty.DocContent)

	// 2. Subsite with custom https doc_url and doc_content exposes both cleanly.
	tenantCustom := &SubsiteTenant{
		ID:           11,
		Status:       SubsiteStatusActive,
		Domain:       "sub2.example.org",
		DomainStatus: SubsiteDomainStatusActive,
		SiteName:     "SubTwo",
		DocURL:       "https://docs.sub2.example.org",
		DocContent:   "### SubTwo Guide",
	}
	pubCustom, err := settingSvc.GetPublicSettings(WithSubsiteTenant(context.Background(), tenantCustom))
	require.NoError(t, err)
	require.Equal(t, "https://docs.sub2.example.org", pubCustom.DocURL)
	require.Equal(t, "### SubTwo Guide", pubCustom.DocContent)

	// 3. Subsite pointing doc_url at main-site host is stripped defensively.
	tenantMainLeak := &SubsiteTenant{
		ID:           12,
		Status:       SubsiteStatusActive,
		Domain:       "sub3.example.org",
		DomainStatus: SubsiteDomainStatusActive,
		SiteName:     "SubThree",
		DocURL:       "https://docs.main.example.com/secret",
	}
	pubLeak, err := settingSvc.GetPublicSettings(WithSubsiteTenant(context.Background(), tenantMainLeak))
	require.NoError(t, err)
	require.Empty(t, pubLeak.DocURL)
}
