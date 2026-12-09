package domain

import "time"

const (
	Activity90Methodology = "rhs-mvp-1.2.0"
	legacyWindowDays      = 140
)

// ActivityWindow fixes the analysis window according to its accepted methodology.
func (v Versions) ActivityWindow(at time.Time) Window {
	return windowEndingAt(at, v.ActivityWindowDays())
}

func (v Versions) ActivityWindowDays() int {
	if v.Methodology == Activity90Methodology {
		return 90
	}
	return legacyWindowDays
}

func windowEndingAt(at time.Time, days int) Window {
	at = at.UTC()
	return Window{From: at.Add(-time.Duration(days) * 24 * time.Hour), Until: at}
}

func (w Window) Equal(other Window) bool {
	return w.From.Equal(other.From) && w.Until.Equal(other.Until)
}
