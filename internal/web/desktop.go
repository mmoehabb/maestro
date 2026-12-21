package web

import (
	"context"
	"net"
	"net/http"
	"time"

	"github.com/gorilla/websocket"
	"github.com/pion/webrtc/v4"

	"github.com/mmoehabb/maestro/internal/desktop"
)

func (s *Server) desktopStream(w http.ResponseWriter, r *http.Request) {
	session := s.auth.session(r, false)
	if session == nil || !terminalOrigin(r) {
		httpError(w, 403, "desktop requires sign-in and same origin")
		return
	}
	ws, err := terminalUpgrader.Upgrade(w, r, nil)
	if err != nil {
		return
	}
	defer ws.Close()
	fail := func(msg string) {
		_ = ws.SetWriteDeadline(time.Now().Add(terminalWriteTimeout))
		_ = ws.WriteJSON(map[string]string{"error": msg})
	}
	s.terminalMu.Lock()
	if s.desktopBusy || s.ctx.Err() != nil {
		s.terminalMu.Unlock()
		fail("Desktop busy. Disconnect the other client first.")
		return
	}
	s.desktopBusy = true
	s.terminals.Add(1)
	s.terminalMu.Unlock()
	defer func() { s.terminalMu.Lock(); s.desktopBusy = false; s.terminalMu.Unlock(); s.terminals.Done() }()
	ctx, cancel := context.WithCancel(s.ctx)
	defer cancel()
	stop := context.AfterFunc(ctx, func() { _ = ws.Close() })
	defer stop()
	ws.SetReadLimit(65536)
	pong := func(string) error { return ws.SetReadDeadline(time.Now().Add(terminalReadTimeout)) }
	_ = pong("")
	ws.SetPongHandler(pong)
	go s.watchTerminal(ctx, cancel, r, ws, session.done)
	host, err := desktop.Open()
	if err != nil {
		fail(err.Error())
		return
	}
	defer host.Close()
	addr := r.Context().Value(http.LocalAddrContextKey).(*net.TCPAddr)
	// Keep the controller slot while a hidden pane is paused. Each new
	// view gets its own track so stale frames cannot unlock remote input.
	for ctx.Err() == nil && desktopCapture(ctx, cancel, ws, host, addr, fail) {
		host.Release()
	}
}

func desktopCapture(ctx context.Context, cancel context.CancelFunc, ws *websocket.Conn, host *desktop.Host, addr *net.TCPAddr, fail func(string)) bool {
	pc, track, cleanup, err := desktopPeer(addr)
	if err != nil {
		fail("Cannot start WebRTC. Check that the HTTP port is free for UDP.")
		return false
	}
	defer cleanup()
	// A retired peer must never close the next capture's signaling socket.
	peerCtx, retire := context.WithCancel(ctx)
	defer retire()
	timer := time.AfterFunc(25*time.Second, func() {
		if peerCtx.Err() == nil {
			cancel()
		}
	})
	defer timer.Stop()
	pc.OnConnectionStateChange(func(state webrtc.PeerConnectionState) {
		switch state {
		case webrtc.PeerConnectionStateConnected:
			timer.Stop()
		case webrtc.PeerConnectionStateFailed, webrtc.PeerConnectionStateDisconnected:
			if peerCtx.Err() == nil {
				cancel()
			}
		}
	})
	offer, err := pc.CreateOffer(nil)
	if err != nil {
		return false
	}
	gathered := webrtc.GatheringCompletePromise(pc)
	if pc.SetLocalDescription(offer) != nil {
		return false
	}
	select {
	case <-ctx.Done():
		return false
	case <-gathered:
	}
	_ = ws.SetWriteDeadline(time.Now().Add(terminalWriteTimeout))
	if ws.WriteJSON(map[string]any{"offer": pc.LocalDescription(), "areas": host.Areas}) != nil {
		return false
	}
	var answer webrtc.SessionDescription
	if ws.ReadJSON(&answer) != nil || answer.Type != webrtc.SDPTypeAnswer || pc.SetRemoteDescription(answer) != nil {
		return false
	}
	var settings desktop.Settings
	settings.Hidden = true
	stopStream := func() {}
	defer func() { stopStream() }()
	for {
		var c desktop.Command
		if ws.ReadJSON(&c) != nil || ctx.Err() != nil {
			return false
		}
		if c.Type == "restart" {
			return true
		}
		if c.Type != "settings" {
			if !settings.Hidden && pc.ConnectionState() == webrtc.PeerConnectionStateConnected {
				host.Input(host.Areas[settings.Monitor], c)
			}
			continue
		}
		if c.Monitor < 0 || c.Monitor >= len(host.Areas) {
			return false
		}
		if settings == c.Settings {
			continue
		}
		// Only the first visible settings on this peer may select a monitor.
		// Subsequent encoder changes preserve held keys and mouse buttons.
		if !settings.Hidden && c.Hidden {
			host.Release()
		}
		if !settings.Hidden && !c.Hidden && settings.Monitor != c.Monitor {
			return false
		}
		stopStream()
		settings = c.Settings
		if settings.Hidden {
			continue
		}
		stream, halt := context.WithCancel(ctx)
		done := make(chan struct{})
		stopStream = func() { halt(); <-done }
		go func(opts desktop.Settings) {
			defer close(done)
			if desktop.Stream(stream, host.Areas[opts.Monitor], opts, track.WriteSample) != nil && stream.Err() == nil {
				fail("Capture failed. Check DISPLAY, monitor geometry and FFmpeg x11grab/libvpx support.")
				cancel()
			}
		}(settings)
	}
}

func desktopPeer(addr *net.TCPAddr) (*webrtc.PeerConnection, *webrtc.TrackLocalStaticSample, func(), error) {
	udp, err := net.ListenUDP("udp", &net.UDPAddr{IP: addr.IP, Port: addr.Port, Zone: addr.Zone})
	if err != nil {
		return nil, nil, nil, err
	}
	mux := webrtc.NewICEUDPMux(nil, udp)
	var engine webrtc.SettingEngine
	engine.SetICEUDPMux(mux)
	engine.SetIncludeLoopbackCandidate(true)
	pc, err := webrtc.NewAPI(webrtc.WithSettingEngine(engine)).NewPeerConnection(webrtc.Configuration{})
	if err != nil {
		_ = mux.Close()
		return nil, nil, nil, err
	}
	cleanup := func() { _ = pc.Close(); _ = mux.Close() }
	track, err := webrtc.NewTrackLocalStaticSample(webrtc.RTPCodecCapability{MimeType: webrtc.MimeTypeVP8}, "screen", "desktop")
	if err != nil {
		cleanup()
		return nil, nil, nil, err
	}
	sender, err := pc.AddTrack(track)
	if err != nil {
		cleanup()
		return nil, nil, nil, err
	}
	go func() {
		for {
			if _, _, e := sender.ReadRTCP(); e != nil {
				return
			}
		}
	}()
	return pc, track, cleanup, nil
}
