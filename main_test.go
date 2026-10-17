package main

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/netip"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"
)

func sample() State {
	return State{Nodes: []Node{{ID: "jp", Protocol: "socks5", Server: "198.51.100.12", Port: 1080, Username: "alice", Password: "secret"}, {ID: "hk", Protocol: "http", Server: "203.0.113.6", Port: 3128}}, Selected: "jp", SSHPorts: []int{2222}, SSHClients: []string{"192.0.2.7/32"}}
}
func TestConfigHasControls(t *testing.T) {
	s := sample()
	b, e := makeConfig(s, "xsecret")
	if e != nil {
		t.Fatal(e)
	}
	var obj map[string]interface{}
	if e = json.Unmarshal(b, &obj); e != nil {
		t.Fatal(e)
	}
	in := obj["inbounds"].([]interface{})[0].(map[string]interface{})
	if in["type"] != "tun" || in["auto_redirect"] != false || in["auto_route"] != true {
		t.Fatal("TUN fields lost")
	}
	exc := in["route_exclude_address"].([]interface{})
	for _, x := range []string{"192.0.2.7/32", "198.51.100.12/32", "203.0.113.6/32"} {
		found := false
		for _, y := range exc {
			if y == x {
				found = true
			}
		}
		if !found {
			t.Fatal("missing exclude", x)
		}
	}
	rt := obj["route"].(map[string]interface{})
	rules := rt["rules"].([]interface{})
	if rules[0].(map[string]interface{})["port"] != float64(53) {
		t.Fatal("DNS must precede UDP reject")
	}
	if rules[len(rules)-1].(map[string]interface{})["network"] != "udp" {
		t.Fatal("no UDP reject")
	}
	out := obj["outbounds"].([]interface{})
	sel := out[0].(map[string]interface{})
	if sel["default"] != "n-jp" {
		t.Fatal("wrong selected")
	}
}
func TestSecretsAndProtocols(t *testing.T) {
	b, e := makeConfig(sample(), "abc")
	if e != nil {
		t.Fatal(e)
	}
	s := string(b)
	for _, frag := range []string{`"type": "socks"`, `"type": "http"`, `"username": "alice"`, `"password": "secret"`, `"secret": "abc"`} {
		if !strings.Contains(s, frag) {
			t.Fatal("missing", frag)
		}
	}
}
func TestRejectHostnameAndDuplicate(t *testing.T) {
	s := sample()
	s.Nodes[0].Server = "proxy.example.com"
	if _, e := makeConfig(s, "s"); e == nil {
		t.Fatal("hostname should not be accepted")
	}
	s = sample()
	s.Nodes[1].ID = "jp"
	if e := validateState(s); e == nil {
		t.Fatal("duplicate ID")
	}
}
func TestBadClientPrefix(t *testing.T) {
	s := sample()
	s.SSHClients = []string{"bad"}
	if e := validateState(s); e == nil {
		t.Fatal("should reject CIDR")
	}
}
func TestBadNode(t *testing.T) {
	n := Node{ID: "bad!", Protocol: "http", Server: "1.2.3.4", Port: 80}
	if validNode(n) == nil {
		t.Fatal("invalid node ID")
	}
	n.ID = "ok"
	n.Protocol = "socks5"
	n.Username = "a"
	if validNode(n) == nil {
		t.Fatal("partial socks auth")
	}
}
func TestPrefParsing(t *testing.T) {
	if !existsPref("0:\tfrom all lookup local\n100:\tfrom all ipproto tcp sport 2222 lookup main\n", 100) {
		t.Fatal("not found")
	}
	if existsPref("1000:\tfrom all lookup main\n", 100) {
		t.Fatal("prefix false positive")
	}
}
func TestIPv4Validation(t *testing.T) {
	p, e := netip.ParseAddr("198.51.100.1")
	if e != nil || !p.Is4() {
		t.Fatal("bad IPv4")
	}
}

func TestDNSUsesProxyHTTPSWithoutBootstrap(t *testing.T) {
	b, err := makeConfig(sample(), "secret")
	if err != nil {
		t.Fatal(err)
	}
	var c struct {
		DNS struct {
			Servers []struct {
				Type   string `json:"type"`
				Server string `json:"server"`
				Port   int    `json:"server_port"`
				Detour string `json:"detour"`
			} `json:"servers"`
		} `json:"dns"`
	}
	if err = json.Unmarshal(b, &c); err != nil {
		t.Fatal(err)
	}
	d := c.DNS.Servers[0]
	if d.Type != "https" || d.Port != 443 || d.Detour != "exit" {
		t.Fatalf("HTTP CONNECT-compatible DoH required, got %+v", d)
	}
	if _, err = netip.ParseAddr(d.Server); err != nil {
		t.Fatal("DoH must have numeric bootstrap address")
	}
}

// External OS commands are injected; state/config persistence uses real temporary files.
func isolated(t *testing.T) {
	t.Helper()
	oldBase := base
	oldPaths := []string{stateFile, configFile, secretFile, telegramFile, alarmFile, guardFile, lockFile, journalFile, progressFile, snapshotFile, recoveryFile, healthFile}
	oldRun, oldAPI, oldProbe, oldHost, oldPersist := run, api, probeNode, probeHost, persistState
	oldRecovery, oldNative := verifyRecovery, nativeProbe
	verifyRecovery = func() error { return nil }
	base = t.TempDir()
	stateFile = base + "/state.json"
	configFile = base + "/sing-box.json"
	secretFile = base + "/api-secret"
	telegramFile = base + "/telegram.json"
	alarmFile = base + "/rollback.json"
	guardFile = base + "/guard.json"
	lockFile = base + "/.lock"
	journalFile = base + "/transaction.json"
	progressFile = base + "/telegram-progress.json"
	snapshotFile = base + "/network-before.json"
	recoveryFile = base + "/recovery-check.json"
	healthFile = base + "/health.json"
	t.Cleanup(func() {
		base = oldBase
		stateFile = oldPaths[0]
		configFile = oldPaths[1]
		secretFile = oldPaths[2]
		telegramFile = oldPaths[3]
		alarmFile = oldPaths[4]
		guardFile = oldPaths[5]
		lockFile = oldPaths[6]
		journalFile = oldPaths[7]
		progressFile = oldPaths[8]
		snapshotFile = oldPaths[9]
		recoveryFile = oldPaths[10]
		healthFile = oldPaths[11]
		verifyRecovery = oldRecovery
		nativeProbe = oldNative
		run = oldRun
		api = oldAPI
		probeNode = oldProbe
		probeHost = oldHost
		persistState = oldPersist
	})
}
func TestCleanupFailureRetainsRecoveryRecord(t *testing.T) {
	isolated(t)
	g := Guard{Rules: []GuardRule{{Family: "-4", Pref: 100, Port: 2222}}}
	if e := writeJSON(guardFile, g); e != nil {
		t.Fatal(e)
	}
	run = func(name string, args ...string) (string, error) {
		if strings.Contains(strings.Join(args, " "), "rule del") {
			return "", errors.New("permission denied")
		}
		return "100: from all ipproto tcp sport 2222 lookup main\n", nil
	}
	if guardDown() == nil {
		t.Fatal("cleanup failure swallowed")
	}
	if _, e := os.Stat(guardFile); e != nil {
		t.Fatal("lost recovery record", e)
	}
	run = func(name string, args ...string) (string, error) { return "", nil }
	if e := guardDown(); e != nil {
		t.Fatal(e)
	}
	if e := guardDown(); e != nil {
		t.Fatal("not idempotent", e)
	}
}
func TestCleanupNeverDeletesDifferentPort(t *testing.T) {
	isolated(t)
	writeJSON(guardFile, Guard{Rules: []GuardRule{{Family: "-4", Pref: 100, Port: 2222}}})
	deleted := false
	run = func(name string, args ...string) (string, error) {
		if strings.Contains(strings.Join(args, " "), " del ") {
			deleted = true
		}
		return "100: from all ipproto tcp sport 22220 lookup main\n", nil
	}
	if guardDown() == nil || deleted {
		t.Fatal("foreign rule not protected")
	}
}
func TestSwitchFailureRestoresRuntimeConfigState(t *testing.T) {
	for _, failure := range []string{"candidate", "api", "host", "state"} {
		t.Run(failure, func(t *testing.T) {
			isolated(t)
			s := sample()
			s.Active = true
			saveState(s)
			atomic(configFile, []byte("old config"))
			runtime := s.Selected
			api = func(method, path string, v interface{}) (map[string]interface{}, error) {
				if method == "PUT" {
					id := strings.TrimPrefix(v.(map[string]string)["name"], "n-")
					if failure == "api" && id == "hk" {
						return nil, errors.New("api down")
					}
					runtime = id
				}
				return map[string]interface{}{"now": "n-" + runtime}, nil
			}
			run = func(name string, args ...string) (string, error) {
				if name == "sing-box" && failure == "candidate" {
					return "", errors.New("bad config")
				}
				return "", nil
			}
			probeNode = func(Node) (string, error) { return "198.51.100.99", nil }
			probeHost = func(string) error {
				if failure == "host" {
					return errors.New("wrong egress")
				}
				return nil
			}
			persistState = func(st State) error {
				if failure == "state" && st.Selected == "hk" {
					return errors.New("disk full")
				}
				return saveState(st)
			}
			if switchNode("hk") == nil {
				t.Fatal("failure expected")
			}
			after, _ := getState()
			b, _ := os.ReadFile(configFile)
			if runtime != "jp" || after.Selected != "jp" || string(b) != "old config" {
				t.Fatalf("inconsistent rollback: runtime %s state %s config %q", runtime, after.Selected, b)
			}
		})
	}
}
func TestEnableStateWriteFailureStopsNetwork(t *testing.T) {
	isolated(t)
	s := sample()
	saveState(s)
	atomic(configFile, []byte("old config"))
	live := false
	api = func(method, path string, v interface{}) (map[string]interface{}, error) {
		if !live {
			return nil, errors.New("stopped")
		}
		return map[string]interface{}{"now": "n-jp"}, nil
	}
	run = func(name string, args ...string) (string, error) {
		joined := strings.Join(args, " ")
		if joined == "start lcg-go" {
			live = true
		}
		if joined == "stop lcg-go" {
			live = false
		}
		if name == "systemctl" && len(args) > 0 && args[0] == "show" {
			return "inactive\n", nil
		}
		return "", nil
	}
	probeNode = func(Node) (string, error) { return "198.51.100.99", nil }
	probeHost = func(string) error { return nil }
	persistState = func(st State) error {
		if st.Active {
			return errors.New("disk full")
		}
		return saveState(st)
	}
	if enable() == nil || live {
		t.Fatal("failed persistence left network running")
	}
	b, _ := os.ReadFile(configFile)
	if string(b) != "old config" {
		t.Fatal("old config not restored")
	}
}
func TestAlarmUsesMonotonicTimeAndBootID(t *testing.T) {
	if expired(Alarm{BootID: bootID(), UptimeDeadline: uptime() + 20, Deadline: 1}) {
		t.Fatal("clock change expired live alarm")
	}
	if !expired(Alarm{BootID: "previous-boot", UptimeDeadline: uptime() + 20}) {
		t.Fatal("alarm from previous boot should expire")
	}
	if !expired(Alarm{BootID: bootID(), UptimeDeadline: uptime() - 1}) {
		t.Fatal("expired alarm ignored")
	}
}
func TestIPv6GuardKeepsNDWithoutBroadPrivateException(t *testing.T) {
	s := guardNFT(sample(), "owner")
	for _, protocol := range []string{"nd-neighbor-solicit", "nd-neighbor-advert", "packet-too-big", "udp sport 546 udp dport 547"} {
		if !strings.Contains(s, protocol) {
			t.Fatal("missing control protocol", protocol)
		}
	}
	if strings.Contains(s, "ip6 daddr fc00::/7 accept") || strings.Contains(s, "ip6 daddr fe80::/10 accept") {
		t.Fatal("overly broad IPv6 exception")
	}
	if !strings.Contains(s, "meta nfproto ipv6 drop") {
		t.Fatal("IPv6 leak guard missing")
	}
}

type transportFunc func(*http.Request) (*http.Response, error)

func (f transportFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }
func TestTelegramErrorsNeverExposeToken(t *testing.T) {
	old := telegramClient
	defer func() { telegramClient = old }()
	tok := "123456:private_token_value"
	telegramClient = &http.Client{Transport: transportFunc(func(r *http.Request) (*http.Response, error) {
		return nil, errors.New("connection to " + r.URL.String() + " failed")
	})}
	_, e := tgRequest(Telegram{Token: tok}, "getUpdates", nil)
	if e == nil || strings.Contains(e.Error(), tok) {
		t.Fatalf("token in error: %v", e)
	}
}

func TestTelegramClaimIsPersistentAndBotScoped(t *testing.T) {
	isolated(t)
	cfg := Telegram{Token: "123:secret", UserID: 1}
	ok, e := claimUpdate(cfg, 40)
	if e != nil || !ok {
		t.Fatal(ok, e)
	}
	ok, e = claimUpdate(cfg, 40)
	if e != nil || ok {
		t.Fatal("duplicate would execute", ok, e)
	}
	offset, e := telegramOffset(cfg)
	if e != nil || offset != 41 {
		t.Fatal("offset lost after restart", offset, e)
	}
	other := Telegram{Token: "456:other", UserID: 1}
	offset, e = telegramOffset(other)
	if e != nil || offset != 0 {
		t.Fatal("new bot inherited old progress")
	}
	b, _ := os.ReadFile(progressFile)
	if strings.Contains(string(b), cfg.Token) {
		t.Fatal("progress leaks token")
	}
}
func TestSwitchSuccessKeepsAllThreeSelections(t *testing.T) {
	isolated(t)
	saveState(sample())
	atomic(configFile, []byte("old"))
	runtime := "jp"
	api = func(method, path string, v interface{}) (map[string]interface{}, error) {
		if method == "PUT" {
			runtime = strings.TrimPrefix(v.(map[string]string)["name"], "n-")
		}
		return map[string]interface{}{"now": "n-" + runtime}, nil
	}
	run = func(string, ...string) (string, error) { return "", nil }
	probeNode = func(Node) (string, error) { return "198.51.100.9", nil }
	probeHost = func(string) error { return nil }
	if e := switchNode("hk"); e != nil {
		t.Fatal(e)
	}
	s, _ := getState()
	b, _ := os.ReadFile(configFile)
	if runtime != "hk" || s.Selected != "hk" || !strings.Contains(string(b), `"default": "n-hk"`) {
		t.Fatal("runtime/state/config differ")
	}
	for _, f := range []string{alarmFile, journalFile} {
		if _, e := os.Stat(f); !os.IsNotExist(e) {
			t.Fatal("committed transaction left pending recovery", f)
		}
	}
}
func TestWatchdogRetriesFailedCleanupAndRestoresFiles(t *testing.T) {
	isolated(t)
	old := sample()
	saveState(old)
	atomic(configFile, []byte("changed"))
	tx := Transaction{OldState: old, OldConfig: []byte("original"), HadConfig: true}
	writeJSON(journalFile, tx)
	writeJSON(alarmFile, Alarm{Deadline: 1})
	writeJSON(guardFile, Guard{Rules: []GuardRule{{Family: "-4", Pref: 100, Port: 2222}}})
	left := true
	run = func(name string, args ...string) (string, error) {
		if name == "systemctl" && args[0] == "show" {
			return "inactive", nil
		}
		if name == "ip" {
			if left {
				return "100: from all ipproto tcp sport 2222 lookup main", nil
			}
			return "", nil
		}
		return "", nil
	}
	if rollbackCheck() == nil {
		t.Fatal("cleanup failure must be reported")
	}
	if _, e := os.Stat(alarmFile); e != nil {
		t.Fatal("alarm removed before cleanup succeeded")
	}
	left = false
	if e := rollbackCheck(); e != nil {
		t.Fatal(e)
	}
	b, _ := os.ReadFile(configFile)
	if string(b) != "original" {
		t.Fatal("old config not restored")
	}
	if e := rollbackCheck(); e != nil {
		t.Fatal("rollback not idempotent")
	}
}
func TestNativeRouteDriftIsRejected(t *testing.T) {
	isolated(t)
	writeJSON(snapshotFile, NetworkSnapshot{BootID: bootID(), Probes: []RouteProbe{{Peer: "192.0.2.8", Port: 2222, Path: RoutePath{Dev: "eth0", Gateway: "192.0.2.1"}}}})
	run = func(string, ...string) (string, error) { return `[{"dev":"lcg-tun","gateway":"172.19.77.1"}]`, nil }
	if verifyRoutes() == nil {
		t.Fatal("management path diverted to TUN")
	}
}
func TestConfirmedJournalDoesNotDisableProxy(t *testing.T) {
	isolated(t)
	writeJSON(alarmFile, Alarm{Deadline: 1})
	writeJSON(journalFile, Transaction{Committed: true})
	run = func(string, ...string) (string, error) {
		t.Fatal("committed transaction must not stop services")
		return "", nil
	}
	if e := rollbackCheck(); e != nil {
		t.Fatal(e)
	}
}
func TestRealSingBoxConfig(t *testing.T) {
	binary := os.Getenv("LCG_TEST_SING_BOX")
	if binary == "" {
		if os.Getenv("LCG_REQUIRE_CORE") == "1" || os.Getenv("LCG_REQUIRE_INTEGRATION") == "1" {
			t.Fatal("LCG_TEST_SING_BOX is mandatory in integration CI")
		}
		t.Skip("set LCG_TEST_SING_BOX for actual core check")
	}
	for _, id := range []string{"jp", "hk"} {
		s := sample()
		s.Selected = id
		b, e := makeConfig(s, "integration-secret")
		if e != nil {
			t.Fatal(e)
		}
		file := t.TempDir() + "/config.json"
		os.WriteFile(file, b, 0600)
		out, e := exec.Command(binary, "check", "-c", file).CombinedOutput()
		if e != nil {
			t.Fatalf("%s: %v %s", id, e, out)
		}
	}
}

func TestOpenRCDisableAlreadyDisabled(t *testing.T) {
	isolated(t)
	old := isAlpine
	isAlpine = func() bool { return true }
	defer func() { isAlpine = old }()
	run = func(name string, args ...string) (string, error) {
		if name == "rc-update" && args[0] == "show" {
			return "", nil
		}
		return "", errors.New("service not in runlevel")
	}
	if e := boot("disable"); e != nil {
		t.Fatal("disable should be idempotent", e)
	}
}
func TestMarkedSSHRouteDriftIsRejected(t *testing.T) {
	isolated(t)
	writeJSON(snapshotFile, NetworkSnapshot{BootID: bootID(), Probes: []RouteProbe{{Peer: "192.0.2.8", Port: 2222, Path: RoutePath{Dev: "eth1"}}}})
	run = func(name string, args ...string) (string, error) {
		if strings.Contains(strings.Join(args, " "), "mark ") {
			return `[{"dev":"eth0"}]`, nil
		}
		return `[{"dev":"eth1"}]`, nil
	}
	if verifyRoutes() == nil {
		t.Fatal("actual marked SSH chooses a different uplink, but check passed")
	}
}
func TestCommittedJournalCleanedWithoutAlarm(t *testing.T) {
	isolated(t)
	writeJSON(journalFile, Transaction{Committed: true})
	if e := rollbackCheck(); e != nil {
		t.Fatal(e)
	}
	if _, e := os.Stat(journalFile); !os.IsNotExist(e) {
		t.Fatal("committed journal never cleaned without alarm")
	}
}
func TestTokenInputFailsClosedWithoutTTY(t *testing.T) {
	original := os.Stdin
	f, e := os.CreateTemp(t.TempDir(), "stdin")
	if e != nil {
		t.Fatal(e)
	}
	defer f.Close()
	os.Stdin = f
	defer func() { os.Stdin = original }()
	value, e := secretPrompt(bufio.NewReader(strings.NewReader("token-that-must-not-be-read\n")), "")
	if e == nil || value != "" {
		t.Fatal("token accepted with no echo suppression")
	}
}
func TestCommittedSwitchCleanupErrorNeverRollsBack(t *testing.T) {
	isolated(t)
	saveState(sample())
	atomic(configFile, []byte("old"))
	runtime := "jp"
	api = func(method, path string, v interface{}) (map[string]interface{}, error) {
		if method == "PUT" {
			runtime = strings.TrimPrefix(v.(map[string]string)["name"], "n-")
		}
		return map[string]interface{}{"now": "n-" + runtime}, nil
	}
	run = func(string, ...string) (string, error) { return "", nil }
	probeNode = func(Node) (string, error) { return "198.51.100.9", nil }
	probeHost = func(string) error { return nil }
	persistState = func(s State) error {
		e := saveState(s)
		if s.Selected == "hk" {
			os.Remove(alarmFile)
			os.Mkdir(alarmFile, 0700)
			os.WriteFile(alarmFile+"/obstruction", []byte("x"), 0600)
		}
		return e
	}
	if switchNode("hk") == nil {
		t.Fatal("cleanup error should be visible")
	}
	s, _ := getState()
	if runtime != "hk" || s.Selected != "hk" {
		t.Fatal("committed operation was rolled back after cleanup error")
	}
	var tx Transaction
	if e := readJSON(journalFile, &tx); e != nil || !tx.Committed {
		t.Fatal("missing committed recovery marker", e)
	}
}

func TestMLDAndDHCPv6UnicastMaintenance(t *testing.T) {
	config := guardNFT(sample(), "owner")
	if !strings.Contains(config, "ip6 hoplimit 1 icmpv6 type { 130, 131, 132, 143 }") {
		t.Fatal("MLD multicast membership maintenance blocked")
	}
	if !strings.Contains(config, "meta nfproto ipv6 udp sport 546 udp dport 547 accept") {
		t.Fatal("DHCPv6 unicast renew blocked")
	}
}
func TestTelegramClientIgnoresEnvironmentProxy(t *testing.T) {
	transport, ok := telegramClient.Transport.(*http.Transport)
	if !ok || transport.Proxy != nil {
		t.Fatal("control client may be routed through environment HTTP proxy")
	}
}
func TestMarkedControlResolverAvoidsSystemStub(t *testing.T) {
	// Invalid caller-supplied resolver must be ignored; numeric upstream dialing does not resolve it.
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	c, e := nativeDialer().Resolver.Dial(ctx, "udp", "bad-system-stub.invalid:53")
	if e != nil {
		if strings.Contains(e.Error(), "bad-system-stub") {
			t.Fatal("control resolver depended on the local stub", e)
		}
		if os.Getenv("LCG_REQUIRE_INTEGRATION") == "1" {
			t.Fatal("SO_MARK required in VM integration", e)
		}
		t.Skip("socket marking unavailable in this container", e)
	}
	defer c.Close()
	if c.RemoteAddr().String() != "1.1.1.1:53" {
		t.Fatal("unexpected control resolver", c.RemoteAddr())
	}
}

func TestOfflineMutationStateFailurePreservesOldFiles(t *testing.T) {
	for _, op := range []string{"add", "remove", "protect", "remove-last"} {
		t.Run(op, func(t *testing.T) {
			isolated(t)
			old := sample()
			if op == "remove-last" {
				old.Nodes = old.Nodes[:1]
			}
			saveState(old)
			atomic(configFile, []byte("original-config"))
			api = func(string, string, interface{}) (map[string]interface{}, error) { return nil, errors.New("stopped") }
			run = offlineCommands
			probeNode = func(Node) (string, error) { return "198.51.100.9", nil }
			persistState = func(s State) error {
				if s.Selected != old.Selected || len(s.Nodes) != len(old.Nodes) || s.SSHPorts[0] != old.SSHPorts[0] {
					return errors.New("simulated disk full")
				}
				return saveState(s)
			}
			var e error
			switch op {
			case "add":
				e = addNode(Node{ID: "new", Protocol: "http", Server: "192.0.2.1", Port: 3128})
			case "remove":
				e = removeNode("hk")
			case "protect":
				e = protect(3333, "192.0.2.8")
			case "remove-last":
				e = removeNode("jp")
			}
			if e == nil {
				t.Fatal("I/O failure not reported")
			}
			after, _ := getState()
			b, _ := os.ReadFile(configFile)
			if after.Selected != old.Selected || len(after.Nodes) != len(old.Nodes) || string(b) != "original-config" {
				t.Fatal("cross-file rollback missing", op, "config length", len(b))
			}
		})
	}
}
func TestConfirmWithoutPendingTaskMustValidatePersistence(t *testing.T) {
	isolated(t)
	s := sample()
	s.Active = false
	saveState(s)
	api = func(string, string, interface{}) (map[string]interface{}, error) {
		return map[string]interface{}{"now": "n-jp"}, nil
	}
	run = func(string, ...string) (string, error) { return "disabled", nil }
	if confirmEnable() == nil {
		t.Fatal("false confirmation with inactive state and disabled autostart")
	}
}

// Network and service calls are isolated; journal, config and state writes are real.
func confirmationFixture(t *testing.T) (*string, *bool) {
	t.Helper()
	isolated(t)
	oldAlpine := isAlpine
	isAlpine = func() bool { return false }
	t.Cleanup(func() { isAlpine = oldAlpine })
	s := sample()
	s.Active, s.LastExitIP = true, "198.51.100.99"
	if e := saveState(s); e != nil {
		t.Fatal(e)
	}
	runtime, enabled := "jp", true
	api = func(method, path string, v interface{}) (map[string]interface{}, error) {
		if method == "PUT" {
			runtime = strings.TrimPrefix(v.(map[string]string)["name"], "n-")
		}
		return map[string]interface{}{"now": "n-" + runtime}, nil
	}
	run = func(name string, args ...string) (string, error) {
		if name == "systemctl" {
			switch args[0] {
			case "is-enabled":
				if enabled {
					return "enabled", nil
				}
				return "disabled", nil
			case "enable":
				enabled = true
			case "disable":
				enabled = false
			}
		}
		if name == "ip" {
			return `[{"dev":"eth0","gateway":"192.0.2.1"}]`, nil
		}
		return "", nil
	}
	probeNode = func(Node) (string, error) { return s.LastExitIP, nil }
	probeHost = func(expected string) error {
		if expected != s.LastExitIP {
			return errors.New("unexpected egress expectation")
		}
		return nil
	}
	b, e := candidateConfig(s)
	if e != nil {
		t.Fatal(e)
	}
	if e = atomic(configFile, b); e != nil {
		t.Fatal(e)
	}
	if e = writeJSON(snapshotFile, NetworkSnapshot{BootID: bootID(), Probes: []RouteProbe{{Peer: "192.0.2.7", Port: 2222, Path: RoutePath{Dev: "eth0", Gateway: "192.0.2.1"}}}}); e != nil {
		t.Fatal(e)
	}
	return &runtime, &enabled
}

func pendingActivation(t *testing.T, kind string, ready bool) {
	t.Helper()
	s, e := getState()
	if e != nil {
		t.Fatal(e)
	}
	b, e := os.ReadFile(configFile)
	if e != nil {
		t.Fatal(e)
	}
	if e = writeJSON(journalFile, map[string]interface{}{"kind": kind, "ready": ready, "boot_enabled": true, "old_state": s, "old_config": b, "had_config": true}); e != nil {
		t.Fatal(e)
	}
	if e = arm(); e != nil {
		t.Fatal(e)
	}
}

func requirePendingRecords(t *testing.T) {
	t.Helper()
	for _, path := range []string{alarmFile, journalFile} {
		if _, e := os.Stat(path); e != nil {
			t.Fatal("recovery record erased", path, e)
		}
	}
}

func TestConfirmRejectsInterruptedSwitch(t *testing.T) {
	for _, checkpoint := range []string{"api", "config", "state"} {
		t.Run(checkpoint, func(t *testing.T) {
			runtime, enabled := confirmationFixture(t)
			if checkpoint == "api" {
				original := api
				api = func(method, path string, v interface{}) (map[string]interface{}, error) {
					result, e := original(method, path, v)
					if method == "PUT" {
						panic("process terminated after API write")
					}
					return result, e
				}
			} else {
				persistState = func(s State) error {
					if checkpoint == "state" {
						if e := saveState(s); e != nil {
							return e
						}
					}
					panic("process terminated at state write")
				}
			}
			func() {
				defer func() {
					if recover() == nil {
						t.Fatal("checkpoint not reached")
					}
				}()
				_ = switchNode("hk")
			}()
			if *runtime != "hk" {
				t.Fatal("API checkpoint not reached")
			}
			if e := confirmEnable(); e == nil {
				t.Fatal("unfinished switch accepted by confirm")
			}
			if !*enabled {
				t.Fatal("confirmation changed startup policy")
			}
			requirePendingRecords(t)
		})
	}
}

func TestConfirmRejectsUnsupportedOrUnreadyTransactions(t *testing.T) {
	for _, kind := range []string{"", "switch", "offline", "unknown", "enable", "upgrade"} {
		t.Run(kind, func(t *testing.T) {
			confirmationFixture(t)
			pendingActivation(t, kind, false)
			if confirmEnable() == nil {
				t.Fatal("unsafe transaction accepted", kind)
			}
			requirePendingRecords(t)
		})
	}
}

func TestPendingConfirmRevalidatesRuntime(t *testing.T) {
	for _, drift := range []string{"selector", "config", "inactive", "host", "routes", "missing-ip"} {
		t.Run(drift, func(t *testing.T) {
			runtime, _ := confirmationFixture(t)
			pendingActivation(t, "enable", true)
			s, _ := getState()
			switch drift {
			case "selector":
				*runtime = "hk"
			case "config":
				if e := atomic(configFile, []byte(`{}`)); e != nil {
					t.Fatal(e)
				}
			case "inactive":
				s.Active = false
				if e := saveState(s); e != nil {
					t.Fatal(e)
				}
			case "missing-ip":
				s.LastExitIP = ""
				if e := saveState(s); e != nil {
					t.Fatal(e)
				}
			case "host":
				probeHost = func(string) error { return errors.New("host egress changed") }
			case "routes":
				run = func(string, ...string) (string, error) { return `[{"dev":"lcg-tun"}]`, nil }
			}
			if confirmEnable() == nil {
				t.Fatal("confirmation ignored drift", drift)
			}
			requirePendingRecords(t)
		})
	}
}

func TestAlreadyConfirmedRevalidatesRuntime(t *testing.T) {
	for _, drift := range []string{"host", "routes", "missing-ip"} {
		t.Run(drift, func(t *testing.T) {
			confirmationFixture(t)
			switch drift {
			case "host":
				probeHost = func(string) error { return errors.New("host egress changed") }
			case "routes":
				run = func(name string, args ...string) (string, error) {
					if name == "systemctl" {
						return "enabled", nil
					}
					return `[{"dev":"lcg-tun"}]`, nil
				}
			case "missing-ip":
				s, _ := getState()
				s.LastExitIP = ""
				if e := saveState(s); e != nil {
					t.Fatal(e)
				}
			}
			if confirmEnable() == nil {
				t.Fatal("idempotent confirm ignored drift", drift)
			}
		})
	}
}

func TestUpgradeConfirmPreservesBootPolicy(t *testing.T) {
	for _, alpine := range []bool{false, true} {
		for _, initiallyEnabled := range []bool{false, true} {
			t.Run(fmt.Sprintf("alpine=%v/enabled=%v", alpine, initiallyEnabled), func(t *testing.T) {
				_, enabled := confirmationFixture(t)
				*enabled = initiallyEnabled
				isAlpine = func() bool { return alpine }
				live := false
				original := run
				run = func(name string, args ...string) (string, error) {
					if name == "rc-update" {
						switch args[0] {
						case "show":
							if *enabled {
								return "lcg-go | default", nil
							}
							return "", nil
						case "add":
							*enabled = true
						case "del":
							*enabled = false
						}
						return "", nil
					}
					if strings.Join(args, " ") == "start lcg-go" || strings.Join(args, " ") == "lcg-go start" {
						live = true
					}
					return original(name, args...)
				}
				api = func(string, string, interface{}) (map[string]interface{}, error) {
					if !live {
						return nil, errors.New("stopped")
					}
					return map[string]interface{}{"now": "n-jp"}, nil
				}
				args := os.Args
				t.Cleanup(func() { os.Args = args })
				flag := "no"
				if initiallyEnabled {
					flag = "yes"
				}
				os.Args = []string{"lcg", "upgrade-enable", flag}
				if e := mainRun(); e != nil {
					t.Fatal("upgrade activation failed", e)
				}
				var tx map[string]interface{}
				if e := readJSON(journalFile, &tx); e != nil {
					t.Fatal(e)
				}
				if tx["kind"] != "upgrade" || tx["ready"] != true || tx["boot_enabled"] != initiallyEnabled {
					t.Fatal("upgrade policy not journaled", tx["kind"], tx["ready"], tx["boot_enabled"])
				}
				os.Args = []string{"lcg", "confirm"}
				if e := mainRun(); e != nil {
					t.Fatal(e)
				}
				if *enabled != initiallyEnabled {
					t.Fatal("upgrade confirm changed startup flag")
				}
				if e := mainRun(); e != nil {
					t.Fatal("repeat confirmation failed", e)
				}
				var saved map[string]interface{}
				if e := readJSON(stateFile, &saved); e != nil || saved["active_boot_id"] != bootID() {
					t.Fatal("activation boot identity missing", e)
				}
				s, e := getState()
				if e != nil || !s.Active {
					t.Fatal("active state lost", e)
				}
				for _, path := range []string{journalFile, alarmFile} {
					if _, e = os.Stat(path); !os.IsNotExist(e) {
						t.Fatal("pending record", path, e)
					}
				}
			})
		}
	}
}

func TestTelegramConfirmCannotCommitActivation(t *testing.T) {
	confirmationFixture(t)
	pendingActivation(t, "enable", true)
	if e := writeJSON(telegramFile, Telegram{Token: "1:test", UserID: 1}); e != nil {
		t.Fatal(e)
	}
	oldClient := telegramClient
	t.Cleanup(func() { telegramClient = oldClient })
	answer := ""
	telegramClient = &http.Client{Transport: transportFunc(func(r *http.Request) (*http.Response, error) {
		if strings.HasSuffix(r.URL.Path, "/sendMessage") {
			var body struct {
				Text string `json:"text"`
			}
			if e := json.NewDecoder(r.Body).Decode(&body); e != nil {
				t.Fatal(e)
			}
			answer = body.Text
			panic("response captured")
		}
		body := `{"ok":true,"result":[{"update_id":1,"message":{"text":"/confirm","from":{"id":1},"chat":{"id":1,"type":"private"}}}]}`
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(body)), Header: make(http.Header)}, nil
	})}
	func() {
		defer func() {
			if recover() != "response captured" {
				t.Fatal("bot did not respond")
			}
		}()
		_ = botLoop()
	}()
	requirePendingRecords(t)
	if !strings.Contains(answer, "新SSH") || !strings.Contains(answer, "lcg confirm") {
		t.Fatal("missing fresh SSH instruction", answer)
	}
}

func TestConfirmRejectsInterruptedEnableBeforeReady(t *testing.T) {
	for _, checkpoint := range []string{"service", "before-state", "after-state"} {
		t.Run(checkpoint, func(t *testing.T) {
			confirmationFixture(t)
			s, _ := getState()
			s.Active = false
			if e := saveState(s); e != nil {
				t.Fatal(e)
			}
			live := false
			api = func(string, string, interface{}) (map[string]interface{}, error) {
				if !live {
					return nil, errors.New("stopped")
				}
				return map[string]interface{}{"now": "n-jp"}, nil
			}
			original := run
			run = func(name string, args ...string) (string, error) {
				if name == "systemctl" && strings.Join(args, " ") == "start lcg-go" {
					live = true
					if checkpoint == "service" {
						panic("process terminated after start")
					}
				}
				return original(name, args...)
			}
			if checkpoint != "service" {
				persistState = func(s State) error {
					if checkpoint == "after-state" {
						if e := saveState(s); e != nil {
							return e
						}
					}
					panic("process terminated before ready marker")
				}
			}
			func() {
				defer func() {
					if recover() == nil {
						t.Fatal("checkpoint not reached")
					}
				}()
				_ = enable()
			}()
			if !live {
				t.Fatal("activation checkpoint not reached")
			}
			if confirmEnable() == nil {
				t.Fatal("incomplete activation accepted")
			}
			requirePendingRecords(t)
		})
	}
}

func TestConfirmStartupFailureRestoresPreviousPolicy(t *testing.T) {
	_, enabled := confirmationFixture(t)
	*enabled = false
	pendingActivation(t, "enable", true)
	original := run
	run = func(name string, args ...string) (string, error) {
		if name == "systemctl" && args[0] == "enable" {
			*enabled = true
			return "", errors.New("enable changed flag but failed")
		}
		return original(name, args...)
	}
	if confirmEnable() == nil {
		t.Fatal("startup failure swallowed")
	}
	if *enabled {
		t.Fatal("previous startup flag not restored")
	}
	requirePendingRecords(t)
}

func TestConfirmCannotCommitAfterSlowStartupOperation(t *testing.T) {
	_, enabled := confirmationFixture(t)
	*enabled = false
	pendingActivation(t, "enable", true)
	// Wall-clock fallback allows a deterministic one-second deadline without changing uptime.
	if e := writeJSON(alarmFile, Alarm{Deadline: time.Now().Unix() + 1}); e != nil {
		t.Fatal(e)
	}
	original := run
	run = func(name string, args ...string) (string, error) {
		if name == "systemctl" && args[0] == "enable" {
			time.Sleep(1100 * time.Millisecond)
		}
		return original(name, args...)
	}
	if confirmEnable() == nil {
		t.Fatal("confirmation committed after deadline")
	}
	if *enabled {
		t.Fatal("expired confirmation changed startup policy")
	}
	requirePendingRecords(t)
}

func TestCommitWriteErrorAfterReplacementPreservesBootPolicy(t *testing.T) {
	_, enabled := confirmationFixture(t)
	*enabled = false
	pendingActivation(t, "enable", true)
	original := persistJournal
	t.Cleanup(func() { persistJournal = original })
	persistJournal = func(tx Transaction) error {
		if e := writeJSON(journalFile, tx); e != nil {
			return e
		}
		return errors.New("directory fsync failed after successful journal rename")
	}
	if confirmEnable() == nil {
		t.Fatal("durability error swallowed")
	}
	if !*enabled {
		t.Fatal("published commit reverted startup policy")
	}
	var tx Transaction
	if e := readJSON(journalFile, &tx); e != nil || !tx.Committed {
		t.Fatal("committed marker absent", e)
	}
	requirePendingRecords(t)
	if e := rollbackCheck(); e != nil {
		t.Fatal("committed cleanup failed", e)
	}
	if !*enabled {
		t.Fatal("watchdog reverted published commit")
	}
	if e := confirmEnable(); e != nil {
		t.Fatal("state and startup inconsistent after cleanup", e)
	}
}

func TestCommitWriteErrorBeforeReplacementRestoresBootPolicy(t *testing.T) {
	_, enabled := confirmationFixture(t)
	*enabled = false
	pendingActivation(t, "enable", true)
	original := persistJournal
	t.Cleanup(func() { persistJournal = original })
	persistJournal = func(Transaction) error { return errors.New("journal write failed before rename") }
	if confirmEnable() == nil {
		t.Fatal("commit error swallowed")
	}
	if *enabled {
		t.Fatal("unpublished commit changed startup policy")
	}
	var tx Transaction
	if e := readJSON(journalFile, &tx); e != nil || tx.Committed {
		t.Fatal("uncommitted marker lost", e)
	}
	requirePendingRecords(t)
}
func TestCLIRejectsPasswordArgumentsBeforeAnyAction(t *testing.T) {
	isolated(t)
	args := os.Args
	defer func() { os.Args = args }()
	os.Args = []string{"lcg", "add", "x", "http", "192.0.2.1", "3128", "user", "credential-in-argv"}
	called := false
	probeNode = func(Node) (string, error) { called = true; return "", errors.New("should not reach probe") }
	api = func(string, string, interface{}) (map[string]interface{}, error) { return nil, errors.New("stopped") }
	e := mainRun()
	if e == nil || called || strings.Contains(e.Error(), "credential-in-argv") {
		t.Fatal("CLI credential mode not rejected before mutation", e, called)
	}
}

func TestLastNodeDeleteFailureRetainsOldState(t *testing.T) {
	isolated(t)
	s := sample()
	s.Nodes = s.Nodes[:1]
	saveState(s)
	atomic(configFile, []byte("old"))
	api = func(string, string, interface{}) (map[string]interface{}, error) { return nil, errors.New("stopped") }
	run = offlineCommands
	old := deleteConfig
	defer func() { deleteConfig = old }()
	deleteConfig = func(string) error { return errors.New("read-only filesystem") }
	if removeNode("jp") == nil {
		t.Fatal("ignored delete failure")
	}
	after, _ := getState()
	if len(after.Nodes) != 1 {
		t.Fatal("state changed despite delete failure")
	}
}

func TestRecoveryFailureKeepsAlarmAndRetries(t *testing.T) {
	isolated(t)
	saveState(sample())
	writeJSON(alarmFile, Alarm{Deadline: 1})
	run = func(name string, args ...string) (string, error) {
		if name == "systemctl" && args[0] == "show" {
			return "inactive", nil
		}
		return "", nil
	}
	old := verifyRecovery
	defer func() { verifyRecovery = old }()
	attempts := 0
	verifyRecovery = func() error {
		attempts++
		if attempts <= 3 {
			return errors.New("TUN residue")
		}
		return nil
	}
	for i := 0; i < 3; i++ {
		if rollbackCheck() == nil {
			t.Fatal("recovery failure swallowed")
		}
		if _, e := os.Stat(alarmFile); e != nil {
			t.Fatal("alarm erased", e)
		}
	}
	if e := rollbackCheck(); e != nil {
		t.Fatal(e)
	}
	if attempts != 4 {
		t.Fatal("retry stopped", attempts)
	}
}

func TestRecoveryDetectsResidueAndPreservesForeignChanges(t *testing.T) {
	for _, residue := range []bool{false, true} {
		t.Run(fmt.Sprint(residue), func(t *testing.T) {
			isolated(t)
			writeJSON(snapshotFile, NetworkSnapshot{BootID: bootID(), Raw: []string{"0: from all lookup local\n", "default dev eth0\n", "", "", ""}, NativeIP: "198.51.100.8"})
			old := nativeProbe
			defer func() { nativeProbe = old }()
			nativeProbe = func() (string, error) { return "198.51.100.8", nil }
			run = func(name string, args ...string) (string, error) {
				if name == "ip" && strings.Join(args, " ") == "-j link show" {
					if residue {
						return `[{"ifname":"lcg-tun"}]`, nil
					}
					return `[{"ifname":"eth0"}]`, nil
				}
				if name == "ip" && strings.Contains(strings.Join(args, " "), "rule show") {
					return "0: from all lookup local\n600: from all lookup 77\n", nil
				}
				return "", nil
			}
			e := verifyRecoveredNetwork()
			if residue && e == nil {
				t.Fatal("TUN residue accepted")
			}
			if !residue && e != nil {
				t.Fatal("foreign change rejected", e)
			}
			var report RecoveryReport
			if e := readJSON(recoveryFile, &report); e != nil || len(report.Differences) == 0 {
				t.Fatal("missing difference report", e)
			}
		})
	}
}

func TestHealthPolicyAlertAndExplicitNative(t *testing.T) {
	for _, policy := range []string{"alert", "native"} {
		t.Run(policy, func(t *testing.T) {
			isolated(t)
			s := sample()
			s.Active = true
			s.FailurePolicy = policy
			s.LastExitIP = "198.51.100.9"
			saveState(s)
			probeHost = func(string) error { return errors.New("proxy disconnected") }
			stops := 0
			run = func(name string, args ...string) (string, error) {
				if name == "systemctl" && args[0] == "stop" {
					stops++
				}
				if name == "systemctl" && args[0] == "show" {
					return "inactive", nil
				}
				return "", nil
			}
			old := verifyRecovery
			defer func() { verifyRecovery = old }()
			verifyRecovery = func() error { return nil }
			for i := 0; i < 3; i++ {
				var h HealthRecord
				readJSON(healthFile, &h)
				h.LastCheck = 0
				writeJSON(healthFile, h)
				if e := healthCheck(); e != nil {
					t.Fatal(e)
				}
			}
			var h HealthRecord
			readJSON(healthFile, &h)
			if h.Failures != 3 || !h.Alert {
				t.Fatal("missing continuous failure alert", h)
			}
			after, _ := getState()
			if policy == "alert" && (stops != 0 || !after.Active) {
				t.Fatal("default alert leaked into fallback")
			}
			if policy == "native" && (stops != 1 || after.Active) {
				t.Fatal("explicit fallback not performed")
			}
		})
	}
}

func TestOfflineCrashRecoveryDoesNotStopNetwork(t *testing.T) {
	isolated(t)
	s := sample()
	saveState(s)
	atomic(configFile, []byte("new"))
	writeJSON(journalFile, Transaction{Kind: "offline", OldState: s, OldConfig: []byte("old"), HadConfig: true})
	run = func(name string, args ...string) (string, error) {
		if name == "systemctl" && args[0] == "show" {
			return "inactive", nil
		}
		if name == "ip" && strings.Join(args, " ") == "-j link show" {
			return "[]", nil
		}
		command := strings.Join(args, " ")
		if name == "ip" && (command == "-N -4 rule show" || command == "-N -4 route show table all" || command == "-N -6 rule show" || command == "-N -6 route show table all") {
			return "", nil
		}
		if name == "nft" && command == "list ruleset" {
			return "", nil
		}
		t.Fatal("offline recovery mutated services/network", name, args)
		return "", nil
	}
	if e := rollbackCheck(); e != nil {
		t.Fatal(e)
	}
	b, _ := os.ReadFile(configFile)
	if string(b) != "old" {
		t.Fatal("old config not restored")
	}
}

func TestRecoveryWithoutSnapshotStillChecksNativeNetwork(t *testing.T) {
	isolated(t)
	old := nativeProbe
	defer func() { nativeProbe = old }()
	nativeProbe = func() (string, error) { return "", errors.New("native DNS unavailable") }
	run = func(name string, args ...string) (string, error) {
		if name == "ip" && strings.Join(args, " ") == "-j link show" {
			return "[]", nil
		}
		return "", nil
	}
	if verifyRecoveredNetwork() == nil {
		t.Fatal("recovery succeeded with unavailable native network and no snapshot")
	}
}

func TestAPIFailureDoesNotPermitOfflineMutationOnActiveState(t *testing.T) {
	isolated(t)
	s := sample()
	s.Active = true
	saveState(s)
	atomic(configFile, []byte("old"))
	api = func(string, string, interface{}) (map[string]interface{}, error) {
		return nil, errors.New("controller down")
	}
	run = func(string, ...string) (string, error) { return "", nil }
	if removeNode("hk") == nil {
		t.Fatal("API outage treated as proof of stopped proxy")
	}
	after, _ := getState()
	if len(after.Nodes) != 2 {
		t.Fatal("state altered while network active")
	}
}

func TestCommittedJournalDoesNotEraseNewRecoveryAlarm(t *testing.T) {
	isolated(t)
	s := sample()
	s.Active = true
	saveState(s)
	writeJSON(journalFile, Transaction{Committed: true, OldState: sample()})
	writeJSON(alarmFile, Alarm{Deadline: 1, Kind: "recovery"})
	run = func(name string, args ...string) (string, error) {
		if name == "systemctl" && args[0] == "show" {
			return "inactive", nil
		}
		return "", nil
	}
	verifyRecovery = func() error { return errors.New("native routes not restored") }
	if rollbackCheck() == nil {
		t.Fatal("committed cleanup hid failed recovery")
	}
	if _, e := os.Stat(alarmFile); e != nil {
		t.Fatal("new recovery alarm lost", e)
	}
	verifyRecovery = func() error { return nil }
	if e := rollbackCheck(); e != nil {
		t.Fatal(e)
	}
	after, _ := getState()
	if after.Active {
		t.Fatal("recovery did not save inactive state")
	}
}

func offlineCommands(name string, args ...string) (string, error) {
	if name == "systemctl" && args[0] == "show" {
		return "inactive", nil
	}
	if name == "ip" && strings.Join(args, " ") == "-j link show" {
		return "[]", nil
	}
	return "", nil
}

func TestOfflineMutationRequiresActualStoppedService(t *testing.T) {
	isolated(t)
	saveState(sample())
	atomic(configFile, []byte("old"))
	api = func(string, string, interface{}) (map[string]interface{}, error) {
		return nil, errors.New("API blocked")
	}
	run = func(name string, args ...string) (string, error) {
		if name == "systemctl" && args[0] == "show" {
			return "active", nil
		}
		return "[]", nil
	}
	if removeNode("hk") == nil {
		t.Fatal("persisted inactive flag overrode actual active service")
	}
	b, _ := os.ReadFile(configFile)
	if string(b) != "old" {
		t.Fatal("changed running configuration")
	}
}

func TestStartupRepairsMismatchAndRejectsUnfinishedOfflineJournal(t *testing.T) {
	isolated(t)
	s := sample()
	saveState(s)
	atomic(configFile, []byte("mismatched"))
	run = offlineCommands
	if e := startupConfig(s); e != nil {
		t.Fatal(e)
	}
	match, e := configMatches(s)
	if e != nil || !match {
		t.Fatal("startup did not reconcile configuration", e)
	}
	writeJSON(journalFile, Transaction{Kind: "offline", OldState: s})
	if startupConfig(s) == nil {
		t.Fatal("loaded unfinished offline transaction")
	}
}

func TestHealthSuccessClearsAlarmAndRecordsLastExit(t *testing.T) {
	isolated(t)
	s := sample()
	s.Active = true
	s.LastExitIP = "198.51.100.8"
	saveState(s)
	writeJSON(healthFile, HealthRecord{BootID: bootID(), Node: s.Selected, ExpectedIP: s.LastExitIP, Failures: 5, Alert: true, Error: "old failure"})
	probeHost = func(expected string) error {
		if expected != s.LastExitIP {
			t.Fatal("wrong expected exit")
		}
		return nil
	}
	if e := healthCheck(); e != nil {
		t.Fatal(e)
	}
	var h HealthRecord
	readJSON(healthFile, &h)
	if h.Failures != 0 || h.Alert || h.Error != "" || h.LastSuccessIP != s.LastExitIP || h.LastSuccess == 0 {
		t.Fatal("health success evidence not persisted", h)
	}
}

func TestRecoveryRejectsCoreRoutingResidue(t *testing.T) {
	for _, line := range []string{"9000: from all lookup 2022", "default dev eth0 table 2022"} {
		t.Run(line, func(t *testing.T) {
			isolated(t)
			nativeProbe = func() (string, error) { return "198.51.100.8", nil }
			run = func(name string, args ...string) (string, error) {
				if name == "ip" && strings.Join(args, " ") == "-j link show" {
					return "[]", nil
				}
				if name == "ip" && strings.Contains(strings.Join(args, " "), "show") {
					return line, nil
				}
				return "", nil
			}
			if verifyRecoveredNetwork() == nil {
				t.Fatal("accepted core routing residue")
			}
		})
	}
}

func inactiveRebootCommands(name string, args ...string) (string, error) {
	if name == "systemctl" && args[0] == "show" {
		return "inactive", nil
	}
	if name == "systemctl" && args[0] == "is-enabled" {
		return "disabled", nil
	}
	if name == "rc-service" && args[1] == "status" {
		return "stopped", errors.New("service stopped")
	}
	if name == "rc-update" && args[0] == "show" {
		return "", nil
	}
	if name == "ip" && strings.Join(args, " ") == "-j link show" {
		return "[]", nil
	}
	if name == "sing-box" || name == "ip" || name == "nft" {
		return "", nil
	}
	return "", fmt.Errorf("unexpected mutation: %s %v", name, args)
}

func staleInactiveBootFixture(t *testing.T, legacy bool) {
	t.Helper()
	confirmationFixture(t)
	s, _ := getState()
	disabled := false
	s.BootEnabled = &disabled
	// Raw JSON keeps this regression runnable on rc3, which has no active_boot_id field.
	b, e := json.Marshal(s)
	if e != nil {
		t.Fatal(e)
	}
	var raw map[string]interface{}
	if e = json.Unmarshal(b, &raw); e != nil {
		t.Fatal(e)
	}
	if !legacy {
		raw["active_boot_id"] = "previous-boot"
	}
	if e = writeJSON(stateFile, raw); e != nil {
		t.Fatal(e)
	}
	if e = writeJSON(snapshotFile, NetworkSnapshot{BootID: "previous-boot"}); e != nil {
		t.Fatal(e)
	}
	if e = writeJSON(healthFile, HealthRecord{BootID: "previous-boot", Node: s.Selected, ExpectedIP: s.LastExitIP, Failures: 3, Alert: true, Error: "stale alert"}); e != nil {
		t.Fatal(e)
	}
	api = func(string, string, interface{}) (map[string]interface{}, error) {
		return nil, errors.New("service stopped")
	}
	run = inactiveRebootCommands
	probeHost = func(string) error { return errors.New("proxy expected stopped after reboot") }
}

func TestDisabledUpgradeConfirmThenReboot(t *testing.T) {
	for _, alpine := range []bool{false, true} {
		for _, trigger := range []string{"watchdog", "offline-command"} {
			t.Run(fmt.Sprintf("alpine=%v/%s", alpine, trigger), func(t *testing.T) {
				_, enabled := confirmationFixture(t)
				*enabled = false
				isAlpine = func() bool { return alpine }
				live := false
				original := run
				run = func(name string, args ...string) (string, error) {
					if name == "rc-update" && args[0] == "show" {
						return "", nil
					}
					if strings.Join(args, " ") == "start lcg-go" || strings.Join(args, " ") == "lcg-go start" {
						live = true
					}
					return original(name, args...)
				}
				api = func(string, string, interface{}) (map[string]interface{}, error) {
					if !live {
						return nil, errors.New("stopped")
					}
					return map[string]interface{}{"now": "n-jp"}, nil
				}
				args := os.Args
				t.Cleanup(func() { os.Args = args })
				os.Args = []string{"lcg", "upgrade-enable", "no"}
				if e := mainRun(); e != nil {
					t.Fatal(e)
				}
				os.Args = []string{"lcg", "confirm"}
				if e := mainRun(); e != nil {
					t.Fatal(e)
				}
				s, e := getState()
				if e != nil || !s.Active || s.BootEnabled == nil || *s.BootEnabled {
					t.Fatal("pre-reboot state", e)
				}
				var raw map[string]interface{}
				if e = readJSON(stateFile, &raw); e != nil {
					t.Fatal(e)
				}
				raw["active_boot_id"] = "previous-boot"
				if e = writeJSON(stateFile, raw); e != nil {
					t.Fatal(e)
				}
				if e = writeJSON(snapshotFile, NetworkSnapshot{BootID: "previous-boot"}); e != nil {
					t.Fatal(e)
				}
				if e = writeJSON(healthFile, HealthRecord{BootID: "previous-boot", Failures: 3, Alert: true, Error: "old alert"}); e != nil {
					t.Fatal(e)
				}
				api = func(string, string, interface{}) (map[string]interface{}, error) {
					return nil, errors.New("stopped after reboot")
				}
				run = inactiveRebootCommands
				probeHost = func(string) error { t.Fatal("stopped boot must not run proxy health probes"); return nil }
				if trigger == "watchdog" {
					if e = healthCheck(); e != nil {
						t.Fatal(e)
					}
				} else {
					if e = protect(3333, "192.0.2.9"); e != nil {
						t.Fatal("first offline command refused", e)
					}
				}
				after, e := getState()
				if e != nil || after.Active || after.BootEnabled == nil || *after.BootEnabled || after.Selected != s.Selected || after.Nodes[0].Password != s.Nodes[0].Password {
					t.Fatal("post-reboot state not reconciled", e)
				}
				if e = protect(3333, "192.0.2.9"); e != nil {
					t.Fatal("offline editing remains blocked", e)
				}
				var h HealthRecord
				if e = readJSON(healthFile, &h); e != nil || h.Alert || h.Failures != 0 || h.Error != "" {
					t.Fatal("stale alert retained", h, e)
				}
			})
		}
	}
}

func TestLegacyDisabledBootStateReconcilesFromSnapshot(t *testing.T) {
	staleInactiveBootFixture(t, true)
	if e := healthCheck(); e != nil {
		t.Fatal(e)
	}
	s, e := getState()
	if e != nil || s.Active {
		t.Fatal("rc3 legacy active state not reconciled", e)
	}
	if e = removeNode("hk"); e != nil {
		t.Fatal("legacy offline mutation refused", e)
	}
}

func TestBootReconciliationRefusesUncertainNetwork(t *testing.T) {
	for _, fault := range []string{"service-active", "service-unknown", "guard", "tun", "rules", "mark-v4", "mark-v6", "ssh-v4", "ssh-v6", "nft", "network-query", "startup-enabled", "startup-query", "pending-alarm", "pending-journal"} {
		t.Run(fault, func(t *testing.T) {
			staleInactiveBootFixture(t, false)
			original := run
			run = func(name string, args ...string) (string, error) {
				joined := strings.Join(args, " ")
				if name == "systemctl" && args[0] == "show" {
					if fault == "service-active" {
						return "active", nil
					}
					if fault == "service-unknown" {
						return "", errors.New("query failed")
					}
				}
				if name == "systemctl" && args[0] == "is-enabled" {
					if fault == "startup-enabled" {
						return "enabled", nil
					}
					if fault == "startup-query" {
						return "", errors.New("query failed")
					}
				}
				if name == "ip" && joined == "-j link show" && fault == "tun" {
					return `[{"ifname":"lcg-tun"}]`, nil
				}
				if name == "ip" && strings.Contains(joined, "rule show") && fault == "rules" {
					return "9000: from all lookup 2022", nil
				}
				if name == "ip" && joined == "-N -4 rule show" {
					if fault == "mark-v4" {
						return "50: from all fwmark 0x4c430001 lookup main", nil
					}
					if fault == "ssh-v4" {
						return "100: from all ipproto tcp sport 2222 lookup 254", nil
					}
				}
				if name == "ip" && joined == "-N -6 rule show" {
					if fault == "mark-v6" {
						return "50: from all fwmark 0x4c430001 lookup 254", nil
					}
					if fault == "ssh-v6" {
						return "100: from all ipproto tcp sport 2222 lookup main", nil
					}
				}
				if name == "nft" && fault == "nft" {
					return "table inet lcg_go_ipv6 {}", nil
				}
				if name == "nft" && fault == "network-query" {
					return "", errors.New("nft unavailable")
				}
				return original(name, args...)
			}
			if fault == "guard" {
				if e := writeJSON(guardFile, Guard{BootID: "previous-boot"}); e != nil {
					t.Fatal(e)
				}
			}
			if fault == "pending-alarm" {
				if e := writeJSON(alarmFile, Alarm{Deadline: 1}); e != nil {
					t.Fatal(e)
				}
			}
			if fault == "pending-journal" {
				if e := writeJSON(journalFile, Transaction{Kind: "enable"}); e != nil {
					t.Fatal(e)
				}
			}
			_ = healthCheck()
			s, e := getState()
			if e != nil || !s.Active {
				t.Fatal("uncertain boot was declared inactive", e)
			}
			if protect(3333, "192.0.2.9") == nil {
				t.Fatal("unsafe offline mutation permitted")
			}
		})
	}
}

func TestSameBootFailureKeepsActiveAndAlertPolicy(t *testing.T) {
	for _, evidence := range []string{"snapshot-current", "state-current"} {
		t.Run(evidence, func(t *testing.T) {
			staleInactiveBootFixture(t, evidence == "snapshot-current")
			if evidence == "snapshot-current" {
				if e := writeJSON(snapshotFile, NetworkSnapshot{BootID: bootID()}); e != nil {
					t.Fatal(e)
				}
			} else {
				var raw map[string]interface{}
				if e := readJSON(stateFile, &raw); e != nil {
					t.Fatal(e)
				}
				raw["active_boot_id"] = bootID()
				if e := writeJSON(stateFile, raw); e != nil {
					t.Fatal(e)
				}
			}
			if e := healthCheck(); e != nil {
				t.Fatal(e)
			}
			s, e := getState()
			if e != nil || !s.Active {
				t.Fatal("same-boot proxy failure silently disabled", e)
			}
			if protect(3333, "192.0.2.9") == nil {
				t.Fatal("same-boot failure allowed offline edit")
			}
		})
	}
}

func TestBootReconciliationStateWriteFailureRetries(t *testing.T) {
	staleInactiveBootFixture(t, false)
	persistState = func(State) error { return errors.New("disk full") }
	if healthCheck() == nil {
		t.Fatal("reconciliation write failure not reported")
	}
	s, e := getState()
	if e != nil || !s.Active {
		t.Fatal("failed state write lost active record", e)
	}
	persistState = saveState
	if e = healthCheck(); e != nil {
		t.Fatal(e)
	}
	s, e = getState()
	if e != nil || s.Active {
		t.Fatal("reconciliation did not retry", e)
	}
}

func TestConfirmExplicitlyWarnsAboutSSHProof(t *testing.T) {
	confirmationFixture(t)
	pendingActivation(t, "enable", true)
	old := os.Stderr
	r, w, e := os.Pipe()
	if e != nil {
		t.Fatal(e)
	}
	os.Stderr = w
	defer func() { os.Stderr = old; r.Close(); w.Close() }()
	confirmationError := confirmEnable()
	w.Close()
	os.Stderr = old
	b, e := io.ReadAll(r)
	if e != nil {
		t.Fatal(e)
	}
	if confirmationError != nil {
		t.Fatal(confirmationError)
	}
	for _, word := range []string{"警告", "原SSH", "无法验证", "独立的新SSH", "回滚", "控制台"} {
		if !strings.Contains(string(b), word) {
			t.Fatal("missing SSH verification warning", word, string(b))
		}
	}
}
