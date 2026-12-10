package main

import (
	"flag"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestMaintenanceAliases(t *testing.T) {
	for _, alias := range []string{"--update", "-u", "--version", "-v"} {
		for _, scenario := range []string{"plain", "target", "extra", "history", "both"} {
			t.Run(alias+"/"+scenario, func(t *testing.T) {
				fs := flag.NewFlagSet("test", flag.ContinueOnError)
				fs.SetOutput(io.Discard)
				var updating, showing bool
				fs.BoolVar(&updating, "update", false, "")
				fs.BoolVar(&updating, "u", false, "")
				fs.BoolVar(&showing, "version", false, "")
				fs.BoolVar(&showing, "v", false, "")
				fs.Int("n", 20, "")
				fs.Bool("resolve-aliases", false, "")
				args := []string{alias}
				switch scenario {
				case "target":
					args = append(args, "0.4.0")
				case "extra":
					args = append(args, "0.4.0", "git")
				case "history":
					args = append(args, "-n", "20")
				case "both":
					args = append(args, "--update", "--version")
				}
				if err := fs.Parse(args); err != nil {
					t.Fatal(err)
				}
				target, err := maintenanceMode(fs, updating, showing)
				wantError := scenario == "extra" || scenario == "history" || scenario == "both" || (scenario == "target" && showing)
				if (err != nil) != wantError {
					t.Fatalf("error=%v, want error %v", err, wantError)
				}
				if !wantError && updating {
					want := "latest"
					if scenario == "target" {
						want = "v0.4.0"
					}
					if target != want {
						t.Fatalf("target=%s", target)
					}
				}
			})
		}
	}
}

func TestVersionBinary(t *testing.T) {
	for _, version := range []string{"dev", "1.2.3"} {
		t.Run(version, func(t *testing.T) {
			binary := filepath.Join(t.TempDir(), "cmdfreq")
			args := []string{"build", "-o", binary}
			if version != "dev" {
				args = append(args, "-ldflags", "-X main.version="+version)
			}
			args = append(args, ".")
			if output, err := exec.Command("go", args...).CombinedOutput(); err != nil {
				t.Fatalf("build: %v\n%s", err, output)
			}
			for _, alias := range []string{"--version", "-v"} {
				cmd := exec.Command(binary, alias)
				cmd.Env = append(cleanEnvironment("HISTFILE", "SHELL"), "HISTFILE="+filepath.Join(t.TempDir(), "missing"), "SHELL=")
				output, err := cmd.CombinedOutput()
				if err != nil || string(output) != "cmdfreq "+version+"\n" {
					t.Fatalf("version: %v %q", err, output)
				}
			}
			for _, alias := range []string{"--update", "-u"} {
				cmd := exec.Command(binary, alias, "invalid")
				cmd.Env = append(os.Environ(), "HISTFILE=/missing", "SHELL=")
				output, err := cmd.CombinedOutput()
				if err == nil || !strings.Contains(string(output), "invalid version") {
					t.Fatalf("update: %v %q", err, output)
				}
			}
		})
	}
}

func TestExcludeSudoBinary(t *testing.T) {
	binary := filepath.Join(t.TempDir(), "cmdfreq")
	if output, err := exec.Command("go", "build", "-o", binary, ".").CombinedOutput(); err != nil {
		t.Fatalf("build: %v\n%s", err, output)
	}
	history := filepath.Join(t.TempDir(), "history")
	if err := os.WriteFile(history, []byte("git status\nsudo -u root git pull\nsudo git pull\nls\nsudo -v\ns git pull\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	shell := filepath.Join(t.TempDir(), "shell")
	if err := os.WriteFile(shell, []byte("#!/bin/sh\nprintf \"alias s='sudo'\\n\"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	type testCase struct {
		name    string
		args    []string
		want    map[string]string
		absent  []string
		message string
		fail    bool
	}
	tests := []testCase{
		{name: "default", want: map[string]string{"git": "1", "sudo": "3", "ls": "1"}},
		{name: "disabled", args: []string{"--exclude-sudo=false"}, want: map[string]string{"sudo": "3"}},
		{name: "enabled", args: []string{"--exclude-sudo"}, want: map[string]string{"git": "3", "ls": "1"}, absent: []string{"sudo"}},
		{name: "arguments", args: []string{"--exclude-sudo", "git"}, want: map[string]string{"pull": "2", "status": "1"}},
		{name: "limit", args: []string{"--exclude-sudo", "-n", "1"}, want: map[string]string{"git": "3"}, absent: []string{"ls"}},
		{name: "aliases", args: []string{"--resolve-aliases", "--exclude-sudo"}, want: map[string]string{"git": "4"}},
		{name: "help", args: []string{"--help"}, message: "[--exclude-sudo]"},
		{name: "usage error", args: []string{"--exclude-sudo", "git", "extra"}, message: "[--exclude-sudo]", fail: true},
	}
	for _, mode := range []string{"--update", "-u", "--version", "-v"} {
		for _, flag := range []string{"--exclude-sudo", "--exclude-sudo=false"} {
			tests = append(tests, testCase{
				name: mode + flag, args: []string{mode, flag}, message: "cannot be combined with history flags", fail: true,
			})
		}
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cmd := exec.Command(binary, tt.args...)
			cmd.Env = append(cleanEnvironment("HISTFILE", "SHELL"), "HISTFILE="+history, "SHELL="+shell)
			output, err := cmd.CombinedOutput()
			if (err != nil) != tt.fail {
				t.Fatalf("error=%v output=%s", err, output)
			}
			plain := stripANSI(string(output))
			if tt.message != "" && !strings.Contains(plain, tt.message) {
				t.Fatalf("missing %q in %s", tt.message, plain)
			}
			counts := map[string]string{}
			for _, line := range strings.Split(plain, "\n") {
				fields := strings.Fields(line)
				for i, field := range fields {
					if strings.HasPrefix(field, "#") && i+2 < len(fields) {
						counts[fields[i+1]] = fields[len(fields)-1]
					}
				}
			}
			for command, want := range tt.want {
				if counts[command] != want {
					t.Errorf("%s count=%q, want %s\n%s", command, counts[command], want, plain)
				}
			}
			for _, command := range tt.absent {
				if _, ok := counts[command]; ok {
					t.Errorf("unexpected %s in %s", command, plain)
				}
			}
		})
	}
}
