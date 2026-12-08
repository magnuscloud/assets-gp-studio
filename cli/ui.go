package cli

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/magnuscloud/assets-gp-studio/engine"
	"github.com/magnuscloud/assets-gp-studio/internal/brand"
	"github.com/magnuscloud/assets-gp-studio/server"
	"github.com/magnuscloud/assets-gp-studio/templates"
	"github.com/magnuscloud/assets-gp-studio/web"
)

func newUI() *cobra.Command {
	var dir string
	var port int
	var noOpen, newTab bool
	var assessDirs []string
	var add, forget []string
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
			out := cmd.OutOrStdout()
			if err := SetupRepos(srv, add, forget, assessDirs, out); err != nil {
				return err
			}
			ln, err := listen(srv, port, cmd.InOrStdin(), out)
			if err != nil {
				return err
			}
			StartSession(srv, srv.Port())
			ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
			defer stop()
			srv.OnQuit(func() {
				fmt.Fprintln(out, "A new GP Studio UI run took over this port; stopping.")
				stop()
			})
			fmt.Fprintf(out, "%s UI for %s\n\n  %s\n\n", brand.Name, abs, srv.URL())
			fmt.Fprintln(out, "Listening on 127.0.0.1 only. Keep this link private; press Ctrl+C to stop.")
			if newTab || !noOpen {
				go func() {
					// An open tab from the last run reloads itself; open one only if none comes back.
					if !newTab && srv.PageConnected(ReconnectWait) {
						fmt.Fprintln(out, "Reloaded the GP Studio tab that was already open (--new-tab opens another).")
						return
					}
					if err := openBrowser(srv.URL()); err != nil {
						fmt.Fprintln(out, "Could not open a browser; open the link above yourself.")
					}
				}()
			}
			return srv.Serve(ctx, ln)
		},
	}
	cmd.Flags().StringVarP(&dir, "dir", "d", "", "output directory the UI may write into, created if missing (default "+brand.OutputDir+"/<project name>)")
	cmd.Flags().IntVar(&port, "port", brand.DefaultPort, "port on 127.0.0.1; 0 picks any free port")
	cmd.Flags().BoolVar(&noOpen, "no-open", false, "print the link but do not open a browser")
	cmd.Flags().BoolVar(&newTab, "new-tab", false, "open a new browser tab even if a tab from the last run reloads itself")
	cmd.Flags().StringArrayVar(&assessDirs, "assess", nil, "a repository the UI may assess, read-only, for this run (repeatable)")
	cmd.Flags().StringArrayVar(&add, "add", nil, "like --assess, and keep listing the folder in later runs (recorded in your user config folder; the folder is never written to)")
	cmd.Flags().StringArrayVar(&forget, "forget", nil, "stop listing a folder kept with --add (repeatable)")
	return cmd
}

// SetupRepos applies --add and --forget, then allows the kept folders and the
// --assess folders. The workspace file also lets the start page's Add
// repository keep folders for later runs. Shared by `gpstudio ui` and the
// Node.js launcher.
func SetupRepos(srv *server.Server, add, forget, assess []string, out io.Writer) error {
	kept, err := workspaceRepos(add, forget, out)
	if err != nil {
		return err
	}
	file, _ := engine.WorkspaceFile() // "" without a config folder: Add repository then lasts this run only
	if err := srv.KeepRepos(file, kept); err != nil {
		return err
	}
	return srv.AllowAssess(assess)
}

// workspaceRepos applies --add and --forget to the workspace file and
// returns the folders it lists.
func workspaceRepos(add, forget []string, out io.Writer) ([]string, error) {
	file, err := engine.WorkspaceFile()
	if err != nil {
		if len(add)+len(forget) > 0 {
			return nil, err
		}
		return nil, nil // no user config folder: nothing was ever added
	}
	if len(add)+len(forget) == 0 {
		list, err := engine.LoadWorkspace(file)
		return existing(list, out), err
	}
	list, err := engine.UpdateWorkspace(file, add, forget)
	if err != nil {
		return nil, err
	}
	fmt.Fprintf(out, "Workspace (%s): %d kept folder(s).\n", file, len(list))
	return existing(list, out), nil
}

// existing drops kept folders that no longer exist, saying which.
func existing(list []string, out io.Writer) []string {
	var ok []string
	for _, d := range list {
		if fi, err := os.Stat(d); err == nil && fi.IsDir() {
			ok = append(ok, d)
		} else {
			fmt.Fprintf(out, "Skipping %s: folder not found (remove it with --forget).\n", d)
		}
	}
	return ok
}

// NewUIServer prepares the UI server for dir. An empty dir means the default
// output folder, with each project in its own subfolder. It is shared by
// `gpstudio ui` and the Node.js launcher (gpstudio.cjs).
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
	// Sample existing pipelines: working copies in the user's cache folder.
	if cache, err := os.UserCacheDir(); err == nil {
		srv.UseDemos(filepath.Join(cache, brand.Command, "samples"))
		srv.UseSummaries(filepath.Join(cache, brand.Command, "assess-summaries.json"))
		srv.UseHistory(filepath.Join(cache, brand.Command, "history.json"))
	}
	return srv, abs, nil
}

// listen binds to port. If the port cannot be used (usually because it is
// in use) it offers the next free port and lets the user type another; with
// no terminal to ask on, it explains how to pick one.
func listen(srv *server.Server, port int, in io.Reader, out io.Writer) (net.Listener, error) {
	r := bufio.NewReader(in)
	replaced := false
	for {
		ln, err := srv.Listen(port)
		if err == nil {
			return ln, nil
		}
		// An older GP Studio UI on this port: ask it to stop, then take its place.
		if !replaced && port != 0 && askQuit(port) {
			replaced = true
			for i := 0; i < 50; i++ {
				time.Sleep(100 * time.Millisecond)
				if ln, err = srv.Listen(port); err == nil {
					fmt.Fprintf(out, "Stopped the GP Studio UI that was already running on port %d.\n", port)
					return ln, nil
				}
			}
		}
		free := freePort(port + 1)
		if !isTerminal(in) {
			return nil, fmt.Errorf("cannot use port %d (%v); run again with --port %d, or --port 0 for any free port", port, err, free)
		}
		fmt.Fprintf(out, "Port %d is not available (it may be in use by another program).\n", port)
		for {
			fmt.Fprintf(out, "Port to use [%d]: ", free)
			line, rerr := r.ReadString('\n')
			line = strings.TrimSpace(line)
			if line == "" {
				if rerr != nil {
					return nil, fmt.Errorf("cannot use port %d; run again with --port %d", port, free)
				}
				port = free
				break
			}
			if n, err := strconv.Atoi(line); err == nil && n >= 1 && n <= 65535 {
				port = n
				break
			}
			fmt.Fprintln(out, "Enter a number from 1 to 65535, or press Enter for the suggested port.")
		}
	}
}

// freePort returns the first port from start that can be bound on
// 127.0.0.1, or 0 (any free port) if none of the next 100 can.
func freePort(start int) int {
	for p := start; p < start+100 && p <= 65535; p++ {
		if ln, err := net.Listen("tcp", net.JoinHostPort("127.0.0.1", strconv.Itoa(p))); err == nil {
			ln.Close()
			return p
		}
	}
	return 0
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
