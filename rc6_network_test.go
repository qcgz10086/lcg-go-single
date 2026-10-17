package main

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestCaptureNormalizesDualStackSSHTuples(t *testing.T) {
	for _, tc := range []struct{ name, line, peer, source, query string }{
		{"mapped", "0 0 [::ffff:192.0.2.1]:2222 [::ffff:198.51.100.7]:54321", "198.51.100.7", "192.0.2.1", "-4 -j route get 198.51.100.7 from 192.0.2.1 ipproto tcp sport 2222 dport 54321"},
		{"mapped-state-column", "ESTAB 0 0 [::ffff:192.0.2.1]:2222 [::ffff:198.51.100.7]:54321", "198.51.100.7", "192.0.2.1", "-4 -j route get 198.51.100.7 from 192.0.2.1 ipproto tcp sport 2222 dport 54321"},
		{"ipv6", "0 0 [2001:db8::1]:2222 [2001:db8::7]:54321", "2001:db8::7", "2001:db8::1", "-6 -j route get 2001:db8::7 from 2001:db8::1 ipproto tcp sport 2222 dport 54321"},
		{"scoped-ipv6", "ESTAB 0 0 [fe80::1%eth0]:2222 [fe80::7%eth0]:54321", "fe80::7%eth0", "fe80::1%eth0", "-6 -j route get fe80::7 from fe80::1 oif eth0 ipproto tcp sport 2222 dport 54321"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := safetyFixture(t)
			s.SSHClients = nil
			clean := safetyCommands(t, make([]string, 5), "[]")
			run = func(name string, args ...string) (string, error) {
				if name == "ss" {
					return tc.line + "\n", nil
				}
				if name == "ip" && strings.Contains(strings.Join(args, " "), " -j route get ") {
					if got := strings.Join(args, " "); got != tc.query {
						t.Errorf("wrong route tuple: %s; want %s", got, tc.query)
					}
					return `[{"dev":"eth0","gateway":"192.0.2.254"}]`, nil
				}
				return clean(name, args...)
			}
			snap, e := captureNetwork(s)
			if e != nil {
				t.Fatal("valid SSH tuple rejected", e)
			}
			if len(snap.Probes) != 1 || snap.Probes[0].Peer != tc.peer || snap.Probes[0].Source != tc.source {
				t.Fatal("snapshot did not retain normalized/scoped tuple", snap.Probes)
			}
		})
	}
}

func TestSSHEnvironmentNormalizesMappedAndScopedAddresses(t *testing.T) {
	for _, tc := range []struct{ address, want string }{{"::ffff:198.51.100.7", "198.51.100.7"}, {"2001:db8::7%eth0", "2001:db8::7"}} {
		t.Run(tc.address, func(t *testing.T) {
			t.Setenv("SSH_CONNECTION", tc.address+" 54321 192.0.2.1 2222")
			ip, port := sshEnvironment()
			if ip != tc.want || port != 2222 {
				t.Fatal("environment tuple not normalized", ip, port)
			}
		})
	}
}

func TestIPv6ManagementStaysOutsideIPv4TUNExcludes(t *testing.T) {
	s := sample()
	s.SSHClients = []string{"192.0.2.7/32", "2001:db8::7/128"}
	b, e := makeConfig(s, "secret")
	if e != nil {
		t.Fatal(e)
	}
	var cfg struct {
		Inbounds []struct {
			Exclude []string `json:"route_exclude_address"`
		} `json:"inbounds"`
	}
	if e = json.Unmarshal(b, &cfg); e != nil {
		t.Fatal(e)
	}
	found := false
	for _, prefix := range cfg.Inbounds[0].Exclude {
		if strings.Contains(prefix, ":") {
			t.Fatal("IPv6 prefix inserted into IPv4 TUN exclusions", prefix)
		}
		if prefix == "192.0.2.7/32" {
			found = true
		}
	}
	if !found {
		t.Fatal("IPv4 management exclusion missing")
	}
	if !strings.Contains(guardNFT(s, "owner"), "ip6 daddr 2001:db8::7/128 accept") {
		t.Fatal("IPv6 management firewall exception missing")
	}
	safetyFixture(t)
	run = safetyCommands(t, make([]string, 5), "[]")
	if snap, e := captureNetwork(s); e != nil || len(snap.Probes) != 2 {
		t.Fatal("IPv6 static management target not probed", snap.Probes, e)
	}
}

func TestManagementPrefixesMustBeSpecificHosts(t *testing.T) {
	for _, prefix := range []string{"192.0.2.0/24", "2001:db8::/64", "0.0.0.0/32", "::/128"} {
		t.Run(prefix, func(t *testing.T) {
			s := sample()
			s.SSHClients = []string{prefix}
			if validateState(s) == nil {
				t.Fatal("invalid management prefix accepted", prefix)
			}
		})
	}
	for _, prefix := range []string{"192.0.2.7/32", "2001:db8::7/128"} {
		s := sample()
		s.SSHClients = []string{prefix}
		if e := validateState(s); e != nil {
			t.Fatal("valid host rejected", prefix, e)
		}
	}
}

func TestOwnedProtectionRulesAcceptNumericMainOnly(t *testing.T) {
	for _, table := range []string{"main", "254", "77"} {
		for _, r := range []GuardRule{{Pref: 50, Mark: controlMark}, {Pref: 100, Port: 2222}} {
			line := fmt.Sprintf("100: from all ipproto tcp sport 2222 lookup %s", table)
			if r.Mark != 0 {
				line = fmt.Sprintf("50: from all fwmark 0x4c430001 lookup %s", table)
			}
			if got := ownedRule(line, r); got != (table != "77") {
				t.Fatalf("wrong ownership for %q: %v", line, got)
			}
		}
	}
}

func TestNodesRejectLocalReservedAndControlAddresses(t *testing.T) {
	for _, ip := range []string{"0.0.0.0", "127.0.0.1", "224.0.0.1", "255.255.255.255", "1.1.1.1", "172.19.77.0", "172.19.77.1", "172.19.77.2", "172.19.77.3"} {
		t.Run(ip, func(t *testing.T) {
			n := sample().Nodes[0]
			n.Server = ip
			if validNode(n) == nil {
				t.Fatal("unsafe node address accepted", ip)
			}
		})
	}
	for _, ip := range []string{"198.51.100.12", "192.168.0.9", "172.19.77.4"} {
		n := sample().Nodes[0]
		n.Server = ip
		if e := validNode(n); e != nil {
			t.Fatal("usable node rejected", ip, e)
		}
	}
}

func TestRealSingBoxIPv6ManagementConfiguration(t *testing.T) {
	core := os.Getenv("LCG_TEST_SING_BOX")
	if core == "" {
		if os.Getenv("LCG_REQUIRE_CORE") == "1" {
			t.Fatal("real core required")
		}
		t.Skip("LCG_TEST_SING_BOX not set")
	}
	s := sample()
	s.SSHClients = append(s.SSHClients, "2001:db8::7/128")
	b, e := makeConfig(s, "core-check-secret")
	if e != nil {
		t.Fatal(e)
	}
	p := filepath.Join(t.TempDir(), "config.json")
	if e = os.WriteFile(p, b, 0600); e != nil {
		t.Fatal(e)
	}
	if out, e := exec.Command(core, "check", "-c", p).CombinedOutput(); e != nil {
		t.Fatal("real core rejected IPv6 management configuration", e, string(out))
	}
}
