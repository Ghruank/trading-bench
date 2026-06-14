// Package hdrcodec decodes the HdrHistogram V2 binary wire format into a
// hdrhistogram-go *Histogram.
//
// bot-worker (Rust) ships histograms produced by the `hdrhistogram` crate's
// V2Serializer, base64-encoded. The Go port (HdrHistogram/hdrhistogram-go)
// cannot read that wire format directly, so we parse the standard V2 layout
// ourselves and rebuild a Go histogram via Import. The V2 format is portable
// across language ports: same header, same ZigZag-LEB128 counts encoding, and
// — given identical (lowest, highest, sigfigs) bounds — an identical counts
// array index→value mapping, so the decoded counts line up by index.
package hdrcodec

import (
	"encoding/base64"
	"encoding/binary"
	"errors"
	"fmt"

	hdrhistogram "github.com/HdrHistogram/hdrhistogram-go"
)

const (
	// v2CookieBase identifies the V2 encoding once the word-size nibble (bits
	// 4-7) is masked off. The on-the-wire cookie is v2CookieBase | 0x10.
	v2CookieBase = 0x1c849303
	// headerLen is the fixed V2 header size: cookie(4) + payloadLen(4) +
	// normalizingIndexOffset(4) + significantDigits(4) + lowest(8) +
	// highest(8) + intToDoubleRatio(8).
	headerLen = 40
)

// DecodeBase64 decodes a base64-encoded HdrHistogram V2 serialization into a
// hdrhistogram-go *Histogram ready to Merge / query.
func DecodeBase64(b64 string) (*hdrhistogram.Histogram, error) {
	raw, err := base64.StdEncoding.DecodeString(b64)
	if err != nil {
		return nil, fmt.Errorf("base64 decode: %w", err)
	}
	return decodeV2(raw)
}

func decodeV2(buf []byte) (*hdrhistogram.Histogram, error) {
	if len(buf) < headerLen {
		return nil, fmt.Errorf("histogram too short: %d bytes", len(buf))
	}

	cookie := binary.BigEndian.Uint32(buf[0:4])
	if cookie&^0xf0 != v2CookieBase {
		return nil, fmt.Errorf("unsupported histogram cookie %#x (want V2 base %#x)", cookie, v2CookieBase)
	}

	payloadLen := int(binary.BigEndian.Uint32(buf[4:8]))
	// buf[8:12] normalizingIndexOffset — always 0 from bot-worker, unused.
	sigFigs := int(binary.BigEndian.Uint32(buf[12:16]))
	low := int64(binary.BigEndian.Uint64(buf[16:24]))
	high := int64(binary.BigEndian.Uint64(buf[24:32]))
	// buf[32:40] integerToDoubleValueConversionRatio (double) — unused.

	payloadEnd := headerLen + payloadLen
	if payloadEnd > len(buf) {
		return nil, fmt.Errorf("declared payload %d exceeds available %d bytes", payloadLen, len(buf)-headerLen)
	}

	counts, err := decodeCounts(buf[headerLen:payloadEnd])
	if err != nil {
		return nil, err
	}

	// Build a Go histogram with the same bounds and overlay the decoded counts
	// by index. copy truncates if the decoder emitted a longer trailing run
	// than the Go port allocates, and leaves zeros where V2 omitted them.
	h := hdrhistogram.New(low, high, sigFigs)
	snap := h.Export()
	copy(snap.Counts, counts)
	return hdrhistogram.Import(snap), nil
}

// decodeCounts expands the ZigZag-LEB128 encoded counts payload into a dense
// per-bucket slice. A negative decoded value is a run length of that many
// zero-count buckets; a non-negative value is the count of the next bucket.
func decodeCounts(payload []byte) ([]int64, error) {
	counts := make([]int64, 0, len(payload))
	for i := 0; i < len(payload); {
		v, n, err := readZigZagVarint(payload[i:])
		if err != nil {
			return nil, err
		}
		i += n
		if v < 0 {
			for z := int64(0); z < -v; z++ {
				counts = append(counts, 0)
			}
		} else {
			counts = append(counts, v)
		}
	}
	return counts, nil
}

// readZigZagVarint decodes one HdrHistogram ZigZag-encoded LEB128 varint:
// 7 bits per byte little-endian with a 0x80 continuation bit, then ZigZag
// decode of the assembled value. Returns the value and bytes consumed.
func readZigZagVarint(b []byte) (int64, int, error) {
	var result uint64
	var shift uint
	for n := 0; n < len(b); n++ {
		by := b[n]
		result |= uint64(by&0x7f) << shift
		if by&0x80 == 0 {
			// ZigZag decode: (u >> 1) ^ -(u & 1).
			return int64(result>>1) ^ -int64(result&1), n + 1, nil
		}
		shift += 7
		if shift >= 64 {
			return 0, 0, errors.New("zigzag varint exceeds 64 bits")
		}
	}
	return 0, 0, errors.New("truncated zigzag varint")
}
