package docker

import "errors"

// diagnosticTail keeps the last part of command diagnostics. A long build or
// backup must not retain a line of progress for every file in memory.
const diagnosticLimit = 32 << 10

type diagnosticTail struct {
	data []byte
}

func (b *diagnosticTail) Write(p []byte) (int, error) {
	n := len(p)
	if n >= diagnosticLimit {
		b.data = append(b.data[:0], p[n-diagnosticLimit:]...)
		return n, nil
	}
	if len(b.data)+n > diagnosticLimit {
		// Discard at least half to avoid shifting the buffer on every line.
		keep := min(diagnosticLimit/2, diagnosticLimit-n)
		copy(b.data, b.data[len(b.data)-keep:])
		b.data = b.data[:keep]
	}
	b.data = append(b.data, p...)
	return n, nil
}

func (b *diagnosticTail) String() string { return string(b.data) }

// Rclone listings are JSON. Reject oversized output rather than returning a
// partial listing, and drain the pipe so the disposable container can exit.
const maxRcloneOutput = 16 << 20

var ErrRcloneOutputLimit = errors.New("backup storage response exceeds 16 MiB")

type rcloneOutput struct {
	data     []byte
	overflow bool
}

func (b *rcloneOutput) Write(p []byte) (int, error) {
	if !b.overflow {
		if len(p) > maxRcloneOutput-len(b.data) {
			b.overflow = true
			b.data = nil
		} else {
			b.data = append(b.data, p...)
		}
	}
	return len(p), nil
}
