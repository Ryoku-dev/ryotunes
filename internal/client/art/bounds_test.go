package art

import (
	"bytes"
	"encoding/binary"
	"hash/crc32"
	"image"
	"image/png"
	"testing"
)

func TestACoverDeclaringTooManyPixelsIsRefused(t *testing.T) {
	var buf bytes.Buffer
	if err := png.Encode(&buf, image.NewGray(image.Rect(0, 0, 4, 4))); err != nil {
		t.Fatal(err)
	}
	if img, err := decodeBounded(bytes.NewReader(buf.Bytes())); err != nil || img.Bounds().Dx() != 4 {
		t.Fatalf("a small cover: %v", err)
	}
	// the header alone says 20000 by 20000
	huge := bytes.Clone(buf.Bytes())
	binary.BigEndian.PutUint32(huge[16:], 20000)
	binary.BigEndian.PutUint32(huge[20:], 20000)
	binary.BigEndian.PutUint32(huge[29:], crc32.ChecksumIEEE(huge[12:29]))
	if _, err := decodeBounded(bytes.NewReader(huge)); err == nil || err.Error() != "cover is too large to show" {
		t.Fatalf("err = %v", err)
	}
}
