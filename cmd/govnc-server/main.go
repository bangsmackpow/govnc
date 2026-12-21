// Command govnc-server is the on-demand headless GoVNC server launched by the
// OpenRMM agent. It only uses the agent-provided environment contract and never
// listens on a network socket.
//
// The Go port is under development; this scaffold validates the session
// contract so CI can build and test all target platforms. Capture/input
// backends and the RFB/TLS relay server arrive in the next milestone.
package main

import (
	"fmt"
	"os"

	"github.com/bangsmackpow/govnc/internal/buildinfo"
	"github.com/bangsmackpow/govnc/internal/session"
)

func main() {
	for _, arg := range os.Args[1:] {
		switch arg {
		case "--version", "-version":
			fmt.Printf("GoVNC Server %s\n", buildinfo.Version)
			return
		case "--help", "-h", "/?":
			fmt.Println("Usage: govnc-server [--version|--help]")
			fmt.Println("Session configuration is supplied by GOVNC_RELAY_URL, GOVNC_RELAY_AUTH,")
			fmt.Println("GOVNC_SESSION_ID, GOVNC_MAX_SECONDS, GOVNC_LOG, GOVNC_TLS_FINGERPRINT_FILE,")
			fmt.Println("and (Windows) GOVNC_SAS_EVENT.")
			return
		}
	}

	cfg, err := session.ConfigFromEnv(os.Getenv)
	if err != nil {
		fmt.Fprintln(os.Stderr, "govnc-server:", err)
		os.Exit(2)
	}
	fmt.Fprintf(os.Stderr, "GoVNC Server %s: capture/input backends are under development (%s).\n", buildinfo.Version, cfg)
	os.Exit(2)
}
