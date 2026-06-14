package hdrcodec

import (
	"encoding/base64"
	"encoding/binary"
	"testing"
)

func TestReadZigZagVarint(t *testing.T) {
	cases := []struct {
		bytes []byte
		want  int64
		n     int
	}{
		{[]byte{0x00}, 0, 1},
		{[]byte{0x01}, -1, 1},
		{[]byte{0x02}, 1, 1},
		{[]byte{0x7e}, 63, 1},
		{[]byte{0x80, 0x01}, 64, 2}, // multi-byte LEB128
		{[]byte{0x09}, -5, 1},       // negative run length
	}
	for _, c := range cases {
		got, n, err := readZigZagVarint(c.bytes)
		if err != nil {
			t.Fatalf("readZigZagVarint(% x): %v", c.bytes, err)
		}
		if got != c.want || n != c.n {
			t.Errorf("readZigZagVarint(% x) = (%d, %d), want (%d, %d)", c.bytes, got, n, c.want, c.n)
		}
	}
}

func TestDecodeCountsRunLength(t *testing.T) {
	// -2 (two zeros), then 3, then 5  ->  [0, 0, 3, 5]
	payload := []byte{0x03, 0x06, 0x0a}
	got, err := decodeCounts(payload)
	if err != nil {
		t.Fatal(err)
	}
	want := []int64{0, 0, 3, 5}
	if len(got) != len(want) {
		t.Fatalf("len = %d, want %d (%v)", len(got), len(want), got)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("counts[%d] = %d, want %d", i, got[i], want[i])
		}
	}
}

func TestDecodeBase64FullBuffer(t *testing.T) {
	// Hand-build a minimal V2 buffer: counts [0, 0, 3, 5] => total 8.
	payload := []byte{0x03, 0x06, 0x0a}
	buf := make([]byte, headerLen+len(payload))
	binary.BigEndian.PutUint32(buf[0:4], v2CookieBase|0x10) // on-wire cookie
	binary.BigEndian.PutUint32(buf[4:8], uint32(len(payload)))
	binary.BigEndian.PutUint32(buf[8:12], 0)  // normalizing index offset
	binary.BigEndian.PutUint32(buf[12:16], 2) // significant digits
	binary.BigEndian.PutUint64(buf[16:24], 1) // lowest discernible value
	binary.BigEndian.PutUint64(buf[24:32], 1000)
	// buf[32:40] conversion ratio left zero (unused)
	copy(buf[headerLen:], payload)

	h, err := DecodeBase64(base64.StdEncoding.EncodeToString(buf))
	if err != nil {
		t.Fatal(err)
	}
	if got := h.TotalCount(); got != 8 {
		t.Errorf("TotalCount = %d, want 8", got)
	}
}

func TestDecodeBase64RejectsBadCookie(t *testing.T) {
	buf := make([]byte, headerLen)
	binary.BigEndian.PutUint32(buf[0:4], 0xdeadbeef)
	if _, err := DecodeBase64(base64.StdEncoding.EncodeToString(buf)); err == nil {
		t.Error("expected error for bad cookie, got nil")
	}
}
