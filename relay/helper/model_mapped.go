package helper

import (
	"errors"
	"hash/fnv"
	"strconv"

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

	// map model name
	modelMapping := c.GetString("model_mapping")
	if modelMapping != "" && modelMapping != "{}" {
		var values map[string]any
		if err := rootcommon.Unmarshal([]byte(modelMapping), &values); err != nil || values == nil {
			return errors.New("unmarshal_model_mapping_failed")
		}
		modelMap := make(map[string][]string, len(values))
		for model, value := range values {
			var candidates []string
			switch value := value.(type) {
			case string:
				if value != "" {
					candidates = append(candidates, value)
				}
			case []any:
				for _, candidate := range value {
					name, ok := candidate.(string)
					if !ok {
						return errors.New("unmarshal_model_mapping_failed")
					}
					if name != "" {
						candidates = append(candidates, name)
					}
				}
			default:
				return errors.New("unmarshal_model_mapping_failed")
			}
			modelMap[model] = candidates
		}
		hash := fnv.New64a()
		_, _ = hash.Write([]byte(strconv.Itoa(info.TokenId) + ":" + strconv.Itoa(info.UserId) + ":" + info.UsingGroup))
		identityHash := hash.Sum64()

		// 支持链式模型重定向，最终使用链尾的模型
		currentModel := info.OriginModelName
		visitedModels := map[string]bool{
			currentModel: true,
		}
		for {
			candidates := modelMap[currentModel]
			baseModel := hostreasoning.BaseModelName(currentModel)
			if len(candidates) == 0 && baseModel != currentModel {
				candidates = modelMap[baseModel]
			}
			if len(candidates) > 0 {
				mappedModel := candidates[identityHash%uint64(len(candidates))]
				// 模型重定向循环检测，避免无限循环
				if visitedModels[mappedModel] {
					if mappedModel == currentModel {
						if currentModel == info.OriginModelName {
							info.IsModelMapped = false
							return nil
						}

						info.IsModelMapped = true
						break
					}
					return errors.New("model_mapping_contains_cycle")
				}
				visitedModels[mappedModel] = true
				currentModel = mappedModel
				info.IsModelMapped = true
			} else {
				break
			}
		}
		if info.IsModelMapped {
			info.UpstreamModelName = currentModel
		}
	}

	if request != nil {
		request.SetModelName(info.UpstreamModelName)
	}
	return nil
}
