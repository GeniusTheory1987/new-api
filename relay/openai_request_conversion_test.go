package relay

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	relayconstant "github.com/QuantumNous/new-api/relay/constant"
	"github.com/QuantumNous/new-api/relay/helper"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// runNonPassThroughOpenAIConversion drives the real TextHelper conversion path
// for an OpenAI/Azure channel with pass-through disabled and returns the body
// received by the fake upstream. The fake upstream rejects after capturing the
// body so the test stops before response billing/logging side effects.
func runNonPassThroughOpenAIConversion(t *testing.T, path string, channelType int, rawBody string) (map[string]json.RawMessage, *relaycommon.RelayInfo) {
	t.Helper()
	service.InitHttpClient()
	gin.SetMode(gin.TestMode)

	captured := make(chan []byte, 1)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, err := io.ReadAll(r.Body)
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		captured <- body
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusBadRequest)
		_, _ = io.WriteString(w, `{"error":{"message":"fixture stop after capture","type":"invalid_request_error"}}`)
	}))
	t.Cleanup(server.Close)

	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	t.Cleanup(func() { common.CleanupBodyStorage(c) })
	c.Request = httptest.NewRequest(http.MethodPost, path, strings.NewReader(rawBody))
	c.Request.Header.Set("Content-Type", "application/json")
	common.SetContextKey(c, constant.ContextKeyOriginalModel, "gpt-test")
	common.SetContextKey(c, constant.ContextKeyChannelType, channelType)
	common.SetContextKey(c, constant.ContextKeyChannelId, 1)
	common.SetContextKey(c, constant.ContextKeyChannelBaseUrl, server.URL)
	common.SetContextKey(c, constant.ContextKeyChannelKey, "test-key")
	common.SetContextKey(c, constant.ContextKeyChannelOtherSetting, dto.ChannelOtherSettings{})
	common.SetContextKey(c, constant.ContextKeyChannelSetting, dto.ChannelSettings{})
	common.SetContextKey(c, constant.ContextKeyEstimatedTokens, 0)

	request, err := helper.GetAndValidateTextRequest(c, relayconstant.Path2RelayMode(path))
	require.NoError(t, err)
	info := relaycommon.GenRelayInfoOpenAI(c, request)
	apiErr := TextHelper(c, info)
	require.NotNil(t, apiErr)
	assert.Equal(t, http.StatusBadRequest, apiErr.StatusCode)

	var upstreamBody []byte
	select {
	case upstreamBody = <-captured:
	default:
		t.Fatal("upstream did not receive a request")
	}
	var decoded map[string]json.RawMessage
	require.NoError(t, json.Unmarshal(upstreamBody, &decoded), string(upstreamBody))
	return decoded, info
}

func TestNonPassThroughOpenAIChatStreamingPreservesUnmodeledFields(t *testing.T) {
	raw := `{
		"model": "gpt-test",
		"messages": [{"role": "user", "content": "hello"}],
		"stream": true,
		"stream_options": {
			"include_usage": true,
			"continuous_usage_stats": true,
			"vendor_stream_option": "keep-me"
		},
		"prompt_logprobs": 3,
		"service_tier": "priority",
		"vendor_top_level": {"nested": true}
	}`

	body, info := runNonPassThroughOpenAIConversion(t, "/v1/chat/completions", constant.ChannelTypeOpenAI, raw)

	assert.JSONEq(t, `"gpt-test"`, string(body["model"]))
	assert.JSONEq(t, `true`, string(body["stream"]))
	assert.JSONEq(t, `3`, string(body["prompt_logprobs"]))
	assert.JSONEq(t, `"priority"`, string(body["service_tier"]))
	assert.JSONEq(t, `{"nested":true}`, string(body["vendor_top_level"]))

	var streamOptions map[string]json.RawMessage
	require.NoError(t, json.Unmarshal(body["stream_options"], &streamOptions), string(body["stream_options"]))
	assert.JSONEq(t, `true`, string(streamOptions["include_usage"]))
	assert.JSONEq(t, `true`, string(streamOptions["continuous_usage_stats"]))
	assert.JSONEq(t, `"keep-me"`, string(streamOptions["vendor_stream_option"]))

	var messages []map[string]any
	require.NoError(t, json.Unmarshal(body["messages"], &messages))
	require.Len(t, messages, 1)
	assert.Equal(t, "user", messages[0]["role"])
	assert.Equal(t, "hello", messages[0]["content"])

	// Handler-local allow_service_tier must not mutate shared relay info.
	assert.False(t, info.ChannelOtherSettings.AllowServiceTier)
}

func TestNonPassThroughOpenAIChatNonStreamingCompatibility(t *testing.T) {
	raw := `{
		"model": "gpt-test",
		"messages": [{"role": "user", "content": "hello"}],
		"stream": false,
		"stream_options": {"include_usage": true, "continuous_usage_stats": true},
		"prompt_logprobs": 3,
		"service_tier": "priority",
		"safety_identifier": "user-secret",
		"inference_geo": "us",
		"speed": "fast",
		"store": false
	}`

	body, _ := runNonPassThroughOpenAIConversion(t, "/v1/chat/completions", constant.ChannelTypeOpenAI, raw)

	// Unmodeled fields forwarded by conversion are preserved.
	assert.JSONEq(t, `3`, string(body["prompt_logprobs"]))
	assert.JSONEq(t, `"priority"`, string(body["service_tier"]))
	// Non-streaming requests still clear stream_options.
	assert.NotContains(t, body, "stream_options")
	// Other gateway-controlled fields keep their default filtering.
	assert.NotContains(t, body, "safety_identifier")
	assert.NotContains(t, body, "inference_geo")
	assert.NotContains(t, body, "speed")
	assert.JSONEq(t, `false`, string(body["store"]))
}

func TestNonPassThroughOpenAIChatStreamExplicitFalseStreamOptions(t *testing.T) {
	raw := `{
		"model": "gpt-test",
		"messages": [{"role": "user", "content": "hello"}],
		"stream": true,
		"stream_options": {"include_usage": false, "continuous_usage_stats": false}
	}`

	body, _ := runNonPassThroughOpenAIConversion(t, "/v1/chat/completions", constant.ChannelTypeOpenAI, raw)

	var streamOptions map[string]json.RawMessage
	require.NoError(t, json.Unmarshal(body["stream_options"], &streamOptions), string(body["stream_options"]))
	assert.JSONEq(t, `false`, string(streamOptions["include_usage"]))
	assert.JSONEq(t, `false`, string(streamOptions["continuous_usage_stats"]))
}

func TestNonPassThroughOpenAIChatForceStreamOptionPreservesFields(t *testing.T) {
	previousForceStreamOption := constant.ForceStreamOption
	constant.ForceStreamOption = true
	t.Cleanup(func() { constant.ForceStreamOption = previousForceStreamOption })

	raw := `{
		"model": "gpt-test",
		"messages": [{"role": "user", "content": "hello"}],
		"stream": true,
		"stream_options": {
			"include_usage": false,
			"continuous_usage_stats": true,
			"vendor_stream_option": "keep-me"
		}
	}`

	body, _ := runNonPassThroughOpenAIConversion(t, "/v1/chat/completions", constant.ChannelTypeOpenAI, raw)

	var streamOptions map[string]json.RawMessage
	require.NoError(t, json.Unmarshal(body["stream_options"], &streamOptions), string(body["stream_options"]))
	assert.JSONEq(t, `true`, string(streamOptions["include_usage"]))
	assert.JSONEq(t, `true`, string(streamOptions["continuous_usage_stats"]))
	assert.JSONEq(t, `"keep-me"`, string(streamOptions["vendor_stream_option"]))
}

func TestNonPassThroughAzureChatPreservesServiceTier(t *testing.T) {
	raw := `{
		"model": "gpt-test",
		"messages": [{"role": "user", "content": "hello"}],
		"stream": false,
		"prompt_logprobs": 1,
		"service_tier": "priority"
	}`

	body, _ := runNonPassThroughOpenAIConversion(t, "/v1/chat/completions", constant.ChannelTypeAzure, raw)

	assert.JSONEq(t, `1`, string(body["prompt_logprobs"]))
	assert.JSONEq(t, `"priority"`, string(body["service_tier"]))
}

func TestNonChatCompletionEndpointsKeepServiceTierFiltering(t *testing.T) {
	raw := `{"model":"gpt-test","prompt":"hello","service_tier":"priority"}`

	body, _ := runNonPassThroughOpenAIConversion(t, "/v1/completions", constant.ChannelTypeOpenAI, raw)

	assert.NotContains(t, body, "service_tier")
}

func TestRemoveDisabledFieldsStillFiltersServiceTierByDefault(t *testing.T) {
	body, err := relaycommon.RemoveDisabledFields([]byte(`{"model":"gpt-test","service_tier":"priority"}`), dto.ChannelOtherSettings{}, false)
	require.NoError(t, err)
	assert.NotContains(t, string(body), "service_tier")
}
