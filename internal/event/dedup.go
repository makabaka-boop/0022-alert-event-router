package event

import (
	"crypto/sha256"
	"encoding/hex"
	"sort"
	"strings"
)

// ComputeKey builds a stable idempotency key from event fields.
func ComputeKey(in *Input) string {
	var sb strings.Builder
	sb.WriteString(in.Source)
	sb.WriteByte(0)
	sb.WriteString(in.Level)
	sb.WriteByte(0)
	sb.WriteString(in.Title)
	sb.WriteByte(0)
	sb.WriteString(in.Message)
	sb.WriteByte(0)
	sb.WriteString(itoa(in.OccurredAt))
	sb.WriteByte(0)
	if in.DedupKey != "" {
		sb.WriteString(in.DedupKey)
		sb.WriteByte(0)
	}
	keys := make([]string, 0, len(in.Tags))
	for k := range in.Tags {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		sb.WriteString(k)
		sb.WriteByte('=')
		sb.WriteString(in.Tags[k])
		sb.WriteByte(0)
	}
	sum := sha256.Sum256([]byte(sb.String()))
	return hex.EncodeToString(sum[:])
}

func itoa(n int64) string {
	if n == 0 {
		return "0"
	}
	neg := n < 0
	if neg {
		n = -n
	}
	var b [20]byte
	i := len(b)
	for n > 0 {
		i--
		b[i] = byte('0' + n%10)
		n /= 10
	}
	if neg {
		i--
		b[i] = '-'
	}
	return string(b[i:])
}
