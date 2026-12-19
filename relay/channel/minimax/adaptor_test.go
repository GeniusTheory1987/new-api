package minimax

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	relaycommon "github.com/QuantumNous/new-api/relay/common"
	relayconstant "github.com/QuantumNous/new-api/relay/constant"
	"github.com/QuantumNous/new-api/relaykit/dto"

	"github.com/gin-gonic/gin"
)

func TestGetRequestURLForImageGeneration(t *testing.T) {
	t.Parallel()

	info := &relaycommon.RelayInfo{
		RelayMode: relayconstant.RelayModeImagesGenerations,
		ChannelMeta: &relaycommon.ChannelMeta{
			ChannelBaseUrl: "https://api.minimax.chat",
		},
	}

	got, err := GetRequestURL(info)
	if err != nil {
		t.Fatalf("GetRequestURL returned error: %v", err)
	}

	want := "https://api.minimax.chat/v1/image_generation"
	if got != want {
		t.Fatalf("GetRequestURL() = %q, want %q", got, want)
	}
}

func TestConvertImageRequest(t *testing.T) {
	t.Parallel()

	adaptor := &Adaptor{}
	info := &relaycommon.RelayInfo{
		RelayMode:       relayconstant.RelayModeImagesGenerations,
		OriginModelName: "image-01",
	}
	request := dto.ImageRequest{
		Model:          "image-01",
		Prompt:         "a red fox in snowfall",
		Size:           "1536x1024",
		ResponseFormat: "url",
		N:              uintPtr(2),
	}

	got, err := adaptor.ConvertImageRequest(gin.CreateTestContextOnly(httptest.NewRecorder(), gin.New()), info, request)
	if err != nil {
		t.Fatalf("ConvertImageRequest returned error: %v", err)
	}

	body, err := json.Marshal(got)
	if err != nil {
		t.Fatalf("json.Marshal returned error: %v", err)
	}

	var payload map[string]any
	if err := json.Unmarshal(body, &payload); err != nil {
		t.Fatalf("json.Unmarshal returned error: %v", err)
	}

	if payload["model"] != "image-01" {
		t.Fatalf("model = %#v, want %q", payload["model"], "image-01")
	}
	if payload["prompt"] != request.Prompt {
		t.Fatalf("prompt = %#v, want %q", payload["prompt"], request.Prompt)
	}
	if payload["n"] != float64(2) {
		t.Fatalf("n = %#v, want 2", payload["n"])
	}
	if payload["aspect_ratio"] != "3:2" {
		t.Fatalf("aspect_ratio = %#v, want %q", payload["aspect_ratio"], "3:2")
	}
	if payload["response_format"] != "url" {
		t.Fatalf("response_format = %#v, want %q", payload["response_format"], "url")
	}
}

func TestConvertAudioRequestUsesUpstreamModelName(t *testing.T) {
	t.Parallel()

	gin.SetMode(gin.TestMode)

	speed := 1.25
	tests := []struct {
		name            string
		originModelName string
		channelMeta     *relaycommon.ChannelMeta
		wantModel       string
	}{
		{
			name:            "mapped model uses upstream model name",
			originModelName: "my-tts",
			channelMeta:     &relaycommon.ChannelMeta{UpstreamModelName: "speech-2.6-turbo"},
			wantModel:       "speech-2.6-turbo",
		},
		{
			name:            "unmapped model keeps origin model name",
			originModelName: "speech-02-hd",
			channelMeta:     &relaycommon.ChannelMeta{UpstreamModelName: "speech-02-hd"},
			wantModel:       "speech-02-hd",
		},
		{
			name:            "empty upstream model falls back to origin model name",
			originModelName: "speech-02-hd",
			channelMeta:     &relaycommon.ChannelMeta{},
			wantModel:       "speech-02-hd",
		},
		{
			name:            "missing channel meta falls back to origin model name",
			originModelName: "speech-02-hd",
			channelMeta:     nil,
			wantModel:       "speech-02-hd",
		},
	}

	for _, tt := range tests {
		tt := tt
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			adaptor := &Adaptor{}
			info := &relaycommon.RelayInfo{
				RelayMode:       relayconstant.RelayModeAudioSpeech,
				OriginModelName: tt.originModelName,
				ChannelMeta:     tt.channelMeta,
			}
			request := dto.AudioRequest{
				Model:          tt.originModelName,
				Input:          "hello minimax",
				Voice:          "female-shaonv",
				ResponseFormat: "hex",
				Speed:          &speed,
			}

			c, _ := gin.CreateTestContext(httptest.NewRecorder())
			reader, err := adaptor.ConvertAudioRequest(c, info, request)
			if err != nil {
				t.Fatalf("ConvertAudioRequest returned error: %v", err)
			}

			body, err := io.ReadAll(reader)
			if err != nil {
				t.Fatalf("io.ReadAll returned error: %v", err)
			}

			var payload MiniMaxTTSRequest
			if err := json.Unmarshal(body, &payload); err != nil {
				t.Fatalf("json.Unmarshal returned error: %v", err)
			}

			if payload.Model != tt.wantModel {
				t.Fatalf("model = %q, want %q (body: %s)", payload.Model, tt.wantModel, body)
			}
			if payload.Text != request.Input {
				t.Fatalf("text = %q, want %q", payload.Text, request.Input)
			}
			if payload.VoiceSetting.VoiceID != request.Voice {
				t.Fatalf("voice_id = %q, want %q", payload.VoiceSetting.VoiceID, request.Voice)
			}
			if payload.VoiceSetting.Speed != speed {
				t.Fatalf("speed = %v, want %v", payload.VoiceSetting.Speed, speed)
			}
			if payload.OutputFormat != "hex" {
				t.Fatalf("output_format = %q, want %q", payload.OutputFormat, "hex")
			}
			if got := c.GetString("response_format"); got != "hex" {
				t.Fatalf("response_format = %q, want %q", got, "hex")
			}
		})
	}
}

func TestDoResponseForImageGeneration(t *testing.T) {
	t.Parallel()

	gin.SetMode(gin.TestMode)
	recorder := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(recorder)

	info := &relaycommon.RelayInfo{
		RelayMode: relayconstant.RelayModeImagesGenerations,
		StartTime: time.Unix(1700000000, 0),
	}
	resp := &http.Response{
		StatusCode: http.StatusOK,
		Header:     make(http.Header),
		Body:       httptest.NewRecorder().Result().Body,
	}
	resp.Body = ioNopCloser(`{"data":{"image_urls":["https://example.com/minimax.png"]}}`)

	adaptor := &Adaptor{}
	usage, err := adaptor.DoResponse(c, resp, info)
	if err != nil {
		t.Fatalf("DoResponse returned error: %v", err)
	}
	if usage == nil {
		t.Fatalf("DoResponse returned nil usage")
	}

	body := recorder.Body.String()
	if !strings.Contains(body, `"url":"https://example.com/minimax.png"`) {
		t.Fatalf("response body = %s, want OpenAI image response with image URL", body)
	}
	if strings.Contains(body, `"image_urls"`) {
		t.Fatalf("response body = %s, should not expose raw MiniMax image_urls payload", body)
	}
}

type nopReadCloser struct {
	*strings.Reader
}

func (n nopReadCloser) Close() error {
	return nil
}

func ioNopCloser(body string) nopReadCloser {
	return nopReadCloser{Reader: strings.NewReader(body)}
}

func uintPtr(v uint) *uint {
	return &v
}
