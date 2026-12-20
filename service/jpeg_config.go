package service

import (
	"bytes"
	"errors"
	"image"
	"image/jpeg"
	"io"
)

// decodeJPEGConfig handles only differing chroma sampling rejected by Go's
// pixel decoder. It validates metadata, then lets DecodeConfig check everything
// else using a small corrected SOF copy. Source bytes and pixels are untouched.
func decodeJPEGConfig(data []byte, decodeErr error) (image.Config, error) {
	var unsupported jpeg.UnsupportedError
	if !errors.As(decodeErr, &unsupported) || unsupported != jpeg.UnsupportedError("luma/chroma subsampling ratio") {
		return image.Config{}, decodeErr
	}
	if len(data) < 2 || data[0] != 0xff || data[1] != 0xd8 {
		return image.Config{}, decodeErr
	}
	var corrected, originalSOF []byte
	var sofStart, sofEnd, frameBlocks int
	jfif := false
	for offset := 2; offset < len(data); {
		if data[offset] != 0xff {
			return image.Config{}, decodeErr
		}
		for offset < len(data) && data[offset] == 0xff {
			offset++
		}
		if offset >= len(data) {
			return image.Config{}, decodeErr
		}
		marker := data[offset]
		offset++
		if marker >= 0xd0 && marker <= 0xd7 {
			continue
		}
		if marker == 0xd8 || marker == 0xd9 || marker == 0 || offset+2 > len(data) {
			return image.Config{}, decodeErr
		}
		length := int(data[offset])<<8 | int(data[offset+1])
		if length < 2 || length > len(data)-offset {
			return image.Config{}, decodeErr
		}
		start, end := offset+2, offset+length
		segment := data[start:end]
		switch marker {
		case 0xe0:
			jfif = len(segment) >= 5 && string(segment[:5]) == "JFIF\x00"
		case 0xc0, 0xc1, 0xc2:
			if corrected != nil {
				return image.Config{}, decodeErr
			}
			var err error
			corrected, err = jpegChromaSOF(segment)
			if err != nil {
				return image.Config{}, err
			}
			sofStart, sofEnd = start, end
			originalSOF = segment
			for i := range 3 {
				hv := segment[7+3*i]
				frameBlocks += int(hv>>4) * int(hv&15)
			}
		case 0xda:
			// Unlike stdlib config-only decoding, require the necessary scan header
			// to be present; entropy-coded pixels need not be present.
			if corrected == nil || len(segment) < 6 || int(segment[0]) < 1 || int(segment[0]) > 3 || len(segment) != 4+2*int(segment[0]) {
				return image.Config{}, decodeErr
			}
			blocks := 0
			var seen [3]bool
			for i := range int(segment[0]) {
				component := -1
				for j := range 3 {
					if segment[1+2*i] == originalSOF[6+3*j] {
						component = j
						break
					}
				}
				if component < 0 || seen[component] {
					return image.Config{}, decodeErr
				}
				seen[component] = true
				hv := originalSOF[7+3*component]
				blocks += int(hv>>4) * int(hv&15)
			}
			// JPEG A.2: single-component scans use one block per MCU.
			if segment[0] > 1 && blocks > 10 {
				return image.Config{}, decodeErr
			}
		}
		if corrected != nil && ((jfif && frameBlocks <= 10) || marker == 0xda) {
			return jpeg.DecodeConfig(io.MultiReader(bytes.NewReader(data[:sofStart]), bytes.NewReader(corrected), bytes.NewReader(data[sofEnd:])))
		}
		offset = end
	}
	return image.Config{}, decodeErr
}

// jpegChromaSOF preserves stdlib's other supported sampling restrictions.
// JPEG B.2.2 bounds each sampling factor to 1..4 and an interleaved MCU to
// ten blocks (checked against SOS components above). Only the Cr-equals-Cb
// assumption is relaxed here.
func jpegChromaSOF(sof []byte) ([]byte, error) {
	invalid := jpeg.FormatError("invalid JPEG chroma metadata")
	if len(sof) != 15 || sof[0] != 8 || sof[5] != 3 || (sof[1] == 0 && sof[2] == 0) || (sof[3] == 0 && sof[4] == 0) {
		return nil, invalid
	}
	var h, v [3]int
	for i := range 3 {
		hv := sof[7+3*i]
		h[i], v[i] = int(hv>>4), int(hv&15)
		if h[i] < 1 || h[i] > 4 || v[i] < 1 || v[i] > 4 || h[i] == 3 || v[i] == 3 {
			return nil, invalid
		}
	}
	if v[0] == 4 || h[0]%h[1] != 0 || v[0]%v[1] != 0 || h[0]%h[2] != 0 || v[0]%v[2] != 0 || sof[10] == sof[13] {
		return nil, invalid
	}
	corrected := bytes.Clone(sof)
	corrected[13] = corrected[10]
	return corrected, nil
}
