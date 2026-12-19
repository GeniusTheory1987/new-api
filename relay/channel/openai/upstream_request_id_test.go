package openai

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/relaykit/types"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func newUpstreamRequestIDTestContext() (*gin.Context, *httptest.ResponseRecorder) {
	recorder := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(recorder)
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/chat/completions", nil)
	return c, recorder
}

func TestOpenaiHandler_CapturesUpstreamResponseID(t *testing.T) {
	c, _ := newUpstreamRequestIDTestContext()
	info, err := relaycommon.GenRelayInfo(c, types.RelayFormatOpenAI, &dto.GeneralOpenAIRequest{Model: "gpt-4o"}, nil)
	require.NoError(t, err)
	info.ChannelMeta = &relaycommon.ChannelMeta{UpstreamModelName: "gpt-4o"}

	body := `{"id":"chatcmpl-nonstream-1","object":"chat.completion","created":1700000000,"model":"gpt-4o","choices":[{"index":0,"message":{"role":"assistant","content":"hi"},"finish_reason":"stop"}],"usage":{"prompt_tokens":5,"completion_tokens":2,"total_tokens":7}}`
	resp := &http.Response{
		StatusCode: http.StatusOK,
		Header:     http.Header{},
		Body:       io.NopCloser(strings.NewReader(body)),
	}

	usage, apiErr := OpenaiHandler(c, info, resp)
	require.Nil(t, apiErr)
	require.NotNil(t, usage)
	assert.Equal(t, "chatcmpl-nonstream-1", c.GetString(common.UpstreamRequestIdKey))
}

func TestOpenaiHandler_DoesNotOverwriteExistingUpstreamRequestID(t *testing.T) {
	c, _ := newUpstreamRequestIDTestContext()
	c.Set(common.UpstreamRequestIdKey, "header-request-id")
	info, err := relaycommon.GenRelayInfo(c, types.RelayFormatOpenAI, &dto.GeneralOpenAIRequest{Model: "gpt-4o"}, nil)
	require.NoError(t, err)
	info.ChannelMeta = &relaycommon.ChannelMeta{UpstreamModelName: "gpt-4o"}

	body := `{"id":"chatcmpl-nonstream-2","object":"chat.completion","created":1700000000,"model":"gpt-4o","choices":[{"index":0,"message":{"role":"assistant","content":"hi"},"finish_reason":"stop"}],"usage":{"prompt_tokens":5,"completion_tokens":2,"total_tokens":7}}`
	resp := &http.Response{
		StatusCode: http.StatusOK,
		Header:     http.Header{},
		Body:       io.NopCloser(strings.NewReader(body)),
	}

	_, apiErr := OpenaiHandler(c, info, resp)
	require.Nil(t, apiErr)
	assert.Equal(t, "header-request-id", c.GetString(common.UpstreamRequestIdKey))
}

func TestOpenaiHandler_MissingResponseIDLeavesContextUnchanged(t *testing.T) {
	t.Run("empty context stays empty", func(t *testing.T) {
		c, _ := newUpstreamRequestIDTestContext()
		info, err := relaycommon.GenRelayInfo(c, types.RelayFormatOpenAI, &dto.GeneralOpenAIRequest{Model: "gpt-4o"}, nil)
		require.NoError(t, err)
		info.ChannelMeta = &relaycommon.ChannelMeta{UpstreamModelName: "gpt-4o"}

		body := `{"object":"chat.completion","created":1700000000,"model":"gpt-4o","choices":[{"index":0,"message":{"role":"assistant","content":"hi"},"finish_reason":"stop"}],"usage":{"prompt_tokens":5,"completion_tokens":2,"total_tokens":7}}`
		resp := &http.Response{
			StatusCode: http.StatusOK,
			Header:     http.Header{},
			Body:       io.NopCloser(strings.NewReader(body)),
		}

		_, apiErr := OpenaiHandler(c, info, resp)
		require.Nil(t, apiErr)
		assert.Equal(t, "", c.GetString(common.UpstreamRequestIdKey))
	})

	t.Run("existing context is not cleared", func(t *testing.T) {
		c, _ := newUpstreamRequestIDTestContext()
		c.Set(common.UpstreamRequestIdKey, "header-request-id")
		info, err := relaycommon.GenRelayInfo(c, types.RelayFormatOpenAI, &dto.GeneralOpenAIRequest{Model: "gpt-4o"}, nil)
		require.NoError(t, err)
		info.ChannelMeta = &relaycommon.ChannelMeta{UpstreamModelName: "gpt-4o"}

		body := `{"id":"","object":"chat.completion","created":1700000000,"model":"gpt-4o","choices":[{"index":0,"message":{"role":"assistant","content":"hi"},"finish_reason":"stop"}],"usage":{"prompt_tokens":5,"completion_tokens":2,"total_tokens":7}}`
		resp := &http.Response{
			StatusCode: http.StatusOK,
			Header:     http.Header{},
			Body:       io.NopCloser(strings.NewReader(body)),
		}

		_, apiErr := OpenaiHandler(c, info, resp)
		require.Nil(t, apiErr)
		assert.Equal(t, "header-request-id", c.GetString(common.UpstreamRequestIdKey))
	})
}

func runStreamUpstreamRequestIDTest(t *testing.T, initialID string, chunks ...string) *gin.Context {
	t.Helper()
	oldTimeout := constant.StreamingTimeout
	constant.StreamingTimeout = 30
	t.Cleanup(func() { constant.StreamingTimeout = oldTimeout })

	c, _ := newUpstreamRequestIDTestContext()
	if initialID != "" {
		c.Set(common.UpstreamRequestIdKey, initialID)
	}
	stream := true
	info, err := relaycommon.GenRelayInfo(c, types.RelayFormatOpenAI, &dto.GeneralOpenAIRequest{Model: "gpt-4o", Stream: &stream}, nil)
	require.NoError(t, err)
	info.ChannelMeta = &relaycommon.ChannelMeta{UpstreamModelName: "gpt-4o"}
	info.DisablePing = true

	body := strings.Join(chunks, "\n\n") + "\n\n"
	usage, apiErr := OaiStreamHandler(c, info, &http.Response{Body: io.NopCloser(strings.NewReader(body))})
	require.Nil(t, apiErr)
	require.NotNil(t, usage)
	return c
}

func TestOaiStreamHandler_CapturesUpstreamIDFromFirstChunk(t *testing.T) {
	c := runStreamUpstreamRequestIDTest(t, "",
		`data: {"id":"chatcmpl-stream-1","object":"chat.completion.chunk","created":1700000000,"model":"gpt-4o","choices":[{"index":0,"delta":{"role":"assistant","content":"Hel"},"finish_reason":null}]}`,
		`data: {"id":"chatcmpl-stream-1","object":"chat.completion.chunk","created":1700000000,"model":"gpt-4o","choices":[{"index":0,"delta":{"content":"lo"},"finish_reason":null}]}`,
		`data: {"id":"","object":"chat.completion.chunk","created":1700000000,"model":"gpt-4o","choices":[{"index":0,"delta":{},"finish_reason":"stop"}],"usage":{"prompt_tokens":5,"completion_tokens":2,"total_tokens":7}}`,
		`data: [DONE]`,
	)
	assert.Equal(t, "chatcmpl-stream-1", c.GetString(common.UpstreamRequestIdKey))
}

func TestOaiStreamHandler_CapturesIDWhenOnlyEarlierChunkHasIt(t *testing.T) {
	c := runStreamUpstreamRequestIDTest(t, "",
		`data: {"id":"chatcmpl-stream-early","object":"chat.completion.chunk","created":1700000000,"model":"gpt-4o","choices":[{"index":0,"delta":{"role":"assistant","content":"Hi"},"finish_reason":null}]}`,
		`data: {"object":"chat.completion.chunk","created":1700000000,"model":"gpt-4o","choices":[{"index":0,"delta":{},"finish_reason":"stop"}],"usage":{"prompt_tokens":5,"completion_tokens":2,"total_tokens":7}}`,
		`data: [DONE]`,
	)
	assert.Equal(t, "chatcmpl-stream-early", c.GetString(common.UpstreamRequestIdKey))
}

func TestOaiStreamHandler_DoesNotOverwriteExistingUpstreamRequestID(t *testing.T) {
	c := runStreamUpstreamRequestIDTest(t, "header-request-id",
		`data: {"id":"chatcmpl-stream-2","object":"chat.completion.chunk","created":1700000000,"model":"gpt-4o","choices":[{"index":0,"delta":{"role":"assistant","content":"Hi"},"finish_reason":null}]}`,
		`data: {"id":"chatcmpl-stream-2","object":"chat.completion.chunk","created":1700000000,"model":"gpt-4o","choices":[{"index":0,"delta":{},"finish_reason":"stop"}],"usage":{"prompt_tokens":5,"completion_tokens":2,"total_tokens":7}}`,
		`data: [DONE]`,
	)
	assert.Equal(t, "header-request-id", c.GetString(common.UpstreamRequestIdKey))
}

func TestOaiStreamHandler_MissingIDLeavesContextUnchanged(t *testing.T) {
	t.Run("empty context stays empty", func(t *testing.T) {
		c := runStreamUpstreamRequestIDTest(t, "",
			`data: {"object":"chat.completion.chunk","created":1700000000,"model":"gpt-4o","choices":[{"index":0,"delta":{"role":"assistant","content":"Hi"},"finish_reason":null}]}`,
			`data: {"object":"chat.completion.chunk","created":1700000000,"model":"gpt-4o","choices":[{"index":0,"delta":{},"finish_reason":"stop"}],"usage":{"prompt_tokens":5,"completion_tokens":2,"total_tokens":7}}`,
			`data: [DONE]`,
		)
		assert.Equal(t, "", c.GetString(common.UpstreamRequestIdKey))
	})

	t.Run("existing context is not cleared", func(t *testing.T) {
		c := runStreamUpstreamRequestIDTest(t, "header-request-id",
			`data: {"id":"","object":"chat.completion.chunk","created":1700000000,"model":"gpt-4o","choices":[{"index":0,"delta":{"role":"assistant","content":"Hi"},"finish_reason":null}]}`,
			`data: {"id":"","object":"chat.completion.chunk","created":1700000000,"model":"gpt-4o","choices":[{"index":0,"delta":{},"finish_reason":"stop"}],"usage":{"prompt_tokens":5,"completion_tokens":2,"total_tokens":7}}`,
			`data: [DONE]`,
		)
		assert.Equal(t, "header-request-id", c.GetString(common.UpstreamRequestIdKey))
	})
}
