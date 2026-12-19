package relay

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/relaykit/dto"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func newResponsesWSFirstResponseInfo(t *testing.T) *relaycommon.RelayInfo {
	t.Helper()
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/responses", nil)
	common.SetContextKey(c, constant.ContextKeyOriginalModel, "gpt-5.3-codex-spark")
	c.Set(common.RequestIdKey, "responses-ws-first-response")
	info := relaycommon.GenRelayInfoResponses(c, &dto.OpenAIResponsesRequest{Model: "gpt-5.3-codex-spark", Stream: common.GetPointer(true)})
	info.StartTime = time.Now().Add(-time.Minute)
	return info
}

func TestResponsesWSEventHasContent(t *testing.T) {
	for _, tc := range []struct {
		name    string
		payload string
		want    bool
	}{
		{name: "codex-rate-limits", payload: `{"type":"codex.rate_limits","rate_limits":{"primary":{"used_percent":10}}}`, want: false},
		{name: "response-created", payload: `{"type":"response.created","response":{"id":"resp_1","status":"in_progress"}}`, want: false},
		{name: "response-in-progress", payload: `{"type":"response.in_progress","response":{"id":"resp_1","status":"in_progress"}}`, want: false},
		{name: "output-item-added-empty", payload: `{"type":"response.output_item.added","output_index":0,"item":{"type":"message","role":"assistant","content":[]}}`, want: false},
		{name: "output-text-delta", payload: `{"type":"response.output_text.delta","delta":"hello"}`, want: true},
		{name: "output-text-done", payload: `{"type":"response.output_text.done","text":"hello"}`, want: true},
		{name: "reasoning-summary-delta", payload: `{"type":"response.reasoning_summary_text.delta","delta":"thinking"}`, want: true},
		{name: "reasoning-delta", payload: `{"type":"response.reasoning_text.delta","delta":"thinking"}`, want: true},
		{name: "function-call-arguments-delta", payload: `{"type":"response.function_call_arguments.delta","delta":"{\"a\":1}"}`, want: true},
		{name: "function-call-arguments-done", payload: `{"type":"response.function_call_arguments.done","arguments":"{\"a\":1}"}`, want: true},
		{name: "custom-tool-input-delta", payload: `{"type":"response.custom_tool_call_input.delta","delta":"input"}`, want: true},
		{name: "refusal-delta", payload: `{"type":"response.refusal.delta","delta":"no"}`, want: true},
		{name: "output-item-done-tool-call", payload: `{"type":"response.output_item.done","item":{"type":"function_call","call_id":"call_1","name":"lookup","arguments":"{}"}}`, want: true},
		{name: "completed-with-output", payload: `{"type":"response.completed","response":{"id":"resp_1","status":"completed","output":[{"type":"message","content":[{"type":"output_text","text":"hi"}]}]}}`, want: true},
		{name: "completed-metadata-only", payload: `{"type":"response.completed","response":{"id":"resp_1","status":"completed","output":[]}}`, want: false},
		{name: "error-frame", payload: `{"type":"error","message":"upstream failed"}`, want: false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var event struct {
				dto.ResponsesStreamResponse
				StreamID string `json:"stream_id"`
			}
			require.NoError(t, common.Unmarshal([]byte(tc.payload), &event))
			assert.Equal(t, tc.want, responsesWSEventHasContent(event.Type, &event.ResponsesStreamResponse))
		})
	}
}

// runResponsesWSFirstResponseStream mirrors the relay WebSocket event loop's
// validation, first-response timing, and byte-for-byte forwarding for a
// sequence of upstream frames.
func runResponsesWSFirstResponseStream(info *relaycommon.RelayInfo, frames []string) (forwarded [][]byte, pendingAfter []bool) {
	for _, frame := range frames {
		body := []byte(frame)
		var event struct {
			dto.ResponsesStreamResponse
			StreamID string `json:"stream_id"`
		}
		if err := common.Unmarshal(body, &event); err != nil {
			continue
		}
		if event.Type != "error" && event.StreamID != "" && event.StreamID != "test-stream" {
			forwarded = append(forwarded, append([]byte(nil), body...))
			pendingAfter = append(pendingAfter, info.IsFirstResponsePending())
			continue
		}
		if event.Type == "error" {
			forwarded = append(forwarded, append([]byte(nil), body...))
			pendingAfter = append(pendingAfter, info.IsFirstResponsePending())
			continue
		}
		responsesWSMarkFirstResponse(info, event.Type, &event.ResponsesStreamResponse)
		forwarded = append(forwarded, append([]byte(nil), body...))
		pendingAfter = append(pendingAfter, info.IsFirstResponsePending())
	}
	return forwarded, pendingAfter
}

func assertResponsesWSForwardedUnchanged(t *testing.T, frames []string, forwarded [][]byte) {
	t.Helper()
	require.Len(t, forwarded, len(frames))
	for i, frame := range frames {
		assert.Equal(t, []byte(frame), forwarded[i], "frame %d must be forwarded byte-for-byte", i)
	}
}

func TestResponsesWSFirstResponseTimeMetadataFirstThenContent(t *testing.T) {
	info := newResponsesWSFirstResponseInfo(t)
	before := info.FirstResponseTime
	frames := []string{
		`{"type":"codex.rate_limits","rate_limits":{"primary":{"used_percent":10}}}`,
		`{"type":"response.created","response":{"id":"resp_1","status":"in_progress"}}`,
		`{"type":"response.output_text.delta","delta":"hello"}`,
		`{"type":"response.completed","response":{"id":"resp_1","status":"completed","output":[]}}`,
	}
	forwarded, pending := runResponsesWSFirstResponseStream(info, frames)
	assertResponsesWSForwardedUnchanged(t, frames, forwarded)
	require.Len(t, pending, 4)
	assert.True(t, pending[0], "metadata event must not set first-response time")
	assert.True(t, pending[1], "response.created metadata must not set first-response time")
	assert.False(t, pending[2], "content delta must set first-response time")
	assert.False(t, pending[3])
	assert.True(t, info.FirstResponseTime.After(info.StartTime))
	assert.NotEqual(t, before, info.FirstResponseTime)
}

func TestResponsesWSFirstResponseTimeContentFirst(t *testing.T) {
	info := newResponsesWSFirstResponseInfo(t)
	frames := []string{
		`{"type":"response.reasoning_summary_text.delta","delta":"thinking"}`,
		`{"type":"codex.rate_limits","rate_limits":{"primary":{"used_percent":20}}}`,
		`{"type":"response.output_text.delta","delta":"hello"}`,
	}
	forwarded, pending := runResponsesWSFirstResponseStream(info, frames)
	assertResponsesWSForwardedUnchanged(t, frames, forwarded)
	require.Len(t, pending, 3)
	assert.False(t, pending[0], "first content event must set first-response time")
	first := info.FirstResponseTime
	assert.False(t, pending[1])
	assert.False(t, pending[2])
	assert.True(t, first.After(info.StartTime))
	assert.Equal(t, first, info.FirstResponseTime, "later events must not overwrite the first content time")
}

func TestResponsesWSFirstResponseTimeMetadataOnly(t *testing.T) {
	info := newResponsesWSFirstResponseInfo(t)
	before := info.FirstResponseTime
	frames := []string{
		`{"type":"codex.rate_limits","rate_limits":{"primary":{"used_percent":10}}}`,
		`{"type":"response.created","response":{"id":"resp_1","status":"in_progress"}}`,
		`{"type":"response.in_progress","response":{"id":"resp_1","status":"in_progress"}}`,
		`{"type":"response.output_item.added","output_index":0,"item":{"type":"message","role":"assistant","content":[]}}`,
		`{"type":"response.completed","response":{"id":"resp_1","status":"completed","output":[]}}`,
	}
	forwarded, pending := runResponsesWSFirstResponseStream(info, frames)
	assertResponsesWSForwardedUnchanged(t, frames, forwarded)
	for i, stillPending := range pending {
		assert.True(t, stillPending, "metadata-only frame %d must leave first-response time unset", i)
	}
	assert.Equal(t, before, info.FirstResponseTime)
}
