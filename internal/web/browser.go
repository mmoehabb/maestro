package web

import (
	"context"
	"encoding/base64"
	"errors"
	"net/http"
	"net/url"
	"time"

	"github.com/chromedp/cdproto/cdp"
	"github.com/chromedp/cdproto/input"
	"github.com/chromedp/cdproto/network"
	"github.com/chromedp/cdproto/page"
	"github.com/chromedp/chromedp"
	"github.com/gorilla/websocket"
)

type browserCommand struct {
	Type, URL, Key, Code, Text, Button         string
	X, Y, DX, DY                               float64
	Width, Height, Modifiers, Buttons, KeyCode int64
}

func (s *Server) browserStream(w http.ResponseWriter, r *http.Request) {
	session := s.auth.session(r, false)
	if session == nil || !terminalOrigin(r) {
		httpError(w, 403, "browser requires sign-in and same origin")
		return
	}
	s.terminalMu.Lock()
	if s.ctx.Err() != nil {
		s.terminalMu.Unlock()
		httpError(w, 503, "server stopping")
		return
	}
	s.terminals.Add(1)
	s.terminalMu.Unlock()
	defer s.terminals.Done()
	conn, err := terminalUpgrader.Upgrade(w, r, nil)
	if err != nil {
		return
	}
	defer conn.Close()
	ctx, cancel := context.WithCancel(s.ctx)
	defer cancel()
	stop := context.AfterFunc(ctx, func() { _ = conn.Close() })
	defer stop()
	conn.SetReadLimit(terminalMessageLimit)
	pong := func(string) error { return conn.SetReadDeadline(time.Now().Add(terminalReadTimeout)) }
	_ = pong("")
	conn.SetPongHandler(pong)
	go s.watchTerminal(ctx, cancel, r, conn, session.done)
	commands := make(chan browserCommand, 16)
	go func() {
		defer cancel()
		for {
			var c browserCommand
			if conn.ReadJSON(&c) != nil {
				return
			}
			select {
			case commands <- c:
			case <-ctx.Done():
				return
			}
		}
	}()
	alloc, release := chromedp.NewExecAllocator(ctx, chromedp.Headless, chromedp.NoFirstRun, chromedp.NoDefaultBrowserCheck, chromedp.Flag("no-sandbox", false))
	defer release()
	tab, closeTab := chromedp.NewContext(alloc)
	defer closeTab()
	frames := make(chan *page.EventScreencastFrame, 4)
	locations := make(chan string, 1)
	var mainFrame cdp.FrameID
	updateLocation := func(location string) {
		select {
		case <-locations:
		default:
		}
		locations <- location
	}
	chromedp.ListenTarget(tab, func(ev any) {
		switch e := ev.(type) {
		case *page.EventScreencastFrame:
			select {
			case frames <- e:
			case <-tab.Done():
			}
		case *page.EventFrameNavigated:
			if e.Frame.ParentID == "" {
				mainFrame = e.Frame.ID
				updateLocation(e.Frame.URL + e.Frame.URLFragment)
			}
		case *page.EventNavigatedWithinDocument:
			if e.FrameID == mainFrame {
				updateLocation(e.URL)
			}
		}
	})
	if err := chromedp.Run(tab, network.Disable(), chromedp.EmulateViewport(960, 640), page.StartScreencast().WithFormat(page.ScreencastFormatJpeg).WithQuality(75)); err != nil {
		_ = conn.SetWriteDeadline(time.Now().Add(terminalWriteTimeout))
		_ = conn.WriteJSON(map[string]string{"error": "Could not launch Chromium. Install Chromium and check its sandbox permissions."})
		return
	}
	_ = conn.SetWriteDeadline(time.Now().Add(terminalWriteTimeout))
	if conn.WriteJSON(map[string]bool{"ready": true}) != nil {
		return
	}
	var navigation <-chan error
	var cancelNavigation context.CancelFunc
	defer func() {
		if cancelNavigation != nil {
			cancelNavigation()
		}
	}()
	for {
		select {
		case err := <-navigation:
			navigation = nil
			cancelNavigation()
			if err != nil {
				_ = conn.SetWriteDeadline(time.Now().Add(terminalWriteTimeout))
				if conn.WriteJSON(map[string]string{"error": "Navigation failed"}) != nil {
					return
				}
			}
		case <-tab.Done():
			return
		case frame := <-frames:
			_ = conn.SetWriteDeadline(time.Now().Add(terminalWriteTimeout))
			data, err := base64.StdEncoding.DecodeString(frame.Data)
			if err != nil || conn.WriteMessage(websocket.BinaryMessage, data) != nil {
				return
			}
			if chromedp.Run(tab, page.ScreencastFrameAck(frame.SessionID)) != nil {
				return
			}
		case location := <-locations:
			_ = conn.SetWriteDeadline(time.Now().Add(terminalWriteTimeout))
			if conn.WriteJSON(map[string]string{"url": location}) != nil {
				return
			}
		case c := <-commands:
			if action := c.action(); action != nil {
				// Chrome can wait for response headers before acknowledging navigation.
				switch c.Type {
				case "navigate", "back", "forward", "reload":
					if cancelNavigation != nil {
						cancelNavigation()
					}
					navCtx, stopNavigation := context.WithTimeout(tab, 30*time.Second)
					cancelNavigation = stopNavigation
					result := make(chan error, 1)
					navigation = result
					go func() { defer stopNavigation(); result <- chromedp.Run(navCtx, action) }()
					continue
				}
				if err := chromedp.Run(tab, action); err != nil {
					_ = conn.SetWriteDeadline(time.Now().Add(terminalWriteTimeout))
					if conn.WriteJSON(map[string]string{"error": "Browser action unavailable"}) != nil {
						return
					}
				}
			}
		}
	}
}

func (c browserCommand) action() chromedp.Action {
	switch c.Type {
	case "navigate":
		u, err := url.Parse(c.URL)
		if err == nil && u.Host != "" && (u.Scheme == "http" || u.Scheme == "https") {
			return chromedp.ActionFunc(func(ctx context.Context) error {
				_, _, failure, err := page.Navigate(u.String()).Do(ctx)
				if failure != "" {
					return errors.New(failure)
				}
				return err
			})
		}
	case "back", "forward":
		return chromedp.ActionFunc(func(ctx context.Context) error {
			index, entries, err := page.GetNavigationHistory().Do(ctx)
			if err != nil {
				return err
			}
			if c.Type == "back" {
				index--
			} else {
				index++
			}
			if index < 0 || index >= int64(len(entries)) {
				return nil
			}
			return page.NavigateToHistoryEntry(entries[index].ID).Do(ctx)
		})
	case "reload":
		return page.Reload()
	case "resize":
		if c.Width > 0 && c.Height > 0 && c.Width <= 4096 && c.Height <= 4096 {
			return chromedp.EmulateViewport(c.Width, c.Height)
		}
	case "mousePressed", "mouseReleased", "mouseMoved", "mouseWheel":
		return input.DispatchMouseEvent(input.MouseType(c.Type), c.X, c.Y).WithButton(input.MouseButton(c.Button)).WithButtons(c.Buttons).WithClickCount(1).WithDeltaX(c.DX).WithDeltaY(c.DY)
	case "keyDown", "keyUp":
		return input.DispatchKeyEvent(input.KeyType(c.Type)).WithKey(c.Key).WithCode(c.Code).WithWindowsVirtualKeyCode(c.KeyCode).WithText(c.Text).WithModifiers(input.Modifier(c.Modifiers))
	case "text":
		return input.InsertText(c.Text)
	}
	return nil
}
