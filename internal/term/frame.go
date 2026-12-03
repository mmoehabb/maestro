package term

import "strings"

// Frame is one rendered snapshot of an agent pane for streaming clients such
// as browser terminals. Frames are relative: "append" frames replay the lines
// that scrolled into view so client scrollback grows naturally, while "full"
// frames repaint the viewport after in-place changes or resizes.
type Frame struct {
	Mode       string   `json:"mode"` // "init", "full" or "append"
	Screen     string   `json:"screen,omitempty"`
	Scrollback []string `json:"scrollback,omitempty"` // "init" only
	Scroll     int      `json:"scroll,omitempty"`     // "append": lines scrolled off the top
	Lines      []string `json:"lines,omitempty"`      // "append": new lines above the bottom row
	Bottom     string   `json:"bottom,omitempty"`     // "append": rewritten bottom row
	X          int      `json:"x"`
	Y          int      `json:"y"`
	Cursor     bool     `json:"cursor"`
	Cols       int      `json:"cols"`
	Rows       int      `json:"rows"`
	State      State    `json:"state,omitempty"`
	Revision   uint64   `json:"revision"`
}

// ScreenLines splits a rendered screen into its lines.
func ScreenLines(screen string) []string {
	return strings.Split(strings.TrimSuffix(screen, "\n"), "\n")
}

// InitFrame builds the first frame of a stream: full screen plus scrollback.
func InitFrame(snap Snapshot, scrollback []string) Frame {
	return Frame{
		Mode:       "init",
		Screen:     strings.TrimSuffix(snap.Screen, "\n"),
		Scrollback: scrollback,
		X:          snap.X,
		Y:          snap.Y,
		Cursor:     snap.CursorVisible,
		Cols:       snap.Cols,
		Rows:       snap.Rows,
		State:      snap.State,
		Revision:   snap.Revision,
	}
}

// NextFrame renders snap relative to prev: pure scrolling appends the new
// bottom lines, any in-place change repaints the whole viewport. It returns
// the frame and the lines to remember as the previous screen.
func NextFrame(prev []string, snap Snapshot) (Frame, []string) {
	cur := ScreenLines(snap.Screen)
	frame := Frame{
		X: snap.X, Y: snap.Y, Cursor: snap.CursorVisible,
		Cols: snap.Cols, Rows: snap.Rows,
		State: snap.State, Revision: snap.Revision,
	}
	if prev == nil || len(cur) != len(prev) {
		frame.Mode = "full"
		frame.Screen = strings.TrimSuffix(snap.Screen, "\n")
		return frame, cur
	}
	if d, ok := scrollDelta(prev, cur); ok {
		frame.Mode = "append"
		frame.Scroll = d
		if d > 0 {
			frame.Lines = append([]string(nil), cur[len(cur)-d:len(cur)-1]...)
		}
		frame.Bottom = cur[len(cur)-1]
		return frame, cur
	}
	frame.Mode = "full"
	frame.Screen = strings.TrimSuffix(snap.Screen, "\n")
	return frame, cur
}

// scrollDelta returns how many lines scrolled off the top between prev and
// cur. The bottom row may differ (it is rewritten on every append frame); any
// other difference means the screens are unrelated and the caller must
// repaint fully.
func scrollDelta(prev, cur []string) (d int, ok bool) {
	for d = 0; d < len(prev); d++ {
		match := true
		for i := 0; i+d < len(prev); i++ {
			if i == len(cur)-1 {
				continue // the bottom row is always rewritten
			}
			if cur[i] != prev[i+d] {
				match = false
				break
			}
		}
		if match {
			return d, true
		}
	}
	return 0, false
}
