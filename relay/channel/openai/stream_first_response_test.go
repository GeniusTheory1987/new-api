package openai

import (
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/relaykit/types"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestHasOpenAIStreamOutput(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		data string
		want bool
	}{
		{
			name: "role and empty content keepalive chunk",
			data: `{"id":"chatcmpl-1","object":"chat.completion.chunk","created":1700000005,"model":"gpt-4o","choices":[{"index":0,"delta":{"role":"assistant","content":""},"finish_reason":null}]}`,
			want: false,
		},
		{
			name: "role only chunk",
			data: `{"id":"chatcmpl-1","object":"chat.completion.chunk","created":1700000000,"model":"gpt-4o","choices":[{"index":0,"delta":{"role":"assistant"}}]}`,
			want: false,
		},
		{
			name: "null content and empty tool calls",
			data: `{"choices":[{"index":0,"delta":{"role":"assistant","content":null,"reasoning_content":null,"tool_calls":[]},"finish_reason":null}]}`,
			want: false,
		},
		{
			name: "usage only chunk with empty choices",
			data: `{"id":"chatcmpl-1","choices":[],"usage":{"prompt_tokens":100,"completion_tokens":0,"total_tokens":100}}`,
			want: false,
		},
		{
			name: "zero output content filter terminal chunk",
			data: `{"choices":[{"index":0,"delta":{"content":""},"finish_reason":"content_filter"}],"usage":{"prompt_tokens":100,"completion_tokens":0,"total_tokens":100}}`,
			want: false,
		},
		{
			name: "legacy completions empty text",
			data: `{"choices":[{"index":0,"text":"","finish_reason":null}]}`,
			want: false,
		},
		{
			name: "inline error object",
			data: `{"error":{"message":"upstream failed","type":"server_error"}}`,
			want: false,
		},
		{
			name: "non-json payload",
			data: `not-json`,
			want: false,
		},
		{
			name: "text content token",
			data: `{"choices":[{"index":0,"delta":{"content":"Hello"}}]}`,
			want: true,
		},
		{
			name: "whitespace content token",
			data: `{"choices":[{"index":0,"delta":{"content":" "}}]}`,
			want: true,
		},
		{
			name: "reasoning_content token",
			data: `{"choices":[{"index":0,"delta":{"reasoning_content":"The"}}]}`,
			want: true,
		},
		{
			name: "reasoning alias token",
			data: `{"choices":[{"index":0,"delta":{"reasoning":"Step 1"}}]}`,
			want: true,
		},
		{
			name: "reasoning_details array",
			data: `{"choices":[{"index":0,"delta":{"reasoning_details":[{"type":"reasoning.text","text":"step"}]}}]}`,
			want: true,
		},
		{
			name: "refusal token",
			data: `{"choices":[{"index":0,"delta":{"refusal":"I cannot help with that."}}]}`,
			want: true,
		},
		{
			name: "tool_calls chunk",
			data: `{"choices":[{"index":0,"delta":{"tool_calls":[{"index":0,"id":"call_1","type":"function","function":{"name":"get_weather","arguments":""}}]}}]}`,
			want: true,
		},
		{
			name: "legacy function_call chunk",
			data: `{"choices":[{"index":0,"delta":{"function_call":{"name":"get_weather","arguments":""}}}]}`,
			want: true,
		},
		{
			name: "audio chunk",
			data: `{"choices":[{"index":0,"delta":{"audio":{"id":"audio_1","data":"//uQ"}}}]}`,
			want: true,
		},
		{
			name: "annotations chunk",
			data: `{"choices":[{"index":0,"delta":{"annotations":[{"type":"url_citation"}]}}]}`,
			want: true,
		},
		{
			name: "multimodal content array",
			data: `{"choices":[{"index":0,"delta":{"content":[{"type":"text","text":"Hi"}]}}]}`,
			want: true,
		},
		{
			name: "legacy completions non-empty text",
			data: `{"choices":[{"index":0,"text":"Hello"}]}`,
			want: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			assert.Equal(t, tt.want, hasOpenAIStreamOutput(tt.data))
		})
	}
}

func TestOaiStreamHandler_FirstResponseTimeSkipsEmptyChunks(t *testing.T) {
	oldTimeout := constant.StreamingTimeout
	constant.StreamingTimeout = 30
	t.Cleanup(func() { constant.StreamingTimeout = oldTimeout })

	pr, pw := io.Pipe()
	go func() {
		defer pw.Close()
		_, _ = fmt.Fprint(pw, "data: {\"id\":\"chatcmpl-1\",\"object\":\"chat.completion.chunk\",\"created\":1700000005,\"model\":\"gpt-4o\",\"choices\":[{\"index\":0,\"delta\":{\"role\":\"assistant\",\"content\":\"\"},\"finish_reason\":null}]}\n\n")
		time.Sleep(80 * time.Millisecond)
		_, _ = fmt.Fprint(pw, "data: {\"id\":\"chatcmpl-1\",\"object\":\"chat.completion.chunk\",\"created\":1700000000,\"model\":\"gpt-4o\",\"choices\":[{\"index\":0,\"delta\":{\"reasoning_content\":\"Think\"},\"finish_reason\":null}]}\n\n")
		_, _ = fmt.Fprint(pw, "data: {\"id\":\"chatcmpl-1\",\"object\":\"chat.completion.chunk\",\"created\":1700000000,\"model\":\"gpt-4o\",\"choices\":[{\"index\":0,\"delta\":{\"content\":\"Hello\"},\"finish_reason\":null}]}\n\n")
		_, _ = fmt.Fprint(pw, "data: {\"id\":\"chatcmpl-1\",\"object\":\"chat.completion.chunk\",\"created\":1700000000,\"model\":\"gpt-4o\",\"choices\":[{\"index\":0,\"delta\":{},\"finish_reason\":\"stop\"}],\"usage\":{\"prompt_tokens\":100,\"completion_tokens\":10,\"total_tokens\":110}}\n\n")
		_, _ = fmt.Fprint(pw, "data: [DONE]\n\n")
	}()

	recorder := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(recorder)
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/chat/completions", nil)

	stream := true
	info, err := relaycommon.GenRelayInfo(c, types.RelayFormatOpenAI, &dto.GeneralOpenAIRequest{Model: "gpt-4o", Stream: &stream}, nil)
	require.NoError(t, err)
	info.ChannelMeta = &relaycommon.ChannelMeta{UpstreamModelName: "gpt-4o"}
	info.DisablePing = true

	usage, apiErr := OaiStreamHandler(c, info, &http.Response{Body: pr})
	require.Nil(t, apiErr)
	require.NotNil(t, usage)
	assert.Equal(t, 100, usage.PromptTokens)
	assert.Equal(t, 10, usage.CompletionTokens)
	assert.True(t, info.HasSendResponse())
	assert.GreaterOrEqual(t, info.FirstResponseTime.Sub(info.StartTime), 70*time.Millisecond)
	assert.Contains(t, recorder.Body.String(), `"reasoning_content":"Think"`)
	assert.Contains(t, recorder.Body.String(), `"content":"Hello"`)
}

func TestHasResponsesStreamOutput(t *testing.T) {
	tests := []struct {
		name string
		data string
		want bool
	}{
		{
			name: "response created",
			data: `{"type":"response.created","response":{"id":"resp_1","model":"gpt-4o"}}`,
		},
		{
			name: "response in progress",
			data: `{"type":"response.in_progress","response":{"id":"resp_1","model":"gpt-4o"}}`,
		},
		{
			name: "response completed",
			data: `{"type":"response.completed","response":{"id":"resp_1","status":"completed","usage":{"input_tokens":10,"output_tokens":10,"total_tokens":20}}}`,
		},
		{
			name: "response done",
			data: `{"type":"response.done","response":{"id":"resp_1","status":"completed"}}`,
		},
		{
			name: "response failed",
			data: `{"type":"response.failed","response":{"id":"resp_1","status":"failed"}}`,
		},
		{
			name: "response incomplete",
			data: `{"type":"response.incomplete","response":{"id":"resp_1","status":"incomplete"}}`,
		},
		{
			name: "response error",
			data: `{"type":"response.error","code":"server_error","message":"failed"}`,
		},
		{
			name: "error event",
			data: `{"type":"error","error":{"message":"failed","type":"server_error"}}`,
		},
		{
			name: "missing type",
			data: `{"response":{"id":"resp_1"}}`,
		},
		{
			name: "unknown type",
			data: `{"type":"response.something_else"}`,
		},
		{
			name: "non json payload",
			data: `not-json`,
		},
		{
			name: "empty payload",
			data: ``,
		},
		{
			name: "output text delta",
			data: `{"type":"response.output_text.delta","output_index":0,"content_index":0,"delta":"Hello"}`,
			want: true,
		},
		{
			name: "output text done",
			data: `{"type":"response.output_text.done","output_index":0,"content_index":0,"text":"Hello"}`,
			want: true,
		},
		{
			name: "output text annotation added",
			data: `{"type":"response.output_text.annotation.added","output_index":0,"content_index":0,"annotation":{"type":"url_citation"}}`,
			want: true,
		},
		{
			name: "refusal delta",
			data: `{"type":"response.refusal.delta","output_index":0,"content_index":0,"delta":"I cannot"}`,
			want: true,
		},
		{
			name: "reasoning text delta",
			data: `{"type":"response.reasoning_text.delta","item_id":"rs_1","output_index":0,"content_index":0,"delta":"Step"}`,
			want: true,
		},
		{
			name: "reasoning summary text delta",
			data: `{"type":"response.reasoning_summary_text.delta","item_id":"rs_1","output_index":0,"summary_index":0,"delta":"Plan"}`,
			want: true,
		},
		{
			name: "reasoning summary part added",
			data: `{"type":"response.reasoning_summary_part.added","item_id":"rs_1","output_index":0,"summary_index":0,"part":{"type":"summary_text","text":""}}`,
			want: true,
		},
		{
			name: "function call arguments delta",
			data: `{"type":"response.function_call_arguments.delta","item_id":"fc_1","output_index":0,"delta":"{\"city\":"}`,
			want: true,
		},
		{
			name: "custom tool call input delta",
			data: `{"type":"response.custom_tool_call_input.delta","item_id":"ctc_1","output_index":0,"delta":"query"}`,
			want: true,
		},
		{
			name: "audio delta",
			data: `{"type":"response.audio.delta","item_id":"msg_1","output_index":0,"content_index":0,"delta":"AAAA"}`,
			want: true,
		},
		{
			name: "audio transcript delta",
			data: `{"type":"response.audio_transcript.delta","item_id":"msg_1","output_index":0,"content_index":0,"delta":"Hello"}`,
			want: true,
		},
		{
			name: "output item added",
			data: `{"type":"response.output_item.added","output_index":0,"item":{"type":"message","id":"msg_1","role":"assistant","content":[]}}`,
			want: true,
		},
		{
			name: "output item done",
			data: `{"type":"response.output_item.done","output_index":0,"item":{"type":"message","id":"msg_1","role":"assistant","content":[]}}`,
			want: true,
		},
		{
			name: "content part added",
			data: `{"type":"response.content_part.added","item_id":"msg_1","output_index":0,"content_index":0,"part":{"type":"output_text","text":""}}`,
			want: true,
		},
		{
			name: "content part done",
			data: `{"type":"response.content_part.done","item_id":"msg_1","output_index":0,"content_index":0,"part":{"type":"output_text","text":"Hello"}}`,
			want: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.want, hasResponsesStreamOutput(tt.data))
		})
	}
}

func TestOaiResponsesStreamHandler_FirstResponseTimeSkipsMetadataEvents(t *testing.T) {
	oldTimeout := constant.StreamingTimeout
	constant.StreamingTimeout = 30
	t.Cleanup(func() { constant.StreamingTimeout = oldTimeout })
	gin.SetMode(gin.TestMode)

	created := `{"type":"response.created","response":{"id":"resp_1","model":"gpt-4o"}}`
	inProgress := `{"type":"response.in_progress","response":{"id":"resp_1","model":"gpt-4o"}}`
	completed := `{"type":"response.completed","response":{"id":"resp_1","model":"gpt-4o","status":"completed","usage":{"input_tokens":10,"output_tokens":0,"total_tokens":10}}}`

	for _, tc := range []struct {
		name         string
		events       []string
		wantResponse bool
	}{
		{
			name:   "metadata only leaves first response pending",
			events: []string{created, inProgress, completed},
		},
		{
			name: "output text delta sets first response",
			events: []string{
				created,
				inProgress,
				`{"type":"response.output_text.delta","output_index":0,"content_index":0,"delta":"hello"}`,
				`{"type":"response.output_text.done","output_index":0,"content_index":0,"text":"hello"}`,
				completed,
			},
			wantResponse: true,
		},
		{
			name: "reasoning summary delta sets first response",
			events: []string{
				created,
				inProgress,
				`{"type":"response.reasoning_summary_text.delta","output_index":0,"item_id":"rs_1","delta":"thinking"}`,
				completed,
			},
			wantResponse: true,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			recorder := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(recorder)
			c.Request = httptest.NewRequest(http.MethodPost, "/v1/responses", nil)
			common.SetContextKey(c, constant.ContextKeyRequestStartTime, time.Now().Add(-time.Second))
			stream := true
			info, err := relaycommon.GenRelayInfo(c, types.RelayFormatOpenAIResponses, &dto.OpenAIResponsesRequest{Model: "gpt-4o", Stream: &stream}, nil)
			require.NoError(t, err)
			info.ChannelMeta = &relaycommon.ChannelMeta{UpstreamModelName: "gpt-4o"}
			info.DisablePing = true
			info.SetEstimatePromptTokens(10)
			initialFirstResponseTime := info.FirstResponseTime

			var body strings.Builder
			for _, event := range tc.events {
				body.WriteString("data: " + event + "\n\n")
			}
			resp := &http.Response{
				StatusCode: http.StatusOK,
				Header:     http.Header{"Content-Type": []string{"text/event-stream"}},
				Body:       io.NopCloser(strings.NewReader(body.String())),
			}

			usage, apiErr := OaiResponsesStreamHandler(c, info, resp)

			require.Nil(t, apiErr)
			require.NotNil(t, usage)
			if tc.wantResponse {
				assert.False(t, info.IsFirstResponsePending())
				assert.True(t, info.HasSendResponse())
				assert.True(t, info.FirstResponseTime.After(initialFirstResponseTime))
			} else {
				assert.True(t, info.IsFirstResponsePending())
				assert.False(t, info.HasSendResponse())
				assert.Equal(t, initialFirstResponseTime, info.FirstResponseTime)
			}
		})
	}
}

func TestOaiStreamHandler_ZeroOutputDoesNotSetFirstResponseTime(t *testing.T) {
	oldTimeout := constant.StreamingTimeout
	constant.StreamingTimeout = 30
	t.Cleanup(func() { constant.StreamingTimeout = oldTimeout })

	body := strings.Join([]string{
		`data: {"id":"chatcmpl-2","object":"chat.completion.chunk","created":1700000005,"model":"gpt-4o-mini","choices":[{"index":0,"delta":{"role":"assistant","content":""},"finish_reason":null}]}`,
		`data: {"id":"chatcmpl-2","object":"chat.completion.chunk","created":1700000000,"model":"gpt-4o-mini","choices":[{"index":0,"delta":{"content":""},"finish_reason":"content_filter"}],"usage":{"prompt_tokens":100,"completion_tokens":0,"total_tokens":100}}`,
		`data: [DONE]`,
		``,
	}, "\n\n")

	recorder := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(recorder)
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/chat/completions", nil)

	stream := true
	info, err := relaycommon.GenRelayInfo(c, types.RelayFormatOpenAI, &dto.GeneralOpenAIRequest{Model: "gpt-4o-mini", Stream: &stream}, nil)
	require.NoError(t, err)
	info.ChannelMeta = &relaycommon.ChannelMeta{UpstreamModelName: "gpt-4o-mini"}
	info.DisablePing = true

	usage, apiErr := OaiStreamHandler(c, info, &http.Response{Body: io.NopCloser(strings.NewReader(body))})
	require.Nil(t, apiErr)
	require.NotNil(t, usage)
	assert.Equal(t, 0, usage.CompletionTokens)
	assert.False(t, info.HasSendResponse())
}
