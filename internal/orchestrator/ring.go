package orchestrator

// Ring is a fixed-capacity buffer that keeps the newest lines. It is not safe
// for concurrent use; the caller must lock.
type Ring struct {
	buf  []Line
	head int // index of the oldest line
	n    int
	// total counts every line ever added, so the line at Lines()[i] has
	// the stable absolute index Total()-Len()+i.
	total uint64
	// copied counts the lines copied out by Lines and Tail; a test seam that
	// lets tests bound the cost of readers.
	copied int
}

// NewRing returns a Ring holding at most capacity lines (minimum 1).
func NewRing(capacity int) *Ring {
	if capacity < 1 {
		capacity = 1
	}
	return &Ring{buf: make([]Line, capacity)}
}

// Add appends l, dropping the oldest line when full.
func (r *Ring) Add(l Line) {
	r.total++
	if r.n < len(r.buf) {
		r.buf[(r.head+r.n)%len(r.buf)] = l
		r.n++
		return
	}
	r.buf[r.head] = l
	r.head = (r.head + 1) % len(r.buf)
}

// Lines returns a copy of the stored lines, oldest first.
func (r *Ring) Lines() []Line {
	out := make([]Line, r.n)
	for i := range out {
		out[i] = r.buf[(r.head+i)%len(r.buf)]
	}
	r.copied += len(out)
	return out
}

// Tail returns a copy of the newest n stored lines (all of them when n is
// larger than Len), oldest first. n <= 0 gives an empty slice. It copies only
// those lines, so its cost is O(n) whatever the capacity.
func (r *Ring) Tail(n int) []Line {
	if n > r.n {
		n = r.n
	}
	if n <= 0 {
		return []Line{}
	}
	out := make([]Line, n)
	start := r.head + r.n - n
	for i := range out {
		out[i] = r.buf[(start+i)%len(r.buf)]
	}
	r.copied += n
	return out
}

// Total returns how many lines were ever added (stored or dropped).
func (r *Ring) Total() uint64 { return r.total }

// Len returns the number of stored lines.
func (r *Ring) Len() int { return r.n }

// updateLast applies f to the newest line; it does nothing when empty.
func (r *Ring) updateLast(f func(*Line)) {
	if r.n == 0 {
		return
	}
	f(&r.buf[(r.head+r.n-1)%len(r.buf)])
}
