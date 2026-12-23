//go:build unit

package service

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestNormalizeBulkOpenAIEndpointCapabilities(t *testing.T) {
	t.Run("default pair normalizes to nil", func(t *testing.T) {
		got, includeChat, err := normalizeBulkOpenAIEndpointCapabilities([]string{"embeddings", "chat_completions"})
		require.NoError(t, err)
		require.Nil(t, got)
		require.True(t, includeChat)
	})

	t.Run("video-only pair is preserved in canonical order", func(t *testing.T) {
		got, includeChat, err := normalizeBulkOpenAIEndpointCapabilities([]any{"minimax_h3", "seedance"})
		require.NoError(t, err)
		require.Equal(t, []string{"seedance", "minimax_h3"}, got)
		require.False(t, includeChat)
	})

	t.Run("chat plus seedance is preserved and not collapsed to nil", func(t *testing.T) {
		got, includeChat, err := normalizeBulkOpenAIEndpointCapabilities([]string{"seedance", "chat_completions"})
		require.NoError(t, err)
		require.Equal(t, []string{"chat_completions", "seedance"}, got)
		require.True(t, includeChat)
	})

	t.Run("all four capabilities are preserved in canonical order", func(t *testing.T) {
		got, includeChat, err := normalizeBulkOpenAIEndpointCapabilities([]string{"minimax_h3", "embeddings", "seedance", "chat_completions"})
		require.NoError(t, err)
		require.Equal(t, []string{"chat_completions", "embeddings", "seedance", "minimax_h3"}, got)
		require.True(t, includeChat)
	})

	t.Run("single video capability is preserved", func(t *testing.T) {
		for _, capName := range []string{"seedance", "minimax_h3"} {
			got, includeChat, err := normalizeBulkOpenAIEndpointCapabilities([]string{capName})
			require.NoError(t, err)
			require.Equal(t, []string{capName}, got)
			require.False(t, includeChat)
		}
	})

	t.Run("invalid values and empty slices are rejected", func(t *testing.T) {
		for _, raw := range []any{[]string{}, []string{"unknown"}, []any{123}} {
			_, _, err := normalizeBulkOpenAIEndpointCapabilities(raw)
			require.Error(t, err)
			require.Contains(t, err.Error(), "minimax_h3")
		}
	})
}
