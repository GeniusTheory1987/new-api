package helper

import (
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"net/http/httptest"
	"testing"
)

func TestModelMappedCandidates(t *testing.T) {
	for _, tc := range []struct {
		name, mapping, origin, want string
		token, user                 int
		group                       string
	}{
		{"fixed vector 5213762765505204499", `{"a":["x","y","z"]}`, "a", "y", 1, 2, "default"},
		{"token changes selection", `{"a":["x","y","z"]}`, "a", "z", 2, 2, "default"},
		{"user changes selection", `{"a":["x","y"]}`, "a", "x", 1, 3, "default"},
		{"group changes selection", `{"a":["x","y","z"]}`, "a", "z", 1, 2, "other"},
		{"same identity each hop", `{"a":["x","b","z"],"b":["end0","end1","end2"]}`, "a", "end1", 1, 2, "default"},
		{"filter exact empties preserve duplicates", `{"a":["","x","x","y",""]}`, "a", "x", 1, 2, "default"},
		{"preserve whitespace", `{"a":[" "]}`, "a", " ", 1, 2, "default"},
		{"empty candidates", `{"a":[]}`, "a", "a", 1, 2, "default"},
		{"all empty", `{"a":["",""]}`, "a", "a", 1, 2, "default"},
		{"string chain", `{"a":"b","b":"c"}`, "a", "c", 1, 2, "default"},
		{"self mapping", `{"a":["a"]}`, "a", "a", 1, 2, "default"},
		{"chain terminal self", `{"a":"b","b":["b"]}`, "a", "b", 1, 2, "default"},
		{"base fallback", `{"qwen3-max@thinking:on":[],"qwen3-max":["up"]}`, "qwen3-max@thinking:on", "up", 1, 2, "default"},
		{"empty config", "", "a", "a", 0, 0, ""},
		{"empty object", "{}", "a", "a", 0, 0, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, _ := gin.CreateTestContext(httptest.NewRecorder())
			ctx.Set("model_mapping", tc.mapping)
			info := &relaycommon.RelayInfo{OriginModelName: tc.origin, TokenId: tc.token, UserId: tc.user, UsingGroup: tc.group, ChannelMeta: &relaycommon.ChannelMeta{UpstreamModelName: tc.origin}}
			req := &dto.ClaudeRequest{Model: tc.origin}
			require.NoError(t, ModelMappedHelper(ctx, info, req))
			assert.Equal(t, tc.want, info.UpstreamModelName)
			assert.Equal(t, tc.want, req.Model)
		})
	}
}

func TestModelMappedRejectsInvalidRootValues(t *testing.T) {
	for _, mapping := range []string{`null`, `[]`, `1`, `true`, `"a"`, `{bad`, `{"unused":null}`, `{"unused":1}`, `{"unused":true}`, `{"unused":{}}`, `{"unused":[["x"]]}`, `{"unused":["x",null]}`, `{"unused":["x",1]}`, `{"unused":["x",false]}`, `{"unused":["x",{}]}`} {
		t.Run(mapping, func(t *testing.T) {
			ctx, _ := gin.CreateTestContext(httptest.NewRecorder())
			ctx.Set("model_mapping", mapping)
			info := &relaycommon.RelayInfo{OriginModelName: "a"}
			require.EqualError(t, ModelMappedHelper(ctx, info, nil), "unmarshal_model_mapping_failed")
		})
	}
}

func TestModelMappedCandidateCycle(t *testing.T) {
	ctx, _ := gin.CreateTestContext(httptest.NewRecorder())
	ctx.Set("model_mapping", `{"a":["b"],"b":"a"}`)
	require.EqualError(t, ModelMappedHelper(ctx, &relaycommon.RelayInfo{OriginModelName: "a"}, nil), "model_mapping_contains_cycle")
}
