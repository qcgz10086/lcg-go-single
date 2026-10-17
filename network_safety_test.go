package main

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"strings"
	"testing"
)

var safetyEntrypoints = []string{"recovery", "reconcile", "offline", "capture"}

// Only external inspection/probe commands are simulated. All production state,
// config, snapshot, journal, health and diagnostic writes use real temp files.
func safetyFixture(t *testing.T) State {
	t.Helper()
	isolated(t)
	oldAlpine := isAlpine
	isAlpine = func() bool { return false }
	t.Cleanup(func() { isAlpine = oldAlpine })
	s := sample() // One current SSH port; historical priorities up to 139 remain reserved.
	disabled := false
	s.BootEnabled = &disabled
	s.ActiveBootID = "previous-boot"
	for path, v := range map[string]interface{}{
		stateFile:    s,
		snapshotFile: NetworkSnapshot{BootID: "previous-boot", NativeIP: "198.51.100.8"},
		healthFile:   HealthRecord{BootID: "previous-boot", Failures: 3, Alert: true},
	} {
		if e := writeJSON(path, v); e != nil {
			t.Fatal(e)
		}
	}
	if e := atomic(configFile, []byte("original-config")); e != nil {
		t.Fatal(e)
	}
	nativeProbe = func() (string, error) { return "198.51.100.8", nil }
	api = func(string, string, interface{}) (map[string]interface{}, error) {
		return nil, errors.New("service stopped")
	}
	probeNode = func(Node) (string, error) { return "198.51.100.9", nil }
	return s
}

func safetyCommands(t *testing.T, raw []string, links string) func(string, ...string) (string, error) {
	t.Helper()
	outputs := map[string]string{
		"systemctl show lcg-go --property=ActiveState --value": "inactive",
		"systemctl is-enabled lcg-go":                          "disabled",
		"ip -j link show":                                      links,
		"ip -N -4 rule show":                                   raw[0], "ip -N -4 route show table all": raw[1],
		"ip -N -6 rule show": raw[2], "ip -N -6 route show table all": raw[3],
		"nft list ruleset": raw[4], "ss -Htn state established": "",
	}
	return func(name string, args ...string) (string, error) {
		command := name + " " + strings.Join(args, " ")
		if out, ok := outputs[command]; ok {
			return out, nil
		}
		if name == "ip" && strings.Contains(command, " -j route get ") {
			return `[{"dev":"eth0","gateway":"192.0.2.1"}]`, nil
		}
		if name == "sing-box" && len(args) > 0 && args[0] == "check" {
			return "", nil
		}
		t.Fatalf("unexpected external command (possible network mutation): %s", command)
		return "", errors.New("unexpected external command")
	}
}

func checkSafetyEntrypoint(s State, entry string) error {
	switch entry {
	case "recovery":
		return verifyRecoveredNetwork()
	case "reconcile":
		s.Active = true
		return withLock(func() error { _, e := reconcileBootState(s); return e })
	case "offline":
		return offlineSafe(s)
	default:
		_, e := captureNetwork(s)
		return e
	}
}

func TestReservedPolicyRulesBlockAllSafetyEntrypoints(t *testing.T) {
	for _, family := range []int{0, 2} {
		for _, table := range []string{"main", "254"} {
			for _, pref := range []int{50, 100, 101, 139} {
				for _, entry := range safetyEntrypoints {
					t.Run(fmt.Sprintf("section%d/%s/pref%d/%s", family, table, pref, entry), func(t *testing.T) {
						s := safetyFixture(t)
						raw := make([]string, 5)
						if pref == 50 {
							raw[family] = "50: from all fwmark 0x4c430001 lookup " + table + "\n"
						} else {
							raw[family] = fmt.Sprintf("%d: from all ipproto tcp sport 22 lookup %s\n", pref, table)
						}
						run = safetyCommands(t, raw, "[]")
						before, _ := os.ReadFile(snapshotFile)
						if e := checkSafetyEntrypoint(s, entry); e == nil {
							t.Fatal("untracked reserved policy rule accepted; must preserve recovery and reject edits")
						}
						after, _ := os.ReadFile(snapshotFile)
						if !bytes.Equal(before, after) {
							t.Fatal("conflict overwrote network snapshot")
						}
						var h HealthRecord
						if e := readJSON(healthFile, &h); e != nil || !h.Alert {
							t.Fatal("conflict cleared health evidence", e)
						}
					})
				}
			}
		}
	}
}

func TestReservedResourcesBlockAllSafetyEntrypoints(t *testing.T) {
	cases := []struct {
		name    string
		section int
		out     string
	}{
		{"table-v4", 1, "default dev eth0 table 2022"},
		{"table-v6", 3, "default dev eth0 table 2022"},
		{"route-tun-v4", 1, "default dev lcg-tun table 77"},
		{"rule-tun-v6", 2, "600: from all iif lcg-tun lookup 77"},
		{"core-start-v4", 0, "9000: from all lookup 77"},
		{"core-end-v6", 2, "9049: from all lookup 77"},
		{"nft", 4, "table inet lcg_go_ipv6 {}"},
		{"foreign-pref-v4", 0, "139: from 192.0.2.99 lookup 77"},
		{"foreign-pref-v6", 2, "50: from 2001:db8::1 lookup 77"},
		{"tun", -1, `[{"ifname":"lcg-tun"}]`},
	}
	for _, tc := range cases {
		for _, entry := range safetyEntrypoints {
			t.Run(tc.name+"/"+entry, func(t *testing.T) {
				s := safetyFixture(t)
				raw, links := make([]string, 5), "[]"
				if tc.section < 0 {
					links = tc.out
				} else {
					raw[tc.section] = tc.out
				}
				run = safetyCommands(t, raw, links)
				if e := checkSafetyEntrypoint(s, entry); e == nil {
					t.Fatal("reserved resource conflict accepted")
				}
			})
		}
	}
}

func TestNetworkQueryFailuresBlockAllSafetyEntrypoints(t *testing.T) {
	for _, command := range []string{"ip -j link show", "ip -N -4 rule show", "ip -N -4 route show table all", "ip -N -6 rule show", "ip -N -6 route show table all", "nft list ruleset", "malformed-link-json", "null-link-json", "nameless-link-json", "empty-ifname-json"} {
		for _, entry := range safetyEntrypoints {
			t.Run(command+"/"+entry, func(t *testing.T) {
				s := safetyFixture(t)
				raw := make([]string, 5)
				raw[0] = "600: from all lookup 77"
				clean := safetyCommands(t, raw, "[]")
				run = func(name string, args ...string) (string, error) {
					joined := name + " " + strings.Join(args, " ")
					if joined == command {
						return "", errors.New("inspection unavailable")
					}
					if joined == "ip -j link show" {
						bad := map[string]string{"malformed-link-json": "not-json", "null-link-json": "null", "nameless-link-json": "[{}]", "empty-ifname-json": `[{"ifname":""}]`}
						if out, ok := bad[command]; ok {
							return out, nil
						}
					}
					return clean(name, args...)
				}
				if e := checkSafetyEntrypoint(s, entry); e == nil {
					t.Fatal("unknown network state accepted")
				}
				if entry == "recovery" && command != "ip -N -4 rule show" {
					var report RecoveryReport
					if e := readJSON(recoveryFile, &report); e != nil || !strings.Contains(strings.Join(report.Differences, "\n"), "600:") {
						t.Fatal("inspection failure lost available network observations", e)
					}
				}
			})
		}
	}
}

func TestUnreservedThirdPartyResourcesRemainUsable(t *testing.T) {
	for _, iface := range []string{"eth0", "lcg-tunnel", "lcg-tun2"} {
		for _, entry := range safetyEntrypoints {
			t.Run(iface+"/"+entry, func(t *testing.T) {
				s := safetyFixture(t)
				rules := "49: from all lookup 77\n51: from all lookup 77\n99: from all lookup 77\n140: from all lookup 77\n8999: from all lookup 77\n9050: from all lookup 77\n600: from all iif " + iface + " lookup 77\n"
				raw := []string{rules, "default dev " + iface + " table 20220", rules, "default dev " + iface + " table 77", "table inet third_party {}\ntable inet lcg_go_ipv6_other {}"}
				run = safetyCommands(t, raw, fmt.Sprintf(`[{"ifname":%q}]`, iface))
				if e := checkSafetyEntrypoint(s, entry); e != nil {
					t.Fatal("unreserved third-party resource blocked", e)
				}
			})
		}
	}
}

func TestOfflineEditsKeepFilesOnUntrackedNetworkConflict(t *testing.T) {
	for _, op := range []string{"switch", "add", "remove", "protect", "repair", "recover-offline"} {
		t.Run(op, func(t *testing.T) {
			s := safetyFixture(t)
			raw := []string{"139: from all ipproto tcp sport 22 lookup 254", "", "", "", ""}
			run = safetyCommands(t, raw, "[]")
			if op == "recover-offline" {
				if e := writeJSON(journalFile, Transaction{Kind: "offline", OldState: s, OldConfig: []byte("rollback-config"), HadConfig: true}); e != nil {
					t.Fatal(e)
				}
			}
			before := map[string][]byte{}
			for _, p := range []string{stateFile, configFile, snapshotFile, journalFile} {
				before[p], _ = os.ReadFile(p)
			}
			var e error
			switch op {
			case "switch":
				e = switchNode("hk")
			case "add":
				e = addNode(Node{ID: "new", Protocol: "http", Server: "192.0.2.1", Port: 3128})
			case "remove":
				e = removeNode("hk")
			case "protect":
				e = protect(3333, "192.0.2.9")
			case "repair":
				e = repair()
			case "recover-offline":
				e = rollbackCheck()
			}
			if e == nil {
				t.Fatal("unsafe offline change succeeded")
			}
			for p, b := range before {
				after, _ := os.ReadFile(p)
				if !bytes.Equal(b, after) {
					t.Fatal("unsafe change altered persisted file", p)
				}
			}
		})
	}
}

func TestRecoveryRetainsEvidenceUntilUntrackedRuleRemoved(t *testing.T) {
	s := safetyFixture(t)
	s.Active = true
	if e := saveState(s); e != nil {
		t.Fatal(e)
	}
	if e := writeJSON(alarmFile, Alarm{Kind: "recovery", Deadline: 1}); e != nil {
		t.Fatal(e)
	}
	if e := writeJSON(journalFile, Transaction{Kind: "enable", OldState: sample(), OldConfig: []byte("restored-config"), HadConfig: true}); e != nil {
		t.Fatal(e)
	}
	verifyRecovery = verifyRecoveredNetwork
	conflict := true
	clean := safetyCommands(t, make([]string, 5), "[]")
	run = func(name string, args ...string) (string, error) {
		if name == "systemctl" && len(args) > 0 && (args[0] == "stop" || args[0] == "disable") {
			return "", nil
		}
		if name == "ip" && strings.Join(args, " ") == "-N -6 rule show" && conflict {
			return "139: from 2001:db8::1 lookup 77", nil
		}
		return clean(name, args...)
	}
	beforeState, _ := os.ReadFile(stateFile)
	beforeConfig, _ := os.ReadFile(configFile)
	for i := 0; i < 2; i++ {
		if e := rollbackCheck(); e == nil {
			t.Fatal("recovery reported success with untracked rule")
		}
		for _, p := range []string{alarmFile, journalFile, snapshotFile, recoveryFile} {
			if _, e := os.Stat(p); e != nil {
				t.Fatal("recovery evidence lost", p, e)
			}
		}
		var report RecoveryReport
		if e := readJSON(recoveryFile, &report); e != nil || len(report.Issues) == 0 {
			t.Fatal("missing conflict diagnosis", e)
		}
		afterState, _ := os.ReadFile(stateFile)
		afterConfig, _ := os.ReadFile(configFile)
		if !bytes.Equal(beforeState, afterState) || !bytes.Equal(beforeConfig, afterConfig) {
			t.Fatal("failed recovery published restored state/config")
		}
	}
	// Removal is an external administrator action; recovery itself must not
	// guess ownership or issue any ip/nft deletion for the untracked rule.
	conflict = false
	if e := rollbackCheck(); e != nil {
		t.Fatal("retry after external correction failed", e)
	}
	for _, p := range []string{alarmFile, journalFile} {
		if _, e := os.Stat(p); !os.IsNotExist(e) {
			t.Fatal("completed recovery retained pending record", p, e)
		}
	}
	if e := rollbackCheck(); e != nil {
		t.Fatal("recovery not idempotent", e)
	}
}
