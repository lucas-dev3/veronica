package claudecode

import (
	"encoding/json"
	"time"

	"github.com/lucas-dev3/veronica/internal/usage"
)

// maxUtilization is the largest utilization taken as real: claude reports a
// fraction that can pass 1 when over the limit, but nothing near 100 (10000%).
const maxUtilization = 100

// maxResetsAt is the last second of year 9999: a later time cannot be saved
// as JSON.
const maxResetsAt = 253402300799

// parseLimits reads the rate_limit_info of a rate_limit_event, seen at now.
// A window without a usable utilization and reset time stays nil; ok is false
// when neither window is usable. Only the numbers and a cleaned status word
// leave the raw event.
func parseLimits(raw json.RawMessage, now time.Time) (usage.Limits, bool) {
	w := fields(fields(raw)["unifiedWindows"])
	l := usage.Limits{FiveHour: parseWindow(w["five_hour"], now), SevenDay: parseWindow(w["seven_day"], now)}
	return l, l.FiveHour != nil || l.SevenDay != nil
}

func parseWindow(raw json.RawMessage, now time.Time) *usage.Window {
	f := fields(raw)
	var used, resets *float64 // nil: missing, null or not a number
	if json.Unmarshal(f["utilization"], &used) != nil || used == nil || *used < 0 || *used > maxUtilization {
		return nil
	}
	if json.Unmarshal(f["resetsAt"], &resets) != nil || resets == nil || *resets <= 0 || *resets > maxResetsAt {
		return nil
	}
	w := &usage.Window{Utilization: *used, ResetsAt: time.Unix(int64(*resets), 0), SeenAt: now}
	var status string
	if json.Unmarshal(f["status"], &status) == nil && status != "" {
		w.Status = safeWord(status)
	}
	return w
}
