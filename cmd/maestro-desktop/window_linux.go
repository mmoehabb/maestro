//go:build desktop

package main

/*
#cgo pkg-config: Qt6Widgets
#cgo CXXFLAGS: -std=c++17 -fPIC
#cgo LDFLAGS: -lQt6WebEngineWidgets -lQt6WebEngineCore
#include <stdlib.h>
int runWindow(char *url, void *icon, int size);
*/
import "C"

import (
	"crypto/rand"
	"errors"
	"log"
	"net"
	"net/http"
	"runtime"
	"strings"
	"time"
	"unsafe"

	"github.com/mmoehabb/maestro/internal/launcher"
)

func init() { runtime.LockOSThread() }

var current *launcher.Launcher

//export sharedHost
func sharedHost() C.int {
	if current.Shared() {
		return 1
	}
	return 0
}

//export resetHost
func resetHost() {
	if err := current.Reset(); err != nil {
		log.Printf("stop Maestro server: %v", err)
	}
}

// Only the native window knows the path to the form containing the launch
// token. Never expose it through the public server or send it as a cross-origin referrer.
func privateLauncher(screen http.Handler, addr, path string) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Referrer-Policy", "same-origin")
		if r.Host != addr {
			http.NotFound(w, r)
			return
		}
		switch {
		case r.Method == http.MethodGet && r.URL.Path == path:
			r.URL.Path = "/"
			r.URL.RawPath = ""
		case r.Method == http.MethodGet && (r.URL.Path == "/launcher.js" || r.URL.Path == "/launcher.css" || strings.HasPrefix(r.URL.Path, "/assets/")):
		case r.Method == http.MethodPost && r.Header.Get("Origin") == "http://"+addr &&
			(r.URL.Path == "/launch" || r.URL.Path == "/tailscale" || r.URL.Path == "/disable"):
		default:
			http.NotFound(w, r)
			return
		}
		screen.ServeHTTP(w, r)
	})
}

func run(screen *launcher.Launcher, icon []byte, stop func()) {
	current = screen
	defer stop()
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		log.Fatal(err)
	}
	addr, path := listener.Addr().String(), "/"+rand.Text()
	server := &http.Server{Handler: privateLauncher(screen, addr, path), ReadTimeout: 5 * time.Second}
	defer func() { _ = server.Close() }()
	go func() {
		if err := server.Serve(listener); !errors.Is(err, http.ErrServerClosed) {
			log.Printf("launcher: %v", err)
		}
	}()
	url := C.CString("http://" + addr + path)
	defer C.free(unsafe.Pointer(url))
	if code := C.runWindow(url, unsafe.Pointer(unsafe.SliceData(icon)), C.int(len(icon))); code != 0 {
		log.Printf("desktop exited with code %d", code)
	}
}
