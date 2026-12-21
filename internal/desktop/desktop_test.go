package desktop

import (
	"context"
	"os"
	"testing"
	"time"

	"github.com/pion/webrtc/v4/pkg/media"
)

func TestX11Capture(t *testing.T) {
	if os.Getenv("MAESTRO_TEST_X11") == "" {
		t.Skip("run under Xvfb with MAESTRO_TEST_X11=1")
	}
	host, err := Open()
	if err != nil {
		t.Fatal(err)
	}
	defer host.Close()
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	frames := 0
	err = Stream(ctx, host.Areas[0], Settings{Level: 2}, func(sample media.Sample) error {
		if len(sample.Data) > 0 {
			frames++
		}
		if frames >= 3 {
			cancel()
		}
		return nil
	})
	if frames < 3 {
		t.Fatalf("captured %d frames: %v", frames, err)
	}
}

func TestPointerAndHeldKeys(t *testing.T) {
	var events [][4]int
	h := Host{held: map[[2]byte]bool{}, flush: func() {}, inject: func(kind, code byte, x, y int16) {
		events = append(events, [4]int{int(kind), int(code), int(x), int(y)})
	}}
	area := Area{1920, 100, 800, 600}
	h.Input(area, Command{Type: "move", X: 1, Y: .5})
	h.Input(area, Command{Type: "move", X: -1})
	h.Input(area, Command{Type: "key", Code: 37, Down: true})
	h.Input(area, Command{Type: "key", Code: 38})
	h.Release()
	h.Release()
	if len(events) != 3 || events[0] != [4]int{6, 0, 2719, 400} || events[1] != [4]int{2, 37, 0, 0} || events[2] != [4]int{3, 37, 0, 0} {
		t.Fatalf("unexpected input %v", events)
	}
}
