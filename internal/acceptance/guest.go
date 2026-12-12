package acceptance

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"github.com/jayyu-asl/OpenDataHub/internal/sshroute"
)

const GuestStaging = "/var/tmp/odh-acceptance"

type Guest struct {
	Target  sshroute.Target
	Dial    Dialer
	Staging string
	Observe func(command string, err error)

	mu    sync.Mutex
	route Route
	err   error
}

func (g *Guest) Exec(ctx context.Context, user string, stdin []byte, argv []string) (sshroute.Result, error) {
	if err := g.Err(); err != nil {
		return sshroute.Result{}, err
	}
	route, err := g.connect(ctx)
	if err != nil {
		return sshroute.Result{}, err
	}
	result, err := route.Run(ctx, g.shaped(user, argv), stdin)
	if g.Observe != nil {
		g.Observe(strings.Join(argv, " "), err)
	}
	if err != nil {
		return sshroute.Result{}, err
	}
	return result, nil
}

func (g *Guest) ReportTo(hook func(command string, err error)) {
	g.Observe = hook
}

func (g *Guest) Stage(name string, content []byte) {
	if err := g.stage(name, content); err != nil {
		g.fail(err)
	}
}

func (g *Guest) InstallFile(name string, destination string, content []byte, mode string) {
	if err := g.installFile(name, destination, content, mode); err != nil {
		g.fail(err)
	}
}

func (g *Guest) AccountOf(name string) string {
	result, err := g.Exec(context.Background(), "", nil, []string{"getent", "passwd", name})
	if err != nil || result.ExitCode != 0 {
		return ""
	}
	return strings.TrimSpace(result.Stdout)
}

func (g *Guest) Err() error {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.err
}

func (g *Guest) Close() error {
	g.mu.Lock()
	route := g.route
	g.route = nil
	g.mu.Unlock()
	if route == nil {
		return nil
	}
	return route.Close()
}

func (g *Guest) shaped(user string, argv []string) []string {
	if user == "" || user == g.Target.User {
		return argv
	}
	return append([]string{"sudo", "-n", "-u", user, "--"}, argv...)
}

func (g *Guest) connect(ctx context.Context) (Route, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.route != nil {
		return g.route, nil
	}
	if g.Target.DNSName == "" {
		return nil, sshroute.ErrNoHost
	}
	dial := g.Dial
	if dial == nil {
		dial = SSH()
	}
	route, err := dial(ctx, g.Target)
	if err != nil {
		return nil, err
	}
	g.route = route
	return route, nil
}

func (g *Guest) fail(err error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.err == nil {
		g.err = err
	}
}

func (g *Guest) stage(name string, content []byte) error {
	staging := g.Staging
	if staging == "" {
		created, err := os.MkdirTemp("", "odh-acceptance")
		if err != nil {
			return fmt.Errorf("acceptance: cannot stage %s: %w", name, err)
		}
		staging = created
		g.Staging = staging
	}
	if err := os.WriteFile(filepath.Join(staging, name), content, 0o644); err != nil {
		return fmt.Errorf("acceptance: cannot stage %s: %w", name, err)
	}
	return nil
}

func (g *Guest) installFile(name string, destination string, content []byte, mode string) error {
	if err := g.stage(name, content); err != nil {
		return err
	}
	staged := GuestStaging + "/" + name
	for _, argv := range [][]string{
		{"install", "-d", "-m", "0755", destination[:strings.LastIndex(destination, "/")]},
		{"install", "-d", "-m", "0755", GuestStaging},
		{"tee", staged},
		{"install", "-m", mode, staged, destination},
	} {
		stdin := content
		if argv[0] != "tee" {
			stdin = nil
		}
		result, err := g.Exec(context.Background(), "root", stdin, argv)
		if err != nil {
			return err
		}
		if result.ExitCode != 0 {
			return fmt.Errorf("acceptance: %s exited %d on %s: %s", strings.Join(argv, " "), result.ExitCode, g.Target.DNSName, strings.TrimSpace(result.Stderr))
		}
	}
	return nil
}
