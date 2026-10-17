package main

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Removing the fixed-target address check must reject these regressions at
// configuration time, while private IPv4 and IPv6 ULA remain usable.
func TestFixedManagementTargetsRejectUnroutableHosts(t *testing.T) {
	for _, prefix := range []string{"127.0.0.1/32", "127.2.3.4/32", "::1/128", "::ffff:127.0.0.1/128", "169.254.1.1/32", "fe80::1/128", "224.0.0.1/32", "ff02::1/128", "255.255.255.255/32"} {
		t.Run(prefix, func(t *testing.T) {
			s := sample()
			s.SSHClients = []string{prefix}
			if e := validateState(s); e == nil {
				t.Fatal("unusable fixed management target accepted", prefix)
			}
		})
	}
	for _, prefix := range []string{"192.168.1.7/32", "10.0.0.7/32", "fd00::7/128", "2001:db8::7/128"} {
		s := sample()
		s.SSHClients = []string{prefix}
		if e := validateState(s); e != nil {
			t.Fatal("unicast management host rejected", prefix, e)
		}
	}
}

func TestProtectRejectsUnroutableTargetWithoutChangingFiles(t *testing.T) {
	for _, ip := range []string{"127.0.0.1", "::1", "169.254.1.1", "fe80::1%eth0", "224.0.0.1", "ff02::1"} {
		t.Run(ip, func(t *testing.T) {
			safetyFixture(t)
			run = safetyCommands(t, make([]string, 5), "[]")
			beforeState, _ := os.ReadFile(stateFile)
			beforeConfig, _ := os.ReadFile(configFile)
			if e := protect(2222, ip); e == nil {
				t.Fatal("protect saved an unusable fixed management target")
			}
			afterState, _ := os.ReadFile(stateFile)
			afterConfig, _ := os.ReadFile(configFile)
			if !bytes.Equal(beforeState, afterState) || !bytes.Equal(beforeConfig, afterConfig) {
				t.Fatal("invalid protect modified persistent files")
			}
			if _, e := os.Stat(journalFile); !os.IsNotExist(e) {
				t.Fatal("invalid protect created a transaction", e)
			}
		})
	}
}

func failedActivationFixture(t *testing.T) (*bool, *bool) {
	t.Helper()
	enabled := stoppedActivationFixture(t)
	stoppedFlag := false
	baseRun := run
	run = func(name string, args ...string) (string, error) {
		if name == "systemctl" && len(args) > 0 {
			if args[0] == "stop" {
				stoppedFlag = true
				return "", nil
			}
			if args[0] == "show" && stoppedFlag {
				return "inactive", nil
			}
		}
		return baseRun(name, args...)
	}
	return enabled, &stoppedFlag
}

func TestSynchronousActivationRollbackConsumesSnapshot(t *testing.T) {
	for _, kind := range []string{"enable", "upgrade"} {
		t.Run(kind, func(t *testing.T) {
			enabled, stoppedFlag := failedActivationFixture(t)
			beforeConfig, _ := os.ReadFile(configFile)
			cause := errors.New("injected post-start host probe failure")
			probeHost = func(string) error { return cause }
			if e := enableWithPolicy(kind, true); !errors.Is(e, cause) {
				t.Fatal("activation failure not returned", e)
			}
			if !*stoppedFlag || *enabled {
				t.Fatal("failed activation did not stop and disable proxy")
			}
			s, e := getState()
			if e != nil || s.Active {
				t.Fatal("restored state still active", e)
			}
			afterConfig, _ := os.ReadFile(configFile)
			if !bytes.Equal(beforeConfig, afterConfig) {
				t.Fatal("old configuration not restored")
			}
			for _, p := range []string{snapshotFile, alarmFile, journalFile} {
				if _, e := os.Stat(p); !os.IsNotExist(e) {
					t.Fatal("completed synchronous rollback retained metadata", p, e)
				}
			}
		})
	}
}

func TestIncompleteActivationRollbackRetainsRecoveryEvidence(t *testing.T) {
	for _, failure := range []string{"network-verification", "file-restore", "snapshot-removal"} {
		t.Run(failure, func(t *testing.T) {
			failedActivationFixture(t)
			cause := errors.New("injected activation failure")
			probeHost = func(string) error { return cause }
			verifyRecovery = func() error {
				if failure == "network-verification" {
					return errors.New("injected recovery verification failure")
				}
				path := configFile
				if failure == "snapshot-removal" {
					path = snapshotFile
				}
				if e := os.Remove(path); e != nil {
					t.Fatal(e)
				}
				if e := os.Mkdir(path, 0700); e != nil {
					t.Fatal(e)
				}
				if e := os.WriteFile(filepath.Join(path, "keep"), []byte("force nonempty directory error"), 0600); e != nil {
					t.Fatal(e)
				}
				return nil
			}
			if e := enableWithPolicy("enable", true); !errors.Is(e, cause) {
				t.Fatal("activation error lost", e)
			}
			for _, p := range []string{snapshotFile, alarmFile, journalFile} {
				if _, e := os.Stat(p); e != nil {
					t.Fatal("incomplete rollback discarded recovery evidence", p, e)
				}
			}
		})
	}
}

func TestCapturePreservesIPv4BoundInterfaceForMarkedRecheck(t *testing.T) {
	for _, tc := range []struct{ name, line, peer, source, query string }{
		{"local-interface", "0 0 192.0.2.1%eth0:2222 198.51.100.7:54321", "198.51.100.7", "192.0.2.1%eth0", "-4 -j route get 198.51.100.7 from 192.0.2.1 oif eth0 ipproto tcp sport 2222 dport 54321"},
		{"both-interface", "ESTAB 0 0 192.0.2.1%eth0:2222 198.51.100.7%eth0:54321", "198.51.100.7%eth0", "192.0.2.1%eth0", "-4 -j route get 198.51.100.7 from 192.0.2.1 oif eth0 ipproto tcp sport 2222 dport 54321"},
		{"peer-interface", "0 0 192.0.2.1:2222 198.51.100.7%eth0.100:54321", "198.51.100.7%eth0.100", "192.0.2.1", "-4 -j route get 198.51.100.7 from 192.0.2.1 oif eth0.100 ipproto tcp sport 2222 dport 54321"},
		{"mapped-interface", "0 0 [::ffff:192.0.2.1%eth0]:2222 [::ffff:198.51.100.7]:54321", "198.51.100.7", "192.0.2.1%eth0", "-4 -j route get 198.51.100.7 from 192.0.2.1 oif eth0 ipproto tcp sport 2222 dport 54321"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := safetyFixture(t)
			s.SSHClients = nil
			clean := safetyCommands(t, make([]string, 5), "[]")
			queries := 0
			run = func(name string, args ...string) (string, error) {
				if name == "ss" {
					return tc.line + "\n", nil
				}
				if name == "ip" && strings.Contains(strings.Join(args, " "), " -j route get ") {
					want := tc.query
					if queries == 1 {
						want = strings.Replace(want, " from ", " mark 0x4c430001 from ", 1)
					}
					if got := strings.Join(args, " "); got != want {
						t.Errorf("management route lost interface/family: %s; want %s", got, want)
					}
					queries++
					return `[{"dev":"eth0","gateway":"192.0.2.254"}]`, nil
				}
				return clean(name, args...)
			}
			snap, e := captureNetwork(s)
			if e != nil {
				t.Fatal("bound IPv4 SSH rejected", e)
			}
			if len(snap.Probes) != 1 || snap.Probes[0].Peer != tc.peer || snap.Probes[0].Source != tc.source {
				t.Fatal("snapshot lost bound interface", snap.Probes)
			}
			if e := verifyRoutes(); e != nil {
				t.Fatal("saved snapshot could not be rechecked with control mark", e)
			}
			if queries != 2 {
				t.Fatal("initial and saved route probes not both executed", queries)
			}
		})
	}
}

func TestBoundInterfaceRejectsMalformedOrConflictingScopes(t *testing.T) {
	isolated(t)
	run = func(string, ...string) (string, error) {
		t.Fatal("invalid management tuple reached external route query")
		return "", nil
	}
	for _, p := range []RouteProbe{
		{Peer: "198.51.100.7%eth0", Source: "192.0.2.1%eth1"},
		{Peer: "198.51.100.7%", Source: "192.0.2.1"},
		{Peer: "198.51.100.7%eth0%eth1", Source: "192.0.2.1"},
		{Peer: "198.51.100.7%eth0", Source: "2001:db8::1%eth0"},
		{Peer: "0.0.0.0%eth0", Source: "192.0.2.1"},
		{Peer: "fe80::7%eth0", Source: "fe80::1%eth1"},
	} {
		if _, e := routeWithMark(p, controlMark); e == nil {
			t.Fatal("invalid interface tuple accepted", p)
		}
	}
}
