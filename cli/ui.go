package cli

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"runtime"

	"github.com/spf13/cobra"

	"github.com/magnuscloud/secureflow/engine"
	"github.com/magnuscloud/secureflow/internal/brand"
	"github.com/magnuscloud/secureflow/server"
	"github.com/magnuscloud/secureflow/templates"
	"github.com/magnuscloud/secureflow/web"
)

func newUI() *cobra.Command {
	var dir string
	var port int
	var noOpen bool
	cmd := &cobra.Command{
		Use:   "ui",
		Short: "Start the local web UI",
		Long: "Start the local web UI on 127.0.0.1 and open it in your browser.\n" +
			"The page is protected by a one-time key in the printed link, and it can only\n" +
			"write inside the output directory. Nothing leaves this machine.",
		RunE: func(cmd *cobra.Command, _ []string) error {
			srv, abs, err := NewUIServer(dir)
			if err != nil {
				return err
			}
			ln, err := srv.Listen(port)
			if err != nil {
				return err
			}
			out := cmd.OutOrStdout()
			fmt.Fprintf(out, "%s UI for %s\n\n  %s\n\n", brand.Name, abs, srv.URL())
			fmt.Fprintln(out, "Listening on 127.0.0.1 only. Keep this link private; press Ctrl+C to stop.")
			if !noOpen {
				if err := openBrowser(srv.URL()); err != nil {
					fmt.Fprintln(out, "Could not open a browser; open the link above yourself.")
				}
			}
			ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
			defer stop()
			return srv.Serve(ctx, ln)
		},
	}
	cmd.Flags().StringVarP(&dir, "dir", "d", "", "output directory the UI may write into, created if missing (default "+brand.OutputDir+"/<project name>)")
	cmd.Flags().IntVar(&port, "port", 0, "port on 127.0.0.1 (default: a free port)")
	cmd.Flags().BoolVar(&noOpen, "no-open", false, "print the link but do not open a browser")
	return cmd
}

// NewUIServer prepares the UI server for dir. An empty dir means the default
// output folder, with each project in its own subfolder. It is shared by
// `secureflow ui` and the Node.js launcher (secureflow.cjs).
func NewUIServer(dir string) (*server.Server, string, error) {
	perProject := dir == ""
	if perProject {
		dir = brand.OutputDir
	}
	abs, err := filepath.Abs(dir)
	if err != nil {
		return nil, "", err
	}
	if err := os.MkdirAll(abs, 0o755); err != nil {
		return nil, "", err
	}
	if fi, err := os.Stat(abs); err != nil || !fi.IsDir() {
		return nil, "", fmt.Errorf("%s is not a directory", abs)
	}
	cat, err := engine.LoadCatalog(templates.FS)
	if err != nil {
		return nil, "", err
	}
	srv, err := server.New(cat, abs, web.FS())
	if err != nil {
		return nil, "", err
	}
	if perProject {
		srv.WritePerProject()
	}
	return srv, abs, nil
}

// openBrowser opens url with the platform's default browser. The URL is
// passed as a single argument, never through a shell.
func openBrowser(url string) error {
	var c *exec.Cmd
	switch runtime.GOOS {
	case "windows":
		c = exec.Command("rundll32", "url.dll,FileProtocolHandler", url)
	case "darwin":
		c = exec.Command("open", url)
	default:
		c = exec.Command("xdg-open", url)
	}
	return c.Start()
}
