// Command govnc is the cross-platform GoVNC viewer and protocol handler.
package main

import (
	"errors"
	"flag"
	"fmt"
	"os"
	"strings"

	"github.com/bangsmackpow/govnc/internal/buildinfo"
	"github.com/bangsmackpow/govnc/internal/protocol"
	"github.com/bangsmackpow/govnc/internal/relayuri"
	"github.com/bangsmackpow/govnc/internal/viewer"
)

func main() {
	args := relayuri.ExpandSessionURI(os.Args[1:])
	if len(args) > 0 && args[0] == "--register-protocol" {
		executable, err := os.Executable()
		if err != nil {
			fmt.Fprintln(os.Stderr, "GoVNC:", err)
			os.Exit(1)
		}
		if err := protocol.Register(executable); err != nil {
			fmt.Fprintln(os.Stderr, "GoVNC:", err)
			os.Exit(1)
		}
		return
	}

	opts, showVersion, showHelp, err := parseOptions(args)
	if showVersion {
		fmt.Printf("GoVNC %s\n", buildinfo.Version)
		return
	}
	if showHelp {
		printUsage(os.Stdout)
		return
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "GoVNC:", err)
		printUsage(os.Stderr)
		os.Exit(2)
	}

	isRelayLaunch := strings.TrimSpace(opts.RelayURL) != ""
	if !isRelayLaunch {
		if executable, err := os.Executable(); err == nil {
			_ = protocol.Register(executable)
		}
	}
	if err := viewer.Run(opts); err != nil {
		fmt.Fprintln(os.Stderr, "GoVNC:", err)
		os.Exit(1)
	}
}

func parseOptions(args []string) (viewer.Options, bool, bool, error) {
	opts := viewer.Options{
		Port:          5900,
		Shared:        true,
		ClipboardMode: "both",
	}
	fs := flag.NewFlagSet("govnc", flag.ContinueOnError)
	fs.SetOutput(ioDiscard{})
	var version, help bool
	var password, username, clipboardMode string
	var viewOnly, noReconnect, noPasswordPrompt, exclusive, fullScreen bool
	fs.BoolVar(&version, "version", false, "")
	fs.BoolVar(&help, "help", false, "")
	fs.BoolVar(&help, "h", false, "")
	fs.StringVar(&password, "password", "", "")
	fs.StringVar(&password, "p", "", "")
	fs.StringVar(&username, "username", "", "")
	fs.StringVar(&username, "u", "", "")
	fs.StringVar(&opts.TLSFingerprint, "tls-fingerprint", "", "")
	fs.StringVar(&opts.RelayURL, "relay", "", "")
	fs.StringVar(&opts.Ticket, "ticket", "", "")
	fs.StringVar(&clipboardMode, "clipboard", "both", "")
	fs.BoolVar(&viewOnly, "view-only", false, "")
	fs.BoolVar(&fullScreen, "fullscreen", false, "")
	fs.BoolVar(&fullScreen, "f", false, "")
	fs.BoolVar(&exclusive, "exclusive", false, "")
	fs.BoolVar(&exclusive, "e", false, "")
	fs.BoolVar(&noReconnect, "no-reconnect", false, "")
	fs.BoolVar(&noPasswordPrompt, "no-password-prompt", false, "")
	fs.BoolVar(&noPasswordPrompt, "name-from-relay", false, "")
	if err := fs.Parse(args); err != nil {
		return opts, false, false, err
	}
	if version {
		return opts, true, false, nil
	}
	if help {
		return opts, false, true, nil
	}
	opts.ViewOnly = viewOnly
	opts.FullScreen = fullScreen
	opts.NoReconnect = noReconnect
	opts.NoPasswordPrompt = noPasswordPrompt
	opts.Shared = !exclusive
	opts.ClipboardMode = clipboardMode
	opts.Password = password
	opts.HasPassword = password != ""
	opts.Username = username
	opts.HasUsername = username != ""
	if opts.Password == "" {
		if env := os.Getenv("GOVNC_PASSWORD"); env != "" {
			opts.Password = env
			opts.HasPassword = true
		}
	}
	if opts.Username == "" {
		if env := os.Getenv("GOVNC_USERNAME"); env != "" {
			opts.Username = env
			opts.HasUsername = true
		}
	}
	if opts.ClipboardMode != "both" && opts.ClipboardMode != "send" && opts.ClipboardMode != "receive" && opts.ClipboardMode != "off" {
		return opts, false, false, errors.New("clipboard mode must be both, send, receive, or off")
	}
	positionals := fs.Args()
	if opts.RelayURL != "" {
		if len(positionals) > 0 {
			return opts, false, false, errors.New("do not combine an address with --relay")
		}
		opts.AutoConnect = true
	} else if len(positionals) > 0 {
		opts.Host = positionals[0]
		opts.AutoConnect = true
	} else if len(args) > 0 && strings.HasPrefix(strings.ToLower(args[0]), "govnc://") {
		return opts, false, false, errors.New("invalid govnc:// session link")
	}
	return opts, false, false, nil
}

type ioDiscard struct{}

func (ioDiscard) Write(p []byte) (int, error) { return len(p), nil }

func printUsage(out *os.File) {
	fmt.Fprintln(out, "Usage:")
	fmt.Fprintln(out, "  govnc [address[:port] | govnc://connect#relay=...] [options]")
	fmt.Fprintln(out)
	fmt.Fprintln(out, "Options:")
	fmt.Fprintln(out, "  -p, --password <pw>          VNC or VeNCrypt Plain password (or GOVNC_PASSWORD)")
	fmt.Fprintln(out, "  -u, --username <user>        VeNCrypt Plain username (or GOVNC_USERNAME)")
	fmt.Fprintln(out, "      --relay <ws|wss-url>     Connect through the OpenRMM remote-session relay")
	fmt.Fprintln(out, "      --tls-fingerprint <hex>  Pin the server TLS certificate SHA-256")
	fmt.Fprintln(out, "  -f, --fullscreen             Start full screen (platform dependent)")
	fmt.Fprintln(out, "  -e, --exclusive              Request exclusive desktop access")
	fmt.Fprintln(out, "      --view-only              Disable keyboard and mouse input")
	fmt.Fprintln(out, "      --clipboard <mode>       both (default), send, receive, off")
	fmt.Fprintln(out, "      --no-reconnect           Disable automatic reconnect")
	fmt.Fprintln(out, "      --no-password-prompt     Fail rather than prompt for credentials")
	fmt.Fprintln(out, "      --register-protocol      Register the govnc:// URL handler")
	fmt.Fprintln(out, "      --version                Print version")
	fmt.Fprintln(out, "      --help                   Show this help")
}
