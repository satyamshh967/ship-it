//go:build integration

// These tests deploy real apps with the real Docker, gVisor, firewall and Caddy. They need root and
// a machine prepared with "host/setup.sh localhost". Run them with: make integration
package deploy

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

const (
	testApp = "itest"
	caRoot  = "/var/lib/caddy/.local/share/caddy/pki/authorities/local/root.crt"
	serve   = "\nCMD httpd -f -p $PORT -h /www\n"
)

func page(text string) string {
	return "FROM busybox:1.37\nRUN mkdir /www && echo '" + text + "' > /www/index.html" + serve
}

func newTestDeployer(t *testing.T) (*Deployer, *bytes.Buffer) {
	t.Helper()
	if os.Geteuid() != 0 {
		t.Fatal("run as root: make integration")
	}
	var out bytes.Buffer
	d, err := New("localhost", &out)
	if err != nil {
		t.Fatal(err)
	}
	d.healthTimeout = 6 * time.Second
	return d, &out
}

func cleanUp(t *testing.T, d *Deployer) {
	t.Helper()
	remove := func() {
		ctx := context.Background()
		_ = os.Remove(filepath.Join(d.routesDir, testApp+".caddy"))
		_, _ = output(ctx, "caddy", "reload", "--config", d.caddyfile)
		_ = d.removeOthers(ctx, testApp, "")
		_, _ = output(ctx, "docker", "image", "rm", "--force", "shipit/"+testApp)
	}
	remove()
	t.Cleanup(remove)
}

func releaseDockerfile(t *testing.T, d *Deployer, dockerfile string) (string, error) {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "Dockerfile"), []byte(dockerfile), 0o600); err != nil {
		t.Fatal(err)
	}
	return d.release(t.Context(), dir, testApp)
}

// get fetches the app through Caddy, checking the certificate against Caddy's local authority.
func get(t *testing.T, url string) string {
	t.Helper()
	pem, err := os.ReadFile(caRoot)
	if err != nil {
		t.Fatal(err)
	}
	roots := x509.NewCertPool()
	roots.AppendCertsFromPEM(pem)
	transport := &http.Transport{
		TLSClientConfig: &tls.Config{RootCAs: roots, MinVersion: tls.VersionTLS12},
		DialContext: func(ctx context.Context, network, _ string) (net.Conn, error) {
			return new(net.Dialer).DialContext(ctx, network, "127.0.0.1:443")
		},
	}
	defer transport.CloseIdleConnections()
	client := &http.Client{Transport: transport, Timeout: 5 * time.Second}

	for range 20 { // Caddy creates the certificate in the background
		var resp *http.Response
		if resp, err = client.Get(url); err == nil {
			body, _ := io.ReadAll(resp.Body)
			_ = resp.Body.Close()
			return strings.TrimSpace(string(body))
		}
		time.Sleep(250 * time.Millisecond)
	}
	t.Fatalf("GET %s: %v", url, err)
	return ""
}

func containers(t *testing.T) []string {
	t.Helper()
	names, err := output(t.Context(), "docker", "ps", "--all", "--filter", "label="+labelApp+"="+testApp, "--format", "{{.Names}}")
	if err != nil {
		t.Fatal(err)
	}
	return strings.Fields(names)
}

func TestDeployAndReplace(t *testing.T) {
	d, out := newTestDeployer(t)
	cleanUp(t, d)

	url, err := releaseDockerfile(t, d, page("version one"))
	if err != nil {
		t.Fatalf("first deploy: %v\n%s", err, out)
	}
	if url != "https://itest.localhost" {
		t.Errorf("url = %q", url)
	}
	if got := get(t, url); got != "version one" {
		t.Fatalf("page = %q, want version one", got)
	}
	first := containers(t)

	// None of these may disturb the running version.
	broken := []struct{ name, dockerfile, want string }{
		{"build fails", "FROM busybox:1.37\nRUN false\n", "the build failed"},
		{"app exits", "FROM busybox:1.37\nCMD echo goodbye; exit 3\n", "exit code 3"},
		{"app never listens", "FROM busybox:1.37\nCMD sleep 600\n", "did not answer on port 8080"},
		{"app listens only on localhost", "FROM busybox:1.37\nCMD httpd -f -p 127.0.0.1:$PORT -h /etc\n", "did not answer on port 8080"},
		{"app answers with an error", "FROM busybox:1.37\nRUN mkdir -p /www/cgi-bin && printf '#!/bin/sh\\nprintf \"Status: 500 Broken\\\\r\\\\n\\\\r\\\\n\"\\n' > /www/cgi-bin/index.cgi && chmod +x /www/cgi-bin/index.cgi" + serve, "status 500"},
		{"app needs root", "FROM busybox:1.37\nCMD mkdir /data && httpd -f -p $PORT -h /data\n", "exit code 1"},
		{"image declares a volume", "FROM busybox:1.37\nVOLUME /data\n", "VOLUME"},
	}
	for _, tt := range broken {
		t.Run(tt.name, func(t *testing.T) {
			_, err := releaseDockerfile(t, d, tt.dockerfile)
			if err == nil {
				t.Fatal("deploy succeeded, want an error")
			}
			if !strings.Contains(err.Error(), tt.want) {
				t.Errorf("error = %q, want it to mention %q", err, tt.want)
			}
			if got := get(t, url); got != "version one" {
				t.Errorf("page = %q, want the old version to stay up", got)
			}
			if now := containers(t); len(now) != 1 || now[0] != first[0] {
				t.Errorf("containers = %v, want only %v", now, first)
			}
		})
	}
	if !strings.Contains(out.String(), "goodbye") {
		t.Error("the output of an app that crashed was not shown")
	}

	if _, err := releaseDockerfile(t, d, page("version two")); err != nil {
		t.Fatalf("second deploy: %v\n%s", err, out)
	}
	if got := get(t, url); got != "version two" {
		t.Errorf("page = %q, want version two", got)
	}
	if now := containers(t); len(now) != 1 || now[0] == first[0] {
		t.Errorf("containers = %v, want one new container", now)
	}
}

func TestRefusesToDeploy(t *testing.T) {
	d, _ := newTestDeployer(t)
	cleanUp(t, d)

	t.Run("T2c: gVisor is missing", func(t *testing.T) {
		other := *d
		other.runtime = "not-installed"
		if _, err := releaseDockerfile(t, &other, page("x")); err == nil || !strings.Contains(err.Error(), "not-installed") {
			t.Errorf("error = %v, want one about the missing runtime", err)
		}
	})
	t.Run("firewall is not loaded", func(t *testing.T) {
		if _, err := output(t.Context(), "nft", "delete", "table", "inet", "shipit"); err != nil {
			t.Fatal(err)
		}
		defer func() {
			if out, err := exec.Command("nft", "-f", "/etc/shipit/firewall.nft").CombinedOutput(); err != nil {
				t.Fatalf("could not restore the firewall: %v\n%s", err, out)
			}
		}()
		if _, err := releaseDockerfile(t, d, page("x")); err == nil || !strings.Contains(err.Error(), "firewall") {
			t.Errorf("error = %v, want one about the firewall", err)
		}
	})
	t.Run("another deploy is running", func(t *testing.T) {
		unlock, err := d.lock()
		if err != nil {
			t.Fatal(err)
		}
		defer unlock()
		if _, err := releaseDockerfile(t, d, page("x")); err == nil || !strings.Contains(err.Error(), "another deploy") {
			t.Errorf("error = %v, want one about the other deploy", err)
		}
	})
	t.Run("Dockerfile is a link out of the repo", func(t *testing.T) {
		dir := t.TempDir()
		if err := os.Symlink("/etc/passwd", filepath.Join(dir, "Dockerfile")); err != nil {
			t.Fatal(err)
		}
		if _, err := d.release(t.Context(), dir, testApp); err == nil || !strings.Contains(err.Error(), "no Dockerfile") {
			t.Errorf("error = %v, want one about the Dockerfile", err)
		}
	})
	t.Run("cancelled while waiting", func(t *testing.T) {
		dir := t.TempDir()
		if err := os.WriteFile(filepath.Join(dir, "Dockerfile"), []byte("FROM busybox:1.37\nCMD sleep 600\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		slow := *d
		slow.healthTimeout = time.Minute
		ctx, cancel := context.WithCancel(t.Context())
		go func() {
			for len(containers(t)) == 0 && ctx.Err() == nil {
				time.Sleep(100 * time.Millisecond)
			}
			cancel()
		}()
		if _, err := slow.release(ctx, dir, testApp); err == nil {
			t.Error("deploy succeeded, want an error")
		}
	})

	if left := containers(t); len(left) != 0 {
		t.Errorf("containers left behind: %v", left)
	}
	if _, err := os.Stat(filepath.Join(d.routesDir, testApp+".caddy")); err == nil {
		t.Error("a failed deploy left a route behind")
	}
}

// TestSandbox deploys an app that reports what it sees, and compares that with Docker's own view.
func TestSandbox(t *testing.T) {
	d, out := newTestDeployer(t)
	cleanUp(t, d)

	url, err := releaseDockerfile(t, d, `FROM busybox:1.37
USER root
CMD { cat /proc/version; echo "uid=$(id -u)"; grep CapEff /proc/self/status; \
  touch /escape 2>/dev/null && echo "root filesystem is writable"; \
  ls /var/run/docker.sock 2>/dev/null; } > /tmp/index.html; httpd -f -p $PORT -h /tmp
`)
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}

	t.Run("T2a: inside", func(t *testing.T) {
		got := get(t, url)
		for _, want := range []string{"gvisor", "uid=10001", "0000000000000000"} {
			if !strings.Contains(got, want) {
				t.Errorf("app reported %q, want it to contain %q", got, want)
			}
		}
		for _, bad := range []string{"writable", "docker.sock"} {
			if strings.Contains(got, bad) {
				t.Errorf("app reported %q", got)
			}
		}
	})

	t.Run("T2b: outside", func(t *testing.T) {
		raw, err := output(t.Context(), "docker", "inspect", containers(t)[0])
		if err != nil {
			t.Fatal(err)
		}
		var info []struct {
			Mounts     []any
			Config     struct{ User string }
			HostConfig struct {
				Runtime, NetworkMode, PidMode, IpcMode       string
				Privileged, ReadonlyRootfs                   bool
				CapAdd, CapDrop, SecurityOpt, Binds, Devices []any
				Memory, MemorySwap, NanoCpus, PidsLimit      int64
				RestartPolicy                                struct{ Name string }
				PortBindings                                 map[string][]struct{ HostIP string }
			}
		}
		if err := json.Unmarshal([]byte(raw), &info); err != nil {
			t.Fatal(err)
		}
		c, h := info[0], info[0].HostConfig
		for what, ok := range map[string]bool{
			"runs under gVisor":     h.Runtime == "runsc",
			"default bridge":        h.NetworkMode == "bridge",
			"own process space":     h.PidMode == "" && h.IpcMode != "host",
			"not privileged":        !h.Privileged,
			"read-only filesystem":  h.ReadonlyRootfs,
			"no capabilities":       len(h.CapAdd) == 0 && len(h.CapDrop) == 1 && h.CapDrop[0] == "ALL",
			"no new privileges":     len(h.SecurityOpt) == 1 && h.SecurityOpt[0] == "no-new-privileges",
			"nothing from the host": len(c.Mounts) == 0 && len(h.Binds) == 0 && len(h.Devices) == 0,
			"not root":              c.Config.User == appUser,
			"memory limit, no swap": h.Memory == 256<<20 && h.MemorySwap == h.Memory,
			"half a CPU":            h.NanoCpus == 500_000_000,
			"process limit":         h.PidsLimit == 256,
			"restarts after reboot": h.RestartPolicy.Name == "unless-stopped",
			"port on localhost":     len(h.PortBindings["8080/tcp"]) == 1 && h.PortBindings["8080/tcp"][0].HostIP == "127.0.0.1",
		} {
			if !ok {
				t.Errorf("container setting is wrong: %s", what)
			}
		}
	})
}

func TestClone(t *testing.T) {
	d, out := newTestDeployer(t)
	dir := t.TempDir()
	if err := d.clone(t.Context(), "https://github.com/satyamshh967/ship-it.git", dir); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	if _, err := os.Stat(filepath.Join(dir, "README.md")); err != nil {
		t.Error(err)
	}
	for name, url := range map[string]string{
		"local folder":       "file:///home",
		"git helper program": "ext::sh -c touch% /tmp/shipit-owned",
		"missing repo":       "https://github.com/satyamshh967/this-repo-does-not-exist.git",
	} {
		if err := d.clone(t.Context(), url, t.TempDir()); err == nil {
			t.Errorf("cloned a %s, want an error", name)
		}
	}
}
