package main

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"strings"
	"testing"
)

func stoppedActivationFixture(t *testing.T) *bool {
	t.Helper()
	_, enabled := confirmationFixture(t)
	live := false
	baseRun := run
	run = func(name string, args ...string) (string, error) {
		if name == "systemctl" && strings.Join(args, " ") == "start lcg-go" {
			live = true
		}
		return baseRun(name, args...)
	}
	api = func(string, string, interface{}) (map[string]interface{}, error) {
		if !live {
			return nil, errors.New("service stopped")
		}
		return map[string]interface{}{"now": "n-jp"}, nil
	}
	return enabled
}

func TestPendingActivationNeverEnablesBootBeforeConfirmation(t *testing.T) {
	for _, tc := range []struct {
		kind   string
		policy bool
	}{{"enable", true}, {"upgrade", true}, {"upgrade", false}} {
		t.Run(fmt.Sprintf("%s/%v", tc.kind, tc.policy), func(t *testing.T) {
			enabled := stoppedActivationFixture(t)
			if e := enableWithPolicy(tc.kind, tc.policy); e != nil {
				t.Fatal(e)
			}
			if *enabled {
				t.Fatal("unconfirmed activation already enabled startup")
			}
			if e := confirmEnable(); e != nil {
				t.Fatal(e)
			}
			if *enabled != tc.policy {
				t.Fatal("confirmation did not apply target boot policy")
			}
		})
	}
}

func TestAutostartRequiresPersistentManagementClient(t *testing.T) {
	for _, kind := range []string{"enable", "upgrade"} {
		t.Run(kind, func(t *testing.T) {
			enabled := stoppedActivationFixture(t)
			s, _ := getState()
			s.SSHClients = nil
			if e := saveState(s); e != nil {
				t.Fatal(e)
			}
			before, _ := os.ReadFile(configFile)
			called := false
			probeNode = func(Node) (string, error) { called = true; return "198.51.100.99", nil }
			if e := enableWithPolicy(kind, true); e == nil {
				t.Fatal("autostart accepted without persistent management target")
			}
			if called {
				t.Fatal("missing-management preflight ran external node probe")
			}
			after, _ := os.ReadFile(configFile)
			if !bytes.Equal(before, after) {
				t.Fatal("invalid activation changed config")
			}
			if !*enabled {
				t.Fatal("invalid activation changed preflight startup policy")
			}
		})
	}
}

func TestConfirmationCannotPublishBootWithoutPersistentClient(t *testing.T) {
	_, enabled := confirmationFixture(t)
	*enabled = false
	s, _ := getState()
	s.SSHClients = nil
	if e := saveState(s); e != nil {
		t.Fatal(e)
	}
	if e := generate(s); e != nil {
		t.Fatal(e)
	}
	pendingActivation(t, "enable", true)
	if e := confirmEnable(); e == nil {
		t.Fatal("confirmation enabled startup without fixed management client")
	}
	if *enabled {
		t.Fatal("invalid confirmation enabled startup")
	}
	requirePendingRecords(t)
}

func TestStartupRejectsRecoveryAndReadyTransactions(t *testing.T) {
	for _, kind := range []string{"recovery", "ready-enable", "ready-upgrade", "initial-enable", "initial-upgrade", "orphan-alarm", "unarmed-tx", "expired-initial"} {
		t.Run(kind, func(t *testing.T) {
			confirmationFixture(t)
			s, _ := getState()
			switch kind {
			case "recovery":
				if e := writeJSON(alarmFile, Alarm{Kind: "recovery", Deadline: 1}); e != nil {
					t.Fatal(e)
				}
			case "ready-enable":
				pendingActivation(t, "enable", true)
			case "ready-upgrade":
				pendingActivation(t, "upgrade", true)
			case "initial-enable":
				pendingActivation(t, "enable", false)
			case "initial-upgrade":
				pendingActivation(t, "upgrade", false)
			case "orphan-alarm":
				if e := arm(); e != nil {
					t.Fatal(e)
				}
			case "unarmed-tx":
				pendingActivation(t, "enable", false)
				if e := os.Remove(alarmFile); e != nil {
					t.Fatal(e)
				}
			case "expired-initial":
				pendingActivation(t, "enable", false)
				if e := writeJSON(alarmFile, Alarm{Deadline: 1}); e != nil {
					t.Fatal(e)
				}
			}
			before, _ := os.ReadFile(snapshotFile)
			e := startupConfig(s)
			allow := kind == "initial-enable" || kind == "initial-upgrade"
			if (e == nil) != allow {
				t.Fatalf("startup gate %s allow=%v error=%v", kind, allow, e)
			}
			after, _ := os.ReadFile(snapshotFile)
			if !bytes.Equal(before, after) {
				t.Fatal("rejected startup changed original snapshot")
			}
			if !allow && os.Geteuid() == 0 {
				if e := guardUp(); e == nil || !strings.Contains(e.Error(), "recover") {
					t.Fatal("guard-up did not apply pending-recovery gate before device/network work", e)
				}
			}
		})
	}
}

func inactiveNetworkCommands(t *testing.T) func(string, ...string) (string, error) {
	t.Helper()
	clean := safetyCommands(t, make([]string, 5), "[]")
	return func(name string, args ...string) (string, error) {
		if name == "systemctl" && len(args) > 0 && (args[0] == "stop" || args[0] == "disable") {
			return "", nil
		}
		return clean(name, args...)
	}
}

func TestCleanInactiveDisableDoesNotCreateRecoveryOnProbeOutage(t *testing.T) {
	safetyFixture(t)
	run = inactiveNetworkCommands(t)
	verifyRecovery = verifyRecoveredNetwork
	probes := 0
	nativeProbe = func() (string, error) { probes++; return "", errors.New("external IP service unavailable") }
	if e := disable(); e != nil {
		t.Fatal("clean inactive system became locked in recovery", e)
	}
	if probes != 0 {
		t.Fatal("clean inactive stop unnecessarily probed historical routes/native IP")
	}
	for _, p := range []string{alarmFile, journalFile, snapshotFile} {
		if _, e := os.Stat(p); !os.IsNotExist(e) {
			t.Fatal("clean stop retained stale/pending metadata", p, e)
		}
	}
}

func TestSuccessfulRecoveryConsumesSnapshotAfterInactiveCommit(t *testing.T) {
	for _, watchdog := range []bool{false, true} {
		t.Run(fmt.Sprint(watchdog), func(t *testing.T) {
			s := safetyFixture(t)
			s.Active = true
			if e := saveState(s); e != nil {
				t.Fatal(e)
			}
			if e := writeJSON(alarmFile, Alarm{Kind: "recovery", Deadline: 1}); e != nil {
				t.Fatal(e)
			}
			run = inactiveNetworkCommands(t)
			verifyRecovery = verifyRecoveredNetwork
			operation := disable
			if watchdog {
				operation = rollbackCheck
			}
			if e := operation(); e != nil {
				t.Fatal(e)
			}
			for _, p := range []string{alarmFile, snapshotFile} {
				if _, e := os.Stat(p); !os.IsNotExist(e) {
					t.Fatal("completed recovery retained consumed metadata", p, e)
				}
			}
			after, _ := getState()
			if after.Active {
				t.Fatal("inactive state not committed")
			}
			nativeProbe = func() (string, error) { return "", errors.New("later IPify outage") }
			if e := disable(); e != nil {
				t.Fatal("repeated disable not idempotent", e)
			}
		})
	}
}

func TestFailedInactiveCommitRetainsRecoverySnapshot(t *testing.T) {
	s := safetyFixture(t)
	s.Active = true
	if e := saveState(s); e != nil {
		t.Fatal(e)
	}
	run = inactiveNetworkCommands(t)
	verifyRecovery = verifyRecoveredNetwork
	persistState = func(State) error { return errors.New("state write failed") }
	if e := disable(); e == nil {
		t.Fatal("inactive commit failure swallowed")
	}
	for _, p := range []string{alarmFile, snapshotFile} {
		if _, e := os.Stat(p); e != nil {
			t.Fatal("failed inactive commit lost recovery evidence", p, e)
		}
	}
}

func TestExplicitRecoveryStopsEvenWithCorruptState(t *testing.T) {
	for _, hasJournal := range []bool{false, true} {
		t.Run(fmt.Sprint(hasJournal), func(t *testing.T) {
			s := safetyFixture(t)
			if hasJournal {
				if e := writeJSON(journalFile, Transaction{Kind: "enable", OldState: s, OldConfig: []byte("old-config"), HadConfig: true}); e != nil {
					t.Fatal(e)
				}
			}
			if e := atomic(stateFile, []byte("{")); e != nil {
				t.Fatal(e)
			}
			stoppedFlag, disabled := false, false
			clean := safetyCommands(t, make([]string, 5), "[]")
			run = func(name string, args ...string) (string, error) {
				if name == "systemctl" && len(args) > 0 {
					switch args[0] {
					case "stop":
						stoppedFlag = true
						return "", nil
					case "disable":
						disabled = true
						return "", nil
					case "show":
						if stoppedFlag {
							return "inactive", nil
						}
						return "active", nil
					}
				}
				return clean(name, args...)
			}
			verifyRecovery = verifyRecoveredNetwork
			e := disable()
			if !stoppedFlag || !disabled {
				t.Fatal("corrupt state prevented emergency shutdown", e)
			}
			if hasJournal {
				if e != nil {
					t.Fatal("intact journal failed to repair corrupt state", e)
				}
				after, e := getState()
				if e != nil || after.Active {
					t.Fatal("repaired state not inactive", e)
				}
				b, _ := os.ReadFile(configFile)
				if string(b) != "old-config" {
					t.Fatal("journal config not restored")
				}
			} else {
				if e == nil {
					t.Fatal("unrepaired corruption reported successful recovery")
				}
				for _, p := range []string{alarmFile, snapshotFile} {
					if _, e := os.Stat(p); e != nil {
						t.Fatal("corruption lost recovery evidence", p, e)
					}
				}
				b, _ := os.ReadFile(stateFile)
				if string(b) != "{" {
					t.Fatal("unknown corrupt state was overwritten")
				}
			}
		})
	}
}
