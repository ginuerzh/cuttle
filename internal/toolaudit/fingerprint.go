package toolaudit

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"strings"
)

// Include the kind and format version. Tool definitions keep their wire
// order, including object key order, because reordering can affect caching.
func fingerprint(kind, value string) string {
	h := sha256.New()
	h.Write([]byte(kind + "\x00"))
	h.Write([]byte(value))
	return "v1:" + hex.EncodeToString(h.Sum(nil))
}

func toolsFingerprint(raw json.RawMessage) string {
	if len(raw) == 0 {
		return fingerprint("tools", "[]")
	}
	if bytes.Equal(raw, []byte("null")) {
		return ""
	}
	return fingerprint("tools", compactJSON(raw))
}

// ArgumentsFingerprint normalizes object key order without rounding large
// numbers. Preserve array order, whitespace inside strings and raw tool input.
func ArgumentsFingerprint(args string) string {
	dec := json.NewDecoder(strings.NewReader(args))
	dec.UseNumber()
	var value any
	if json.Valid([]byte(args)) && dec.Decode(&value) == nil {
		if normalized, err := json.Marshal(value); err == nil {
			args = string(normalized)
		}
	}
	return fingerprint("arguments", args)
}

// Hash the full content before flattening text blocks for display.
func resultFingerprint(raw json.RawMessage) string {
	if len(raw) == 0 {
		return ""
	}
	return fingerprint("result", compactJSON(raw))
}
