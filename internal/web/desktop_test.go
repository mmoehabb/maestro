package web

import (
	"net"
	"testing"
	"time"

	"github.com/pion/webrtc/v4"
	"github.com/pion/webrtc/v4/pkg/media"
)

func TestDesktopVideo(t *testing.T) {
	// Like the web server, reserve a TCP port and reuse its UDP counterpart
	// for successive captures within one controller session.
	listener, err := net.ListenTCP("tcp4", &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	addr := listener.Addr().(*net.TCPAddr)
	for range 2 {
		checkDesktopCapture(t, addr)
	}
}

func checkDesktopCapture(t *testing.T, addr *net.TCPAddr) {
	t.Helper()
	server, track, cleanup, err := desktopPeer(addr)
	if err != nil {
		t.Fatal(err)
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
			return
		case <-timeout:
			t.Fatal("missing video packet")
		}
	}
}
