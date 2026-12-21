// Command govnc is the cross-platform GoVNC viewer.
//
// The Go port is being developed alongside the legacy C#/.NET Framework
// implementation. This scaffold currently handles version/help output and the
// OpenRMM govnc:// session URI contract; the Gio viewer arrives in the next
// milestone.
package main

import (
	"fmt"
	"os"

	"github.com/bangsmackpow/govnc/internal/buildinfo"
	"github.com/bangsmackpow/govnc/internal/relayuri"
)

func main() {
	args := relayuri.ExpandSessionURI(os.Args[1:])
	if len(args) > 0 {
		switch args[0] {
		case "--version", "-version":
			fmt.Printf("GoVNC %s\n", buildinfo.Version)
			return
		case "--help", "-h", "/?":
			printUsage()
			return
		}
	}
	fmt.Fprintf(os.Stderr, "GoVNC %s: the Go viewer is under development; no graphical viewer is available yet.\n", buildinfo.Version)
	fmt.Fprintln(os.Stderr, "The current Windows viewer is the legacy C# build (see build.ps1).")
	printUsageTo(os.Stderr)
	os.Exit(2)
}

func printUsage() {
	printUsageTo(os.Stdout)
}

func printUsageTo(out *os.File) {
	fmt.Fprintln(out, "Usage:")
	fmt.Fprintln(out, "  govnc [address[:port] | govnc://connect#relay=...] [options]")
	fmt.Fprintln(out)
	fmt.Fprintln(out, "  --version        Print version")
	fmt.Fprintln(out, "  --help           Show this help")
	fmt.Fprintln(out)
	fmt.Fprintln(out, "The Gio viewer, VNC/RFB client, and protocol handler are implemented in the Go port.")
}
