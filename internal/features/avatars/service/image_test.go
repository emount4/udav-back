package service

import (
	"bytes"
	"errors"
	"image"
	"image/png"
	"testing"
)

func TestVerifyAvatarImageChecksContentAndDimensions(t *testing.T) {
	encode := func(width, height int) []byte {
		t.Helper()
		var data bytes.Buffer
		if err := png.Encode(&data, image.NewNRGBA(image.Rect(0, 0, width, height))); err != nil {
			t.Fatal(err)
		}
		return data.Bytes()
	}
	valid := encode(3, 5)
	info, err := verifyImage(valid, "image/png")
	if err != nil || info.Width != 3 || info.Height != 5 || len(info.SHA256) != 64 {
		t.Fatalf("valid avatar: %+v, %v", info, err)
	}
	for _, tc := range []struct {
		name, contentType string
		data              []byte
	}{
		{"content type mismatch", "image/jpeg", valid},
		{"truncated PNG", "image/png", valid[:len(valid)-12]},
		{"image side exceeds the limit", "image/png", encode(maxImageSide+1, 1)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := verifyImage(tc.data, tc.contentType); !errors.Is(err, errImage) {
				t.Fatalf("expected invalid image, got %v", err)
			}
		})
	}
}
