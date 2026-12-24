//go:build isolation

// These tests prove what a hostile app can and cannot reach. They need root and a machine
// prepared by setup.sh:
//
//	make isolation
//
// They use no outside websites. A second network namespace plays the internet and the private
// networks, with something listening on every address, so "blocked" can never mean "nobody was
// there". The test binary is also the listener and the program that runs inside containers.
package host

import (
	"encoding/json"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

const (
	helperEnv = "SHIPIT_TEST_HELPER"
	netns     = "shipit-test"
	// TEST-NET-3 is reserved for documentation. The firewall treats it like any public address.
	gateway  = "203.0.113.1"
	internet = "203.0.113.10"
	image    = "alpine:3.22"
)

// One address from each private range, all served by the fake network.
var privateAddrs = []string{
	"169.254.169.254", "10.200.0.2", "172.31.0.2", "192.168.200.2", "100.64.0.2", "198.18.0.2",
}

var mailPorts = []string{"25", "465", "587", "2525"}

func TestMain(m *testing.M) {
	switch os.Getenv(helperEnv) {
	case "listen":
		helperListen(os.Args[1:])
	case "probe":
		helperProbe(os.Args[1:])
	case "burst":
		helperBurst(os.Args[1], os.Args[2])
	default:
		os.Exit(m.Run())
	}
}

// helperListen accepts connections on the given ports until it is killed.
func helperListen(ports []string) {
	for _, port := range ports {
		l, err := net.Listen("tcp", ":"+port)
		if err != nil {
			fmt.Println(err)
			os.Exit(1)
		}
		go func() {
			for {
				if c, err := l.Accept(); err == nil {
					_ = c.Close()
				}
			}
		}()
	}
	fmt.Println("ready")
	select {}
}

// helperProbe dials every address at once and prints which ones answered.
func helperProbe(addrs []string) {
	open := make(map[string]bool)
	var mu sync.Mutex
	var wg sync.WaitGroup
	for _, addr := range addrs {
		wg.Go(func() {
			ok := dial(addr)
			mu.Lock()
			defer mu.Unlock()
			open[addr] = ok
		})
	}
	wg.Wait()
	_ = json.NewEncoder(os.Stdout).Encode(open)
}

// helperBurst opens n connections as fast as it can and prints how many succeeded.
func helperBurst(addr, n string) {
	total, _ := strconv.Atoi(n)
	var ok atomic.Int64
	var wg sync.WaitGroup
	for range total {
		wg.Go(func() {
			if c, err := net.DialTimeout("tcp", addr, 800*time.Millisecond); err == nil {
				ok.Add(1)
				_ = c.Close()
			}
		})
	}
	wg.Wait()
	fmt.Println(ok.Load())
}

func dial(addr string) bool {
	c, err := net.DialTimeout("tcp", addr, 3*time.Second)
	if err != nil {
		return false
	}
	_ = c.Close()
	return true
}

func run(t *testing.T, name string, args ...string) string {
	t.Helper()
	out, err := exec.CommandContext(t.Context(), name, args...).CombinedOutput()
	if err != nil {
		t.Fatalf("%s %s: %v\n%s", name, strings.Join(args, " "), err, out)
	}
	return strings.TrimSpace(string(out))
}

// container runs a helper inside a gVisor container.
func container(t *testing.T, options []string, helper string, args ...string) string {
	t.Helper()
	self, err := filepath.Abs(os.Args[0])
	if err != nil {
		t.Fatal(err)
	}
	cmd := append([]string{"run", "--rm", "--runtime=runsc", "-v", self + ":/helper:ro", "-e", helperEnv + "=" + helper}, options...)
	return run(t, "docker", append(append(cmd, image, "/helper"), args...)...)
}

func probe(t *testing.T, options []string, addrs ...string) map[string]bool {
	t.Helper()
	open := make(map[string]bool)
	out := container(t, options, "probe", addrs...)
	if err := json.Unmarshal([]byte(out), &open); err != nil {
		t.Fatalf("probe output %q: %v", out, err)
	}
	return open
}

// startFakeNetwork builds the namespace and checks that this machine can reach every address.
func startFakeNetwork(t *testing.T) {
	t.Helper()
	if os.Geteuid() != 0 {
		t.Fatal("run as root: make isolation")
	}
	_ = exec.Command("ip", "netns", "del", netns).Run() // left over from an interrupted run
	run(t, "ip", "netns", "add", netns)
	t.Cleanup(func() { _ = exec.Command("ip", "netns", "del", netns).Run() })

	run(t, "ip", "link", "add", "shipit-t0", "type", "veth", "peer", "name", "eth0", "netns", netns)
	run(t, "ip", "addr", "add", gateway+"/24", "dev", "shipit-t0")
	run(t, "ip", "link", "set", "shipit-t0", "up")
	run(t, "ip", "-n", netns, "addr", "add", internet+"/24", "dev", "eth0")
	run(t, "ip", "-n", netns, "link", "set", "lo", "up")
	run(t, "ip", "-n", netns, "link", "set", "eth0", "up")
	run(t, "ip", "-n", netns, "route", "add", "default", "via", gateway)
	for _, addr := range privateAddrs {
		run(t, "ip", "-n", netns, "addr", "add", addr+"/32", "dev", "lo")
		run(t, "ip", "route", "replace", addr+"/32", "via", internet) // removed with the link
	}

	ports := append([]string{"80", "443"}, mailPorts...)
	listener := exec.Command("ip", append([]string{"netns", "exec", netns, os.Args[0]}, ports...)...)
	listener.Env = append(os.Environ(), helperEnv+"=listen")
	if err := listener.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = listener.Process.Kill()
		_ = listener.Wait()
	})

	for _, addr := range append([]string{internet}, privateAddrs...) {
		reachable(t, addr+":80")
	}
	for _, port := range mailPorts {
		reachable(t, internet+":"+port)
	}
}

// reachable waits until this machine itself can connect, which proves something is listening.
func reachable(t *testing.T, addr string) {
	t.Helper()
	for range 20 {
		if dial(addr) {
			return
		}
		time.Sleep(100 * time.Millisecond)
	}
	t.Fatalf("test setup is broken: this machine cannot reach %s", addr)
}

func TestFirewall(t *testing.T) {
	startFakeNetwork(t)
	run(t, "docker", "pull", "-q", image)

	t.Run("fresh", checkFirewall)

	// Docker rewrites its own firewall rules when it starts.
	run(t, "systemctl", "restart", "docker")
	t.Run("after Docker restarts", checkFirewall)
}

func checkFirewall(t *testing.T) {
	t.Run("T4a and T8a: private networks and mail ports", func(t *testing.T) {
		t.Parallel()
		var blocked []string
		for _, addr := range privateAddrs {
			blocked = append(blocked, addr+":80")
		}
		for _, port := range mailPorts {
			blocked = append(blocked, internet+":"+port)
		}
		allowed := []string{internet + ":80", internet + ":443"}
		assertAccess(t, probe(t, nil, append(allowed, blocked...)...), allowed, blocked)
	})

	t.Run("T4a: this machine", func(t *testing.T) {
		t.Parallel()
		l, err := net.Listen("tcp4", ":0")
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = l.Close() }()
		port := strconv.Itoa(l.Addr().(*net.TCPAddr).Port)

		addrs, err := net.InterfaceAddrs()
		if err != nil {
			t.Fatal(err)
		}
		var blocked []string
		for _, a := range addrs {
			if ip := a.(*net.IPNet).IP; ip.To4() != nil && !ip.IsLoopback() {
				blocked = append(blocked, net.JoinHostPort(ip.String(), port))
				reachable(t, net.JoinHostPort(ip.String(), port))
			}
		}
		assertAccess(t, probe(t, nil, append(blocked, internet+":80")...), []string{internet + ":80"}, blocked)
	})

	t.Run("T4c: hostname that points at a private address", func(t *testing.T) {
		t.Parallel()
		options := []string{"--add-host", "good.test:" + internet, "--add-host", "sneaky.test:" + privateAddrs[0]}
		assertAccess(t, probe(t, options, "good.test:80", "sneaky.test:80"), []string{"good.test:80"}, []string{"sneaky.test:80"})
	})

	t.Run("T4a: container on another Docker network", func(t *testing.T) {
		t.Parallel()
		run(t, "docker", "network", "create", "shipit-test-net")
		defer func() { _ = exec.Command("docker", "network", "rm", "shipit-test-net").Run() }()
		blocked := []string{privateAddrs[0] + ":80", internet + ":25"}
		got := probe(t, []string{"--network", "shipit-test-net"}, append(blocked, internet+":80")...)
		assertAccess(t, got, []string{internet + ":80"}, blocked)
	})

	t.Run("T3a: another app", func(t *testing.T) {
		t.Parallel()
		id := container(t, []string{"-d"}, "listen", "8080")
		defer func() { _ = exec.Command("docker", "kill", id).Run() }()
		ip := run(t, "docker", "inspect", "-f", "{{.NetworkSettings.Networks.bridge.IPAddress}}", id)
		reachable(t, ip+":8080")
		assertAccess(t, probe(t, nil, ip+":8080", internet+":80"), []string{internet + ":80"}, []string{ip + ":8080"})
	})

	t.Run("T8b: connection flood", func(t *testing.T) {
		t.Parallel()
		out := container(t, nil, "burst", internet+":80", "1500")
		opened, err := strconv.Atoi(out)
		if err != nil {
			t.Fatalf("burst output %q", out)
		}
		t.Logf("opened %d of 1500 connections", opened)
		// The limit is a burst of 200, then 50 a second.
		if opened < 100 || opened > 700 {
			t.Errorf("opened %d of 1500 connections, want between 100 and 700", opened)
		}
	})
}

func assertAccess(t *testing.T, open map[string]bool, allowed, blocked []string) {
	t.Helper()
	for _, addr := range allowed {
		if !open[addr] {
			t.Errorf("%s is blocked, want open", addr)
		}
	}
	for _, addr := range blocked {
		ok, probed := open[addr]
		if !probed {
			t.Errorf("%s was never tried", addr)
		}
		if ok {
			t.Errorf("%s is REACHABLE from an app, want blocked", addr)
		}
	}
}
