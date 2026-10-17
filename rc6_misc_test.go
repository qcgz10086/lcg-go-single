package main

import (
	"bytes"
	"context"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestMenuEOFAndSharedOperations(t *testing.T) {
	if scenario := os.Getenv("LCG_MENU_REGRESSION"); scenario != "" {
		safetyFixture(t)
		run = offlineCommands
		probes := 0
		probeNode = func(Node) (string, error) { probes++; return "198.51.100.99", nil }
		if e := menu(); e != nil {
			t.Fatal(e)
		}
		s, e := getState()
		if e != nil {
			t.Fatal(e)
		}
		if scenario == "anonymous-add" {
			if len(s.Nodes) != 3 || s.Nodes[2].Username != "" || s.Nodes[2].Password != "" {
				t.Fatal("anonymous node was not added without password prompt")
			}
		} else if len(s.Nodes) != 2 {
			t.Fatal("incomplete form changed nodes")
		}
		if scenario == "probe-node" && probes != 1 {
			t.Fatal("menu bypassed shared node probe", probes)
		}
		if (scenario == "eof" || scenario == "partial-form") && probes != 0 {
			t.Fatal("EOF performed a node operation")
		}
		return
	}
	for _, tc := range []struct{ name, input string }{{"eof", ""}, {"partial-form", "2\nnew\n"}, {"anonymous-add", "2\nnew\nsocks5\n203.0.113.8\n1080\n\n0\n"}, {"missing-node", "3\nunknown\n0\n"}, {"probe-node", "3\njp\n0\n"}} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
			defer cancel()
			cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestMenuEOFAndSharedOperations$")
			cmd.Env = append(os.Environ(), "LCG_MENU_REGRESSION="+tc.name)
			cmd.Stdin = strings.NewReader(tc.input)
			var output, stderr bytes.Buffer
			cmd.Stdout = &output
			if tc.name == "eof" || tc.name == "partial-form" {
				cmd.Stdout = io.Discard
			}
			cmd.Stderr = &stderr
			if e := cmd.Run(); e != nil {
				t.Fatal("menu subprocess did not finish correctly", e, ctx.Err(), output.String(), stderr.String())
			}
			if tc.name == "missing-node" && !strings.Contains(output.String()+stderr.String(), "节点不存在") {
				t.Fatal("unknown node received no explanation")
			}
		})
	}
}

func TestAlpineDetectionUsesMarkerAndQuotedID(t *testing.T) {
	for _, tc := range []struct {
		name, osText string
		marker, want bool
	}{{"marker", "ID=debian\n", true, true}, {"plain", "ID=alpine\n", false, true}, {"quoted", "ID=\"alpine\"\n", false, true}, {"single-quoted", "ID='alpine'\n", false, true}, {"debian", "ID=debian\n", false, false}, {"unrelated-value", "PRETTY_NAME=alpine\nID=debian\n", false, false}} {
		t.Run(tc.name, func(t *testing.T) {
			d := t.TempDir()
			marker := filepath.Join(d, "alpine-release")
			osFile := filepath.Join(d, "os-release")
			if e := os.WriteFile(osFile, []byte(tc.osText), 0600); e != nil {
				t.Fatal(e)
			}
			if tc.marker {
				if e := os.WriteFile(marker, []byte("3.test"), 0600); e != nil {
					t.Fatal(e)
				}
			}
			if got := detectAlpineAt(marker, osFile); got != tc.want {
				t.Fatal("wrong init-system detection", got)
			}
		})
	}
}

func TestRemovingSelectedNodeClearsOldExitEvidence(t *testing.T) {
	for _, last := range []bool{false, true} {
		t.Run(map[bool]string{false: "fallback", true: "last"}[last], func(t *testing.T) {
			s := safetyFixture(t)
			s.LastExitIP = "198.51.100.99"
			if last {
				s.Nodes = s.Nodes[:1]
			}
			if e := saveState(s); e != nil {
				t.Fatal(e)
			}
			run = offlineCommands
			if e := removeNode("jp"); e != nil {
				t.Fatal(e)
			}
			after, _ := getState()
			if after.LastExitIP != "" {
				t.Fatal("removed node's exit IP still attached to new selection", after.Selected, after.LastExitIP)
			}
		})
	}
}

func TestProtectExplicitNoneClearsClientsAndBlankPreserves(t *testing.T) {
	safetyFixture(t)
	run = offlineCommands
	if e := protect(3333, ""); e != nil {
		t.Fatal(e)
	}
	s, _ := getState()
	if len(s.SSHClients) != 1 || s.SSHClients[0] != "192.0.2.7/32" {
		t.Fatal("blank did not preserve clients")
	}
	if e := protect(3333, "none"); e != nil {
		t.Fatal("explicit clear rejected", e)
	}
	s, _ = getState()
	if len(s.SSHClients) != 0 {
		t.Fatal("explicit clear retained old client")
	}
}
