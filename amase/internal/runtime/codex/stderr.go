package codex

import "io"

func (s *Session) drainStderr(mirror io.Writer) {
	defer close(s.stderrDone)
	defer s.stderrPipe.Close()
	if mirror == nil {
		_, _ = io.Copy(s.stderr, s.stderrPipe)
		return
	}

	// Keep draining and retaining diagnostics if the caller's writer stalls.
	chunks := make(chan []byte, 8)
	defer close(chunks)
	go func() {
		for chunk := range chunks {
			if _, err := mirror.Write(chunk); err != nil {
				return
			}
		}
	}()
	var buf [stderrTailBytes]byte
	for {
		n, err := s.stderrPipe.Read(buf[:])
		if n > 0 {
			_, _ = s.stderr.Write(buf[:n])
			select {
			case chunks <- append([]byte(nil), buf[:n]...):
			default:
			}
		}
		if err != nil {
			return
		}
	}
}
