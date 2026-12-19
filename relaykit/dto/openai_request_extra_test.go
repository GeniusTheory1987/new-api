package dto

import (
	"encoding/json"
	"strings"
	"testing"

	kitutil "github.com/QuantumNous/new-api/relaykit/relayconvert/kitutil"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestGeneralOpenAIRequestPreserveUnknownTopLevelFields(t *testing.T) {
	raw := []byte(`{
		"model": "gpt-4o-mini",
		"messages": [{"role": "user", "content": "hello"}],
		"prompt_logprobs": 3,
		"service_tier": "priority",
		"vendor_extension": {"enabled": true, "weight": 2}
	}`)

	var req GeneralOpenAIRequest
	require.NoError(t, kitutil.Unmarshal(raw, &req))

	require.Contains(t, req.Extra, "prompt_logprobs")
	require.Contains(t, req.Extra, "vendor_extension")
	assert.NotContains(t, req.Extra, "model")
	assert.NotContains(t, req.Extra, "messages")
	assert.NotContains(t, req.Extra, "service_tier")
	assert.JSONEq(t, `"priority"`, string(req.ServiceTier))

	encoded, err := kitutil.Marshal(req)
	require.NoError(t, err)

	var out map[string]json.RawMessage
	require.NoError(t, json.Unmarshal(encoded, &out))
	assert.JSONEq(t, `"gpt-4o-mini"`, string(out["model"]))
	assert.JSONEq(t, `3`, string(out["prompt_logprobs"]))
	assert.JSONEq(t, `"priority"`, string(out["service_tier"]))
	assert.JSONEq(t, `{"enabled":true,"weight":2}`, string(out["vendor_extension"]))
	assert.Equal(t, 1, strings.Count(string(encoded), `"prompt_logprobs"`))
	assert.Equal(t, 1, strings.Count(string(encoded), `"service_tier"`))
	assert.Equal(t, 1, strings.Count(string(encoded), `"vendor_extension"`))
}

func TestGeneralOpenAIRequestExtraKeepsModeledFieldsWinning(t *testing.T) {
	raw := []byte(`{
		"model": "gpt-4o-mini",
		"temperature": 0.5,
		"prompt_logprobs": 1,
		"thinking_budget": 64
	}`)

	var req GeneralOpenAIRequest
	require.NoError(t, kitutil.Unmarshal(raw, &req))
	req.Model = "gpt-4.1"
	temperature := 0.9
	req.Temperature = &temperature
	// Modeled fields must win over conflicting Extra entries, even when a
	// caller populates Extra by hand.
	req.Extra["model"] = json.RawMessage(`"stale-model"`)
	req.Extra["temperature"] = json.RawMessage(`0.1`)

	encoded, err := kitutil.Marshal(req)
	require.NoError(t, err)

	var out map[string]json.RawMessage
	require.NoError(t, json.Unmarshal(encoded, &out))
	assert.JSONEq(t, `"gpt-4.1"`, string(out["model"]))
	assert.JSONEq(t, `0.9`, string(out["temperature"]))
	assert.JSONEq(t, `1`, string(out["prompt_logprobs"]))
	// thinking_budget is modeled and still dropped for non-Qwen models.
	assert.NotContains(t, out, "thinking_budget")
	assert.Equal(t, 1, strings.Count(string(encoded), `"model"`))
	assert.Equal(t, 1, strings.Count(string(encoded), `"temperature"`))
}

func TestGeneralOpenAIRequestExtraWithQwenThinkingBudget(t *testing.T) {
	raw := []byte(`{
		"model": "qwen-plus",
		"thinking_budget": 0,
		"prompt_logprobs": 2
	}`)

	var req GeneralOpenAIRequest
	require.NoError(t, kitutil.Unmarshal(raw, &req))

	encoded, err := kitutil.Marshal(req)
	require.NoError(t, err)

	var out map[string]json.RawMessage
	require.NoError(t, json.Unmarshal(encoded, &out))
	assert.JSONEq(t, `0`, string(out["thinking_budget"]))
	assert.JSONEq(t, `2`, string(out["prompt_logprobs"]))
}

func TestStreamOptionsPreserveFieldsAndExplicitFalse(t *testing.T) {
	tests := []struct {
		name string
		raw  string
		want string
	}{
		{
			name: "known and unknown fields",
			raw:  `{"include_usage":true,"continuous_usage_stats":true,"vendor_option":{"nested":1}}`,
			want: `{"include_usage":true,"continuous_usage_stats":true,"vendor_option":{"nested":1}}`,
		},
		{
			name: "explicit false include_usage",
			raw:  `{"include_usage":false}`,
			want: `{"include_usage":false}`,
		},
		{
			name: "explicit false continuous_usage_stats",
			raw:  `{"include_usage":true,"continuous_usage_stats":false}`,
			want: `{"include_usage":true,"continuous_usage_stats":false}`,
		},
		{
			name: "explicit false include_obfuscation",
			raw:  `{"include_usage":true,"include_obfuscation":false}`,
			want: `{"include_usage":true,"include_obfuscation":false}`,
		},
		{
			name: "case-insensitive known fields canonicalize",
			raw:  `{"Include_Usage":false,"Continuous_Usage_Stats":true,"Vendor_Option":1}`,
			want: `{"include_usage":false,"continuous_usage_stats":true,"Vendor_Option":1}`,
		},
		{
			name: "empty object stays empty",
			raw:  `{}`,
			want: `{}`,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var opts StreamOptions
			require.NoError(t, kitutil.Unmarshal([]byte(tt.raw), &opts))

			encoded, err := kitutil.Marshal(opts)
			require.NoError(t, err)
			assert.JSONEq(t, tt.want, string(encoded))
		})
	}
}

func TestGeneralOpenAIRequestKnownFieldsMatchCaseInsensitively(t *testing.T) {
	raw := []byte(`{
		"Model": "gpt-test",
		"Service_Tier": "priority",
		"prompt_logprobs": 1
	}`)

	var req GeneralOpenAIRequest
	require.NoError(t, kitutil.Unmarshal(raw, &req))
	assert.NotContains(t, req.Extra, "Model")
	assert.NotContains(t, req.Extra, "Service_Tier")
	assert.Contains(t, req.Extra, "prompt_logprobs")

	encoded, err := kitutil.Marshal(req)
	require.NoError(t, err)
	var out map[string]json.RawMessage
	require.NoError(t, json.Unmarshal(encoded, &out))
	assert.JSONEq(t, `"gpt-test"`, string(out["model"]))
	assert.JSONEq(t, `"priority"`, string(out["service_tier"]))
	assert.JSONEq(t, `1`, string(out["prompt_logprobs"]))
	assert.NotContains(t, out, "Model")
	assert.NotContains(t, out, "Service_Tier")
}

func TestStreamOptionsContinuousUsageStatsPointer(t *testing.T) {
	var opts StreamOptions
	require.NoError(t, kitutil.Unmarshal([]byte(`{"continuous_usage_stats":false}`), &opts))
	require.NotNil(t, opts.ContinuousUsageStats)
	assert.False(t, *opts.ContinuousUsageStats)

	var enabled StreamOptions
	require.NoError(t, kitutil.Unmarshal([]byte(`{"continuous_usage_stats":true}`), &enabled))
	require.NotNil(t, enabled.ContinuousUsageStats)
	assert.True(t, *enabled.ContinuousUsageStats)
}

func TestStreamOptionsReuseResetsExtra(t *testing.T) {
	var opts StreamOptions
	require.NoError(t, kitutil.Unmarshal([]byte(`{"include_usage":false,"vendor_option":1}`), &opts))
	require.NotEmpty(t, opts.Extra)
	assert.JSONEq(t, `{"include_usage":false,"vendor_option":1}`, string(opts.Extra))

	require.NoError(t, kitutil.Unmarshal([]byte(`{"include_usage":true}`), &opts))
	assert.Empty(t, opts.Extra)
	encoded, err := kitutil.Marshal(opts)
	require.NoError(t, err)
	assert.JSONEq(t, `{"include_usage":true}`, string(encoded))
}

func TestGeneralOpenAIRequestStreamOptionsRoundTrip(t *testing.T) {
	raw := []byte(`{
		"model": "gpt-test",
		"messages": [{"role": "user", "content": "hello"}],
		"stream": true,
		"stream_options": {
			"include_usage": true,
			"continuous_usage_stats": true,
			"vendor_option": "keep"
		}
	}`)

	var req GeneralOpenAIRequest
	require.NoError(t, kitutil.Unmarshal(raw, &req))
	require.NotNil(t, req.StreamOptions)
	require.NotNil(t, req.StreamOptions.ContinuousUsageStats)
	assert.True(t, *req.StreamOptions.ContinuousUsageStats)

	encoded, err := kitutil.Marshal(req)
	require.NoError(t, err)

	var out map[string]json.RawMessage
	require.NoError(t, json.Unmarshal(encoded, &out))
	var streamOptions map[string]json.RawMessage
	require.NoError(t, json.Unmarshal(out["stream_options"], &streamOptions))
	assert.JSONEq(t, `true`, string(streamOptions["include_usage"]))
	assert.JSONEq(t, `true`, string(streamOptions["continuous_usage_stats"]))
	assert.JSONEq(t, `"keep"`, string(streamOptions["vendor_option"]))
}

func TestGeneralOpenAIRequestStreamOptionsExplicitFalseRoundTrip(t *testing.T) {
	raw := []byte(`{
		"model": "gpt-test",
		"messages": [{"role": "user", "content": "hello"}],
		"stream": true,
		"stream_options": {
			"include_usage": false,
			"continuous_usage_stats": false
		}
	}`)

	var req GeneralOpenAIRequest
	require.NoError(t, kitutil.Unmarshal(raw, &req))
	require.NotNil(t, req.StreamOptions)
	require.NotNil(t, req.StreamOptions.ContinuousUsageStats)
	assert.False(t, *req.StreamOptions.ContinuousUsageStats)

	encoded, err := kitutil.Marshal(req)
	require.NoError(t, err)

	var out map[string]json.RawMessage
	require.NoError(t, json.Unmarshal(encoded, &out))
	var streamOptions map[string]json.RawMessage
	require.NoError(t, json.Unmarshal(out["stream_options"], &streamOptions))
	assert.JSONEq(t, `false`, string(streamOptions["include_usage"]))
	assert.JSONEq(t, `false`, string(streamOptions["continuous_usage_stats"]))
}

func TestGeneralOpenAIRequestEmptyStreamOptionsUnchanged(t *testing.T) {
	req := GeneralOpenAIRequest{
		Model:         "gpt-test",
		Messages:      []Message{{Role: "user", Content: "hello"}},
		StreamOptions: &StreamOptions{},
	}

	encoded, err := kitutil.Marshal(req)
	require.NoError(t, err)

	var out map[string]json.RawMessage
	require.NoError(t, json.Unmarshal(encoded, &out))
	assert.JSONEq(t, `{}`, string(out["stream_options"]))
}
