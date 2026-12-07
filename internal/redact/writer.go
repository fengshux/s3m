package redact

import (
	"bytes"
	"io"
	"sync"
)

// Writer 在写入诊断日志前按完整行脱敏。
// 尾部不完整行会保留到后续 Write，避免敏感内容恰好跨 Write 时绕过规则。
type Writer struct {
	mu      sync.Mutex
	dst     io.Writer
	pending []byte
}

func NewWriter(dst io.Writer) *Writer {
	if dst == nil {
		dst = io.Discard
	}
	return &Writer{dst: dst}
}

func (w *Writer) Write(p []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()

	originalLength := len(p)
	data := make([]byte, 0, len(w.pending)+len(p))
	data = append(data, w.pending...)
	data = append(data, p...)
	w.pending = w.pending[:0]

	start := 0
	for start < len(data) {
		relativeEnd := bytes.IndexByte(data[start:], '\n')
		if relativeEnd < 0 {
			break
		}
		end := start + relativeEnd + 1
		if err := w.write(data[start:end]); err != nil {
			w.pending = append(w.pending, data[start:]...)
			return originalLength, err
		}
		start = end
	}
	w.pending = append(w.pending, data[start:]...)
	return originalLength, nil
}

// Flush 写入没有换行结尾的剩余日志。
func (w *Writer) Flush() error {
	w.mu.Lock()
	defer w.mu.Unlock()
	if len(w.pending) == 0 {
		return nil
	}
	pending := w.pending
	w.pending = nil
	return w.write(pending)
}

// write 的调用方必须持有 w.mu。
func (w *Writer) write(p []byte) error {
	redacted := Text(string(p))
	n, err := io.WriteString(w.dst, redacted)
	if err != nil {
		return err
	}
	if n != len(redacted) {
		return io.ErrShortWrite
	}
	return nil
}
