package relay

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/relay/helper"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/setting/model_setting"
	"github.com/gin-gonic/gin"
	"github.com/jinzhu/copier"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestRequestDeepCopyResponses(t *testing.T) {
	t.Run("nil source", func(t *testing.T) {
		clone, err := common.DeepCopy[dto.OpenAIResponsesRequest](nil)
		require.Error(t, err)
		assert.Nil(t, clone)
	})

	for _, raw := range []json.RawMessage{nil, {}, []byte(`null`), []byte(`false`), []byte(`0`), []byte(`[]`), []byte(`{"x":1}`)} {
		t.Run(fmt.Sprintf("raw_%q_nil_%t", raw, raw == nil), func(t *testing.T) {
			src := &dto.OpenAIResponsesRequest{}
			populateResponsesCloneFixture(t, reflect.ValueOf(src).Elem(), raw)
			want := &dto.OpenAIResponsesRequest{}
			populateResponsesCloneFixture(t, reflect.ValueOf(want).Elem(), raw)
			clone, err := common.DeepCopy(src)
			require.NoError(t, err)
			assert.Equal(t, src, clone, "including internal state and explicit zero pointers")

			// Mutate every reachable field, including nested pointers and raw bytes.
			// A later channel attempt must still see the original request.
			populateResponsesCloneFixture(t, reflect.ValueOf(clone).Elem(), []byte(`true`))
			assert.Equal(t, want, src)
			retry, err := common.DeepCopy(src)
			require.NoError(t, err)
			assert.Equal(t, want, retry)
		})
	}

	t.Run("absent optional fields", func(t *testing.T) {
		src := &dto.OpenAIResponsesRequest{Model: "gpt-4.1", Input: []byte(`"hello"`)}
		clone, err := common.DeepCopy(src)
		require.NoError(t, err)
		assert.Equal(t, src, clone)
		clone.Input[1] = 'H'
		assert.Equal(t, json.RawMessage(`"hello"`), src.Input)
	})

	t.Run("large input", func(t *testing.T) {
		input := bytes.Repeat([]byte("a"), 1<<20)
		input[0], input[len(input)-1] = '"', '"'
		src := &dto.OpenAIResponsesRequest{Model: "gpt-4.1", Input: input}
		clone, err := common.DeepCopy(src)
		require.NoError(t, err)
		assert.Equal(t, src, clone)
		clone.Input[len(input)/2] = 'b'
		assert.Equal(t, byte('a'), src.Input[len(input)/2])
	})

	t.Run("model mapping on successive channel attempts", func(t *testing.T) {
		src := &dto.OpenAIResponsesRequest{Model: "client-model", Input: []byte(`"hello"`)}
		for _, model := range []string{"first-channel-model", "retry-channel-model"} {
			request, err := common.DeepCopy(src)
			require.NoError(t, err)
			assert.Equal(t, json.RawMessage(`"hello"`), request.Input)
			c, _ := gin.CreateTestContext(httptest.NewRecorder())
			c.Set("model_mapping", fmt.Sprintf(`{"client-model":%q}`, model))
			info := &relaycommon.RelayInfo{OriginModelName: src.Model}
			require.NoError(t, helper.ModelMappedHelper(c, info, request))
			assert.Equal(t, model, request.Model)
			assert.Equal(t, "client-model", src.Model)
			request.Input[1] = 'H'
			assert.Equal(t, json.RawMessage(`"hello"`), src.Input)
		}
	})
}

// Populate all mutable fields so newly added request fields also exercise the
// retry-isolation contract, rather than silently escaping a hand-written list.
func populateResponsesCloneFixture(t *testing.T, value reflect.Value, raw json.RawMessage) {
	t.Helper()
	switch value.Kind() {
	case reflect.Struct:
		for i := 0; i < value.NumField(); i++ {
			populateResponsesCloneFixture(t, value.Field(i), raw)
		}
	case reflect.Pointer:
		if value.IsNil() {
			value.Set(reflect.New(value.Type().Elem()))
		}
		populateResponsesCloneFixture(t, value.Elem(), raw)
	case reflect.Slice:
		require.Equal(t, reflect.TypeFor[json.RawMessage](), value.Type())
		if value.Len() > 0 {
			value.Index(0).SetUint('!')
		}
		value.Set(reflect.ValueOf(json.RawMessage(bytes.Clone(raw))))
	case reflect.String:
		value.SetString(value.String() + "gpt-4.1")
	case reflect.Bool:
		value.SetBool(bytes.Equal(raw, []byte(`true`)))
	case reflect.Int:
		if bytes.Equal(raw, []byte(`true`)) {
			value.SetInt(1)
		}
	case reflect.Uint:
		if bytes.Equal(raw, []byte(`true`)) {
			value.SetUint(1)
		}
	case reflect.Float64:
		if bytes.Equal(raw, []byte(`true`)) {
			value.SetFloat(1)
		}
	default:
		require.FailNow(t, "extend clone fixture for new field type", "%s", value.Type())
	}
}

func TestRequestDeepCopyRawMutation(t *testing.T) {
	t.Run("edits before cloning are included", func(t *testing.T) {
		src := &dto.OpenAIResponsesRequest{Input: json.RawMessage(`"hello"`)}
		src.Input[1] = 'H'
		clone, err := common.DeepCopy(src)
		require.NoError(t, err)
		assert.Equal(t, json.RawMessage(`"Hello"`), clone.Input)
	})

	t.Run("edits after cloning are isolated in both directions", func(t *testing.T) {
		input := make(json.RawMessage, len(`"hello"`), 32)
		copy(input, `"hello"`)
		src := &dto.OpenAIResponsesRequest{Input: input}
		clone, err := common.DeepCopy(src)
		require.NoError(t, err)

		clone.Input[1] = 'H'
		assert.Equal(t, json.RawMessage(`"hello"`), src.Input)
		src.Input[2] = 'A'
		assert.Equal(t, json.RawMessage(`"Hello"`), clone.Input)
		clone.Input = append(clone.Input, ' ')
		src.Input = append(src.Input, '\n')
		assert.Equal(t, json.RawMessage("\"Hello\" "), clone.Input)
		assert.Equal(t, json.RawMessage("\"hAllo\"\n"), src.Input)
		clone.Input = json.RawMessage(`"replacement"`)
		assert.Equal(t, json.RawMessage("\"hAllo\"\n"), src.Input)
	})

	t.Run("raw map and slice entries retain nil and empty values", func(t *testing.T) {
		src := &struct {
			Fields map[string]json.RawMessage
			Items  []json.RawMessage
		}{
			Fields: map[string]json.RawMessage{"absent": nil, "empty": {}, "value": []byte(`false`)},
			Items:  []json.RawMessage{nil, {}, []byte(`0`)},
		}
		clone, err := common.DeepCopy(src)
		require.NoError(t, err)
		assert.Equal(t, src, clone)
		clone.Fields["value"][0] = '!'
		clone.Items[2][0] = '1'
		delete(clone.Fields, "absent")
		assert.Contains(t, src.Fields, "absent")
		assert.Equal(t, json.RawMessage(`false`), src.Fields["value"])
		assert.Equal(t, json.RawMessage(`0`), src.Items[2])
	})
}

func TestRequestDeepCopyOtherProtocols(t *testing.T) {
	t.Run("chat nested fields remain isolated", func(t *testing.T) {
		assertRequestCloneIsolation(t, `{
			"model":"gpt-4.1","max_tokens":0,"stream":false,"thinking_budget":128,
			"messages":[{"role":"assistant","content":[{"type":"text","text":"hello"}],"tool_calls":[{"id":"call_1"}]}],
			"response_format":{"type":"json_schema","json_schema":{"strict":false}}
		}`, func(clone *dto.GeneralOpenAIRequest) {
			clone.Messages[0].ToolCalls[0] = '!'
			clone.Messages[0].Content.([]any)[0].(map[string]any)["text"] = "changed"
			clone.ResponseFormat.JsonSchema[0] = '!'
			*clone.MaxTokens = 1
			*clone.Stream = true
		})
	})

	t.Run("claude dynamic tools and raw fields remain isolated", func(t *testing.T) {
		assertRequestCloneIsolation(t, `{
			"model":"claude-sonnet-4-5","max_tokens":1024,"temperature":0,
			"tools":[{"name":"lookup","input_schema":{"type":"object"}}],
			"metadata":{"user_id":"test"},"messages":[{"role":"user","content":"hello"}]
		}`, func(clone *dto.ClaudeRequest) {
			clone.Metadata[0] = '!'
			clone.Tools.(json.RawMessage)[0] = '!'
			clone.Messages[0].Content = "changed"
			*clone.Temperature = 1
		})
	})

	t.Run("gemini nested parts and configuration remain isolated", func(t *testing.T) {
		assertRequestCloneIsolation(t, `{
			"contents":[{"role":"model","parts":[{"text":"hello","thoughtSignature":"signature","inlineData":{"mimeType":"text/plain","data":"aGk="}}]}],
			"tools":[{"googleSearch":{}}],"generationConfig":{"responseJsonSchema":{"type":"object"}}
		}`, func(clone *dto.GeminiChatRequest) {
			clone.Contents[0].Parts[0].ThoughtSignature[1] = '!'
			clone.Contents[0].Parts[0].InlineData.Data = "changed"
			clone.Tools[0] = '!'
			clone.GenerationConfig.ResponseJsonSchema[0] = '!'
		})
	})

	t.Run("image extra parameters remain isolated", func(t *testing.T) {
		assertRequestCloneIsolation(t, `{
			"model":"gpt-image-1","prompt":"a cat","n":1,"watermark":false,
			"image":["https://example.com/image.png"],"parameters":{"seed":0}
		}`, func(clone *dto.ImageRequest) {
			clone.Image[0] = '!'
			clone.Extra["parameters"][0] = '!'
			clone.Extra["new_field"] = json.RawMessage(`true`)
			*clone.N = 2
			*clone.Watermark = true
		})
	})

	t.Run("audio raw parameters and speed remain isolated", func(t *testing.T) {
		assertRequestCloneIsolation(t, `{
			"model":"tts-1","input":"hello","voice":"alloy","speed":1,"metadata":{"tag":"test"},"ref_audio":"sample"
		}`, func(clone *dto.AudioRequest) {
			clone.Metadata[0] = '!'
			clone.RefAudio[1] = '!'
			*clone.Speed = 2
		})
	})

	t.Run("embedding dynamic input and dimensions remain isolated", func(t *testing.T) {
		assertRequestCloneIsolation(t, `{"model":"text-embedding-3-small","input":[[1,2],[3]],"dimensions":256}`,
			func(clone *dto.EmbeddingRequest) {
				clone.Input.([]any)[0].([]any)[0] = float64(9)
				*clone.Dimensions = 512
			})
	})

	t.Run("rerank documents and options remain isolated", func(t *testing.T) {
		assertRequestCloneIsolation(t, `{
			"model":"rerank-v3.5","query":"hello","documents":["first","second"],"top_n":1,"return_documents":false
		}`, func(clone *dto.RerankRequest) {
			clone.Documents[0] = "changed"
			*clone.TopN = 2
			*clone.ReturnDocuments = true
		})
	})
}

// A channel attempt may mutate its clone without changing the request used by
// later attempts. Decode the expected request independently to avoid aliases.
func assertRequestCloneIsolation[T any](t *testing.T, body string, mutate func(*T)) {
	t.Helper()
	var src, want T
	input := []byte(body)
	require.NoError(t, common.UnmarshalNoCopy(input, &src))
	require.NoError(t, common.UnmarshalJsonStr(body, &want))
	clone, err := common.DeepCopy(&src)
	require.NoError(t, err)
	require.Equal(t, &want, clone)
	wantJSON, err := common.Marshal(&want)
	require.NoError(t, err)
	cloneJSON, err := common.Marshal(clone)
	require.NoError(t, err)
	assert.Equal(t, string(wantJSON), string(cloneJSON), "preserve the outbound JSON")
	mutate(clone)
	assert.Equal(t, want, src, "a channel attempt must not mutate the original request")
	assert.Equal(t, body, string(input), "borrowed input must remain unchanged after attempt edits")
	retry, err := common.DeepCopy(&src)
	require.NoError(t, err)
	assert.Equal(t, &want, retry)
}

func TestBorrowedResponsesRequestRetryBodies(t *testing.T) {
	previous := common.GetDiskCacheConfig()
	t.Cleanup(func() { common.SetDiskCacheConfig(previous) })
	settings := model_setting.GetGlobalSettings()
	previousPassthrough := settings.PassThroughRequestEnabled
	settings.PassThroughRequestEnabled = false
	t.Cleanup(func() { settings.PassThroughRequestEnabled = previousPassthrough })
	for _, disk := range []bool{false, true} {
		t.Run(fmt.Sprintf("disk=%t", disk), func(t *testing.T) {
			common.SetDiskCacheConfig(common.DiskCacheConfig{Enabled: disk, ThresholdMB: 0, MaxSizeMB: 16, Path: t.TempDir()})
			const originalTools = `[{"type":"image_generation","model":"image-alias"},{"type":"image_generation","model":"unmapped"}]`
			const original = `{"model":"client-model","input":"original input","metadata":{"key":"original"},"tools":` + originalTools + `}`
			c, _ := gin.CreateTestContext(httptest.NewRecorder())
			c.Request = httptest.NewRequest(http.MethodPost, "/v1/responses", strings.NewReader(original))
			c.Request.Header.Set("Content-Type", "application/json")
			t.Cleanup(func() { common.CleanupBodyStorage(c) })
			common.SetContextKey(c, constant.ContextKeyOriginalModel, "client-model")
			common.SetContextKey(c, constant.ContextKeyChannelType, constant.ChannelTypeOpenAI)
			req, err := helper.GetAndValidateResponsesRequest(c)
			require.NoError(t, err)
			info := relaycommon.GenRelayInfoResponses(c, req)
			var attempts []common.ReplayableBody
			for _, model := range []string{"first-channel", "retry-channel"} {
				c.Set("model_mapping", fmt.Sprintf(`{"client-model":%q,"image-alias":%q}`, model, model+"-image"))
				common.SetContextKey(c, constant.ContextKeyChannelParamOverride, map[string]any{
					"operations": []any{
						map[string]any{"path": "input", "mode": "set", "value": model + " input"},
						map[string]any{"path": "metadata.key", "mode": "set", "value": model},
					},
				})
				_, body, closer, apiErr := PrepareResponsesRequest(c, info, req)
				require.Nil(t, apiErr)
				assert.Equal(t, model, info.UpstreamModelName, "tool mapping must not replace the top-level upstream model")
				assert.True(t, info.IsModelMapped)
				t.Cleanup(func() { require.NoError(t, closer.Close()) })
				attempts = append(attempts, body)
			}
			originalStorage, err := common.GetBodyStorage(c)
			require.NoError(t, err)
			originalBytes, err := originalStorage.Bytes()
			require.NoError(t, err)
			assert.Equal(t, original, string(originalBytes))
			common.CleanupBodyStorage(c)
			const replacement = `{"model":"replacement-model","input":"replacement input"}`
			storage, err := common.CreateBodyStorage([]byte(replacement))
			require.NoError(t, err)
			c.Set(common.KeyBodyStorage, storage)
			for i, model := range []string{"first-channel", "retry-channel"} {
				reader, err := attempts[i].NewReader()
				require.NoError(t, err)
				wire, err := io.ReadAll(reader)
				require.NoError(t, err)
				require.NoError(t, reader.Close())
				var got dto.OpenAIResponsesRequest
				require.NoError(t, common.Unmarshal(wire, &got))
				assert.Equal(t, model, got.Model)
				assert.JSONEq(t, strings.Replace(originalTools, `"model":"image-alias"`, fmt.Sprintf(`"model":%q`, model+"-image"), 1), string(got.Tools), "map image_generation and retain the unmapped sibling in the replayable outbound body")
				assert.JSONEq(t, fmt.Sprintf(`%q`, model+" input"), string(got.Input))
				assert.JSONEq(t, fmt.Sprintf(`{"key":%q}`, model), string(got.Metadata))
			}
			assert.Equal(t, "client-model", info.OriginModelName)
			assert.Equal(t, info.UpstreamModelName, req.Model, "baseline reasoning preparation records the upstream top model on info.Request")
			assert.Equal(t, json.RawMessage(originalTools), req.Tools)
			assert.Equal(t, json.RawMessage(`"original input"`), req.Input)
			assert.Equal(t, json.RawMessage(`{"key":"original"}`), req.Metadata)
			next, err := helper.GetAndValidateResponsesRequest(c)
			require.NoError(t, err)
			assert.Equal(t, "replacement-model", next.Model)
			assert.Equal(t, json.RawMessage(`"replacement input"`), next.Input)
		})
	}
}

const toolMappingSchema = `{"type":"object","properties":{"z":{"type":"string"},"a":{"type":"number"},"m":{"type":"boolean"}},"required":["z","a","m"],"additionalProperties":false}`
const toolMappingFixture = `[{"type":"TOOL_TYPE","model":"advisor","strict":true,"unknown":{"标记":"雪","escaped":"quote \" slash \\ newline \n unicode 雪","model":"advisor"},"input_schema":` + toolMappingSchema + `}]`

func TestToolModelMapping(t *testing.T) {
	const schema = toolMappingSchema
	const tool = toolMappingFixture
	const ignoredTools = `[{"model":null},{"model":false},{"model":42},{"model":{}},{"model":[]},{"model":""},{"model":"unknown"},{"name":"function","input_schema":` + schema + `},null,7]`
	mixedTools := `[{"type":"TOOL_TYPE","model":"advisor"},` + strings.TrimPrefix(ignoredTools, "[")
	for _, protocol := range []string{"claude", "responses"} {
		for _, tc := range []struct {
			name, origin, mapping, tools, wantTop, wantTools, wantError string
			mapped                                                      bool
		}{
			{"top and tool chains", "main", `{"main":"main-up","advisor":"hop","hop":"advisor-up","advisor-up":"advisor-up"}`, tool, "main-up", strings.Replace(tool, `"model":"advisor"`, `"model":"advisor-up"`, 1), "", true},
			{"tool only", "main", `{"advisor":"advisor-up"}`, tool, "main", strings.Replace(tool, `"model":"advisor"`, `"model":"advisor-up"`, 1), "", false},
			{"top self map still maps tools", "main", `{"main":"main","advisor":"advisor-up"}`, tool, "main", strings.Replace(tool, `"model":"advisor"`, `"model":"advisor-up"`, 1), "", false},
			{"tool self map", "main", `{"advisor":"advisor"}`, tool, "main", tool, "", false},
			{"unmapped and invalid models", "main", `{"advisor":"advisor-up"}`, ignoredTools, "main", ignoredTools, "", false},
			{"mixed mapped and ignored siblings", "main", `{"main":"main-up","advisor":"advisor-up"}`, mixedTools, "main-up", strings.Replace(mixedTools, `"model":"advisor"`, `"model":"advisor-up"`, 1), "", true},
			{"empty target", "main", `{"advisor":""}`, tool, "main", tool, "", false},
			{"exact modifier key wins", "main", `{"advisor@reasoning_effort:high":"exact","advisor":"base"}`, strings.Replace(tool, `"advisor"`, `"advisor@reasoning_effort:high"`, 1), "main", strings.Replace(tool, `"advisor"`, `"exact"`, 1), "", false},
			{"modifier base fallback", "main", `{"advisor":"base"}`, strings.Replace(tool, `"advisor"`, `"advisor@reasoning_effort:high"`, 1), "main", strings.Replace(tool, `"advisor"`, `"base"`, 1), "", false},
			{"empty exact modifier falls back", "main", `{"advisor@reasoning_effort:high":"","advisor":"base"}`, strings.Replace(tool, `"advisor"`, `"advisor@reasoning_effort:high"`, 1), "main", strings.Replace(tool, `"advisor"`, `"base"`, 1), "", false},
			{"top modifier base fallback", "main@reasoning_effort:high", `{"main":"main-up","advisor":"advisor-up"}`, tool, "main-up", strings.Replace(tool, `"advisor"`, `"advisor-up"`, 1), "", true},
			{"tool cycle", "main", `{"advisor":"hop","hop":"advisor"}`, tool, "main", "", "model_mapping_contains_cycle", false},
			{"top cycle", "main", `{"main":"hop","hop":"main"}`, tool, "main", "", "model_mapping_contains_cycle", false},
			{"invalid channel mapping", "main", `{"advisor":7}`, tool, "main", "", "unmarshal_model_mapping_failed", false},
			{"absent mapping", "main", "", tool, "main", tool, "", false},
			{"empty mapping", "main", "{}", tool, "main", tool, "", false},
			{"absent tools", "main", `{"main":"main-up","advisor":"advisor-up"}`, "", "main-up", "", "", true},
			{"null tools", "main", `{"advisor":"advisor-up"}`, "null", "main", "null", "", false},
			{"empty tools", "main", `{"advisor":"advisor-up"}`, "[]", "main", "[]", "", false},
		} {
			t.Run(protocol+"/"+tc.name, func(t *testing.T) {
				toolType := "advisor_20260301"
				if protocol == "responses" {
					toolType = "image_generation"
				}
				tools := strings.ReplaceAll(tc.tools, "TOOL_TYPE", toolType)
				wantTools := strings.ReplaceAll(tc.wantTools, "TOOL_TYPE", toolType)
				if wantTools == "" {
					wantTools = tools
				}
				body := []byte(fmt.Sprintf(`{"model":%q}`, tc.origin))
				if tools != "" {
					body = []byte(fmt.Sprintf(`{"model":%q,"tools":%s}`, tc.origin, tools))
				}
				originalBody := string(body)
				var request dto.Request
				if protocol == "claude" {
					source := &dto.ClaudeRequest{}
					require.NoError(t, common.UnmarshalNoCopy(body, source))
					clone := *source // Tools still shares the borrowed raw bytes.
					request = &clone
					t.Cleanup(func() {
						if tools == "null" || tools == "" {
							assert.Nil(t, source.Tools)
							return
						}
						assert.Equal(t, tools, string(source.Tools.(json.RawMessage)))
					})
				} else {
					source := &dto.OpenAIResponsesRequest{}
					require.NoError(t, common.UnmarshalNoCopy(body, source))
					clone := *source
					request = &clone
					t.Cleanup(func() { assert.Equal(t, tools, string(source.Tools)) })
				}
				c, _ := gin.CreateTestContext(httptest.NewRecorder())
				c.Set("model_mapping", tc.mapping)
				info := &relaycommon.RelayInfo{OriginModelName: tc.origin, ChannelMeta: &relaycommon.ChannelMeta{UpstreamModelName: tc.origin}}
				err := helper.ModelMappedHelper(c, info, request)
				if tc.wantError != "" {
					require.EqualError(t, err, tc.wantError)
					return
				}
				require.NoError(t, err)
				wire, err := common.Marshal(request)
				require.NoError(t, err)
				var fields map[string]json.RawMessage
				require.NoError(t, common.Unmarshal(wire, &fields))
				assert.JSONEq(t, fmt.Sprintf(`%q`, tc.wantTop), string(fields["model"]))
				if tools == "" || (protocol == "claude" && tools == "null") {
					assert.NotContains(t, fields, "tools", "absent tools and Claude nil tools retain their baseline omission")
				} else {
					assert.Equal(t, wantTools, string(fields["tools"]), "preserve untouched raw fragments, unknown fields, and z,a,m schema order")
				}
				if tc.name == "top and tool chains" {
					var decoded []struct {
						Type, Model string
						Strict      bool
						Unknown     struct{ Escaped, Model string }
						InputSchema json.RawMessage `json:"input_schema"`
					}
					require.NoError(t, common.Unmarshal(fields["tools"], &decoded))
					require.Len(t, decoded, 1)
					assert.Equal(t, toolType, decoded[0].Type)
					assert.Equal(t, "advisor-up", decoded[0].Model)
					assert.True(t, decoded[0].Strict)
					assert.Equal(t, "quote \" slash \\ newline \n unicode 雪", decoded[0].Unknown.Escaped)
					assert.Equal(t, "advisor", decoded[0].Unknown.Model, "unrelated nested model must not be mapped")
					assert.Equal(t, schema, string(decoded[0].InputSchema))
				}
				assert.Equal(t, tc.wantTop, info.UpstreamModelName)
				assert.Equal(t, tc.mapped, info.IsModelMapped, "tool mappings must not change routing flags")
				assert.Equal(t, originalBody, string(body), "borrowed request bytes must not be patched in place")
			})
		}
	}
}

func TestToolModelMappingDuplicateRawKeys(t *testing.T) {
	escapedKey := strings.Replace(`"model"`, "d", string(rune(92))+"u0064", 1)
	otherEscapedKey := strings.Replace(`"model"`, "o", string(rune(92))+"u006f", 1)
	for _, protocol := range []string{"claude", "responses"} {
		for _, tc := range []struct {
			name, members, wantMembers, wantError string
		}{
			{"first ignored last mapped", `"model":"unknown", "model":"advisor"`, `"model":"unknown", "model":"advisor-up"`, ""},
			{"first non-string last mapped", `"model":false, "model":"advisor"`, `"model":false, "model":"advisor-up"`, ""},
			{"first cyclic last unmapped", `"model":"cycle-a", "model":"unknown"`, `"model":"cycle-a", "model":"unknown"`, ""},
			{"equal duplicates", `"model":"advisor", "model":"advisor"`, `"model":"advisor", "model":"advisor-up"`, ""},
			{"escaped last key", `"model":"unknown", ` + escapedKey + `:"advisor"`, `"model":"unknown", ` + escapedKey + `:"advisor-up"`, ""},
			{"escaped first key", escapedKey + `:"cycle-a", "model":"unknown"`, escapedKey + `:"cycle-a", "model":"unknown"`, ""},
			{"both escaped equivalent keys", escapedKey + `:"unknown", ` + otherEscapedKey + `:"advisor"`, escapedKey + `:"unknown", ` + otherEscapedKey + `:"advisor-up"`, ""},
			{"last null", `"model":"advisor", "model":null`, `"model":"advisor", "model":null`, ""},
			{"last boolean", `"model":"advisor", "model":false`, `"model":"advisor", "model":false`, ""},
			{"last number", `"model":"advisor", "model":42`, `"model":"advisor", "model":42`, ""},
			{"last object", `"model":"advisor", "model":{}`, `"model":"advisor", "model":{}`, ""},
			{"last array", `"model":"advisor", "model":[]`, `"model":"advisor", "model":[]`, ""},
			{"last empty", `"model":"advisor", "model":""`, `"model":"advisor", "model":""`, ""},
			{"last cyclic", `"model":"unknown", "model":"cycle-a"`, "", "model_mapping_contains_cycle"},
			{"mapped string escaping", `"model":"unknown", "model":"quoted"`, `"model":"unknown", "model":"up\"雪\\end"`, ""},
		} {
			t.Run(protocol+"/"+tc.name, func(t *testing.T) {
				toolType := "advisor_20260301"
				if protocol == "responses" {
					toolType = "image_generation"
				}
				prefix := `[ { "type":` + fmt.Sprintf("%q", toolType) + `, `
				suffix := `, "strict":true, "unknown":{"model":"advisor","escaped":"quote \" snow 雪"}, "input_schema":` + toolMappingSchema + ` }, {"name":"ignored","model":"unknown"} ]`
				tools := prefix + tc.members + suffix
				body := []byte(`{"model":"main","tools":` + tools + `}`)
				originalBody := string(body)
				var request dto.Request
				if protocol == "claude" {
					source := &dto.ClaudeRequest{}
					require.NoError(t, common.UnmarshalNoCopy(body, source))
					clone := *source
					request = &clone
					t.Cleanup(func() { assert.Equal(t, tools, string(source.Tools.(json.RawMessage))) })
				} else {
					source := &dto.OpenAIResponsesRequest{}
					require.NoError(t, common.UnmarshalNoCopy(body, source))
					clone := *source
					request = &clone
					t.Cleanup(func() { assert.Equal(t, tools, string(source.Tools)) })
				}
				c, _ := gin.CreateTestContext(httptest.NewRecorder())
				c.Set("model_mapping", `{"main":"main-up","advisor":"advisor-up","cycle-a":"cycle-b","cycle-b":"cycle-a","quoted":"up\"雪\\end"}`)
				info := &relaycommon.RelayInfo{OriginModelName: "main", ChannelMeta: &relaycommon.ChannelMeta{UpstreamModelName: "main"}}
				err := helper.ModelMappedHelper(c, info, request)
				assert.Equal(t, originalBody, string(body), "duplicate handling must not mutate borrowed source bytes")
				if tc.wantError != "" {
					require.EqualError(t, err, tc.wantError)
					return
				}
				require.NoError(t, err)
				var got json.RawMessage
				switch req := request.(type) {
				case *dto.ClaudeRequest:
					got = req.Tools.(json.RawMessage)
					assert.Equal(t, "main-up", req.Model)
				case *dto.OpenAIResponsesRequest:
					got = req.Tools
					assert.Equal(t, "main-up", req.Model)
				}
				want := prefix + tc.wantMembers + suffix
				assert.Equal(t, want, string(got), "patch only the last decoded model value span; retain every other byte")
				var decoded, expected []map[string]any
				require.NoError(t, common.Unmarshal(got, &decoded))
				require.NoError(t, common.UnmarshalJsonStr(want, &expected))
				assert.Equal(t, expected, decoded, "outbound tools must agree with the gateway codec's last-key-wins semantics")
				assert.Equal(t, "main-up", info.UpstreamModelName)
				assert.True(t, info.IsModelMapped)
			})
		}
	}
}

func TestToolModelMappingRawRetryIsolation(t *testing.T) {
	for _, protocol := range []string{"claude", "responses"} {
		t.Run(protocol, func(t *testing.T) {
			toolType := "advisor_20260301"
			var source dto.Request = &dto.ClaudeRequest{}
			if protocol == "responses" {
				toolType = "image_generation"
				source = &dto.OpenAIResponsesRequest{}
			}
			originalTools := strings.ReplaceAll(toolMappingFixture, "TOOL_TYPE", toolType)
			body := []byte(`{"model":"main","tools":` + originalTools + `}`)
			originalBody := string(body)
			require.NoError(t, common.UnmarshalNoCopy(body, source))
			originalSource, err := common.Marshal(source)
			require.NoError(t, err)
			var attempts []dto.Request
			var snapshots [][]byte
			for i, channel := range []string{"channel-A", "channel-B", "channel-A", "channel-B"} {
				var request dto.Request
				switch src := source.(type) {
				case *dto.ClaudeRequest:
					request, err = common.DeepCopy(src)
				case *dto.OpenAIResponsesRequest:
					request, err = common.DeepCopy(src)
				}
				require.NoError(t, err)
				c, _ := gin.CreateTestContext(httptest.NewRecorder())
				c.Set("model_mapping", fmt.Sprintf(`{"main":%q,"advisor":%q}`, channel+"-main", channel+"-tool"))
				info := &relaycommon.RelayInfo{OriginModelName: "main", ChannelMeta: &relaycommon.ChannelMeta{UpstreamModelName: "main"}}
				require.NoError(t, helper.ModelMappedHelper(c, info, request))
				wire, err := common.Marshal(request)
				require.NoError(t, err)
				var fields map[string]json.RawMessage
				require.NoError(t, common.Unmarshal(wire, &fields))
				assert.JSONEq(t, fmt.Sprintf(`%q`, channel+"-main"), string(fields["model"]))
				assert.Equal(t, strings.Replace(originalTools, `"model":"advisor"`, fmt.Sprintf(`"model":%q`, channel+"-tool"), 1), string(fields["tools"]))
				assert.Equal(t, channel+"-main", info.UpstreamModelName)
				assert.True(t, info.IsModelMapped)
				assert.Equal(t, "main", info.OriginModelName)
				if i >= 2 {
					assert.Equal(t, snapshots[i-2], wire, "independent repeated preparations must be deterministic")
				}
				for j, previous := range attempts {
					previousWire, err := common.Marshal(previous)
					require.NoError(t, err)
					assert.Equal(t, snapshots[j], previousWire, "preparing B or a repeat must not modify saved A/B outputs")
				}
				attempts = append(attempts, request)
				snapshots = append(snapshots, bytes.Clone(wire))
				sourceWire, err := common.Marshal(source)
				require.NoError(t, err)
				assert.Equal(t, originalSource, sourceWire, "retry source must retain the original top and tool aliases")
				assert.Equal(t, originalBody, string(body), "borrowed original bytes must remain unchanged")
			}
		})
	}
}

func TestToolModelMappingConstructedClaudeRetryIsolation(t *testing.T) {
	originalTool := strings.ReplaceAll(toolMappingFixture, "TOOL_TYPE", "advisor_20260301")
	var tools []any
	require.NoError(t, common.UnmarshalJsonStr(originalTool, &tools))
	tools = append(tools, map[string]any{"model": nil}, map[string]any{"model": 1}, map[string]any{"model": false},
		map[string]any{"model": map[string]any{}}, map[string]any{"model": []any{}}, map[string]any{"model": ""},
		map[string]any{"model": "unknown"}, map[string]any{"name": "missing-model"}, dto.Tool{Name: "typed-function"}, nil)
	source := &dto.ClaudeRequest{Model: "main", Tools: tools}
	originalSource, err := common.Marshal(source)
	require.NoError(t, err)
	var attempts []*dto.ClaudeRequest
	var snapshots [][]byte
	for i, channel := range []string{"channel-A", "channel-B", "channel-A", "channel-B"} {
		clone := *source // The helper must copy dynamic slices and maps before writing.
		c, _ := gin.CreateTestContext(httptest.NewRecorder())
		c.Set("model_mapping", fmt.Sprintf(`{"main":%q,"advisor":%q}`, channel+"-main", channel+"-tool"))
		info := &relaycommon.RelayInfo{OriginModelName: "main", ChannelMeta: &relaycommon.ChannelMeta{UpstreamModelName: "main"}}
		require.NoError(t, helper.ModelMappedHelper(c, info, &clone))
		got, ok := clone.Tools.([]any)
		require.True(t, ok)
		require.Len(t, got, len(tools))
		firstTool, err := common.Marshal(got[:1])
		require.NoError(t, err)
		assert.JSONEq(t, strings.Replace(originalTool, `"model":"advisor"`, fmt.Sprintf(`"model":%q`, channel+"-tool"), 1), string(firstTool), "preserve equivalent schema, escaped content, strictness, and unrelated nested model")
		assert.Equal(t, tools[1:], got[1:], "all ignored siblings must retain their type and value")
		assert.Equal(t, channel+"-main", clone.Model)
		assert.Equal(t, channel+"-main", info.UpstreamModelName)
		assert.True(t, info.IsModelMapped)
		wire, err := common.Marshal(&clone)
		require.NoError(t, err)
		if i >= 2 {
			assert.Equal(t, snapshots[i-2], wire, "repeat from original aliases, not a previous channel's output")
		}
		for j, previous := range attempts {
			previousWire, err := common.Marshal(previous)
			require.NoError(t, err)
			assert.Equal(t, snapshots[j], previousWire, "later channels must not mutate saved outputs")
		}
		attempts = append(attempts, &clone)
		snapshots = append(snapshots, bytes.Clone(wire))
		sourceWire, err := common.Marshal(source)
		require.NoError(t, err)
		assert.Equal(t, originalSource, sourceWire, "constructed source maps and slices must remain unchanged")
	}
	for _, unchanged := range []any{nil, []any{}, []dto.Tool{{Name: "typed"}}, "unsupported", map[string]any{"model": "advisor"}} {
		clone := &dto.ClaudeRequest{Model: "main", Tools: unchanged}
		c, _ := gin.CreateTestContext(httptest.NewRecorder())
		c.Set("model_mapping", `{"advisor":"up"}`)
		require.NoError(t, helper.ModelMappedHelper(c, &relaycommon.RelayInfo{OriginModelName: "main", ChannelMeta: &relaycommon.ChannelMeta{UpstreamModelName: "main"}}, clone))
		assert.Equal(t, unchanged, clone.Tools)
	}
}

func BenchmarkRequestDeepCopy(b *testing.B) {
	for _, size := range []int{256, 4 << 10, 1 << 20, 10 << 20, 40 << 20} {
		input := bytes.Repeat([]byte("a"), size)
		input[0], input[len(input)-1] = '"', '"'
		src := &dto.OpenAIResponsesRequest{Model: "gpt-4.1", Input: input}
		for _, method := range []struct {
			name string
			copy func(*dto.OpenAIResponsesRequest) (*dto.OpenAIResponsesRequest, error)
		}{
			{"reflect", func(src *dto.OpenAIResponsesRequest) (*dto.OpenAIResponsesRequest, error) {
				var dst dto.OpenAIResponsesRequest
				err := copier.CopyWithOption(&dst, src, copier.Option{DeepCopy: true, IgnoreEmpty: true})
				return &dst, err
			}},
			{"raw_bytes", common.DeepCopy[dto.OpenAIResponsesRequest]},
		} {
			b.Run(fmt.Sprintf("%dB/%s", size, method.name), func(b *testing.B) {
				b.ReportAllocs()
				b.SetBytes(int64(size))
				for b.Loop() {
					clone, err := method.copy(src)
					require.NoError(b, err)
					require.Len(b, clone.Input, size)
				}
			})
		}
	}
}
