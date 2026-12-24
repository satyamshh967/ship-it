// Package deploy builds a repo and puts it online on this machine.
//
// The order of steps is the safety property: traffic moves only after the new container has
// answered a request, so a deploy that fails earlier leaves the running version untouched.
package deploy

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/satyamshh967/ship-it/internal/app"
)

const (
	cloneTimeout = 2 * time.Minute
	buildTimeout = 10 * time.Minute
	appPort      = "8080"
	appUser      = "10001:10001"
	labelApp     = "shipit.app"

	// Below the range Linux hands out for outgoing connections, so a port is still free after a reboot.
	firstPort, lastPort = 20000, 29999
)

const rules = `Apps on ShipIt must:
  - listen on 0.0.0.0 at the port in the PORT variable (not on 127.0.0.1)
  - answer GET / with a status below 500
  - work without root, and write files only to /tmp`

var domainPattern = regexp.MustCompile(`^([a-z0-9]([a-z0-9-]*[a-z0-9])?\.)*[a-z0-9]([a-z0-9-]*[a-z0-9])?$`)

// Deployer deploys apps to this machine. It must run as root.
type Deployer struct {
	domain        string
	out           io.Writer
	runtime       string
	healthTimeout time.Duration
	caddyfile     string
	routesDir     string
	lockFile      string
}

// New returns a Deployer that serves apps at NAME.domain and reports progress to out.
func New(domain string, out io.Writer) (*Deployer, error) {
	if len(domain) > 200 || !domainPattern.MatchString(domain) {
		return nil, fmt.Errorf("%q is not a valid domain", domain)
	}
	return &Deployer{
		domain:        domain,
		out:           plainText{out},
		runtime:       "runsc",
		healthTimeout: time.Minute,
		caddyfile:     "/etc/caddy/Caddyfile",
		routesDir:     "/etc/caddy/apps",
		lockFile:      "/run/shipit.lock",
	}, nil
}

// Deploy clones repoURL, builds it and puts it online. It returns the app's address.
func (d *Deployer) Deploy(ctx context.Context, repoURL, name string) (string, error) {
	repoURL, err := app.ParseRepoURL(repoURL)
	if err != nil {
		return "", err
	}
	if err := app.ValidateName(name); err != nil {
		return "", err
	}

	dir, err := os.MkdirTemp("", "shipit-src-")
	if err != nil {
		return "", err
	}
	defer func() { _ = os.RemoveAll(dir) }()

	d.step("Cloning %s", repoURL)
	if err := d.clone(ctx, repoURL, dir); err != nil {
		return "", err
	}
	return d.release(ctx, dir, name)
}

func (d *Deployer) clone(ctx context.Context, repoURL, dir string) error {
	ctx, cancel := context.WithTimeout(ctx, cloneTimeout)
	defer cancel()
	cmd := command(ctx, "git", "clone", "--quiet", "--depth=1", "--single-branch", "--no-tags", "--", repoURL, dir)
	// Ignore this machine's git settings and saved logins, never prompt, and speak only https.
	cmd.Env = []string{
		"PATH=" + os.Getenv("PATH"), "HOME=/nonexistent", "GIT_CONFIG_NOSYSTEM=1",
		"GIT_TERMINAL_PROMPT=0", "GIT_ALLOW_PROTOCOL=https",
	}
	cmd.Stdout, cmd.Stderr = d.out, d.out
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("could not clone the repo (is it public, and is the address right?): %w", cause(ctx, err))
	}
	return nil
}

// release builds the source in dir and replaces the running version of the app with it.
func (d *Deployer) release(ctx context.Context, dir, name string) (string, error) {
	unlock, err := d.lock()
	if err != nil {
		return "", err
	}
	defer unlock()

	// Without these rules, apps could reach private networks and the cloud metadata address.
	if _, err := output(ctx, "nft", "list", "table", "inet", "shipit"); err != nil {
		return "", fmt.Errorf("the ShipIt firewall is not loaded, so nothing was deployed; run host/setup.sh: %w", err)
	}

	image, err := d.build(ctx, dir, name)
	if err != nil {
		return "", err
	}
	container, port, err := d.start(ctx, image, name)
	if err != nil {
		return "", err
	}
	live := false
	defer func() {
		if !live {
			// The deploy may have failed because ctx was cancelled; clean up regardless.
			_, _ = output(context.WithoutCancel(ctx), "docker", "rm", "--force", "--volumes", container)
		}
	}()

	d.step("Waiting for the app to answer")
	if err := d.waitHealthy(ctx, container, port); err != nil {
		return "", err
	}
	if _, err := output(ctx, "docker", "update", "--restart=unless-stopped", container); err != nil {
		return "", err
	}

	d.step("Moving traffic to the new version")
	// Past this point an interruption must not leave things half done.
	ctx = context.WithoutCancel(ctx)
	host := name + "." + d.domain
	if err := d.route(ctx, name, host, port); err != nil {
		return "", err
	}
	live = true

	if err := d.removeOthers(ctx, name, container); err != nil {
		// The new version is live, so this is a warning and not a failed deploy.
		_, _ = fmt.Fprintf(d.out, "Warning: could not remove the previous version: %v\n", err)
	}
	return "https://" + host, nil
}

func (d *Deployer) lock() (func(), error) {
	f, err := os.OpenFile(d.lockFile, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, err
	}
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		_ = f.Close()
		return nil, errors.New("another deploy is running on this machine; try again when it finishes")
	}
	return func() { _ = f.Close() }, nil // closing releases the lock
}

// build returns the ID of the image built from dir.
func (d *Deployer) build(ctx context.Context, dir, name string) (string, error) {
	// Lstat: a symlink could point at a file outside the repo.
	info, err := os.Lstat(filepath.Join(dir, "Dockerfile"))
	if err != nil || !info.Mode().IsRegular() {
		return "", errors.New("the repo has no Dockerfile at its top level")
	}
	tmp, err := os.MkdirTemp("", "shipit-build-")
	if err != nil {
		return "", err
	}
	defer func() { _ = os.RemoveAll(tmp) }()
	idFile := filepath.Join(tmp, "image")

	d.step("Building the image")
	ctx, cancel := context.WithTimeout(ctx, buildTimeout)
	defer cancel()
	cmd := command(ctx, "docker", "build", "--progress=plain", "--iidfile", idFile,
		"--label", labelApp+"="+name, "--tag", "shipit/"+name, "--", dir)
	cmd.Env = append(os.Environ(), "NO_COLOR=1")
	cmd.Stdout, cmd.Stderr = d.out, d.out
	if err := cmd.Run(); err != nil {
		return "", fmt.Errorf("the build failed; the reason is in the output above: %w", cause(ctx, err))
	}
	id, err := os.ReadFile(idFile) //nolint:gosec // our own temporary folder
	if err != nil {
		return "", err
	}
	image := strings.TrimSpace(string(id))

	// A volume is a writable folder on this machine with no size limit, even in a read-only container.
	volumes, err := output(ctx, "docker", "image", "inspect", "--format", "{{len .Config.Volumes}}", image)
	if err != nil {
		return "", err
	}
	if volumes != "0" {
		return "", errors.New("the image declares a VOLUME, which ShipIt does not support: files would be lost on the next deploy; use an outside database or storage service")
	}
	return image, nil
}

// start runs the image next to the current version and returns the container name and local port.
func (d *Deployer) start(ctx context.Context, image, name string) (string, int, error) {
	port, err := freePort()
	if err != nil {
		return "", 0, err
	}
	suffix := make([]byte, 4)
	_, _ = rand.Read(suffix) // never fails
	container := "shipit-" + name + "-" + hex.EncodeToString(suffix)
	if _, err := output(ctx, "docker", d.runArgs(image, name, container, port)...); err != nil {
		// Docker can create a container and still fail to start it.
		_, _ = output(context.WithoutCancel(ctx), "docker", "rm", "--force", "--volumes", container)
		return "", 0, fmt.Errorf("could not start the app: %w", err)
	}
	return container, port, nil
}

// runArgs is the sandbox. Every line removes something a hostile app could use.
func (d *Deployer) runArgs(image, name, container string, port int) []string {
	return []string{
		"run", "--detach", "--pull=never",
		"--name", container,
		"--label", labelApp + "=" + name,
		"--runtime", d.runtime,
		"--network", "bridge",
		"--user", appUser,
		"--cap-drop", "ALL",
		"--security-opt", "no-new-privileges",
		"--read-only",
		"--tmpfs", "/tmp:rw,nosuid,nodev,size=64m,mode=1777",
		"--memory", "256m", "--memory-swap", "256m",
		"--cpus", "0.5",
		"--pids-limit", "256",
		"--env", "PORT=" + appPort,
		"--env", "HOME=/tmp",
		"--publish", "127.0.0.1:" + strconv.Itoa(port) + ":" + appPort,
		image,
	}
}

func freePort() (int, error) {
	for port := firstPort; port <= lastPort; port++ {
		l, err := net.Listen("tcp", "127.0.0.1:"+strconv.Itoa(port)) //nolint:noctx // closed at once
		if err == nil {
			return port, l.Close()
		}
	}
	return 0, errors.New("no free port left on this machine")
}

// waitHealthy waits until the app answers GET / with a status below 500.
func (d *Deployer) waitHealthy(ctx context.Context, container string, port int) error {
	ctx, cancel := context.WithTimeout(ctx, d.healthTimeout)
	defer cancel()
	client := &http.Client{
		Timeout: 5 * time.Second,
		// The app chooses where a redirect goes, and this request comes from the host.
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	defer client.CloseIdleConnections()
	url := "http://127.0.0.1:" + strconv.Itoa(port) + "/"
	last := "it did not answer on port " + appPort

	for {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
		if err != nil {
			return err
		}
		if resp, err := client.Do(req); err == nil {
			_ = resp.Body.Close()
			if resp.StatusCode < http.StatusInternalServerError {
				return nil
			}
			last = "it answered with status " + strconv.Itoa(resp.StatusCode)
		}

		state, err := output(ctx, "docker", "inspect", "--format", "{{.State.Status}} {{.State.ExitCode}}", container)
		if status, code, _ := strings.Cut(state, " "); err == nil && status != "running" {
			return d.unhealthy(ctx, container, "it stopped with exit code "+code)
		}
		select {
		case <-ctx.Done():
			if errors.Is(ctx.Err(), context.Canceled) {
				return ctx.Err()
			}
			return d.unhealthy(ctx, container, fmt.Sprintf("%s within %s", last, d.healthTimeout))
		case <-time.After(500 * time.Millisecond):
		}
	}
}

// unhealthy shows the app's last words and says what ShipIt expects.
func (d *Deployer) unhealthy(ctx context.Context, container, reason string) error {
	_, _ = fmt.Fprintln(d.out, "\nLast output from the app:")
	cmd := command(context.WithoutCancel(ctx), "docker", "logs", "--tail", "50", container)
	cmd.Stdout, cmd.Stderr = d.out, d.out
	_ = cmd.Run()
	return fmt.Errorf("the app did not start properly: %s\n\n%s", reason, rules)
}

// route points the hostname at the port. If Caddy refuses, the previous route is put back.
func (d *Deployer) route(ctx context.Context, name, host string, port int) error {
	path := filepath.Join(d.routesDir, name+".caddy")
	previous, err := os.ReadFile(path) //nolint:gosec // name has been validated
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if err := writeFile(path, fmt.Appendf(nil, "%s {\n\treverse_proxy 127.0.0.1:%d\n}\n", host, port)); err != nil {
		return err
	}
	if _, err := output(ctx, "caddy", "reload", "--config", d.caddyfile); err != nil {
		var undo error
		if previous == nil {
			undo = os.Remove(path)
		} else {
			undo = writeFile(path, previous)
		}
		return errors.Join(fmt.Errorf("could not update the web server: %w", err), undo)
	}
	return nil
}

// writeFile replaces path in one step, so Caddy never reads half a file.
func writeFile(path string, data []byte) error {
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o644); err != nil { //nolint:gosec // Caddy reads it as another user
		return err
	}
	return os.Rename(tmp, path)
}

// removeOthers stops every other container of the app, including any left by an interrupted deploy,
// and deletes images that nothing uses any more.
func (d *Deployer) removeOthers(ctx context.Context, name, keep string) error {
	filter := "label=" + labelApp + "=" + name
	names, err := output(ctx, "docker", "ps", "--all", "--filter", filter, "--format", "{{.Names}}")
	if err != nil {
		return err
	}
	for _, old := range strings.Fields(names) {
		if old == keep {
			continue
		}
		// Asks the app to finish its open requests, and kills it after ten seconds.
		_, stopErr := output(ctx, "docker", "stop", "--timeout=10", old)
		_, rmErr := output(ctx, "docker", "rm", "--force", "--volumes", old)
		if rmErr != nil {
			err = errors.Join(err, stopErr, rmErr)
		}
	}
	_, pruneErr := output(ctx, "docker", "image", "prune", "--force", "--filter", filter)
	return errors.Join(err, pruneErr)
}

func (d *Deployer) step(format string, args ...any) {
	_, _ = fmt.Fprintf(d.out, "==> "+format+"\n", args...)
}

// command is exec.CommandContext, except that cancelling asks the program to stop before killing it.
func command(ctx context.Context, name string, args ...string) *exec.Cmd {
	cmd := exec.CommandContext(ctx, name, args...) //nolint:gosec // arguments are validated and no shell is involved
	cmd.Cancel = func() error { return cmd.Process.Signal(os.Interrupt) }
	cmd.WaitDelay = 10 * time.Second
	return cmd
}

// output runs a command and returns what it printed. Errors include what it printed to stderr.
func output(ctx context.Context, name string, args ...string) (string, error) {
	out, err := command(ctx, name, args...).Output()
	if err != nil {
		var exit *exec.ExitError
		if errors.As(err, &exit) && len(exit.Stderr) > 0 {
			err = fmt.Errorf("%w: %s", err, strings.TrimSpace(string(exit.Stderr)))
		}
		return "", fmt.Errorf("%s %s: %w", name, args[0], cause(ctx, err))
	}
	return strings.TrimSpace(string(out)), nil
}

// cause prefers "deadline exceeded" or "canceled" over the "signal: interrupt" they lead to.
func cause(ctx context.Context, err error) error {
	if ctx.Err() != nil {
		return ctx.Err()
	}
	return err
}

// plainText drops control characters. Build output and app logs are written by strangers, and
// terminals obey escape codes.
type plainText struct{ w io.Writer }

func (p plainText) Write(b []byte) (int, error) {
	clean := make([]byte, 0, len(b))
	for _, c := range b {
		if c == '\n' || c == '\t' || (c >= 0x20 && c != 0x7f) {
			clean = append(clean, c)
		}
	}
	if _, err := p.w.Write(clean); err != nil {
		return 0, err
	}
	return len(b), nil
}
