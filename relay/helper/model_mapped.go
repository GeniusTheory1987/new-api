package helper

import (
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"

	"github.com/MoeForge/moego/ojson"
	rootcommon "github.com/QuantumNous/new-api/common"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/relaykit/dto"
	hostreasoning "github.com/QuantumNous/new-api/setting/reasoning"
	"github.com/gin-gonic/gin"
)

func ModelMappedHelper(c *gin.Context, info *relaycommon.RelayInfo, request dto.Request) error {
	if info.ChannelMeta == nil {
		info.ChannelMeta = &relaycommon.ChannelMeta{}
	}
	var modelMap map[string]string
	isOriginSelfMapped := false
	modelMapping := c.GetString("model_mapping")
	if modelMapping != "" && modelMapping != "{}" {
		if err := rootcommon.Unmarshal([]byte(modelMapping), &modelMap); err != nil {
			return fmt.Errorf("unmarshal_model_mapping_failed")
		}
		model, isMapped, isSelfMapped, err := resolveModelMapping(info.OriginModelName, modelMap)
		if err != nil {
			return err
		}
		isOriginSelfMapped = isSelfMapped
		if isSelfMapped {
			info.IsModelMapped = false
		} else {
			if isMapped {
				info.IsModelMapped = true
			}
			if info.IsModelMapped {
				info.UpstreamModelName = model
			}
		}
	}
	if request != nil {
		// Preserve the original top-level self-map behavior without skipping tools.
		if !isOriginSelfMapped {
			request.SetModelName(info.UpstreamModelName)
		}
		if len(modelMap) != 0 {
			switch req := request.(type) {
			case *dto.ClaudeRequest:
				tools, err := mapToolModels(req.Tools, modelMap)
				if err != nil {
					return err
				}
				req.Tools = tools
			case *dto.OpenAIResponsesRequest:
				tools, err := mapRawToolModels(req.Tools, modelMap)
				if err != nil {
					return err
				}
				req.Tools = tools
			}
		}
	}
	return nil
}

// The final boolean distinguishes an origin self-map from an unmapped model.
// Only the former resets the existing top-level mapping flag.
func resolveModelMapping(origin string, modelMap map[string]string) (string, bool, bool, error) {
	current := origin
	isMapped := false
	visited := map[string]bool{current: true}
	for {
		mapped, exists := modelMap[current]
		base := hostreasoning.BaseModelName(current)
		if (!exists || mapped == "") && base != current {
			mapped, exists = modelMap[base]
		}
		if !exists || mapped == "" {
			return current, isMapped, false, nil
		}
		if visited[mapped] {
			if mapped == current {
				return current, isMapped, current == origin, nil
			}
			return current, isMapped, false, errors.New("model_mapping_contains_cycle")
		}
		visited[mapped] = true
		current = mapped
		isMapped = true
	}
}

func mapToolModels(tools any, modelMap map[string]string) (any, error) {
	switch tools := tools.(type) {
	case json.RawMessage:
		return mapRawToolModels(tools, modelMap)
	case []any:
		result := tools
		for i, tool := range tools {
			fields, ok := tool.(map[string]any)
			if !ok {
				continue
			}
			model, ok := fields["model"].(string)
			if !ok || model == "" {
				continue
			}
			mapped, isMapped, _, err := resolveModelMapping(model, modelMap)
			if err != nil {
				return nil, err
			}
			if !isMapped {
				continue
			}
			if result == nil || &result[0] == &tools[0] {
				result = slices.Clone(tools)
			}
			copy := maps.Clone(fields)
			copy["model"] = mapped
			result[i] = copy
		}
		return result, nil
	default:
		return tools, nil
	}
}

func mapRawToolModels(tools json.RawMessage, modelMap map[string]string) (json.RawMessage, error) {
	var entries []json.RawMessage
	if err := rootcommon.Unmarshal(tools, &entries); err != nil {
		return tools, nil // Unsupported representations retain their original bytes.
	}
	positions := ojson.ParseBytes(tools).Array()
	if len(positions) != len(entries) {
		return tools, nil
	}
	var result json.RawMessage
	cursor := 0
	for i, entry := range entries {
		var value ojson.Result
		// Match the gateway codec: the last decoded model key is effective.
		ojson.ParseBytes(entry).ForEach(func(key, member ojson.Result) bool {
			if key.Str == "model" {
				value = member
			}
			return true
		})
		if value.Type != ojson.String || value.Str == "" {
			continue
		}
		mapped, isMapped, _, err := resolveModelMapping(value.Str, modelMap)
		if err != nil {
			return nil, err
		}
		if !isMapped {
			continue
		}
		start := positions[i].Index + value.Index
		end := start + len(value.Raw)
		if value.Index < 0 || value.Index+len(value.Raw) > len(entry) || start < cursor || end > len(tools) {
			return tools, nil
		}
		// Patch only the effective value, preserving earlier duplicates and raw spans.
		patched, err := rootcommon.Marshal(mapped)
		if err != nil {
			return nil, fmt.Errorf("map_tool_model_failed: %w", err)
		}
		if result == nil {
			result = make(json.RawMessage, 0, len(tools))
		}
		result = append(result, tools[cursor:start]...)
		result = append(result, patched...)
		cursor = end
	}
	if result == nil {
		return tools, nil
	}
	return append(result, tools[cursor:]...), nil
}
