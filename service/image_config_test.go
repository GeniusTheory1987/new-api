package service

import (
	"bytes"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"image"
	"image/gif"
	"image/jpeg"
	"image/png"
	"net/http/httptest"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/relaykit/types"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Header-only fixture: config decoding deliberately does not validate pixels.
func jpegConfigFixture(marker, y, cb, cr byte) []byte {
	return []byte{0xff, 0xd8, 0xff, marker, 0, 17, 8, 2, 0, 4, 0, 3, 1, y, 0, 2, cb, 1, 3, cr, 1,
		0xff, 0xda, 0, 12, 3, 1, 0, 2, 0x11, 3, 0x11, 0, 63, 0}
}

func TestImageConfigDifferingChroma(t *testing.T) {
	for _, marker := range []byte{0xc0, 0xc1, 0xc2} {
		t.Run(fmt.Sprintf("SOF%x", marker-0xc0), func(t *testing.T) {
			data := jpegConfigFixture(marker, 0x22, 0x11, 0x22)
			original := bytes.Clone(data)
			_, err := jpeg.DecodeConfig(bytes.NewReader(data))
			require.Error(t, err, "fixture must reproduce stdlib rejection")
			for _, decode := range []func([]byte) (image.Config, string, error){decodeImageConfig, func(b []byte) (image.Config, string, error) { return getImageConfig(bytes.NewReader(b)) }} {
				config, format, err := decode(data)
				require.NoError(t, err)
				assert.Equal(t, "jpeg", format)
				assert.Equal(t, 1024, config.Width)
				assert.Equal(t, 512, config.Height)
			}
			assert.Equal(t, original, data, "input is never rewritten")
		})
	}
}

func TestImageConfigJPEGMetadataMarkers(t *testing.T) {
	good := jpegConfigFixture(0xc0, 0x22, 0x11, 0x22)
	jfif := append([]byte{0xff, 0xd8, 0xff, 0xe0, 0, 16, 'J', 'F', 'I', 'F', 0, 1, 1, 0, 0, 1, 0, 1, 0, 0}, good[2:21]...)
	comment := append([]byte{0xff, 0xd8, 0xff, 0xfe, 0, 4, 'o', 'k', 0xff}, good[2:]...)
	for _, tc := range []struct {
		name string
		data []byte
	}{
		{"JFIF config without pixels", jfif}, {"comment and marker fill", comment},
		{"reverse chroma sampling", jpegConfigFixture(0xc0, 0x22, 0x22, 0x11)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			for _, decode := range []func([]byte) (image.Config, string, error){decodeImageConfig, func(b []byte) (image.Config, string, error) { return getImageConfig(bytes.NewReader(b)) }} {
				config, format, err := decode(tc.data)
				require.NoError(t, err)
				assert.Equal(t, "jpeg", format)
				assert.Equal(t, 1024, config.Width)
				assert.Equal(t, 512, config.Height)
			}
		})
	}
}

func TestImageConfigJPEGScanSampling(t *testing.T) {
	data, err := hex.DecodeString("ffd8ffc20011080200040003014200022101031101ffda0008010100000000")
	require.NoError(t, err)
	for _, tc := range []struct {
		name  string
		data  []byte
		valid bool
	}{
		{"single component exact review fixture", data, true},
		{"two components ten blocks", append(bytes.Clone(data[:21]), []byte{0xff, 0xda, 0, 10, 2, 1, 0, 2, 0, 0, 0, 0}...), true},
		{"interleaved eleven blocks", jpegConfigFixture(0xc2, 0x42, 0x21, 0x11), false},
		{"unknown scan component", append(bytes.Clone(data[:21]), []byte{0xff, 0xda, 0, 8, 1, 4, 0, 0, 0, 0}...), false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			for _, decode := range []func([]byte) (image.Config, string, error){decodeImageConfig, func(b []byte) (image.Config, string, error) { return getImageConfig(bytes.NewReader(b)) }} {
				config, format, err := decode(tc.data)
				if !tc.valid {
					assert.Error(t, err)
					continue
				}
				require.NoError(t, err)
				assert.Equal(t, "jpeg", format)
				assert.Equal(t, 1024, config.Width)
				assert.Equal(t, 512, config.Height)
			}
		})
	}
}

func TestImageConfigMalformedJPEG(t *testing.T) {
	good := jpegConfigFixture(0xc0, 0x22, 0x11, 0x22)
	cases := []struct {
		name string
		data []byte
	}{
		{"truncated SOI", good[:1]}, {"truncated length", good[:5]}, {"truncated SOF", good[:20]},
		{"missing next marker", good[:21]}, {"truncated SOS", good[:28]},
		{"zero sampling", jpegConfigFixture(0xc0, 0x22, 0x11, 0)},
		{"sampling above four", jpegConfigFixture(0xc0, 0x22, 0x11, 0x52)},
		{"nondividing chroma", jpegConfigFixture(0xc0, 0x22, 0x11, 0x31)},
		{"unsupported luma", jpegConfigFixture(0xc0, 0x24, 0x11, 0x22)},
		{"too many MCU blocks", jpegConfigFixture(0xc0, 0x42, 0x11, 0x22)},
	}
	for _, change := range []struct {
		name  string
		index int
		value byte
	}{
		{"short segment", 5, 1}, {"long segment", 5, 30}, {"precision", 6, 12},
		{"zero width", 9, 0}, {"zero height", 7, 0}, {"component count", 11, 2},
		{"repeated component", 18, 2}, {"quantization table", 20, 4}, {"unsupported SOF", 3, 0xc3},
	} {
		data := bytes.Clone(good)
		data[change.index] = change.value
		cases = append(cases, struct {
			name string
			data []byte
		}{change.name, data})
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, _, err := decodeImageConfig(tc.data)
			assert.Error(t, err)
			_, _, err = getImageConfig(bytes.NewReader(tc.data))
			assert.Error(t, err)
		})
	}
}

func TestImageConfigNormalFormats(t *testing.T) {
	img := image.NewRGBA(image.Rect(0, 0, 16, 8))
	for _, tc := range []struct {
		name   string
		encode func(*bytes.Buffer) error
	}{
		{"jpeg", func(b *bytes.Buffer) error { return jpeg.Encode(b, img, nil) }},
		{"png", func(b *bytes.Buffer) error { return png.Encode(b, img) }},
		{"gif", func(b *bytes.Buffer) error { return gif.Encode(b, img, nil) }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var b bytes.Buffer
			require.NoError(t, tc.encode(&b))
			expected, format, err := image.DecodeConfig(bytes.NewReader(b.Bytes()))
			require.NoError(t, err)
			actual, actualFormat, err := decodeImageConfig(b.Bytes())
			require.NoError(t, err)
			assert.Equal(t, expected, actual)
			assert.Equal(t, format, actualFormat)
			legacy, legacyFormat, err := getImageConfig(bytes.NewReader(b.Bytes()))
			require.NoError(t, err)
			assert.Equal(t, expected, legacy)
			assert.Equal(t, format, legacyFormat)
		})
	}
	// Minimal VP8X header understood by the existing WebP config decoder.
	webp := append([]byte("RIFF\x16\x00\x00\x00WEBPVP8X\x0a\x00\x00\x00"), []byte{0, 0, 0, 0, 15, 0, 0, 7, 0, 0}...)
	// Existing HEIF ispe path: ftyp + full meta box containing ispe.
	heif := []byte{0, 0, 0, 12, 'f', 't', 'y', 'p', 'h', 'e', 'i', 'c', 0, 0, 0, 32, 'm', 'e', 't', 'a', 0, 0, 0, 0, 0, 0, 0, 20, 'i', 's', 'p', 'e', 0, 0, 0, 0, 0, 0, 0, 16, 0, 0, 0, 8}
	for _, tc := range []struct {
		name string
		data []byte
	}{{"webp", webp}, {"heic", heif}} {
		t.Run(tc.name, func(t *testing.T) {
			for _, decode := range []func([]byte) (image.Config, string, error){decodeImageConfig, func(b []byte) (image.Config, string, error) { return getImageConfig(bytes.NewReader(b)) }} {
				config, format, err := decode(tc.data)
				require.NoError(t, err)
				assert.Equal(t, tc.name, format)
				assert.Equal(t, 16, config.Width)
				assert.Equal(t, 8, config.Height)
			}
		})
	}
}

func TestImageTokenDifferingChroma(t *testing.T) {
	oldMedia, oldNotStream := constant.GetMediaToken, constant.GetMediaTokenNotStream
	oldCache := common.GetDiskCacheConfig()
	constant.GetMediaToken, constant.GetMediaTokenNotStream = true, true
	common.SetDiskCacheConfig(common.DiskCacheConfig{})
	t.Cleanup(func() {
		constant.GetMediaToken, constant.GetMediaTokenNotStream = oldMedia, oldNotStream
		common.SetDiskCacheConfig(oldCache)
	})
	for _, tc := range []struct {
		name, detail string
		stream       bool
		want         int
	}{
		{"stream high", "high", true, 425}, {"nonstream high", "high", false, 425}, {"low", "low", true, 85},
	} {
		t.Run(tc.name, func(t *testing.T) {
			data := base64.StdEncoding.EncodeToString(jpegConfigFixture(0xc0, 0x22, 0x11, 0x22))
			source := types.NewBase64FileSource(data, "image/jpeg")
			c, _ := gin.CreateTestContext(httptest.NewRecorder())
			c.Request = httptest.NewRequest("POST", "/", nil)
			t.Cleanup(func() { CleanupFileSources(c) })
			tokens, err := getImageToken(c, types.NewImageFileMeta(source, tc.detail), "gpt-4o", tc.stream)
			require.NoError(t, err)
			assert.Equal(t, tc.want, tokens)
			assert.Equal(t, data, source.Base64Data)
			if tc.detail == "high" {
				require.NotNil(t, source.GetCache())
				cached, err := source.GetCache().GetBase64Data()
				require.NoError(t, err)
				assert.Equal(t, data, cached)
			}
		})
	}
}
