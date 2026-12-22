package sshpool

import (
	"sync"
)

const (
	DefaultMaxProbeBytes  = 256 * 1024 // 256 KiB
	DefaultMaxLogBytes    = 64 * 1024  // 64 KiB
	DefaultMaxActionBytes = 64 * 1024  // 64 KiB
)

// LimitedTailBuffer is an io.Writer that retains only the final maxBytes written.
// Prevents huge remote logs or runaway commands from causing OOM or UI freezes (EC5).
type LimitedTailBuffer struct {
	mu           sync.Mutex
	maxBytes     int
	buf          []byte
	totalBytes   int64
	droppedBytes int64
}

func NewLimitedTailBuffer(maxBytes int) *LimitedTailBuffer {
	if maxBytes <= 0 {
		maxBytes = DefaultMaxActionBytes
	}
	return &LimitedTailBuffer{
		maxBytes: maxBytes,
		buf:      make([]byte, 0, min(maxBytes, 4096)),
	}
}

func (b *LimitedTailBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	n := len(p)
	b.totalBytes += int64(n)
	if n == 0 {
		return 0, nil
	}
	if n >= b.maxBytes {
		b.droppedBytes += int64(len(b.buf)) + int64(n-b.maxBytes)
		b.buf = append(b.buf[:0], p[n-b.maxBytes:]...)
		return n, nil
	}
	excess := len(b.buf) + n - b.maxBytes
	if excess > 0 {
		b.droppedBytes += int64(excess)
		copy(b.buf, b.buf[excess:])
		b.buf = b.buf[:len(b.buf)-excess]
	}
	b.buf = append(b.buf, p...)
	return n, nil
}

func (b *LimitedTailBuffer) Bytes() []byte {
	b.mu.Lock()
	defer b.mu.Unlock()
	out := make([]byte, len(b.buf))
	copy(out, b.buf)
	return out
}

func (b *LimitedTailBuffer) String() string {
	return string(b.Bytes())
}

func (b *LimitedTailBuffer) Truncated() bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.droppedBytes > 0
}

func (b *LimitedTailBuffer) DroppedBytes() int64 {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.droppedBytes
}

func (b *LimitedTailBuffer) TotalBytes() int64 {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.totalBytes
}
