package claudecode

import "bytes"

// MaxStatusOutput is how much of a status program's output is kept.
const MaxStatusOutput = 4 << 10

// CappedBuffer keeps the first Max bytes written (MaxStatusOutput when Max
// is zero) and discards the rest. Write always reports full success, so the
// pipe keeps draining and the child never blocks.
type CappedBuffer struct {
	Max       int
	buf       bytes.Buffer
	truncated bool
}

func (c *CappedBuffer) Write(p []byte) (int, error) {
	limit := c.Max
	if limit <= 0 {
		limit = MaxStatusOutput
	}
	room := limit - c.buf.Len()
	if len(p) > room {
		c.truncated = true
	}
	if room > 0 {
		c.buf.Write(p[:min(room, len(p))])
	}
	return len(p), nil
}

// Bytes returns what was kept.
func (c *CappedBuffer) Bytes() []byte { return c.buf.Bytes() }

// Truncated reports whether anything written was discarded.
func (c *CappedBuffer) Truncated() bool { return c.truncated }
