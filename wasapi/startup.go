package wasapi

const startupEvents = 8

// A shared stream starts with one engine period plus half a period of
// scheduling slack. Restore the full endpoint buffer after the first few
// events. Never change the physical buffer size or the replay queue.
type startupWindow struct {
	depth     uint32
	idleDepth uint32
	quiet     bool
	probeMS   uint32
	left      int
}

func startupPeriod(duration100ns int64, rate, capacity uint32) startupWindow {
	// Short-period clients already have sub-10 ms events. Very long or
	// unknown driver periods are not suitable for a reduced reserve.
	if duration100ns < 100000 || duration100ns > 200000 || rate == 0 {
		return startupWindow{}
	}
	// An unusually deep client (e.g. a high-latency transport) may
	// depend on the extra reserve. Leave buffers over 2.5 periods alone.
	units := uint64(duration100ns) * uint64(rate)
	depth := (units*3 + 19999999) / 20000000
	if depth >= uint64(capacity) || uint64(capacity)*20000000 > units*5 {
		return startupWindow{}
	}
	// Only trim further once the previous tail has been presented.
	// Use ceil(1.25 periods) for silence, never to prime active audio.
	return startupWindow{depth: uint32(depth), idleDepth: uint32((units*5 + 39999999) / 40000000), probeMS: uint32(duration100ns / 30000), left: startupEvents}
}

func (w *startupWindow) event(padding uint32, activated, idle bool) {
	if w.depth == 0 {
		return
	}
	// An empty endpoint is a warning even if the source ring is full.
	// Prefer the full reserve for the rest of this client lifetime.
	if padding == 0 {
		*w = startupWindow{}
		return
	}
	// Keep silence short before parking. Preparing another voice during
	// sustained playback must not shrink an already stable queue.
	w.quiet = idle && !activated
	if idle || activated && w.left > 0 {
		w.left = startupEvents
	} else if w.left > 0 {
		w.left--
	}
}

func (w startupWindow) available(capacity, padding uint32) uint32 {
	if w.quiet {
		capacity = w.idleDepth
	} else if w.left > 0 {
		capacity = w.depth
	}
	if padding >= capacity {
		return 0
	}
	return capacity - padding
}
