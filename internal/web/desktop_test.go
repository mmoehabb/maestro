package web

import (
	"errors"
	"net"
	"testing"
	"time"

	"github.com/pion/webrtc/v4"
	"github.com/pion/webrtc/v4/pkg/media"
)

func TestDesktopVideo(t *testing.T) {
	// Windows can reserve a UDP port independently of TCP. Keep rejected
	// TCP listeners open so the OS picks a different port on each attempt.
	var lastErr error
	for range 16 {
		listener, err := net.ListenTCP("tcp4", &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1)})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = listener.Close() })
		addr := listener.Addr().(*net.TCPAddr)
		if err := checkDesktopCapture(t, addr); err != nil {
			var op *net.OpError
			if !errors.As(err, &op) || op.Op != "listen" || op.Net != "udp" {
				t.Fatal(err)
			}
			lastErr = err
			continue
		}
		// A second capture must reuse the same port after cleanup.
		if err := checkDesktopCapture(t, addr); err != nil {
			t.Fatal(err)
		}
		return
	}
	t.Fatalf("could not find a shared TCP/UDP loopback port: %v", lastErr)
}

func checkDesktopCapture(t *testing.T, addr *net.TCPAddr) error {
	t.Helper()
	server, track, cleanup, err := desktopPeer(addr)
	if err != nil {
		return err
	}
	defer cleanup()
	var engine webrtc.SettingEngine
	engine.SetIncludeLoopbackCandidate(true)
	client, err := webrtc.NewAPI(webrtc.WithSettingEngine(engine)).NewPeerConnection(webrtc.Configuration{})
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	got := make(chan struct{})
	client.OnTrack(func(remote *webrtc.TrackRemote, _ *webrtc.RTPReceiver) {
		if _, _, e := remote.ReadRTP(); e == nil {
			close(got)
		}
	})
	exchange := func(from, to *webrtc.PeerConnection, desc webrtc.SessionDescription) {
		ready := webrtc.GatheringCompletePromise(from)
		if e := from.SetLocalDescription(desc); e != nil {
			t.Fatal(e)
		}
		select {
		case <-ready:
		case <-time.After(5 * time.Second):
			t.Fatal("ICE timeout")
		}
		if e := to.SetRemoteDescription(*from.LocalDescription()); e != nil {
			t.Fatal(e)
		}
	}
	offer, err := server.CreateOffer(nil)
	if err != nil {
		t.Fatal(err)
	}
	exchange(server, client, offer)
	answer, err := client.CreateAnswer(nil)
	if err != nil {
		t.Fatal(err)
	}
	exchange(client, server, answer)
	tick := time.NewTicker(time.Second / 30)
	defer tick.Stop()
	timeout := time.After(10 * time.Second)
	for {
		select {
		case <-tick.C:
			if err = track.WriteSample(media.Sample{Data: []byte{0, 1, 2, 3}, Duration: time.Second / 30}); err != nil {
				t.Fatal(err)
			}
		case <-got:
			return nil
		case <-timeout:
			t.Fatal("missing video packet")
		}
	}
}
