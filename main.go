// LCG Go Single - a single Go-source-file / static binary VPS egress manager.
// SPDX-License-Identifier: MIT
package main

import (
	"bufio"
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"syscall"
	"time"
)

var (
	base            = "/etc/lcg-go"
	stateFile       = base + "/state.json"
	configFile      = base + "/sing-box.json"
	secretFile      = base + "/api-secret"
	telegramFile    = base + "/telegram.json"
	alarmFile       = base + "/rollback.json"
	guardFile       = base + "/guard.json"
	lockFile        = base + "/.lock"
	controller      = "http://127.0.0.1:19090"
	serviceName     = "lcg-go"
	secondsRollback = 180
	journalFile     = base + "/transaction.json"
	progressFile    = base + "/telegram-progress.json"
	snapshotFile    = base + "/network-before.json"
	recoveryFile    = base + "/recovery-check.json"
	healthFile      = base + "/health.json"
)

const controlMark = 0x4c430001

var run = runCommand
var api = requestAPI
var probeNode = testNode
var probeHost = verifyHost
var persistState = saveState
var persistJournal = func(tx Transaction) error { return writeJSON(journalFile, tx) }

type Node struct {
	ID       string `json:"id"`
	Protocol string `json:"protocol"`
	Server   string `json:"server"`
	Port     int    `json:"port"`
	Username string `json:"username,omitempty"`
	Password string `json:"password,omitempty"`
}
type State struct {
	Nodes         []Node   `json:"nodes"`
	Selected      string   `json:"selected"`
	SSHPorts      []int    `json:"ssh_ports"`
	SSHClients    []string `json:"ssh_clients"`
	Active        bool     `json:"active"`
	FailurePolicy string   `json:"failure_policy,omitempty"`
	LastExitIP    string   `json:"last_exit_ip,omitempty"`
	BootEnabled   *bool    `json:"boot_enabled,omitempty"`
	ActiveBootID  string   `json:"active_boot_id,omitempty"`
}
type Telegram struct {
	Token  string `json:"token"`
	UserID int64  `json:"user_id"`
}
type Alarm struct {
	Kind           string `json:"kind,omitempty"`
	Token          string `json:"token"`
	Deadline       int64  `json:"deadline"`
	BootID         string `json:"boot_id,omitempty"`
	UptimeDeadline int64  `json:"uptime_deadline,omitempty"`
}
type GuardRule struct {
	Family string `json:"family"`
	Pref   int    `json:"pref"`
	Port   int    `json:"port"`
	Mark   int    `json:"mark,omitempty"`
}
type Guard struct {
	Rules  []GuardRule `json:"rules"`
	NFT    bool        `json:"nft"`
	BootID string      `json:"boot_id"`
	Owner  string      `json:"owner,omitempty"`
}

type Transaction struct {
	Kind        string `json:"kind,omitempty"`
	OldState    State  `json:"old_state"`
	OldConfig   []byte `json:"old_config"`
	HadConfig   bool   `json:"had_config"`
	WasRunning  bool   `json:"was_running"`
	Committed   bool   `json:"committed"`
	Ready       bool   `json:"ready"`
	BootEnabled *bool  `json:"boot_enabled,omitempty"`
}
type RoutePath struct {
	Dev     string `json:"dev"`
	Gateway string `json:"gateway"`
	PrefSrc string `json:"prefsrc"`
	Src     string `json:"src"`
}
type RouteProbe struct {
	Peer     string    `json:"peer"`
	Source   string    `json:"source,omitempty"`
	Port     int       `json:"port"`
	PeerPort int       `json:"peer_port,omitempty"`
	Path     RoutePath `json:"path"`
}
type NetworkSnapshot struct {
	BootID   string       `json:"boot_id"`
	NativeIP string       `json:"native_ip,omitempty"`
	Raw      []string     `json:"raw"`
	Probes   []RouteProbe `json:"probes"`
}

func must(err error) {
	if err != nil {
		fmt.Fprintln(os.Stderr, "错误:", err)
		os.Exit(1)
	}
}
func root() error {
	if os.Geteuid() != 0 {
		return errors.New("请以 root 运行")
	}
	return nil
}
func runCommand(name string, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 25*time.Second)
	defer cancel()
	c := exec.CommandContext(ctx, name, args...)
	b, e := c.CombinedOutput()
	if e != nil {
		return string(b), fmt.Errorf("%s %v: %w: %s", name, args, e, strings.TrimSpace(string(b)))
	}
	return string(b), nil
}
func readJSON(path string, dest interface{}) error {
	b, e := os.ReadFile(path)
	if e != nil {
		return e
	}
	return json.Unmarshal(b, dest)
}
func atomic(path string, b []byte) error {
	if e := os.MkdirAll(filepath.Dir(path), 0700); e != nil {
		return e
	}
	f, e := os.CreateTemp(filepath.Dir(path), ".new-*")
	if e != nil {
		return e
	}
	defer os.Remove(f.Name())
	if e = f.Chmod(0600); e != nil {
		f.Close()
		return e
	}
	if _, e = f.Write(b); e != nil {
		f.Close()
		return e
	}
	if e = f.Sync(); e != nil {
		f.Close()
		return e
	}
	if e = f.Close(); e != nil {
		return e
	}
	if e = os.Rename(f.Name(), path); e != nil {
		return e
	}
	d, e := os.Open(filepath.Dir(path))
	if e != nil {
		return e
	}
	defer d.Close()
	return d.Sync()
}
func writeJSON(path string, v interface{}) error {
	b, e := json.MarshalIndent(v, "", "  ")
	if e != nil {
		return e
	}
	return atomic(path, append(b, '\n'))
}
func getState() (State, error) {
	s := State{Nodes: []Node{}, SSHPorts: []int{22}, SSHClients: []string{}}
	e := readJSON(stateFile, &s)
	if os.IsNotExist(e) {
		return s, nil
	}
	if e != nil {
		return s, e
	}
	if len(s.SSHPorts) == 0 {
		s.SSHPorts = []int{22}
	}
	return s, nil
}
func saveState(s State) error { return writeJSON(stateFile, s) }
func withLock(fn func() error) error {
	if e := os.MkdirAll(base, 0700); e != nil {
		return e
	}
	f, e := os.OpenFile(lockFile, os.O_CREATE|os.O_RDWR, 0600)
	if e != nil {
		return e
	}
	defer f.Close()
	if e = syscall.Flock(int(f.Fd()), syscall.LOCK_EX); e != nil {
		return e
	}
	defer syscall.Flock(int(f.Fd()), syscall.LOCK_UN)
	return fn()
}
func token() (string, error) {
	b := make([]byte, 24)
	_, e := rand.Read(b)
	return hex.EncodeToString(b), e
}
func ensureSecret() error {
	if _, e := os.Stat(secretFile); e == nil {
		return nil
	}
	s, e := token()
	if e != nil {
		return e
	}
	return atomic(secretFile, []byte(s+"\n"))
}
func validNode(n Node) error {
	if ok, _ := regexp.MatchString(`^[a-zA-Z0-9_-]{1,24}$`, n.ID); !ok {
		return errors.New("节点 ID 只能由字母/数字/_/- 组成，最长24位")
	}
	if n.Protocol != "socks5" && n.Protocol != "http" {
		return errors.New("协议只能 socks5 或 http")
	}
	a, e := netip.ParseAddr(n.Server)
	if e != nil || !a.Is4() {
		return errors.New("为防止 DNS/路由环路，节点 server 必须是 IPv4 数字地址")
	}
	if !a.IsGlobalUnicast() || a.String() == "1.1.1.1" || netip.MustParsePrefix("172.19.77.0/30").Contains(a) {
		return errors.New("节点不能使用本地/多播地址、TUN网段或控制DNS地址 1.1.1.1")
	}
	if n.Port < 1 || n.Port > 65535 {
		return errors.New("端口不合法")
	}
	if len(n.Username) > 255 || len(n.Password) > 255 {
		return errors.New("账号密码过长")
	}
	if n.Protocol == "http" && n.Password != "" && n.Username == "" {
		return errors.New("HTTP 密码不能在用户名为空时单独设置")
	}
	if n.Protocol == "socks5" && (n.Username == "") != (n.Password == "") {
		return errors.New("SOCKS5 用户名密码必须同时填写，或都不填")
	}
	return nil
}
func validateState(s State) error {
	if s.FailurePolicy != "" && s.FailurePolicy != "alert" && s.FailurePolicy != "native" {
		return errors.New("未知健康故障策略")
	}
	if len(s.SSHPorts) == 0 || len(s.SSHPorts) > 40 {
		return errors.New("必须设置 1~40 个 SSH 端口")
	}
	seen := map[int]bool{}
	for _, p := range s.SSHPorts {
		if p < 1 || p > 65535 || seen[p] {
			return errors.New("SSH 端口非法或重复")
		}
		seen[p] = true
	}
	for _, ip := range s.SSHClients {
		p, e := netip.ParsePrefix(ip)
		if e != nil {
			return fmt.Errorf("SSH 客户端 CIDR 无效: %s", ip)
		}
		if p.Bits() != p.Addr().BitLen() || !p.Addr().Unmap().IsGlobalUnicast() {
			return fmt.Errorf("SSH 固定管理IP必须是单播主机 IPv4 /32 或 IPv6 /128，不支持回环、链路本地、多播或未指定地址: %s", ip)
		}
	}
	ids := map[string]bool{}
	for _, n := range s.Nodes {
		if e := validNode(n); e != nil {
			return e
		}
		if ids[n.ID] {
			return errors.New("重复节点ID")
		}
		ids[n.ID] = true
	}
	if len(s.Nodes) > 0 && !ids[s.Selected] {
		return errors.New("选中的节点不存在")
	}
	return nil
}

var isAlpine = detectAlpine

func detectAlpine() bool {
	return detectAlpineAt("/etc/alpine-release", "/etc/os-release")
}
func detectAlpineAt(releaseFile, osFile string) bool {
	if info, e := os.Stat(releaseFile); e == nil && info.Mode().IsRegular() {
		return true
	}
	b, e := os.ReadFile(osFile)
	if e != nil {
		return false
	}
	for _, line := range strings.Split(string(b), "\n") {
		key, value, ok := strings.Cut(strings.TrimSpace(line), "=")
		if ok && key == "ID" {
			return strings.Trim(value, "\"'") == "alpine"
		}
	}
	return false
}
func service(op string) error {
	var n string
	var a []string
	if isAlpine() {
		n = "rc-service"
		a = []string{serviceName, op}
	} else {
		n = "systemctl"
		a = []string{op, serviceName}
	}
	_, e := run(n, a...)
	return e
}
func setBoot(name, op string) error {
	if !isAlpine() {
		_, e := run("systemctl", op, name)
		return e
	}
	out, e := run("rc-update", "show", "default")
	if e != nil {
		return e
	}
	enabled := false
	for _, line := range strings.Split(out, "\n") {
		fields := strings.Fields(line)
		if len(fields) > 0 && fields[0] == name {
			enabled = true
		}
	}
	if (op == "enable" && enabled) || (op == "disable" && !enabled) {
		return nil
	}
	action := "add"
	if op == "disable" {
		action = "del"
	}
	if _, e = run("rc-update", action, name, "default"); e != nil {
		return e
	}
	out, e = run("rc-update", "show", "default")
	if e != nil {
		return e
	}
	enabled = false
	for _, line := range strings.Split(out, "\n") {
		fields := strings.Fields(line)
		if len(fields) > 0 && fields[0] == name {
			enabled = true
		}
	}
	if enabled != (op == "enable") {
		return errors.New("OpenRC自启状态未按预期改变")
	}
	return nil
}
func boot(op string) error { return setBoot(serviceName, op) }
func botService(op string) error {
	var n string
	var a []string
	if isAlpine() {
		n = "rc-service"
		a = []string{"lcg-go-bot", op}
	} else {
		n = "systemctl"
		a = []string{op, "lcg-go-bot"}
	}
	_, e := run(n, a...)
	return e
}
func botBoot(op string) error { return setBoot("lcg-go-bot", op) }
func running() bool {
	if _, e := api("GET", "/proxies/exit", nil); e == nil {
		return true
	}
	return false
}
func requestAPI(method, path string, value interface{}) (map[string]interface{}, error) {
	key, e := os.ReadFile(secretFile)
	if e != nil {
		return nil, e
	}
	var body io.Reader
	if value != nil {
		b, e := json.Marshal(value)
		if e != nil {
			return nil, e
		}
		body = bytes.NewReader(b)
	}
	r, e := http.NewRequest(method, controller+path, body)
	if e != nil {
		return nil, e
	}
	r.Header.Set("Authorization", "Bearer "+strings.TrimSpace(string(key)))
	if body != nil {
		r.Header.Set("Content-Type", "application/json")
	}
	c := http.Client{Timeout: 5 * time.Second, Transport: &http.Transport{Proxy: nil}}
	res, e := c.Do(r)
	if e != nil {
		return nil, e
	}
	defer res.Body.Close()
	b, _ := io.ReadAll(io.LimitReader(res.Body, 8192))
	if res.StatusCode < 200 || res.StatusCode >= 300 {
		return nil, fmt.Errorf("控制 API HTTP %d: %s", res.StatusCode, string(b))
	}
	var data map[string]interface{}
	if len(b) > 0 {
		_ = json.Unmarshal(b, &data)
	}
	return data, nil
}
func sshEnvironment() (string, int) {
	a := strings.Fields(os.Getenv("SSH_CONNECTION"))
	if len(a) != 4 {
		return "", 0
	}
	ip, e := netip.ParseAddr(a[0])
	if e != nil {
		return "", 0
	}
	p, e := strconv.Atoi(a[3])
	if e != nil || p < 1 || p > 65535 {
		return "", 0
	}
	return ip.Unmap().WithZone("").String(), p
}
func makeConfig(s State, secret string) ([]byte, error) {
	if len(s.Nodes) == 0 {
		return nil, errors.New("请先添加节点")
	}
	if e := validateState(s); e != nil {
		return nil, e
	}
	tags := []string{}
	outbounds := []interface{}{}
	exclude := []string{"127.0.0.0/8", "10.0.0.0/8", "172.16.0.0/12", "192.168.0.0/16", "169.254.0.0/16", "100.64.0.0/10"}
	rules := []interface{}{map[string]interface{}{"port": 53, "action": "hijack-dns"}}
	for _, port := range s.SSHPorts {
		rules = append(rules, map[string]interface{}{"network": "tcp", "source_port": []int{port}, "action": "route", "outbound": "direct"})
	}
	rules = append(rules, map[string]interface{}{"ip_is_private": true, "action": "route", "outbound": "direct"}, map[string]interface{}{"network": "udp", "action": "reject"})
	for _, n := range s.Nodes {
		tags = append(tags, "n-"+n.ID)
		exclude = append(exclude, n.Server+"/32")
		o := map[string]interface{}{"type": n.Protocol, "tag": "n-" + n.ID, "server": n.Server, "server_port": n.Port}
		if n.Protocol == "socks5" {
			o["type"] = "socks"
			o["version"] = "5"
		}
		if n.Username != "" {
			o["username"] = n.Username
		}
		if n.Password != "" {
			o["password"] = n.Password
		}
		outbounds = append(outbounds, o)
	}
	for _, cl := range s.SSHClients {
		p, _ := netip.ParsePrefix(cl) // validated above
		if a := p.Addr().Unmap(); a.Is4() {
			exclude = append(exclude, netip.PrefixFrom(a, 32).String())
		}
	}
	selectOut := map[string]interface{}{"type": "selector", "tag": "exit", "outbounds": tags, "default": "n-" + s.Selected, "interrupt_exist_connections": true}
	outbounds = append([]interface{}{selectOut}, outbounds...)
	outbounds = append(outbounds, map[string]string{"type": "direct", "tag": "direct"})
	doc := map[string]interface{}{
		"log":          map[string]interface{}{"level": "warn", "timestamp": true},
		"dns":          map[string]interface{}{"servers": []interface{}{map[string]interface{}{"type": "https", "tag": "dns-through-exit", "server": "1.1.1.1", "server_port": 443, "path": "/dns-query", "tls": map[string]interface{}{"enabled": true, "server_name": "cloudflare-dns.com"}, "detour": "exit"}}, "final": "dns-through-exit", "strategy": "ipv4_only"},
		"inbounds":     []interface{}{map[string]interface{}{"type": "tun", "tag": "lcg-tun", "interface_name": "lcg-tun", "address": []string{"172.19.77.1/30"}, "mtu": 1400, "auto_route": true, "iproute2_table_index": 2022, "iproute2_rule_index": 9000, "stack": "system", "auto_redirect": false, "strict_route": true, "route_exclude_address": exclude}},
		"outbounds":    outbounds,
		"route":        map[string]interface{}{"auto_detect_interface": true, "rules": rules, "final": "exit"},
		"experimental": map[string]interface{}{"clash_api": map[string]interface{}{"external_controller": "127.0.0.1:19090", "secret": secret}},
	}
	return json.MarshalIndent(doc, "", "  ")
}
func candidateConfig(s State) ([]byte, error) {
	if e := ensureSecret(); e != nil {
		return nil, e
	}
	sec, e := os.ReadFile(secretFile)
	if e != nil {
		return nil, e
	}
	b, e := makeConfig(s, strings.TrimSpace(string(sec)))
	if e != nil {
		return nil, e
	}
	f, e := os.CreateTemp(base, ".candidate-*.json")
	if e != nil {
		return nil, e
	}
	path := f.Name()
	f.Close()
	defer os.Remove(path)
	if e = atomic(path, append(b, '\n')); e != nil {
		return nil, e
	}
	if _, e = run("sing-box", "check", "-c", path); e != nil {
		return nil, e
	}
	return append(b, '\n'), nil
}
func generate(s State) error {
	b, e := candidateConfig(s)
	if e != nil {
		return e
	}
	return atomic(configFile, b)
}
func testNode(n Node) (string, error) {
	if e := validNode(n); e != nil {
		return "", e
	}
	ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
	defer cancel()
	c, e := (&net.Dialer{Timeout: 7 * time.Second}).DialContext(ctx, "tcp", net.JoinHostPort(n.Server, strconv.Itoa(n.Port)))
	if e != nil {
		return "", e
	}
	defer c.Close()
	_ = c.SetDeadline(time.Now().Add(12 * time.Second))
	const target = "api4.ipify.org"
	if n.Protocol == "socks5" {
		auth := byte(0)
		if n.Username != "" {
			auth = 2
		}
		_, e = c.Write([]byte{5, 1, auth})
		if e != nil {
			return "", e
		}
		p := make([]byte, 2)
		if _, e = io.ReadFull(c, p); e != nil {
			return "", e
		}
		if p[0] != 5 || p[1] != auth {
			return "", errors.New("SOCKS5 认证方式不匹配")
		}
		if auth == 2 {
			req := []byte{1, byte(len(n.Username))}
			req = append(req, []byte(n.Username)...)
			req = append(req, byte(len(n.Password)))
			req = append(req, []byte(n.Password)...)
			if _, e = c.Write(req); e != nil {
				return "", e
			}
			if _, e = io.ReadFull(c, p); e != nil {
				return "", e
			}
			if p[1] != 0 {
				return "", errors.New("SOCKS5 用户名或密码错误")
			}
		}
		req := []byte{5, 1, 0, 3, byte(len(target))}
		req = append(req, []byte(target)...)
		req = append(req, 0x01, 0xbb)
		if _, e = c.Write(req); e != nil {
			return "", e
		}
		h := make([]byte, 4)
		if _, e = io.ReadFull(c, h); e != nil {
			return "", e
		}
		if h[1] != 0 {
			return "", fmt.Errorf("SOCKS5 CONNECT 失败，代码 %d", h[1])
		}
		var left int
		switch h[3] {
		case 1:
			left = 4
		case 4:
			left = 16
		case 3:
			var sz [1]byte
			if _, e = io.ReadFull(c, sz[:]); e != nil {
				return "", e
			}
			left = int(sz[0])
		default:
			return "", errors.New("SOCKS5 地址类型不支持")
		}
		if _, e = io.CopyN(io.Discard, c, int64(left+2)); e != nil {
			return "", e
		}
	} else {
		req := "CONNECT " + target + ":443 HTTP/1.1\r\nHost: " + target + ":443\r\n"
		if n.Username != "" {
			req += "Proxy-Authorization: Basic " + base64.StdEncoding.EncodeToString([]byte(n.Username+":"+n.Password)) + "\r\n"
		}
		req += "Connection: keep-alive\r\n\r\n"
		if _, e = io.WriteString(c, req); e != nil {
			return "", e
		}
		br := bufio.NewReader(c)
		line, e := br.ReadString('\n')
		if e != nil {
			return "", e
		}
		if !strings.Contains(line, " 200 ") {
			return "", fmt.Errorf("HTTP CONNECT 失败: %s", strings.TrimSpace(line))
		}
		total := len(line)
		for {
			line, e = br.ReadString('\n')
			if e != nil {
				return "", e
			}
			total += len(line)
			if total > 8192 {
				return "", errors.New("HTTP 响应头过长")
			}
			if line == "\r\n" {
				break
			}
		}
		c = &bufferedConn{Conn: c, reader: br}
	}
	tlsConn := tls.Client(c, &tls.Config{ServerName: target, MinVersion: tls.VersionTLS12})
	defer tlsConn.Close()
	if e = tlsConn.HandshakeContext(ctx); e != nil {
		return "", e
	}
	if _, e = io.WriteString(tlsConn, "GET / HTTP/1.1\r\nHost: "+target+"\r\nUser-Agent: lcg-go-test\r\nConnection: close\r\n\r\n"); e != nil {
		return "", e
	}
	resp, e := http.ReadResponse(bufio.NewReader(tlsConn), &http.Request{Method: "GET"})
	if e != nil {
		return "", e
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return "", fmt.Errorf("出口检测 HTTP %d", resp.StatusCode)
	}
	buf, e := io.ReadAll(io.LimitReader(resp.Body, 100))
	if e != nil {
		return "", e
	}
	ip := strings.TrimSpace(string(buf))
	addr, e := netip.ParseAddr(ip)
	if e != nil || !addr.Is4() {
		return "", fmt.Errorf("出口 IP 无效: %q", ip)
	}
	return ip, nil
}

type bufferedConn struct {
	net.Conn
	reader *bufio.Reader
}

func (b *bufferedConn) Read(p []byte) (int, error) { return b.reader.Read(p) }
func listNodes() string {
	s, e := getState()
	if e != nil {
		return e.Error()
	}
	if len(s.Nodes) == 0 {
		return "未添加节点"
	}
	var b strings.Builder
	for _, n := range s.Nodes {
		mark := " "
		if n.ID == s.Selected {
			mark = "*"
		}
		fmt.Fprintf(&b, "%s %-20s %-7s %s:%d\n", mark, n.ID, n.Protocol, n.Server, n.Port)
	}
	return b.String()
}
func status() string {
	s, e := getState()
	if e != nil {
		return e.Error()
	}
	l := "已停止"
	if running() {
		l = "运行中"
	}
	pending := "否"
	if _, e = os.Stat(alarmFile); e == nil {
		pending = "是"
	}
	var h HealthRecord
	he := readJSON(healthFile, &h)
	health := "尚无健康检查记录"
	if he == nil {
		health = fmt.Sprintf("最近成功=%d 出口=%s 连续失败=%d 告警=%t", h.LastSuccess, h.LastSuccessIP, h.Failures, h.Alert)
	} else if !os.IsNotExist(he) {
		health = "健康记录读取失败"
	}
	return fmt.Sprintf("健康策略：%s\n健康：%s\n状态：%s\n当前节点：%s\n节点数：%d\nSSH端口：%v\n管理IP白名单：%v\n回滚待确认：%s\nAPI: 127.0.0.1:19090", failurePolicy(s), health, l, s.Selected, len(s.Nodes), s.SSHPorts, s.SSHClients, pending)
}

// Network mutations are recorded before execution; failures retain recovery data.
func routePref(portIndex int) int { return 100 + portIndex }
func existsPref(output string, pref int) bool {
	return regexp.MustCompile(fmt.Sprintf(`(?m)^%d:\s`, pref)).MatchString(output)
}
func bootID() string {
	b, _ := os.ReadFile("/proc/sys/kernel/random/boot_id")
	return strings.TrimSpace(string(b))
}
func uptime() int64 {
	var info syscall.Sysinfo_t
	if syscall.Sysinfo(&info) != nil {
		return 0
	}
	return int64(info.Uptime)
}
func ruleArgs(r GuardRule) []string {
	a := []string{"pref", strconv.Itoa(r.Pref)}
	if r.Mark != 0 {
		return append(a, "fwmark", fmt.Sprintf("0x%x", r.Mark), "lookup", "main")
	}
	return append(a, "ipproto", "tcp", "sport", strconv.Itoa(r.Port), "lookup", "main")
}
func ownedRule(line string, r GuardRule) bool {
	fields := strings.Fields(line)
	has := func(key, value string) bool {
		for i := 0; i+1 < len(fields); i++ {
			if fields[i] == key && fields[i+1] == value {
				return true
			}
		}
		return false
	}
	if !has("lookup", "main") && !has("lookup", "254") {
		return false
	}
	if r.Mark != 0 {
		return has("fwmark", fmt.Sprintf("0x%x", r.Mark))
	}
	return has("ipproto", "tcp") && has("sport", strconv.Itoa(r.Port))
}
func prefLine(out string, pref int) string {
	for _, l := range strings.Split(out, "\n") {
		if strings.HasPrefix(strings.TrimSpace(l), fmt.Sprintf("%d:", pref)) {
			return l
		}
	}
	return ""
}
func nftPresent() (bool, error) {
	out, e := run("nft", "-j", "list", "tables")
	if e != nil {
		return false, e
	}
	var v struct {
		NFT []struct {
			Table struct {
				Family string `json:"family"`
				Name   string `json:"name"`
			} `json:"table"`
		} `json:"nftables"`
	}
	if e = json.Unmarshal([]byte(out), &v); e != nil {
		return false, e
	}
	for _, x := range v.NFT {
		if x.Table.Family == "inet" && x.Table.Name == "lcg_go_ipv6" {
			return true, nil
		}
	}
	return false, nil
}

var runInput = func(name, input string, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 25*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Stdin = strings.NewReader(input)
	b, e := cmd.CombinedOutput()
	if e != nil {
		return string(b), fmt.Errorf("%s: %w: %s", name, e, strings.TrimSpace(string(b)))
	}
	return string(b), nil
}

func guardNFT(s State, owner string) string {
	var b strings.Builder
	fmt.Fprintf(&b, "table inet lcg_go_ipv6 {\n comment \"lcg-go:%s\"\n chain management { type route hook output priority -150; policy accept;\n", owner)
	for _, p := range s.SSHPorts {
		fmt.Fprintf(&b, "tcp sport %d meta mark set 0x%x\n", p, controlMark)
	}
	b.WriteString("}\n chain output { type filter hook output priority 0; policy accept;\n oifname \"lo\" accept\n")
	// IPv6 is intentionally not proxied. Only protocol maintenance and management bypass it.
	b.WriteString("meta nfproto ipv6 icmpv6 type { destination-unreachable, packet-too-big, time-exceeded, parameter-problem, nd-router-solicit, nd-router-advert, nd-neighbor-solicit, nd-neighbor-advert } accept\n")
	b.WriteString("meta nfproto ipv6 udp sport 546 udp dport 547 accept\n")
	b.WriteString("ip6 daddr ff02::/16 ip6 hoplimit 1 icmpv6 type { 130, 131, 132, 143 } accept\n")
	for _, p := range s.SSHPorts {
		fmt.Fprintf(&b, "meta nfproto ipv6 tcp sport %d accept\n", p)
	}
	for _, cl := range s.SSHClients {
		p, e := netip.ParsePrefix(cl)
		if e == nil && p.Addr().Is6() {
			fmt.Fprintf(&b, "ip6 daddr %s accept\n", p.String())
		}
	}
	b.WriteString("meta nfproto ipv6 drop\n }\n}\n")
	return b.String()
}
func routeFor(p RouteProbe) (RoutePath, error) { return routeWithMark(p, 0) }
func parseRouteAddress(raw string) (netip.Addr, string, error) {
	// ss can append a bound device to either address family. Split it before
	// parsing so IPv4 and mapped IPv4 keep the device through normalization.
	host, zone, scoped := strings.Cut(raw, "%")
	if scoped && (zone == "" || strings.ContainsAny(zone, "% \t\r\n")) {
		return netip.Addr{}, "", errors.New("管理回程接口作用域无效")
	}
	a, e := netip.ParseAddr(host)
	return a.Unmap(), zone, e
}
func normalizeRouteProbe(p RouteProbe) (RouteProbe, error) {
	peer, zone, e := parseRouteAddress(p.Peer)
	if e != nil || peer.IsUnspecified() {
		return p, errors.New("管理回程目标不是有效 IP 地址")
	}
	p.Peer = peer.String()
	if zone != "" {
		p.Peer += "%" + zone
	}
	if p.Source != "" {
		source, sourceZone, e := parseRouteAddress(p.Source)
		if e != nil || source.IsUnspecified() || source.Is4() != peer.Is4() {
			return p, errors.New("管理回程源地址无效或地址族不一致")
		}
		if zone != "" && sourceZone != "" && zone != sourceZone {
			return p, errors.New("管理回程源地址与目标的作用域接口不一致")
		}
		p.Source = source.String()
		if sourceZone != "" {
			p.Source += "%" + sourceZone
		}
	}
	return p, nil
}
func routeWithMark(p RouteProbe, mark int) (RoutePath, error) {
	var e error
	if p, e = normalizeRouteProbe(p); e != nil {
		return RoutePath{}, e
	}
	peer, zone, _ := parseRouteAddress(p.Peer)
	fam := "-4"
	if peer.Is6() {
		fam = "-6"
	}
	args := []string{fam, "-j", "route", "get", peer.String()}
	if mark != 0 {
		args = append(args, "mark", fmt.Sprintf("0x%x", mark))
	}
	if p.Source != "" {
		source, sourceZone, _ := parseRouteAddress(p.Source)
		args = append(args, "from", source.String())
		if zone == "" {
			zone = sourceZone
		}
	}
	if zone != "" {
		args = append(args, "oif", zone)
	}
	args = append(args, "ipproto", "tcp", "sport", strconv.Itoa(p.Port))
	if p.PeerPort != 0 {
		args = append(args, "dport", strconv.Itoa(p.PeerPort))
	}
	out, e := run("ip", args...)
	if e != nil {
		return RoutePath{}, e
	}
	var paths []RoutePath
	if e = json.Unmarshal([]byte(out), &paths); e != nil || len(paths) != 1 {
		return RoutePath{}, fmt.Errorf("不能解析管理路由: %s", out)
	}
	r := paths[0]
	if r.Dev == "" || r.Dev == "lcg-tun" {
		return r, errors.New("管理路由无原生接口")
	}
	return r, nil
}
func captureNetwork(s State) (NetworkSnapshot, error) {
	snap := NetworkSnapshot{BootID: bootID()}
	var e error
	snap.Raw, e = inspectReservedNetwork()
	if e != nil {
		return snap, e
	}
	snap.NativeIP, e = nativeProbe()
	if e != nil {
		return snap, e
	}
	var out string
	seen := map[string]bool{}
	add := func(p RouteProbe) error {
		p, e := normalizeRouteProbe(p)
		if e != nil {
			return e
		}
		k := fmt.Sprintf("%s/%s/%d/%d", p.Peer, p.Source, p.Port, p.PeerPort)
		if seen[k] {
			return nil
		}
		seen[k] = true
		r, e := routeFor(p)
		if e != nil {
			return e
		}
		p.Path = r
		snap.Probes = append(snap.Probes, p)
		return nil
	}
	for _, cl := range s.SSHClients {
		prefix, e := netip.ParsePrefix(cl)
		if e != nil {
			return snap, e
		}
		if prefix.Bits() != prefix.Addr().BitLen() {
			return snap, errors.New("管理IP必须为单个IPv4 /32或IPv6 /128，便于验证原生回程")
		}
		for _, port := range s.SSHPorts {
			if e = add(RouteProbe{Peer: prefix.Addr().String(), Port: port}); e != nil {
				return snap, e
			}
		}
	}
	out, e = run("ss", "-Htn", "state", "established")
	if e != nil {
		return snap, e
	}
	for _, line := range strings.Split(out, "\n") {
		f := strings.Fields(line)
		if len(f) < 4 {
			continue
		}
		// With a state filter, ss versions may omit or include the state
		// column. The final two columns are always the endpoint tuples.
		local, port, e := net.SplitHostPort(f[len(f)-2])
		if e != nil {
			continue
		}
		peer, pp, e := net.SplitHostPort(f[len(f)-1])
		if e != nil {
			continue
		}
		n, _ := strconv.Atoi(port)
		pn, _ := strconv.Atoi(pp)
		for _, p := range s.SSHPorts {
			if n == p {
				if e = add(RouteProbe{Peer: peer, Source: local, Port: n, PeerPort: pn}); e != nil {
					return snap, e
				}
			}
		}
	}
	if len(snap.Probes) == 0 {
		return snap, errors.New("未检测到管理IP；请先 lcg protect SSH_PORT CLIENT_IP")
	}
	if e = writeJSON(snapshotFile, snap); e != nil {
		return snap, e
	}
	return snap, nil
}
func verifyRoutes() error {
	var snap NetworkSnapshot
	if e := readJSON(snapshotFile, &snap); e != nil {
		return e
	}
	if snap.BootID != bootID() {
		return errors.New("管理路由快照属于其他启动周期")
	}
	for _, p := range snap.Probes {
		r, e := routeWithMark(p, controlMark)
		if e != nil {
			return e
		}
		if r.Dev != p.Path.Dev || r.Gateway != p.Path.Gateway || r.PrefSrc != p.Path.PrefSrc || r.Src != p.Path.Src {
			return fmt.Errorf("管理路由改变 %s: 原路径 %+v 当前 %+v", p.Peer, p.Path, r)
		}
	}
	return nil
}
func guardUp() error {
	if e := root(); e != nil {
		return e
	}
	if e := startupAllowed(); e != nil {
		return e
	}
	st, e := os.Stat("/dev/net/tun")
	if e != nil || st.Mode()&os.ModeCharDevice == 0 {
		return errors.New("缺少 /dev/net/tun 字符设备")
	}
	s, e := getState()
	if e != nil {
		return e
	}
	if e = validateState(s); e != nil {
		return e
	}
	if e = startupConfig(s); e != nil {
		return e
	}
	if len(s.Nodes) == 0 {
		return errors.New("没有出口节点")
	}
	if _, e = os.Stat(guardFile); e == nil {
		if e = guardDown(); e != nil {
			return fmt.Errorf("遗留保护记录恢复失败: %w", e)
		}
	} else if !os.IsNotExist(e) {
		return e
	}
	present, e := nftPresent()
	if e != nil {
		return e
	}
	if present {
		return errors.New("nft inet lcg_go_ipv6 已存在；拒绝覆盖")
	}
	if _, e = captureNetwork(s); e != nil {
		return e
	}
	owner, e := token()
	if e != nil {
		return e
	}
	g := Guard{BootID: bootID(), Owner: owner}
	abort := func(cause error) error { return errors.Join(cause, guardDown()) }
	for _, fam := range []string{"-4", "-6"} {
		out, e := run("ip", fam, "rule", "show")
		if e != nil {
			return abort(e)
		}
		rules := []GuardRule{{Family: fam, Pref: 50, Mark: controlMark}}
		for i, p := range s.SSHPorts {
			rules = append(rules, GuardRule{Family: fam, Pref: routePref(i), Port: p})
		}
		for _, r := range rules {
			if existsPref(out, r.Pref) {
				return abort(fmt.Errorf("ip %s rule pref %d 已占用", fam, r.Pref))
			}
			g.Rules = append(g.Rules, r)
			if e = writeJSON(guardFile, g); e != nil {
				return abort(e)
			}
			args := append([]string{fam, "rule", "add"}, ruleArgs(r)...)
			if _, e = run("ip", args...); e != nil {
				return abort(e)
			}
		}
	}
	g.NFT = true
	if e = writeJSON(guardFile, g); e != nil {
		return abort(e)
	}
	if _, e = runInput("nft", guardNFT(s, owner), "-f", "-"); e != nil {
		return abort(e)
	}
	if e = verifyRoutes(); e != nil {
		return abort(e)
	}
	return nil
}
func guardDown() error {
	var g Guard
	e := readJSON(guardFile, &g)
	if os.IsNotExist(e) {
		return nil
	}
	if e != nil {
		return e
	}
	var failures []error
	if g.NFT {
		present, e := nftPresent()
		if e != nil {
			failures = append(failures, e)
		} else if !present {
			g.NFT = false
		} else {
			owned := true
			if g.Owner != "" {
				out, err := run("nft", "-j", "list", "table", "inet", "lcg_go_ipv6")
				owned = err == nil && strings.Contains(out, "lcg-go:"+g.Owner)
			}
			if !owned {
				failures = append(failures, errors.New("nft表归属不匹配，保留恢复记录"))
			} else {
				_, delErr := run("nft", "delete", "table", "inet", "lcg_go_ipv6")
				left, checkErr := nftPresent()
				if checkErr == nil && !left {
					g.NFT = false
				} else {
					failures = append(failures, errors.Join(delErr, checkErr, errors.New("nft表仍残留")))
				}
			}
		}
	}
	remaining := []GuardRule{}
	for _, r := range g.Rules {
		out, e := run("ip", r.Family, "rule", "show")
		if e != nil {
			remaining = append(remaining, r)
			failures = append(failures, e)
			continue
		}
		line := prefLine(out, r.Pref)
		if line == "" {
			continue
		}
		if !ownedRule(line, r) {
			remaining = append(remaining, r)
			failures = append(failures, fmt.Errorf("pref %d归属冲突，未删除", r.Pref))
			continue
		}
		_, delErr := run("ip", append([]string{r.Family, "rule", "del"}, ruleArgs(r)...)...)
		out, checkErr := run("ip", r.Family, "rule", "show")
		if checkErr != nil || prefLine(out, r.Pref) != "" {
			remaining = append(remaining, r)
			failures = append(failures, errors.Join(delErr, checkErr, fmt.Errorf("ip规则 pref %d仍残留", r.Pref)))
		}
	}
	g.Rules = remaining
	if len(g.Rules) == 0 && !g.NFT && len(failures) == 0 {
		return removeIfExists(guardFile)
	}
	failures = append(failures, writeJSON(guardFile, g))
	return errors.Join(failures...)
}
func removeIfExists(path string) error {
	e := os.Remove(path)
	if os.IsNotExist(e) {
		return nil
	}
	return e
}

type RecoveryReport struct {
	CheckedAt   int64    `json:"checked_at"`
	BootID      string   `json:"boot_id"`
	NativeIP    string   `json:"native_ip,omitempty"`
	Issues      []string `json:"issues,omitempty"`
	Differences []string `json:"differences,omitempty"`
}
type HealthRecord struct {
	Node          string `json:"node,omitempty"`
	ExpectedIP    string `json:"expected_ip,omitempty"`
	BootID        string `json:"boot_id"`
	LastCheck     int64  `json:"last_check_uptime"`
	Failures      int    `json:"consecutive_failures"`
	LastSuccess   int64  `json:"last_success_unix,omitempty"`
	LastSuccessIP string `json:"last_success_ip,omitempty"`
	Error         string `json:"error,omitempty"`
	Alert         bool   `json:"alert"`
}

var verifyRecovery = verifyRecoveredNetwork
var nativeProbe = probeNativeNetwork

func probeNativeNetwork() (string, error) {
	// A fresh curl process resolves the hostname via the host's normal resolver.
	out, e := run("curl", "--noproxy", "*", "-4", "--fail", "--silent", "--show-error", "--max-time", "12", "https://api4.ipify.org")
	if e != nil {
		return "", fmt.Errorf("原生IPv4/DNS探测失败: %w", e)
	}
	ip := strings.TrimSpace(out)
	a, parseErr := netip.ParseAddr(ip)
	if parseErr != nil || !a.Is4() || !a.IsGlobalUnicast() || a.IsPrivate() {
		return "", errors.New("原生出口不是有效公网IPv4")
	}
	return ip, nil
}
func reservedNetworkLine(line string) bool {
	// All 40 SSH slots remain reserved even after the configured port list
	// shrinks. A conflict says nothing about ownership and permits no deletion.
	return regexp.MustCompile(`(?:^|\s)lcg-tun(?:\s|$)`).MatchString(line) || regexp.MustCompile(`\b(?:lookup|table)\s+2022\b`).MatchString(line) || regexp.MustCompile(`^\s*(?:50|1[0-3][0-9]|90[0-4][0-9]):(?:\s|$)`).MatchString(line)
}
func rawNetwork() ([]string, error) {
	var raw []string
	for _, fam := range []string{"-4", "-6"} {
		for _, what := range []string{"rule", "route"} {
			// Numeric table names also reveal reserved table IDs when rt_tables defines aliases.
			args := []string{"-N", fam, what, "show"}
			if what == "route" {
				args = append(args, "table", "all")
			}
			out, e := run("ip", args...)
			if e != nil {
				return raw, fmt.Errorf("网络检查 ip %s %s 查询失败: %w", fam, what, e)
			}
			raw = append(raw, out)
		}
	}
	out, e := run("nft", "list", "ruleset")
	if e != nil {
		return raw, fmt.Errorf("网络检查 nft ruleset 查询失败: %w", e)
	}
	return append(raw, out), nil
}
func noReservedLinks() error {
	out, e := run("ip", "-j", "link", "show")
	if e != nil {
		return e
	}
	var links []struct {
		Name string `json:"ifname"`
	}
	if e = json.Unmarshal([]byte(out), &links); e != nil {
		return fmt.Errorf("不能读取接口列表: %w", e)
	}
	if links == nil {
		return errors.New("不能读取接口列表: 必须是 JSON 数组，不能为 null")
	}
	for _, l := range links {
		if strings.TrimSpace(l.Name) == "" {
			return errors.New("不能读取接口列表: 接口记录缺少有效 ifname")
		}
		if l.Name == "lcg-tun" {
			return errors.New("lcg-tun 接口仍存在")
		}
	}
	return nil
}

// Shared read-only gate for activation, recovery, reboot reconciliation and
// offline edits. Keep partial observations for recovery diagnostics; an
// inspection error must never be interpreted as an empty network.
func inspectReservedNetwork() ([]string, error) {
	linkErr := noReservedLinks()
	raw, e := rawNetwork()
	issues := []error{linkErr, e}
	for i, out := range raw {
		for _, line := range strings.Split(out, "\n") {
			if i < 4 && reservedNetworkLine(line) {
				issues = append(issues, fmt.Errorf("保留网络资源冲突（段 %d），归属不明时不删除，请从控制台检查: %s", i, line))
			}
			if i == 4 && regexp.MustCompile(`^\s*table\s+inet\s+lcg_go_ipv6(?:\s|\{|$)`).MatchString(line) {
				issues = append(issues, errors.New("inet lcg_go_ipv6 保留防护表仍存在"))
			}
		}
	}
	return raw, errors.Join(issues...)
}
func verifyRecoveredNetwork() error {
	report := RecoveryReport{CheckedAt: time.Now().Unix(), BootID: bootID()}
	add := func(e error) {
		if e != nil {
			report.Issues = append(report.Issues, e.Error())
		}
	}
	raw, e := inspectReservedNetwork()
	add(e)
	var snap NetworkSnapshot
	se := readJSON(snapshotFile, &snap)
	if se != nil && !os.IsNotExist(se) {
		add(se)
	}
	// Read-only comparison: never restore a complete ruleset over another program.
	for i, out := range raw {
		baseline := ""
		if se == nil && i < len(snap.Raw) {
			baseline = snap.Raw[i]
		}
		if out != baseline {
			report.Differences = append(report.Differences, fmt.Sprintf("section %d: before=%q after=%q", i, baseline, out))
		}
	}
	if se == nil {
		if snap.BootID == bootID() {
			for _, p := range snap.Probes {
				r, e := routeFor(p)
				add(e)
				if e == nil && r != p.Path {
					add(fmt.Errorf("原生管理回程改变 %s: 原 %+v 当前 %+v", p.Peer, p.Path, r))
				}
			}
		} else {
			report.Differences = append(report.Differences, "快照属于其他启动周期；跳过过期管理路由精确比较")
		}
	}
	ip, ne := nativeProbe()
	report.NativeIP = ip
	add(ne)
	if ne == nil && se == nil && snap.NativeIP != "" && snap.BootID == bootID() && ip != snap.NativeIP {
		add(fmt.Errorf("原生IPv4出口改变: 原 %s 当前 %s", snap.NativeIP, ip))
	}

	if e = writeJSON(recoveryFile, report); e != nil {
		return e
	}
	if len(report.Issues) > 0 {
		return fmt.Errorf("原生网络恢复未通过，保留恢复记录供watchdog重试；控制台检查 %s: %s", recoveryFile, strings.Join(report.Issues, "; "))
	}
	return nil
}
func ensureRecoveryAlarm() error {
	var a Alarm
	e := readJSON(alarmFile, &a)
	if e == nil && a.Kind == "recovery" {
		return nil
	}
	if e != nil && !os.IsNotExist(e) {
		return e
	}
	return writeJSON(alarmFile, Alarm{Kind: "recovery", Deadline: 1, BootID: bootID(), UptimeDeadline: uptime()})
}
func failurePolicy(s State) string {
	if s.FailurePolicy == "native" {
		return "native"
	}
	return "alert"
}

// Caller holds the global lock. Reconcile only a proven previous-boot activation
// with disabled startup and a fully stopped, residue-free current service.
func reconcileBootState(s State) (State, error) {
	if !s.Active || s.BootEnabled == nil || *s.BootEnabled {
		return s, nil
	}
	currentBoot := bootID()
	if currentBoot == "" || s.ActiveBootID == currentBoot {
		return s, nil
	}
	previousBoot := s.ActiveBootID
	var snap NetworkSnapshot
	e := readJSON(snapshotFile, &snap)
	if e != nil && !os.IsNotExist(e) {
		return s, fmt.Errorf("开机状态协调不能读取快照，请 recover: %w", e)
	}
	if e == nil {
		// A current-boot snapshot may belong to a manual service activation.
		if snap.BootID == currentBoot {
			return s, nil
		}
		if previousBoot == "" {
			previousBoot = snap.BootID // migration from rc3
		}
	}
	if previousBoot == "" || running() {
		return s, nil
	}
	for _, path := range []string{journalFile, alarmFile, guardFile} {
		if _, e = os.Stat(path); e == nil {
			return s, errors.New("开机状态协调发现恢复/防护记录，请先 recover")
		} else if !os.IsNotExist(e) {
			return s, e
		}
	}
	if !stopped() {
		return s, errors.New("开机状态协调无法证明代理服务已停止，请检查服务或 recover")
	}
	enabled, e := bootEnabled()
	if e != nil {
		return s, e
	}
	if enabled {
		return s, errors.New("当前自启与已保存策略不一致，拒绝自动协调；请检查服务或 recover")
	}
	if _, e = inspectReservedNetwork(); e != nil {
		return s, fmt.Errorf("开机状态协调未通过，请 recover: %w", e)
	}
	// Health evidence is advisory; reset it before publishing inactive state so
	// a failed state write is retried without leaving an inactive stale alert.
	if e = writeJSON(healthFile, HealthRecord{BootID: currentBoot, Node: s.Selected, ExpectedIP: s.LastExitIP}); e != nil {
		return s, e
	}
	next := s
	next.Active, next.ActiveBootID = false, ""
	if e = persistState(next); e != nil {
		return s, e
	}
	fmt.Fprintln(os.Stderr, "开机状态已协调：代理未自启且服务/网络无残留，旧运行状态和健康告警已清除。")
	return next, nil
}
func getMutableState() (State, error) {
	s, e := getState()
	if e != nil {
		return s, e
	}
	return reconcileBootState(s)
}
func healthCheck() error {
	return withLock(func() error {
		for _, f := range []string{journalFile, alarmFile} {
			if _, e := os.Stat(f); e == nil {
				return nil
			} else if !os.IsNotExist(e) {
				return e
			}
		}
		s, e := getMutableState()
		if e != nil {
			return e
		}
		if !s.Active {
			return nil
		}
		var h HealthRecord
		e = readJSON(healthFile, &h)
		if e != nil && !os.IsNotExist(e) {
			return e
		}
		now := uptime()
		if h.Node != s.Selected || h.ExpectedIP != s.LastExitIP {
			h.Failures = 0
			h.LastCheck = 0
		}
		if h.BootID == bootID() && h.LastCheck > 0 && now-h.LastCheck < 30 {
			return nil
		}
		if h.BootID != bootID() {
			h.Failures = 0
		}
		h.BootID = bootID()
		h.Node = s.Selected
		h.ExpectedIP = s.LastExitIP
		h.LastCheck = now
		if s.LastExitIP == "" {
			e = errors.New("缺少出口基线，请 disable / enable 后重新确认")
		} else {
			e = probeHost(s.LastExitIP)
		}
		if e == nil {
			h.Failures = 0
			h.Error = ""
			h.Alert = false
			h.LastSuccess = time.Now().Unix()
			h.LastSuccessIP = s.LastExitIP
		} else {
			h.Failures++
			h.Error = e.Error()
			h.Alert = h.Failures >= 3
		}
		if e = writeJSON(healthFile, h); e != nil {
			return e
		}
		if !h.Alert {
			return nil
		}
		fmt.Fprintf(os.Stderr, "健康告警：连续%d次失败，策略=%s: %s\n", h.Failures, failurePolicy(s), h.Error)
		if failurePolicy(s) != "native" {
			return nil
		}
		// Native fallback is opt-in and goes through the same verified recovery path.
		if e = ensureRecoveryAlarm(); e != nil {
			return e
		}
		if e = stopNetwork(); e != nil {
			return e
		}
		return finishRecovery(s)
	})
}
func setHealthPolicy(policy string) error {
	if policy != "alert" && policy != "native" {
		return errors.New("用法: lcg health-policy alert|native")
	}
	return withLock(func() error {
		for _, f := range []string{journalFile, alarmFile} {
			if _, e := os.Stat(f); e == nil {
				return errors.New("先 confirm / recover 完成待处理事务")
			} else if !os.IsNotExist(e) {
				return e
			}
		}
		s, e := getState()
		if e != nil {
			return e
		}
		s.FailurePolicy = policy
		if e = persistState(s); e != nil {
			return e
		}
		fmt.Println("健康故障策略:", policy, "（native 会在连续3次失败后停用代理并恢复原生出口）")
		return nil
	})
}

func watchdogReady() error {
	if isAlpine() {
		_, e := run("rc-service", "lcg-go-watchdog", "status")
		return e
	}
	_, e := run("systemctl", "is-active", "--quiet", "lcg-go-watchdog.service")
	return e
}
func arm() error {
	if e := watchdogReady(); e != nil {
		return fmt.Errorf("独立回滚服务未运行，拒绝启用: %w", e)
	}
	tok, e := token()
	if e != nil {
		return e
	}
	return writeJSON(alarmFile, Alarm{Token: tok, Deadline: time.Now().Add(time.Duration(secondsRollback) * time.Second).Unix(), BootID: bootID(), UptimeDeadline: uptime() + int64(secondsRollback)})
}
func confirm() error { return removeIfExists(alarmFile) }

// Only call after stopped/network verification, or the clean inactive gate.
// Keep the baseline and pending records until inactive state is durable.
func finishRecovery(s State) error {
	s.Active, s.ActiveBootID = false, ""
	if e := persistState(s); e != nil {
		return e
	}
	if e := removeIfExists(snapshotFile); e != nil {
		return e
	}
	if e := removeIfExists(journalFile); e != nil {
		return e
	}
	return confirm()
}
func expired(a Alarm) bool {
	if a.BootID != "" && a.BootID != bootID() {
		return true
	}
	if a.UptimeDeadline > 0 {
		return uptime() >= a.UptimeDeadline
	}
	return time.Now().Unix() >= a.Deadline
}
func stopped() bool {
	if isAlpine() {
		out, e := run("rc-service", serviceName, "status")
		return e != nil && (strings.Contains(out, "stopped") || strings.Contains(out, "crashed"))
	}
	out, e := run("systemctl", "show", serviceName, "--property=ActiveState", "--value")
	return e == nil && (strings.TrimSpace(out) == "inactive" || strings.TrimSpace(out) == "failed")
}
func stopNetwork() error {
	stopErr := service("stop")
	if !stopped() {
		return errors.Join(stopErr, errors.New("未能确认代理已停止，保留恢复记录"))
	}
	// A failed ExecStopPost is retried explicitly below.
	e := errors.Join(boot("disable"), guardDown())
	if e != nil {
		return e
	}
	return verifyRecovery()
}
func rollbackCheck() error {
	return withLock(func() error {
		var tx Transaction
		txErr := readJSON(journalFile, &tx)
		var pending Alarm
		pendingErr := readJSON(alarmFile, &pending)
		if pendingErr != nil && !os.IsNotExist(pendingErr) {
			return pendingErr
		}
		if txErr == nil && tx.Committed && (os.IsNotExist(pendingErr) || pending.Kind != "recovery") {
			if e := confirm(); e != nil {
				return e
			}
			return removeIfExists(journalFile)
		}
		if txErr == nil && tx.Kind == "offline" && !tx.Committed {
			if e := offlineSafe(tx.OldState); e != nil {
				return e
			}
			if e := restoreFiles(tx); e != nil {
				return e
			}
			return removeIfExists(journalFile)
		}
		var a Alarm
		e := readJSON(alarmFile, &a)
		if os.IsNotExist(e) && os.IsNotExist(txErr) {
			return nil
		}
		if e != nil && !os.IsNotExist(e) {
			return e
		}
		if e == nil && !expired(a) {
			return nil
		}
		if e = stopNetwork(); e != nil {
			return e
		}
		if txErr == nil && !tx.Committed {
			if e = restoreFiles(tx); e != nil {
				return e
			}
		} else if txErr != nil && !os.IsNotExist(txErr) {
			return txErr
		}
		s, e := getState()
		if e != nil {
			return e
		}
		return finishRecovery(s)
	})
}
func watchdogLoop() error {
	for {
		if e := rollbackCheck(); e != nil {
			fmt.Fprintln(os.Stderr, "watchdog:", e)
		}
		if e := healthCheck(); e != nil {
			fmt.Fprintln(os.Stderr, "watchdog health:", e)
		}
		time.Sleep(2 * time.Second)
	}
}
func rollbackWorker(tok string) error { return rollbackCheck() } // legacy CLI; no detached process
func verifySelection(id string) error {
	v, e := api("GET", "/proxies/exit", nil)
	if e != nil {
		return e
	}
	if v["now"] != "n-"+id {
		return errors.New("运行中selector与预期节点不一致")
	}
	return nil
}
func dnsCheck() error {
	// Ask the TUN DNS listener directly, so the check cannot be answered by the native resolver.
	msg := []byte{0x4c, 0x43, 1, 0, 0, 1, 0, 0, 0, 0, 0, 0, 4, 'a', 'p', 'i', '4', 5, 'i', 'p', 'i', 'f', 'y', 3, 'o', 'r', 'g', 0, 0, 1, 0, 1}
	c, e := net.DialTimeout("udp4", "172.19.77.2:53", 5*time.Second)
	if e != nil {
		return e
	}
	defer c.Close()
	_ = c.SetDeadline(time.Now().Add(8 * time.Second))
	if _, e = c.Write(msg); e != nil {
		return e
	}
	b := make([]byte, 4096)
	n, e := c.Read(b)
	if e != nil {
		return e
	}
	if n < 12 || b[0] != 0x4c || b[1] != 0x43 || b[2]&0x80 == 0 || b[3]&15 != 0 || int(b[6])<<8|int(b[7]) == 0 {
		return errors.New("TUN DoH解析失败")
	}
	return nil
}
func verifyHost(expected string) error {
	out, e := run("curl", "--noproxy", "*", "-4", "--fail", "--silent", "--show-error", "--max-time", "12", "https://api4.ipify.org")
	if e != nil {
		return fmt.Errorf("宿主机出口检测失败: %w", e)
	}
	actual := strings.TrimSpace(out)
	if actual != expected {
		return fmt.Errorf("宿主机出口 %s 与代理预检 %s 不一致", actual, expected)
	}
	if e = dnsCheck(); e != nil {
		return fmt.Errorf("代理DoH验证失败: %w", e)
	}
	if out, e = run("curl", "--noproxy", "*", "-6", "--fail", "--silent", "--show-error", "--max-time", "5", "https://api6.ipify.org"); e == nil {
		return fmt.Errorf("检测到非预期IPv6公网出口: %s", strings.TrimSpace(out))
	}
	return verifyRoutes()
}
func beginTransaction(s State, kind string, bootPolicy *bool) (Transaction, error) {
	if kind != "enable" && kind != "upgrade" && kind != "switch" {
		return Transaction{}, errors.New("无效在线事务类型")
	}
	if _, e := os.Stat(journalFile); e == nil {
		return Transaction{}, errors.New("存在未恢复事务，请执行 lcg recover")
	}
	if _, e := os.Stat(alarmFile); e == nil {
		return Transaction{}, errors.New("存在待确认启动，请先 confirm 或 disable")
	}
	b, e := os.ReadFile(configFile)
	exists := e == nil
	if e != nil && !os.IsNotExist(e) {
		return Transaction{}, e
	}
	tx := Transaction{Kind: kind, OldState: s, OldConfig: b, HadConfig: exists, WasRunning: running(), BootEnabled: bootPolicy}
	if e = writeJSON(journalFile, tx); e != nil {
		return tx, e
	}
	if e = arm(); e != nil {
		return tx, errors.Join(e, removeIfExists(journalFile))
	}
	return tx, nil
}
func restoreFiles(tx Transaction) error {
	var e error
	if tx.HadConfig {
		e = atomic(configFile, tx.OldConfig)
	} else {
		e = removeIfExists(configFile)
	}
	return errors.Join(e, persistState(tx.OldState))
}
func finishTransaction(tx Transaction) (bool, error) {
	tx.Committed = true
	if e := persistJournal(tx); e != nil {
		// atomic may have published the marker before its directory fsync failed.
		// A visible committed journal must never trigger rollback of its runtime/boot policy.
		var published Transaction
		readErr := readJSON(journalFile, &published)
		return readErr == nil && published.Committed, errors.Join(e, readErr)
	}
	// Cleanup cannot undo an already committed selection. Watchdog retries it even without an alarm.
	if e := confirm(); e != nil {
		return true, e
	}
	return true, removeIfExists(journalFile)
}
func rollbackSwitch(tx Transaction, cause error) error {
	var runtimeErr error
	if tx.WasRunning {
		_, runtimeErr = api("PUT", "/proxies/exit", map[string]string{"name": "n-" + tx.OldState.Selected})
		if runtimeErr == nil {
			runtimeErr = verifySelection(tx.OldState.Selected)
		}
	}
	fileErr := restoreFiles(tx)
	if runtimeErr != nil || fileErr != nil {
		// Leave journal and alarm for independent recovery; do not report a completed rollback.
		return errors.Join(cause, runtimeErr, fileErr, errors.New("恢复未完成，独立回滚将停用网络；可执行 lcg recover"))
	}
	return errors.Join(cause, confirm(), removeIfExists(journalFile))
}
func enable() error {
	return enableWithPolicy("enable", true)
}
func enableWithPolicy(kind string, bootPolicy bool) error {
	return withLock(func() error {
		if running() {
			return errors.New("代理已运行，请先停止")
		}
		s, e := getState()
		if e != nil {
			return e
		}
		if e = validateState(s); e != nil {
			return e
		}
		if bootPolicy && len(s.SSHClients) == 0 {
			return errors.New("开启自启前必须保存管理IP；请先 lcg protect SSH_PORT CLIENT_IP，开机时不能依赖现有SSH会话")
		}
		var selected *Node
		for i := range s.Nodes {
			if s.Nodes[i].ID == s.Selected {
				selected = &s.Nodes[i]
			}
		}
		if selected == nil {
			return errors.New("没有选中的节点")
		}
		expected, e := probeNode(*selected)
		if e != nil {
			return e
		}
		b, e := candidateConfig(s)
		if e != nil {
			return e
		}
		s.Active = false
		tx, e := beginTransaction(s, kind, &bootPolicy)
		if e != nil {
			return e
		}
		fail := func(cause error) error {
			cleanup := stopNetwork()
			if cleanup != nil {
				return errors.Join(cause, cleanup)
			}
			restore := restoreFiles(tx)
			if restore != nil {
				return errors.Join(cause, restore)
			}
			if e := removeIfExists(snapshotFile); e != nil {
				return errors.Join(cause, e)
			}
			return errors.Join(cause, confirm(), removeIfExists(journalFile))
		}
		if e = boot("disable"); e != nil {
			return fail(e)
		}
		if e = atomic(configFile, b); e != nil {
			return fail(e)
		}
		if e = service("start"); e != nil {
			return fail(e)
		}
		ready := false
		for i := 0; i < 16; i++ {
			if running() {
				ready = true
				break
			}
			time.Sleep(500 * time.Millisecond)
		}
		if !ready {
			return fail(errors.New("sing-box 控制API不可用"))
		}
		if e = verifySelection(s.Selected); e != nil {
			return fail(e)
		}
		if e = probeHost(expected); e != nil {
			return fail(e)
		}
		s.LastExitIP = expected
		s.Active = true
		s.BootEnabled = &bootPolicy
		s.ActiveBootID = bootID()
		if e = persistState(s); e != nil {
			return fail(e)
		}
		tx.Ready = true
		if e = writeJSON(journalFile, tx); e != nil {
			return fail(e)
		}
		// Keep the uncommitted transaction and alarm until the administrator confirms new SSH.
		fmt.Println("已临时启动；180秒内在新SSH连接执行 lcg confirm。独立服务负责超时恢复。")
		return nil
	})
}
func desiredStartup(s State) bool {
	// Previously confirmed releases always enabled startup and had no explicit flag.
	return s.BootEnabled == nil || *s.BootEnabled
}
func validateConfirmation(s State) error {
	if e := validateState(s); e != nil {
		return e
	}
	if !s.Active {
		return errors.New("持久化状态未启用，不能确认；请 recover")
	}
	if desiredStartup(s) && len(s.SSHClients) == 0 {
		return errors.New("缺少持久管理IP，不能确认开启自启；请停用后执行 lcg protect SSH_PORT CLIENT_IP")
	}
	ip, e := netip.ParseAddr(s.LastExitIP)
	if e != nil || !ip.Is4() {
		return errors.New("缺少已验证的 IPv4 出口，不能确认；请 recover")
	}
	if e = verifySelection(s.Selected); e != nil {
		return e
	}
	match, e := configMatches(s)
	if e != nil {
		return e
	}
	if !match {
		return errors.New("持久化配置与状态不一致，请 recover / repair")
	}
	if e = probeHost(s.LastExitIP); e != nil {
		return e
	}
	return verifyRoutes()
}
func confirmEnable() error {
	fmt.Fprintln(os.Stderr, "警告：lcg confirm 无法验证本次命令是否来自独立的新SSH连接。\n原SSH仍可用不代表能重新登录；请先另开 SSH 登录验证，再确认。确认将取消180秒回滚；请保留带外救援控制台。")
	return withLock(func() error {
		if !running() {
			return errors.New("服务未运行，无法确认")
		}
		var a Alarm
		e := readJSON(alarmFile, &a)
		if os.IsNotExist(e) {
			s, err := getState()
			if err != nil {
				return err
			}
			enabled, err := bootEnabled()
			if err != nil {
				return err
			}
			if enabled != desiredStartup(s) {
				return errors.New("无待确认任务，但运行/持久化/自启状态不一致；先 disable 后 enable")
			}
			if _, err = os.Stat(journalFile); !os.IsNotExist(err) {
				return errors.New("恢复事务记录尚未清理，不能报确认完成")
			}
			if err = validateConfirmation(s); err != nil {
				return err
			}
			fmt.Println("已确认，节点、配置、出口、管理回程及开机启动策略一致。无需重复确认。")
			return nil
		}
		if e != nil {
			return e
		}
		if a.Kind != "" || expired(a) {
			return errors.New("确认超时，等待回滚或执行 disable")
		}
		var tx Transaction
		if e = readJSON(journalFile, &tx); e != nil {
			return e
		}
		if (tx.Kind != "enable" && tx.Kind != "upgrade") || !tx.Ready || tx.WasRunning || tx.BootEnabled == nil {
			return errors.New("未完成的切换、旧版或未就绪事务不能确认；请执行 lcg recover")
		}
		s, e := getState()
		if e != nil {
			return e
		}
		if desiredStartup(s) != *tx.BootEnabled || (tx.Kind == "enable" && !*tx.BootEnabled) {
			return errors.New("事务与持久化开机启动策略不一致；请 recover")
		}
		if e = validateConfirmation(s); e != nil {
			return e
		}
		if expired(a) {
			return errors.New("验证期间确认超时，请 recover")
		}
		previousBoot, e := bootEnabled()
		if e != nil {
			return e
		}
		startupOp := func(enabled bool) string {
			if enabled {
				return "enable"
			}
			return "disable"
		}
		if e = boot(startupOp(*tx.BootEnabled)); e != nil {
			return errors.Join(e, boot(startupOp(previousBoot)))
		}
		if expired(a) {
			return errors.Join(errors.New("开机启动操作完成时确认已超时，请 recover"), boot(startupOp(previousBoot)))
		}
		if committed, err := finishTransaction(tx); err != nil {
			if committed {
				return fmt.Errorf("确认提交标记已发布，同步或清理失败；恢复记录保留待重试: %w", err)
			}
			return errors.Join(err, boot(startupOp(previousBoot)))
		}
		fmt.Printf("确认成功；开机启动: %v（升级保留原策略）。\n", *tx.BootEnabled)
		return nil
	})
}
func disable() error {
	return withLock(func() error {
		var offline Transaction
		if e := readJSON(journalFile, &offline); e == nil && offline.Kind == "offline" && !offline.Committed {
			if e = offlineSafe(offline.OldState); e != nil {
				return e
			}
			if e = restoreFiles(offline); e != nil {
				return e
			}
			return removeIfExists(journalFile)
		}
		s, e := getState()
		// An unreadable state only disqualifies the fast path. Explicit
		// recovery must still stop the service and try the durable journal.
		clean := e == nil && !s.Active && stopped()
		for _, path := range []string{guardFile, alarmFile, journalFile} {
			if _, err := os.Stat(path); err == nil {
				clean = false
			} else if !os.IsNotExist(err) {
				clean = false
			}
		}
		if clean {
			if _, err := inspectReservedNetwork(); err == nil {
				// No active transaction/network: stale snapshots and an external
				// IP service outage must not manufacture a new recovery alarm.
				if err = boot("disable"); err != nil {
					return err
				}
				return finishRecovery(s)
			}
		}
		if e := ensureRecoveryAlarm(); e != nil {
			return e
		}
		if e := stopNetwork(); e != nil {
			return e
		}
		var tx Transaction
		e = readJSON(journalFile, &tx)
		if e == nil && !tx.Committed {
			if e = restoreFiles(tx); e != nil {
				return e
			}
		} else if e != nil && !os.IsNotExist(e) {
			return e
		}
		s, e = getState()
		if e != nil {
			return e
		}
		return finishRecovery(s)
	})
}
func switchNode(id string) error {
	return withLock(func() error {
		s, e := getMutableState()
		if e != nil {
			return e
		}
		var n *Node
		for i := range s.Nodes {
			if s.Nodes[i].ID == id {
				n = &s.Nodes[i]
			}
		}
		if n == nil {
			return errors.New("没有该节点")
		}
		if s.Selected == id {
			return nil
		}
		expected, e := probeNode(*n)
		if e != nil {
			return fmt.Errorf("目标节点预检失败，未切换: %w", e)
		}
		next := s
		next.Selected = id
		next.LastExitIP = expected
		if !running() {
			if e = commitOffline(s, next); e != nil {
				return e
			}
			fmt.Println("离线选择已保存:", id)
			return nil
		}
		b, e := candidateConfig(next)
		if e != nil {
			return e
		}
		tx, e := beginTransaction(s, "switch", nil)
		if e != nil {
			return e
		}
		fail := func(cause error) error { return rollbackSwitch(tx, cause) }
		if tx.WasRunning {
			if _, e = api("PUT", "/proxies/exit", map[string]string{"name": "n-" + id}); e != nil {
				return fail(e)
			}
			if e = verifySelection(id); e != nil {
				return fail(e)
			}
			if e = probeHost(expected); e != nil {
				return fail(e)
			}
		}
		if e = atomic(configFile, b); e != nil {
			return fail(e)
		}
		if e = persistState(next); e != nil {
			return fail(e)
		}
		if committed, err := finishTransaction(tx); err != nil {
			if committed {
				return fmt.Errorf("节点已切换并持久化，恢复记录清理待重试: %w", err)
			}
			return fail(err)
		}
		fmt.Println("切换成功：", id, "出口IP:", expected)
		return nil
	})
}

var deleteConfig = removeIfExists

func configMatches(s State) (bool, error) {
	if len(s.Nodes) == 0 {
		_, e := os.Stat(configFile)
		if os.IsNotExist(e) {
			return true, nil
		}
		if e != nil {
			return false, e
		}
		return false, nil
	}
	if e := ensureSecret(); e != nil {
		return false, e
	}
	sec, e := os.ReadFile(secretFile)
	if e != nil {
		return false, e
	}
	expected, e := makeConfig(s, strings.TrimSpace(string(sec)))
	if e != nil {
		return false, e
	}
	actual, e := os.ReadFile(configFile)
	if os.IsNotExist(e) {
		return false, nil
	}
	if e != nil {
		return false, e
	}
	var a, b interface{}
	if json.Unmarshal(actual, &a) != nil {
		return false, nil
	}
	if e = json.Unmarshal(expected, &b); e != nil {
		return false, e
	}
	aa, _ := json.Marshal(a)
	bb, _ := json.Marshal(b)
	return bytes.Equal(aa, bb), nil
}
func startupAllowed() error {
	var a Alarm
	ae := readJSON(alarmFile, &a)
	if ae != nil && !os.IsNotExist(ae) {
		return ae
	}
	if ae == nil && a.Kind != "" {
		return errors.New("恢复告警尚未完成，拒绝启动；先执行 lcg recover")
	}
	var tx Transaction
	e := readJSON(journalFile, &tx)
	if e != nil && !os.IsNotExist(e) {
		return e
	}
	if e == nil && !tx.Committed {
		if (tx.Kind != "enable" && tx.Kind != "upgrade") || tx.WasRunning || tx.Ready || ae != nil || expired(a) {
			return errors.New("未完成/待确认事务，拒绝再次启动；先执行 lcg recover")
		}
	} else if os.IsNotExist(e) && ae == nil {
		return errors.New("待处理告警缺少启动事务，拒绝启动；先执行 lcg recover")
	}
	return nil
}
func startupConfig(s State) error {
	if e := startupAllowed(); e != nil {
		return e
	}
	match, e := configMatches(s)
	if e != nil {
		return e
	}
	if match {
		return nil
	}
	if len(s.Nodes) == 0 {
		return errors.New("无节点但旧配置残留；先 repair / recover")
	}
	return generate(s)
}
func offlineSafe(s State) error {
	if s.Active {
		return errors.New("持久状态仍为启用，先 disable / recover；API失联不能视为已停止")
	}
	if !stopped() {
		return errors.New("未确认代理服务已停止，拒绝离线配置修改/恢复")
	}
	if _, e := os.Stat(guardFile); e == nil {
		return errors.New("仍有网络保护记录，先 recover")
	} else if !os.IsNotExist(e) {
		return e
	}
	_, e := inspectReservedNetwork()
	return e
}
func commitOffline(old, next State) error {
	if e := offlineSafe(old); e != nil {
		return e
	}
	if e := validateState(next); e != nil {
		return e
	}
	if _, e := os.Stat(journalFile); e == nil {
		return errors.New("存在未恢复事务，先 recover")
	} else if !os.IsNotExist(e) {
		return e
	}
	if _, e := os.Stat(alarmFile); e == nil {
		return errors.New("存在待确认操作，先 confirm / recover")
	} else if !os.IsNotExist(e) {
		return e
	}
	var candidate []byte
	var e error
	if len(next.Nodes) > 0 {
		candidate, e = candidateConfig(next)
		if e != nil {
			return e
		}
	}
	oldConfig, e := os.ReadFile(configFile)
	exists := e == nil
	if e != nil && !os.IsNotExist(e) {
		return e
	}
	tx := Transaction{Kind: "offline", OldState: old, OldConfig: oldConfig, HadConfig: exists}
	if e = writeJSON(journalFile, tx); e != nil {
		return e
	}
	rollback := func(cause error) error {
		restoreErr := restoreFiles(tx)
		if restoreErr != nil {
			return errors.Join(cause, restoreErr)
		}
		return errors.Join(cause, removeIfExists(journalFile))
	}
	if len(next.Nodes) == 0 {
		e = deleteConfig(configFile)
	} else {
		e = atomic(configFile, candidate)
	}
	if e != nil {
		return rollback(e)
	}
	if e = persistState(next); e != nil {
		return rollback(e)
	}
	if committed, err := finishTransaction(tx); err != nil {
		if committed {
			return fmt.Errorf("离线修改已提交，日志清理待重试: %w", err)
		}
		return rollback(err)
	}
	return nil
}
func bootEnabled() (bool, error) {
	if isAlpine() {
		out, e := run("rc-update", "show", "default")
		if e != nil {
			return false, e
		}
		for _, l := range strings.Split(out, "\n") {
			f := strings.Fields(l)
			if len(f) > 0 && f[0] == serviceName {
				return true, nil
			}
		}
		return false, nil
	}
	out, e := run("systemctl", "is-enabled", serviceName)
	v := strings.TrimSpace(out)
	if v == "enabled" {
		return true, nil
	}
	if v == "disabled" || v == "static" || v == "masked" {
		return false, nil
	}
	if e != nil {
		return false, e
	}
	return false, fmt.Errorf("无法识别自启状态: %q", v)
}

func addNode(n Node) error {
	return withLock(func() error {
		if running() {
			return errors.New("添加节点需先 disable，避免意外重启影响 SSH")
		}
		if e := validNode(n); e != nil {
			return e
		}
		s, e := getMutableState()
		if e != nil {
			return e
		}
		for _, v := range s.Nodes {
			if v.ID == n.ID {
				return errors.New("节点ID重复")
			}
		}
		ip, e := probeNode(n)
		if e != nil {
			return fmt.Errorf("节点测试失败，不保存: %w", e)
		}
		old := s
		s.Nodes = append(append([]Node{}, s.Nodes...), n)
		if s.Selected == "" {
			s.Selected = n.ID
		}
		if e = commitOffline(old, s); e != nil {
			return e
		}
		fmt.Println("节点保存成功，出口IP:", ip)
		return nil
	})
}
func removeNode(id string) error {
	return withLock(func() error {
		if running() {
			return errors.New("删除节点前先 disable")
		}
		s, e := getMutableState()
		if e != nil {
			return e
		}
		newNodes := []Node{}
		for _, n := range s.Nodes {
			if n.ID != id {
				newNodes = append(newNodes, n)
			}
		}
		if len(newNodes) == len(s.Nodes) {
			return errors.New("节点不存在")
		}
		old := s
		s.Nodes = newNodes
		if s.Selected == id {
			s.LastExitIP = ""
			if len(s.Nodes) > 0 {
				s.Selected = s.Nodes[0].ID
			} else {
				s.Selected = ""
			}
		}
		return commitOffline(old, s)
	})
}
func repair() error {
	return withLock(func() error {
		s, e := getMutableState()
		if e != nil {
			return e
		}
		if e = offlineSafe(s); e != nil {
			return e
		}
		if _, e = os.Stat(journalFile); !os.IsNotExist(e) {
			return errors.New("先 recover 完成旧事务，再 repair")
		}
		if e = generate(s); e != nil {
			return e
		}
		fmt.Println("配置已重建并由 sing-box check 检查。不会自动重启正在运行的代理。")
		return nil
	})
}
func protect(port int, client string) error {
	return withLock(func() error {
		if running() {
			return errors.New("修改SSH保护前必须 disable")
		}
		s, e := getMutableState()
		if e != nil {
			return e
		}
		if port < 1 || port > 65535 {
			return errors.New("SSH端口无效")
		}
		old := s
		s.SSHPorts = []int{port}
		if strings.EqualFold(client, "none") {
			s.SSHClients = nil
		} else if client != "" {
			ip, e := netip.ParseAddr(client)
			if e != nil {
				return e
			}
			ip = ip.Unmap().WithZone("")
			s.SSHClients = []string{netip.PrefixFrom(ip, ip.BitLen()).String()}
		}
		if e = validateState(s); e != nil {
			return e
		}
		return commitOffline(old, s)
	})
}
func configureBot(tok, id string) error {
	if e := watchdogReady(); e != nil {
		return fmt.Errorf("请先启动独立回滚服务: %w", e)
	}
	if !regexp.MustCompile(`^\d+:[A-Za-z0-9_-]+$`).MatchString(tok) {
		return errors.New("Telegram Token 格式不正确")
	}
	v, e := strconv.ParseInt(id, 10, 64)
	if e != nil || v <= 0 {
		return errors.New("Telegram User ID 必须是正整数")
	}
	if e = writeJSON(telegramFile, Telegram{Token: tok, UserID: v}); e != nil {
		return e
	}
	if e = botBoot("enable"); e != nil {
		return e
	}
	return botService("restart")
}
func controlSocket(network, address string, raw syscall.RawConn) error {
	var socketErr error
	e := raw.Control(func(fd uintptr) {
		socketErr = syscall.SetsockoptInt(int(fd), syscall.SOL_SOCKET, syscall.SO_MARK, controlMark)
	})
	return errors.Join(e, socketErr)
}
func nativeDialer() *net.Dialer {
	resolver := &net.Resolver{PreferGo: true, Dial: func(ctx context.Context, network, address string) (net.Conn, error) {
		d := net.Dialer{Timeout: 8 * time.Second, Control: controlSocket}
		dnsNetwork := "udp4"
		if strings.HasPrefix(network, "tcp") {
			dnsNetwork = "tcp4"
		}
		return d.DialContext(ctx, dnsNetwork, "1.1.1.1:53")
	}}
	return &net.Dialer{Timeout: 10 * time.Second, Control: controlSocket, Resolver: resolver}
}

var telegramClient = &http.Client{Transport: &http.Transport{Proxy: nil, DialContext: func(ctx context.Context, network, address string) (net.Conn, error) {
	return nativeDialer().DialContext(ctx, "tcp4", address)
}}, Timeout: 37 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}

func redactTelegram(err error, tok string) error {
	if err == nil {
		return nil
	}
	return errors.New(strings.ReplaceAll(err.Error(), tok, "[REDACTED]"))
}
func tgRequest(cfg Telegram, method string, body interface{}) (json.RawMessage, error) {
	if !regexp.MustCompile(`^[A-Za-z]+$`).MatchString(method) {
		return nil, errors.New("Telegram method无效")
	}
	b, e := json.Marshal(body)
	if e != nil {
		return nil, redactTelegram(e, cfg.Token)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 37*time.Second)
	defer cancel()
	r, e := http.NewRequestWithContext(ctx, "POST", "https://api.telegram.org/bot"+cfg.Token+"/"+method, bytes.NewReader(b))
	if e != nil {
		return nil, redactTelegram(e, cfg.Token)
	}
	r.Header.Set("Content-Type", "application/json")
	res, e := telegramClient.Do(r)
	if e != nil {
		return nil, redactTelegram(e, cfg.Token)
	}
	defer res.Body.Close()
	raw, e := io.ReadAll(io.LimitReader(res.Body, 1<<20))
	if e != nil {
		return nil, redactTelegram(e, cfg.Token)
	}
	var out struct {
		OK          bool            `json:"ok"`
		Description string          `json:"description"`
		Result      json.RawMessage `json:"result"`
	}
	if e = json.Unmarshal(raw, &out); e != nil {
		return nil, redactTelegram(e, cfg.Token)
	}
	if res.StatusCode != 200 || !out.OK {
		return nil, redactTelegram(fmt.Errorf("Telegram %s HTTP %d: %s", method, res.StatusCode, out.Description), cfg.Token)
	}
	return out.Result, nil
}

type TelegramProgress struct {
	Bot    string `json:"bot"`
	Offset int64  `json:"offset"`
}

func botFingerprint(cfg Telegram) string {
	sum := sha256.Sum256([]byte(cfg.Token))
	return hex.EncodeToString(sum[:])
}
func telegramOffset(cfg Telegram) (int64, error) {
	var p TelegramProgress
	e := readJSON(progressFile, &p)
	if os.IsNotExist(e) {
		return 0, nil
	}
	if e != nil {
		return 0, e
	}
	if p.Bot != botFingerprint(cfg) {
		return 0, nil
	}
	return p.Offset, nil
}
func claimUpdate(cfg Telegram, id int64) (bool, error) {
	claimed := false
	e := withLock(func() error {
		offset, e := telegramOffset(cfg)
		if e != nil {
			return e
		}
		if id < offset {
			return nil
		}
		if e = writeJSON(progressFile, TelegramProgress{Bot: botFingerprint(cfg), Offset: id + 1}); e != nil {
			return e
		}
		claimed = true
		return nil
	})
	return claimed, e
}
func botLoop() error {
	for {
		var cfg Telegram
		if e := readJSON(telegramFile, &cfg); e != nil || cfg.Token == "" {
			time.Sleep(5 * time.Second)
			continue
		}
		offset, e := telegramOffset(cfg)
		if e != nil {
			return fmt.Errorf("Telegram进度读取失败，停止执行指令: %w", e)
		}
		raw, e := tgRequest(cfg, "getUpdates", map[string]interface{}{"offset": offset, "timeout": 20, "allowed_updates": []string{"message", "callback_query"}})
		if e != nil {
			fmt.Fprintln(os.Stderr, "bot:", e)
			time.Sleep(5 * time.Second)
			continue
		}
		var updates []struct {
			UpdateID int64 `json:"update_id"`
			Message  *struct {
				Text string `json:"text"`
				From struct {
					ID int64 `json:"id"`
				} `json:"from"`
				Chat struct {
					ID   int64  `json:"id"`
					Type string `json:"type"`
				} `json:"chat"`
			} `json:"message"`
			Callback *struct {
				ID   string `json:"id"`
				Data string `json:"data"`
				From struct {
					ID int64 `json:"id"`
				} `json:"from"`
				Message struct {
					Chat struct {
						ID   int64  `json:"id"`
						Type string `json:"type"`
					} `json:"chat"`
				} `json:"message"`
			} `json:"callback_query"`
		}
		if e = json.Unmarshal(raw, &updates); e != nil {
			continue
		}
		for _, u := range updates {
			claimed, claimErr := claimUpdate(cfg, u.UpdateID)
			if claimErr != nil {
				return fmt.Errorf("Telegram进度保存失败，未执行指令: %w", claimErr)
			}
			if !claimed {
				continue
			}
			var uid, chatID int64
			var typ, txt string
			if u.Message != nil {
				uid = u.Message.From.ID
				chatID = u.Message.Chat.ID
				typ = u.Message.Chat.Type
				txt = strings.TrimSpace(u.Message.Text)
			}
			if u.Callback != nil {
				uid = u.Callback.From.ID
				chatID = u.Callback.Message.Chat.ID
				typ = u.Callback.Message.Chat.Type
				txt = u.Callback.Data
				_, _ = tgRequest(cfg, "answerCallbackQuery", map[string]string{"callback_query_id": u.Callback.ID})
			}
			if uid != cfg.UserID || chatID != cfg.UserID || typ != "private" {
				continue
			}
			ans := ""
			switch {
			case txt == "/help" || txt == "/start":
				ans = "LCG Go 指令：\n/status 状态\n/nodes 节点按钮\n/enable 启动（180秒确认）\n/disable 停止\n启动确认必须在新SSH连接中执行 lcg confirm；Telegram 无法证明 SSH 可用。"
			case txt == "/status":
				ans = status()
			case txt == "/nodes":
				s, _ := getState()
				keyboard := [][]map[string]string{}
				for _, n := range s.Nodes {
					keyboard = append(keyboard, []map[string]string{{"text": n.ID + " / " + n.Protocol, "callback_data": "s:" + n.ID}})
				}
				_, _ = tgRequest(cfg, "sendMessage", map[string]interface{}{"chat_id": cfg.UserID, "text": "选择节点：", "reply_markup": map[string]interface{}{"inline_keyboard": keyboard}})
				continue
			case strings.HasPrefix(txt, "s:"):
				err := switchNode(strings.TrimPrefix(txt, "s:"))
				if err != nil {
					ans = "切换失败：" + err.Error()
				} else {
					ans = "节点切换成功"
				}
			case txt == "/enable":
				if e = enable(); e != nil {
					ans = "启动失败：" + e.Error()
				} else {
					ans = "临时启动成功。请180秒内建立新SSH连接，在该连接中执行 lcg confirm。"
				}
			case txt == "/confirm":
				ans = "Telegram 不能确认启动。请180秒内建立新SSH连接，在该连接中执行 lcg confirm；到期前恢复记录会保留。"
			case txt == "/disable":
				if e = disable(); e != nil {
					ans = "停止失败：" + e.Error()
				} else {
					ans = "代理已停用"
				}
			default:
				ans = "未知命令，/help"
			}
			_, _ = tgRequest(cfg, "sendMessage", map[string]interface{}{"chat_id": cfg.UserID, "text": ans})
		}
	}
}
func prompt(br *bufio.Reader, s string) (string, error) {
	fmt.Print(s)
	line, e := br.ReadString('\n')
	if e != nil && (!errors.Is(e, io.EOF) || len(line) == 0) {
		return "", e
	}
	return strings.TrimSpace(line), nil
}
func secretPrompt(br *bufio.Reader, message string) (string, error) {
	state := exec.Command("stty", "-g")
	state.Stdin = os.Stdin
	saved, e := state.Output()
	if e != nil {
		return "", errors.New("无法读取终端状态；请在交互终端输入凭据")
	}
	hide := exec.Command("stty", "-echo")
	hide.Stdin = os.Stdin
	if e = hide.Run(); e != nil {
		return "", errors.New("无法关闭终端回显，未读取凭据")
	}
	restore := func() {
		cmd := exec.Command("stty", strings.TrimSpace(string(saved)))
		cmd.Stdin = os.Stdin
		_ = cmd.Run()
	}
	defer restore()
	interrupts := make(chan os.Signal, 1)
	signal.Notify(interrupts, os.Interrupt, syscall.SIGTERM, syscall.SIGHUP)
	defer signal.Stop(interrupts)
	done := make(chan struct{})
	defer close(done)
	go func() {
		select {
		case <-interrupts:
			restore()
			os.Exit(130)
		case <-done:
		}
	}()
	fmt.Print(message)
	line, e := br.ReadString('\n')
	fmt.Println()
	if e != nil {
		return "", e
	}
	return strings.TrimSpace(line), nil
}

func menu() error {
	br := bufio.NewReader(os.Stdin)
	var inputErr error
	ask := func(label string) string {
		if inputErr != nil {
			return ""
		}
		var value string
		value, inputErr = prompt(br, label)
		return value
	}
	for {
		fmt.Println("\n====== LCG Go VPS 多出口管理 ======")
		fmt.Println(status())
		fmt.Println("1. 节点列表 / 切换\n2. 添加 SOCKS5/HTTP 节点\n3. 测试节点\n4. 删除节点\n5. 启用代理 (180秒确认)\n6. 验收新SSH后确认（升级保留自启策略）\n7. 停止代理\n8. 设置 SSH 保护\n9. Telegram Bot 设置\n10. 修复 sing-box 配置\n0. 退出")
		choice := ask("请选择: ")
		if inputErr != nil {
			if errors.Is(inputErr, io.EOF) {
				return nil
			}
			return inputErr
		}
		var e error
		switch choice {
		case "1":
			fmt.Print(listNodes())
			id := ask("输入节点ID以切换，回车返回: ")
			if inputErr != nil {
				break
			}
			if id != "" {
				e = switchNode(id)
			}
		case "2":
			n := Node{ID: ask("节点ID (英文): "), Protocol: ask("协议(socks5/http): "), Server: ask("IPv4地址: ")}
			n.Port, _ = strconv.Atoi(ask("端口: "))
			n.Username = ask("用户名(可空): ")
			if inputErr != nil {
				break
			}
			if n.Username != "" {
				n.Password, e = secretPrompt(br, "密码: ")
				if e != nil {
					break
				}
			}
			e = addNode(n)
		case "3":
			s, err := getState()
			if err != nil {
				e = err
				break
			}
			id := ask("要测试的节点ID: ")
			if inputErr != nil {
				break
			}
			found := false
			for _, n := range s.Nodes {
				if n.ID == id {
					found = true
					var ip string
					ip, e = probeNode(n)
					if e == nil {
						fmt.Println("出口公网 IP:", ip)
					}
					break
				}
			}
			if !found {
				e = errors.New("节点不存在")
			}
		case "4":
			id := ask("要删除的节点ID: ")
			if inputErr != nil {
				break
			}
			e = removeNode(id)
		case "5":
			e = enable()
		case "6":
			e = confirmEnable()
		case "7":
			e = disable()
		case "8":
			p, _ := strconv.Atoi(ask("SSH 服务端口: "))
			cl := ask("管理员IP (空保持原值，none清空；启用自启需固定IP): ")
			if inputErr != nil {
				break
			}
			e = protect(p, cl)
		case "9":
			t, err := secretPrompt(br, "Telegram Bot Token: ")
			if err != nil {
				e = err
				break
			}
			id := ask("允许的 Telegram 数字 User ID: ")
			if inputErr != nil {
				break
			}
			e = configureBot(t, id)
		case "10":
			e = repair()
		case "0":
			return nil
		default:
			fmt.Println("未识别的菜单编号")
		}
		if inputErr != nil {
			if errors.Is(inputErr, io.EOF) {
				return nil
			}
			return inputErr
		}
		if errors.Is(e, io.EOF) {
			return nil
		}
		if e != nil {
			fmt.Fprintln(os.Stderr, "操作失败:", e)
		}
	}
}
func doctor() error {
	out, e := run("sing-box", "version")
	if e != nil {
		return e
	}
	match := regexp.MustCompile(`sing-box version (\d+)\.(\d+)\.(\d+)`).FindStringSubmatch(out)
	if len(match) != 4 {
		return errors.New("无法识别sing-box版本")
	}
	major, _ := strconv.Atoi(match[1])
	minor, _ := strconv.Atoi(match[2])
	if major != 1 || minor < 12 {
		return errors.New("需要sing-box 1.12.0或以上的1.x版本")
	}
	if !strings.Contains(out, "with_clash_api") {
		return errors.New("sing-box构建缺少with_clash_api，不能提供selector控制接口")
	}
	for _, name := range []string{"ip", "nft", "ss", "curl"} {
		if _, e := exec.LookPath(name); e != nil {
			return e
		}
	}
	// No network activation. This exercises the actual target build's config decoder.
	sample := State{Nodes: []Node{{ID: "capability", Protocol: "socks5", Server: "192.0.2.1", Port: 1080}}, Selected: "capability", SSHPorts: []int{22}}
	if _, e = candidateConfig(sample); e != nil {
		return fmt.Errorf("TUN/selector/Clash API/DoH能力检查失败: %w", e)
	}
	fmt.Println(strings.TrimSpace(out))
	fmt.Println("TUN/selector/Clash API/DoH配置检查通过（未启用网络）")
	return nil
}

func initState() error {
	if e := root(); e != nil {
		return e
	}
	if e := os.MkdirAll(base, 0700); e != nil {
		return e
	}
	if e := ensureSecret(); e != nil {
		return e
	}
	if _, e := os.Stat(stateFile); os.IsNotExist(e) {
		s := State{Nodes: []Node{}, SSHPorts: []int{22}, SSHClients: []string{}}
		if ip, port := sshEnvironment(); port != 0 {
			s.SSHPorts = []int{port}
			if addr, e := netip.ParseAddr(ip); e == nil {
				s.SSHClients = []string{netip.PrefixFrom(addr, addr.BitLen()).String()}
			}
		}
		return saveState(s)
	}
	return nil
}
func mainRun() error {
	if len(os.Args) < 2 {
		if e := root(); e != nil {
			return e
		}
		return menu()
	}
	cmd := os.Args[1]
	if cmd == "version" {
		fmt.Println("LCG Go Single v1.1.0-rc7")
		return nil
	}
	if e := root(); e != nil {
		return e
	}
	switch cmd {
	case "health-policy":
		if len(os.Args) != 3 {
			return errors.New("用法: lcg health-policy alert|native")
		}
		return setHealthPolicy(os.Args[2])
	case "doctor":
		return doctor()
	case "init":
		return initState()
	case "guard-up":
		return guardUp()
	case "guard-down":
		return guardDown()
	case "recover":
		return disable()
	case "rollback-check":
		return rollbackCheck()
	case "watchdog":
		return watchdogLoop()
	case "rollback-worker":
		if len(os.Args) < 3 {
			return errors.New("缺少 token")
		}
		return rollbackWorker(os.Args[2])
	case "bot":
		return botLoop()
	case "status":
		fmt.Println(status())
		return nil
	case "nodes":
		fmt.Print(listNodes())
		return nil
	case "enable":
		return enable()
	case "upgrade-enable":
		if len(os.Args) != 3 || (os.Args[2] != "yes" && os.Args[2] != "no") {
			return errors.New("安装器用法: lcg upgrade-enable yes|no")
		}
		return enableWithPolicy("upgrade", os.Args[2] == "yes")
	case "disable":
		return disable()
	case "confirm":
		return confirmEnable()
	case "repair":
		return repair()
	case "add":
		if len(os.Args) > 7 {
			return errors.New("禁止密码参数模式；请用 lcg 菜单或 lcg add ID PROTOCOL IPv4 PORT USER 的无回显输入")
		}
		if len(os.Args) < 6 {
			return errors.New("用法: lcg add ID socks5|http IPv4 PORT [USER]")
		}
		p, e := strconv.Atoi(os.Args[5])
		if e != nil {
			return e
		}
		n := Node{ID: os.Args[2], Protocol: os.Args[3], Server: os.Args[4], Port: p}
		if len(os.Args) > 6 {
			n.Username = os.Args[6]
		}
		if n.Username != "" {
			n.Password, e = secretPrompt(bufio.NewReader(os.Stdin), "密码(无回显): ")
			if e != nil {
				return e
			}
		}
		return addNode(n)
	case "remove":
		if len(os.Args) != 3 {
			return errors.New("用法: lcg remove ID")
		}
		return removeNode(os.Args[2])
	case "test":
		if len(os.Args) != 3 {
			return errors.New("用法: lcg test ID")
		}
		s, e := getState()
		if e != nil {
			return e
		}
		for _, n := range s.Nodes {
			if n.ID == os.Args[2] {
				ip, e := testNode(n)
				if e == nil {
					fmt.Println("出口 IP:", ip)
				}
				return e
			}
		}
		return errors.New("节点不存在")
	case "switch":
		if len(os.Args) != 3 {
			return errors.New("用法: lcg switch ID")
		}
		return switchNode(os.Args[2])
	case "protect":
		if len(os.Args) < 3 {
			return errors.New("用法: lcg protect SSH_PORT [CLIENT_IP/none]（省略保持，none清空）")
		}
		p, e := strconv.Atoi(os.Args[2])
		if e != nil {
			return e
		}
		client := ""
		if len(os.Args) > 3 {
			client = os.Args[3]
		}
		return protect(p, client)
	default:
		return fmt.Errorf("未知命令 %q", cmd)
	}
}
func main() { must(mainRun()) }
