package claudemessages

import (
	"context"
	"testing"

	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/relaykit/relayconvert/convmeta"
	"github.com/samber/lo"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestClaudeMessagesRequestToOpenAIChatToolResultContent(t *testing.T) {
	const imageData = "iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mP8z8BQDwAEhQGAhKmMIQAAAABJRU5ErkJggg=="
	const dataURL = "data:image/png;base64," + imageData
	imageBlock := dto.ClaudeMediaMessage{
		Type:   "image",
		Source: &dto.ClaudeMessageSource{Type: "base64", MediaType: "image/png", Data: imageData},
	}
	textBlock := func(text string) dto.ClaudeMediaMessage {
		return dto.ClaudeMediaMessage{Type: "text", Text: lo.ToPtr(text)}
	}

	tests := []struct {
		name        string
		content     any
		wantContent string
		wantImages  []string
	}{
		{
			name:        "string passes through",
			content:     "done",
			wantContent: "done",
		},
		{
			name:        "text and image keep text on tool message",
			content:     []dto.ClaudeMediaMessage{textBlock("screenshot taken"), imageBlock},
			wantContent: "screenshot taken",
			wantImages:  []string{dataURL},
		},
		{
			name:        "image only uses placeholder",
			content:     []dto.ClaudeMediaMessage{imageBlock},
			wantContent: "[image]",
			wantImages:  []string{dataURL},
		},
		{
			name: "url image source is forwarded as is",
			content: []dto.ClaudeMediaMessage{{
				Type:   "image",
				Source: &dto.ClaudeMessageSource{Type: "url", Url: "https://example.com/shot.png"},
			}},
			wantContent: "[image]",
			wantImages:  []string{"https://example.com/shot.png"},
		},
		{
			name:        "text blocks join with newline",
			content:     []dto.ClaudeMediaMessage{textBlock("first"), textBlock(""), textBlock("second")},
			wantContent: "first\nsecond",
		},
		{
			name:        "unknown block keeps whole array",
			content:     []dto.ClaudeMediaMessage{textBlock("see doc"), {Type: "document", Data: "opaque"}},
			wantContent: `[{"type":"text","text":"see doc"},{"type":"document","data":"opaque"}]`,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := ClaudeMessagesRequestToOpenAIChat(context.Background(), dto.ClaudeRequest{
				Model:     "claude-test",
				MaxTokens: lo.ToPtr(uint(64)),
				Messages: []dto.ClaudeMessage{
					{Role: "user", Content: "take a screenshot"},
					{Role: "assistant", Content: []dto.ClaudeMediaMessage{
						{Type: "tool_use", Id: "toolu_1", Name: "screenshot", Input: map[string]any{}},
					}},
					{Role: "user", Content: []dto.ClaudeMediaMessage{
						{Type: "tool_result", ToolUseId: "toolu_1", Content: tt.content},
						textBlock("what do you see?"),
					}},
				},
			}, &convmeta.Values{})
			require.NoError(t, err)

			require.Len(t, got.Messages, 4)
			tool := got.Messages[2]
			assert.Equal(t, "tool", tool.Role)
			assert.Equal(t, "toolu_1", tool.ToolCallId)
			if tt.wantImages == nil && tt.wantContent[0] == '[' {
				assert.JSONEq(t, tt.wantContent, tool.StringContent())
			} else {
				assert.Equal(t, tt.wantContent, tool.StringContent())
			}

			user := got.Messages[3]
			assert.Equal(t, "user", user.Role)
			parts := user.ParseContent()
			require.Len(t, parts, len(tt.wantImages)+1)
			for i, wantURL := range tt.wantImages {
				assert.Equal(t, dto.ContentTypeImageURL, parts[i].Type)
				require.NotNil(t, parts[i].GetImageMedia())
				assert.Equal(t, wantURL, parts[i].GetImageMedia().Url)
			}
			assert.Equal(t, dto.ContentTypeText, parts[len(parts)-1].Type)
			assert.Equal(t, "what do you see?", parts[len(parts)-1].Text)
		})
	}
}

func TestClaudeMessagesRequestToOpenAIChatFlattensAssistantTextContent(t *testing.T) {
	textBlock := func(text string) dto.ClaudeMediaMessage {
		return dto.ClaudeMediaMessage{Type: "text", Text: lo.ToPtr(text)}
	}

	t.Run("single text block becomes string content", func(t *testing.T) {
		got, err := ClaudeMessagesRequestToOpenAIChat(context.Background(), dto.ClaudeRequest{
			Model:     "claude-test",
			MaxTokens: lo.ToPtr(uint(64)),
			Messages: []dto.ClaudeMessage{
				{Role: "user", Content: "hello"},
				{Role: "assistant", Content: []dto.ClaudeMediaMessage{textBlock("hi there")}},
			},
		}, &convmeta.Values{})
		require.NoError(t, err)
		require.Len(t, got.Messages, 2)
		assistant := got.Messages[1]
		assert.Equal(t, "assistant", assistant.Role)
		assert.True(t, assistant.IsStringContent())
		assert.Equal(t, "hi there", assistant.StringContent())
	})

	t.Run("multiple text blocks join with newline skipping empty", func(t *testing.T) {
		got, err := ClaudeMessagesRequestToOpenAIChat(context.Background(), dto.ClaudeRequest{
			Model:     "claude-test",
			MaxTokens: lo.ToPtr(uint(64)),
			Messages: []dto.ClaudeMessage{
				{Role: "user", Content: "explain"},
				{Role: "assistant", Content: []dto.ClaudeMediaMessage{
					textBlock("first"),
					textBlock(""),
					textBlock("second"),
					{Type: "input_text", Text: lo.ToPtr("third")},
				}},
			},
		}, &convmeta.Values{})
		require.NoError(t, err)
		require.Len(t, got.Messages, 2)
		assistant := got.Messages[1]
		assert.True(t, assistant.IsStringContent())
		assert.Equal(t, "first\nsecond\nthird", assistant.StringContent())
	})

	t.Run("user assistant user multi-turn flattens assistant content", func(t *testing.T) {
		got, err := ClaudeMessagesRequestToOpenAIChat(context.Background(), dto.ClaudeRequest{
			Model:     "claude-test",
			MaxTokens: lo.ToPtr(uint(64)),
			Messages: []dto.ClaudeMessage{
				{Role: "user", Content: []dto.ClaudeMediaMessage{textBlock("question")}},
				{Role: "assistant", Content: []dto.ClaudeMediaMessage{textBlock("part one"), textBlock("part two")}},
				{Role: "user", Content: "follow-up"},
			},
		}, &convmeta.Values{})
		require.NoError(t, err)
		require.Len(t, got.Messages, 3)
		assert.Equal(t, []string{"user", "assistant", "user"}, []string{got.Messages[0].Role, got.Messages[1].Role, got.Messages[2].Role})
		assert.True(t, got.Messages[1].IsStringContent())
		assert.Equal(t, "part one\npart two", got.Messages[1].StringContent())
		assert.Equal(t, "follow-up", got.Messages[2].StringContent())
	})
}

func TestClaudeMessagesRequestToOpenAIChatKeepsNonTextAssistantArrays(t *testing.T) {
	const imageData = "iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mP8z8BQDwAEhQGAhKmMIQAAAABJRU5ErkJggg=="

	t.Run("assistant text and tool_use keeps tool calls and array content", func(t *testing.T) {
		got, err := ClaudeMessagesRequestToOpenAIChat(context.Background(), dto.ClaudeRequest{
			Model:     "claude-test",
			MaxTokens: lo.ToPtr(uint(64)),
			Messages: []dto.ClaudeMessage{
				{Role: "user", Content: "take a screenshot"},
				{Role: "assistant", Content: []dto.ClaudeMediaMessage{
					{Type: "text", Text: lo.ToPtr("Let me look.")},
					{Type: "tool_use", Id: "toolu_1", Name: "screenshot", Input: map[string]any{}},
				}},
			},
		}, &convmeta.Values{})
		require.NoError(t, err)
		require.Len(t, got.Messages, 2)
		assistant := got.Messages[1]
		assert.Equal(t, "assistant", assistant.Role)
		assert.False(t, assistant.IsStringContent())
		assert.Len(t, assistant.ParseToolCalls(), 1)
		assert.Equal(t, "toolu_1", assistant.ParseToolCalls()[0].ID)
		parts := assistant.ParseContent()
		require.Len(t, parts, 1)
		assert.Equal(t, dto.ContentTypeText, parts[0].Type)
		assert.Equal(t, "Let me look.", parts[0].Text)
	})

	t.Run("assistant text and image keeps media content array", func(t *testing.T) {
		got, err := ClaudeMessagesRequestToOpenAIChat(context.Background(), dto.ClaudeRequest{
			Model:     "claude-test",
			MaxTokens: lo.ToPtr(uint(64)),
			Messages: []dto.ClaudeMessage{
				{Role: "user", Content: "describe"},
				{Role: "assistant", Content: []dto.ClaudeMediaMessage{
					{Type: "text", Text: lo.ToPtr("An image:")},
					{Type: "image", Source: &dto.ClaudeMessageSource{Type: "base64", MediaType: "image/png", Data: imageData}},
				}},
			},
		}, &convmeta.Values{})
		require.NoError(t, err)
		require.Len(t, got.Messages, 2)
		assistant := got.Messages[1]
		assert.False(t, assistant.IsStringContent())
		assert.IsType(t, []dto.MediaContent{}, assistant.Content)
		parts := assistant.ParseContent()
		require.Len(t, parts, 2)
		assert.Equal(t, dto.ContentTypeText, parts[0].Type)
		assert.Equal(t, dto.ContentTypeImageURL, parts[1].Type)
		require.NotNil(t, parts[1].GetImageMedia())
		assert.Equal(t, "data:image/png;base64,"+imageData, parts[1].GetImageMedia().Url)
	})
}

func TestClaudeMessagesRequestToOpenAIChatKeepsParallelToolResultsContiguous(t *testing.T) {
	const dataURL = "data:image/png;base64,iVBORw0KGgo="
	got, err := ClaudeMessagesRequestToOpenAIChat(context.Background(), dto.ClaudeRequest{
		Model:     "claude-test",
		MaxTokens: lo.ToPtr(uint(64)),
		Messages: []dto.ClaudeMessage{
			{Role: "user", Content: "screenshot and read the note"},
			{Role: "assistant", Content: []dto.ClaudeMediaMessage{
				{Type: "text", Text: lo.ToPtr("Let me look.")},
				{Type: "tool_use", Id: "toolu_shot", Name: "screenshot", Input: map[string]any{}},
				{Type: "tool_use", Id: "toolu_read", Name: "read_file", Input: map[string]any{"path": "note.txt"}},
			}},
			{Role: "user", Content: []dto.ClaudeMediaMessage{
				{Type: "tool_result", ToolUseId: "toolu_shot", Content: []dto.ClaudeMediaMessage{{
					Type:   "image",
					Source: &dto.ClaudeMessageSource{Type: "base64", MediaType: "image/png", Data: "iVBORw0KGgo="},
				}}},
				{Type: "tool_result", ToolUseId: "toolu_read", Content: "note contents"},
			}},
		},
	}, &convmeta.Values{})
	require.NoError(t, err)

	roles := make([]string, 0, len(got.Messages))
	for _, message := range got.Messages {
		roles = append(roles, message.Role)
	}
	assert.Equal(t, []string{"user", "assistant", "tool", "tool", "user"}, roles)
	assert.Len(t, got.Messages[1].ParseToolCalls(), 2)
	assert.Equal(t, "[image]", got.Messages[2].StringContent())
	assert.Equal(t, "toolu_shot", got.Messages[2].ToolCallId)
	assert.Equal(t, "note contents", got.Messages[3].StringContent())
	assert.NotContains(t, got.Messages[2].StringContent()+got.Messages[3].StringContent(), "base64")

	parts := got.Messages[4].ParseContent()
	require.Len(t, parts, 1)
	assert.Equal(t, dto.ContentTypeImageURL, parts[0].Type)
	require.NotNil(t, parts[0].GetImageMedia())
	assert.Equal(t, dataURL, parts[0].GetImageMedia().Url)
}
