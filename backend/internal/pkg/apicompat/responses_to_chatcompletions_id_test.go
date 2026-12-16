package apicompat

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestResponsesToChatCompletions_NormalizesIDPrefix(t *testing.T) {
	tests := []struct {
		name     string
		rawID    string
		wantID   string
		wantRand bool
	}{
		{
			name:   "resp underscore prefix replaced with chatcmpl dash",
			rawID:  "resp_08615c3fc23a6ffd016b21db03c5b887d0a109677bf3ebcb8a",
			wantID: "chatcmpl-08615c3fc23a6ffd016b21db03c5b887d0a109677bf3ebcb8a",
		},
		{
			name:   "resp dash prefix replaced with chatcmpl dash",
			rawID:  "resp-abc123",
			wantID: "chatcmpl-abc123",
		},
		{
			name:   "existing chatcmpl prefix preserved",
			rawID:  "chatcmpl-existing-123",
			wantID: "chatcmpl-existing-123",
		},
		{
			name:   "anthropic msg prefix wrapped with chatcmpl dash",
			rawID:  "msg_01XYZ",
			wantID: "chatcmpl-msg_01XYZ",
		},
		{
			name:   "arbitrary non-empty id prefixed with chatcmpl dash",
			rawID:  "custom_id",
			wantID: "chatcmpl-custom_id",
		},
		{
			name:     "empty id generates random chatcmpl hex id",
			rawID:    "",
			wantRand: true,
		},
		{
			name:     "whitespace id generates random chatcmpl hex id",
			rawID:    "   ",
			wantRand: true,
		},
		{
			name:     "bare resp underscore generates random chatcmpl hex id",
			rawID:    "resp_",
			wantRand: true,
		},
		{
			name:     "bare resp dash generates random chatcmpl hex id",
			rawID:    "resp-",
			wantRand: true,
		},
		{
			name:     "bare chatcmpl dash generates random chatcmpl hex id",
			rawID:    "chatcmpl-",
			wantRand: true,
		},
		{
			name:     "bare chatcmpl dash with trailing whitespace generates random chatcmpl hex id",
			rawID:    "chatcmpl-   ",
			wantRand: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			resp := &ResponsesResponse{
				ID:     tt.rawID,
				Status: "completed",
				Output: []ResponsesOutput{{
					Type: "message",
					Role: "assistant",
					Content: []ResponsesContentPart{{
						Type: "output_text",
						Text: "ok",
					}},
				}},
			}
			got := ResponsesToChatCompletions(resp, "gpt-6-astra")
			require.NotNil(t, got)
			require.True(t, strings.HasPrefix(got.ID, "chatcmpl-"), "id=%q", got.ID)
			if tt.wantRand {
				require.Greater(t, len(got.ID), len("chatcmpl-"))
				return
			}
			require.Equal(t, tt.wantID, got.ID)
		})
	}
}

func TestResponsesEventToChatChunks_NormalizesIDPrefix(t *testing.T) {
	t.Run("normalizes response.created ID across all chunks", func(t *testing.T) {
		state := NewResponsesEventToChatState()
		state.Model = "gpt-6-astra"
		state.IncludeUsage = true

		events := []*ResponsesStreamEvent{
			{
				Type:     "response.created",
				Response: &ResponsesResponse{ID: "resp_08615c3fc23a6ffd016b21db03c5b887d0a109677bf3ebcb8a"},
			},
			{
				Type:  "response.output_text.delta",
				Delta: "hello",
			},
			{
				Type: "response.completed",
				Response: &ResponsesResponse{
					ID:     "resp_08615c3fc23a6ffd016b21db03c5b887d0a109677bf3ebcb8a",
					Status: "completed",
					Usage:  &ResponsesUsage{InputTokens: 3, OutputTokens: 1, TotalTokens: 4},
				},
			},
		}

		var chunks []ChatCompletionsChunk
		for _, evt := range events {
			chunks = append(chunks, ResponsesEventToChatChunks(evt, state)...)
		}
		require.Len(t, chunks, 4)
		for _, chunk := range chunks {
			require.Equal(t, "chatcmpl-08615c3fc23a6ffd016b21db03c5b887d0a109677bf3ebcb8a", chunk.ID)
		}
	})

	t.Run("missing or whitespace response.created ID keeps generated chatcmpl id", func(t *testing.T) {
		state := NewResponsesEventToChatState()
		state.Model = "gpt-6-astra"

		var chunks []ChatCompletionsChunk
		chunks = append(chunks, ResponsesEventToChatChunks(&ResponsesStreamEvent{
			Type:     "response.created",
			Response: &ResponsesResponse{ID: "   "},
		}, state)...)
		chunks = append(chunks, ResponsesEventToChatChunks(&ResponsesStreamEvent{
			Type:  "response.output_text.delta",
			Delta: "hi",
		}, state)...)
		chunks = append(chunks, ResponsesEventToChatChunks(&ResponsesStreamEvent{
			Type:     "response.completed",
			Response: &ResponsesResponse{Status: "completed"},
		}, state)...)

		require.Len(t, chunks, 3)
		for _, chunk := range chunks {
			require.True(t, strings.HasPrefix(chunk.ID, "chatcmpl-"), "id=%q", chunk.ID)
			require.Equal(t, chunks[0].ID, chunk.ID)
		}
	})

	t.Run("stream without response.created keeps generated chatcmpl id", func(t *testing.T) {
		state := NewResponsesEventToChatState()
		state.Model = "gpt-6-astra"

		chunks := append(
			ResponsesEventToChatChunks(&ResponsesStreamEvent{Type: "response.output_text.delta", Delta: "hi"}, state),
			FinalizeResponsesChatStream(state)...,
		)
		require.Len(t, chunks, 2)
		for _, chunk := range chunks {
			require.True(t, strings.HasPrefix(chunk.ID, "chatcmpl-"), "id=%q", chunk.ID)
			require.Equal(t, chunks[0].ID, chunk.ID)
		}
	})

	t.Run("stream without response.created and ID only on response.completed keeps initial chatcmpl id consistent", func(t *testing.T) {
		state := NewResponsesEventToChatState()
		state.Model = "gpt-6-astra"
		state.IncludeUsage = true
		initialID := state.ID
		require.True(t, strings.HasPrefix(initialID, "chatcmpl-"), "initialID=%q", initialID)

		var chunks []ChatCompletionsChunk
		chunks = append(chunks, ResponsesEventToChatChunks(&ResponsesStreamEvent{
			Type:  "response.output_text.delta",
			Delta: "hi",
		}, state)...)
		chunks = append(chunks, ResponsesEventToChatChunks(&ResponsesStreamEvent{
			Type: "response.completed",
			Response: &ResponsesResponse{
				ID:     "resp_only_on_completed",
				Status: "completed",
				Usage:  &ResponsesUsage{InputTokens: 2, OutputTokens: 1, TotalTokens: 3},
			},
		}, state)...)

		require.Len(t, chunks, 3)
		for _, chunk := range chunks {
			require.Equal(t, initialID, chunk.ID)
			require.True(t, strings.HasPrefix(chunk.ID, "chatcmpl-"), "id=%q", chunk.ID)
		}
	})
}
