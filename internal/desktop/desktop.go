// Package desktop shares a local Linux X11 session.
package desktop

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"runtime"
	"strconv"
	"time"

	"github.com/jezek/xgb"
	"github.com/jezek/xgb/randr"
	"github.com/jezek/xgb/xproto"
	"github.com/jezek/xgb/xtest"
	"github.com/pion/webrtc/v4/pkg/media"
	"github.com/pion/webrtc/v4/pkg/media/ivfreader"
)

type (
	Area     struct{ X, Y, W, H int }
	Settings struct {
		Monitor, FPS, Level int
		Hidden              bool
	}
)

type Command struct {
	Type string
	Code uint8
	Down bool
	X, Y float64
	Settings
}

type Host struct {
	inject    func(byte, byte, int16, int16)
	flush     func()
	closeConn func()

	Areas []Area
	held  map[[2]byte]bool
}

func Open() (*Host, error) {
	if runtime.GOOS != "linux" || os.Getenv("XDG_SESSION_TYPE") == "wayland" || os.Getenv("DISPLAY") == "" {
		return nil, errors.New("start Maestro inside a Linux X11 desktop session")
	}
	if _, err := exec.LookPath("ffmpeg"); err != nil {
		return nil, errors.New("install FFmpeg with x11grab and libvpx")
	}
	c, err := xgb.NewConn()
	if err != nil {
		return nil, errors.New("cannot access X11. Check DISPLAY and XAUTHORITY")
	}
	if xtest.Init(c) != nil {
		c.Close()
		return nil, errors.New("enable the XTEST extension on the X server")
	}
	s := xproto.Setup(c).DefaultScreen(c)
	h := &Host{closeConn: c.Close, flush: c.Sync, inject: func(kind, code byte, x, y int16) { xtest.FakeInput(c, kind, code, 0, s.Root, x, y, 0) }, held: make(map[[2]byte]bool), Areas: []Area{{0, 0, int(s.WidthInPixels), int(s.HeightInPixels)}}}
	if randr.Init(c) == nil {
		if reply, e := randr.GetMonitors(c, s.Root, true).Reply(); e == nil && reply != nil {
			for _, m := range reply.Monitors {
				h.Areas = append(h.Areas, Area{int(m.X), int(m.Y), int(m.Width), int(m.Height)})
			}
		}
	}
	return h, nil
}

func (h *Host) Close() { h.Release(); h.closeConn() }

func (h *Host) Release() {
	for k := range h.held {
		h.inject(k[0]+1, k[1], 0, 0)
		delete(h.held, k)
	}
	h.flush()
}

func (h *Host) Input(a Area, c Command) {
	var kind byte
	switch c.Type {
	case "release":
		h.Release()
		return
	case "move":
		if c.X < 0 || c.X > 1 || c.Y < 0 || c.Y > 1 {
			return
		}
		h.inject(xproto.MotionNotify, 0, int16(a.X+min(a.W-1, int(c.X*float64(a.W)))), int16(a.Y+min(a.H-1, int(c.Y*float64(a.H)))))
		return
	case "key":
		if c.Code < 8 {
			return
		}
		kind = xproto.KeyPress
	case "button":
		if c.Code < 1 || c.Code > 9 {
			return
		}
		kind = xproto.ButtonPress
	default:
		return
	}
	k := [2]byte{kind, c.Code}
	switch {
	case c.Down:
		h.held[k] = true
	case h.held[k]:
		delete(h.held, k)
		kind++
	default:
		return
	}
	h.inject(kind, c.Code, 0, 0)
}

func Stream(ctx context.Context, a Area, s Settings, write func(media.Sample) error) error {
	fps := 30
	if s.FPS == 60 {
		fps = 60
	}
	rate := []string{"2M", "5M", "10M", "18M"}[max(0, min(3, s.Level))]
	width := min(a.W, []int{960, 1600, a.W, a.W}[max(0, min(3, s.Level))])
	cmd := exec.CommandContext(ctx, "ffmpeg", "-nostdin", "-loglevel", "error", "-f", "x11grab", "-framerate", strconv.Itoa(fps),
		"-video_size", fmt.Sprintf("%dx%d", a.W, a.H), "-i", fmt.Sprintf("%s+%d,%d", os.Getenv("DISPLAY"), a.X, a.Y),
		"-vf", fmt.Sprintf("scale=%d:-2:flags=fast_bilinear", width), "-pix_fmt", "yuv420p", "-c:v", "libvpx",
		"-deadline", "realtime", "-cpu-used", "8", "-threads", "4",
		"-lag-in-frames", "0", "-auto-alt-ref", "0", "-g", strconv.Itoa(fps),
		"-b:v", rate, "-maxrate", rate, "-bufsize", "1M",
		"-fps_mode", "passthrough", "-f", "ivf", "pipe:1")
	cmd.Env = []string{"HOME=" + os.Getenv("HOME"), "DISPLAY=" + os.Getenv("DISPLAY")}
	if auth := os.Getenv("XAUTHORITY"); auth != "" {
		cmd.Env = append(cmd.Env, "XAUTHORITY="+auth)
	}
	out, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}
	if err = cmd.Start(); err != nil {
		return err
	}
	defer func() { _ = cmd.Process.Kill(); _ = cmd.Wait() }()
	reader, _, err := ivfreader.NewWith(out)
	if err != nil {
		return err
	}
	for {
		data, _, e := reader.ParseNextFrame()
		if e != nil {
			return e
		}
		if e = write(media.Sample{Data: data, Duration: time.Second / time.Duration(fps)}); e != nil {
			return e
		}
	}
}
