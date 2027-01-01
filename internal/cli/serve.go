package cli

import (
	"context"
	"html"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"runtime"
	"strconv"
	"syscall"

	"github.com/spf13/cobra"

	"github.com/Hout/dayledger/internal/errs"
	"github.com/Hout/dayledger/internal/web"
)

// defaultPort is where the page is served unless told otherwise.
const defaultPort = 8765

// launch opens a file in the default browser; tests replace it.
var launch = func(path string) error {
	switch runtime.GOOS {
	case "darwin":
		return exec.Command("open", path).Run() //nolint:gosec // a fixed opener and a file made here
	case "windows":
		return exec.Command("rundll32", "url.dll,FileProtocolHandler", path).Run() //nolint:gosec // a fixed opener and a file made here
	}
	return exec.Command("xdg-open", path).Run() //nolint:gosec // a fixed opener and a file made here
}

// openPage opens the page through a private file that redirects to it, so the
// token is not in the arguments of a process, where other users could read it.
// The returned function removes the file.
func openPage(url string) (cleanup func(), err error) {
	dir, err := os.MkdirTemp("", "dayledger-")
	if err != nil {
		return func() {}, err
	}
	cleanup = func() { _ = os.RemoveAll(dir) }
	escaped := html.EscapeString(url)
	page := "<!doctype html><meta charset=utf-8><meta http-equiv=refresh content=\"0;url=" + escaped +
		"\"><a href=\"" + escaped + "\">dayledger</a>\n"
	path := filepath.Join(dir, "open.html")
	if err := os.WriteFile(path, []byte(page), 0o600); err != nil {
		return cleanup, err
	}
	return cleanup, launch(path)
}

func (a *app) serveCommand() *cobra.Command {
	cmd := a.journalCommand("serve", "Serve the journal to a browser on this machine", cobra.NoArgs, nil,
		func(j journal, cmd *cobra.Command, _ []string) error {
			port := defaultPort
			if value := option(cmd, "port"); value != "" {
				n, err := integer(value)
				if err != nil || n < 0 || n > 65535 {
					return errs.Inputf("%s", "port must be 0-65535")
				}
				port = int(n)
			}
			server, err := web.New(web.Options{Path: j.store.Path, Cfg: j.cfg, Port: port})
			if err != nil {
				return err
			}
			j.echo("serving on " + server.URL())
			j.echo("press Ctrl-C to stop")
			if flagSet(cmd, "open") {
				cleanup, err := openPage(server.URL())
				defer cleanup()
				if err != nil {
					j.warn("cannot open the browser: " + err.Error())
				}
			}
			ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM, syscall.SIGHUP)
			defer stop()
			return server.Serve(ctx)
		})
	cmd.Flags().String("port", strconv.Itoa(defaultPort), "Port to listen on (0 picks a free one)")
	cmd.Flags().Bool("open", false, "Open the page in the default browser")
	return cmd
}
