package main

import (
	"context"
	"flag"
	"fmt"
	"io"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strings"

	"github.com/codestutis/cmdfreq/internal/histparse"
	"github.com/codestutis/cmdfreq/internal/update"
)

func historyFilePath(getenv func(string) string, userHomeDir func() (string, error)) (string, error) {
	if path := getenv("HISTFILE"); path != "" {
		return path, nil
	}

	historyName := ""
	switch filepath.Base(getenv("SHELL")) {
	case "bash":
		historyName = ".bash_history"
	case "zsh":
		historyName = ".zsh_history"
	default:
		return "", fmt.Errorf("HISTFILE is not set and SHELL is not supported; set HISTFILE to your shell history file")
	}

	home, err := userHomeDir()
	if err != nil {
		return "", fmt.Errorf("find home directory: %w", err)
	}
	if home == "" {
		return "", fmt.Errorf("find home directory: empty path")
	}
	return filepath.Join(home, historyName), nil
}

func mustGetHistoryFile() io.ReadCloser {
	file, err := openHistoryFile(os.Getenv, os.UserHomeDir)
	if err != nil {
		log.Fatal(err)
	}
	return file
}

func openHistoryFile(getenv func(string) string, userHomeDir func() (string, error)) (io.ReadCloser, error) {
	path, err := historyFilePath(getenv, userHomeDir)
	if err != nil {
		return nil, err
	}

	file, err := os.Open(path)
	if err != nil {
		return nil, fmt.Errorf("open history file %s: %w", path, err)
	}
	return file, nil
}

type CommandFreq struct {
	Command string
	Count   int
}

const (
	maxBarWidth = 36
	defaultTopN = 20
)

// ANSI helpers
func fg(hex, text string) string { return fmt.Sprintf("\033[38;2;%sm%s\033[0m", hexToANSI(hex), text) }

func bg(hex, text string) string { return fmt.Sprintf("\033[48;2;%sm%s\033[0m", hexToANSI(hex), text) }
func bold(text string) string    { return fmt.Sprintf("\033[1m%s\033[0m", text) }
func dim(text string) string     { return fmt.Sprintf("\033[2m%s\033[0m", text) }

func hexToANSI(hex string) string {
	hex = strings.TrimPrefix(hex, "#")
	var r, g, b int
	fmt.Sscanf(hex, "%02x%02x%02x", &r, &g, &b)
	return fmt.Sprintf("%d;%d;%d", r, g, b)
}

func stripANSI(s string) string {
	out := strings.Builder{}
	inEsc := false
	for _, c := range s {
		if c == '\033' {
			inEsc = true
		}
		if !inEsc {
			out.WriteRune(c)
		}
		if inEsc && c == 'm' {
			inEsc = false
		}
	}
	return out.String()
}

func padRight(s string, width int) string {
	visible := stripANSI(s)
	pad := max(width-len([]rune(visible)), 0)
	return s + strings.Repeat(" ", pad)
}

type rankTheme struct {
	barColor   string
	labelColor string
	medal      string
}

var themes = []rankTheme{
	{"#FFD700", "#FFD700", "🥇"},
	{"#C0C0C0", "#A8B2D8", "🥈"},
	{"#CD7F32", "#FF8C42", "🥉"},
}
var defaultTheme = rankTheme{"#6272A4", "#CDD6F4", "  "}

func getTheme(i int) rankTheme {
	if i < len(themes) {
		return themes[i]
	}
	return defaultTheme
}

func renderBar(i int, cmd CommandFreq, maxCount int) string {
	width := int(float64(cmd.Count) / float64(maxCount) * maxBarWidth)
	if width < 1 {
		width = 1
	}
	t := getTheme(i)
	rank := dim(fmt.Sprintf("#%-2d", i+1))
	label := padRight(bold(fg(t.labelColor, cmd.Command)), 16)
	bar := bg(t.barColor, strings.Repeat(" ", width))
	count := dim(fmt.Sprintf(" %d", cmd.Count))
	// A tab stop keeps ranks aligned across terminals with different emoji widths.
	return fmt.Sprintf("  %s\t%s %s%s%s", t.medal, rank, label, bar, count)
}

func printSummary(ranked []CommandFreq, topN int) {
	fmt.Println()
	fmt.Println("  " + bold(fg("#E2E8F0", "cmdfreq")) + "  " + dim("most used commands"))
	fmt.Println("  " + dim(strings.Repeat("─", 58)))
	fmt.Println()

	if len(ranked) == 0 {
		fmt.Println("  " + dim("─── 0 unique command(s)"))
		fmt.Println()
		return
	}

	maxCount := ranked[0].Count
	limit := topN
	if len(ranked) < limit {
		limit = len(ranked)
	}
	for i, cmd := range ranked[:limit] {
		fmt.Println(renderBar(i, cmd, maxCount))
	}

	fmt.Println()
	fmt.Println("  " + dim(fmt.Sprintf("─── %d unique command(s)", len(ranked))))
	fmt.Println()
}

func loadAliases(shell string) (map[string]string, error) {
	if strings.TrimSpace(shell) == "" {
		return nil, fmt.Errorf("cannot resolve aliases: SHELL is not set")
	}

	output, err := exec.Command(shell, "-ic", "alias").Output()
	if err != nil {
		return nil, fmt.Errorf("cannot resolve aliases using %s: %w", shell, err)
	}
	return histparse.ParseAliases(string(output)), nil
}

var version = "dev"

// maintenanceMode validates modes before touching shell history.
func maintenanceMode(fs *flag.FlagSet, updating, showingVersion bool) (string, error) {
	if !updating && !showingVersion {
		return "", nil
	}
	conflict := false
	fs.Visit(func(f *flag.Flag) {
		if f.Name == "n" || f.Name == "resolve-aliases" || f.Name == "exclude-sudo" {
			conflict = true
		}
	})
	if conflict {
		return "", fmt.Errorf("update/version flags cannot be combined with history flags")
	}
	if updating && showingVersion {
		return "", fmt.Errorf("update and version flags cannot be combined")
	}
	if showingVersion {
		if fs.NArg() != 0 {
			return "", fmt.Errorf("version flags do not accept arguments")
		}
		return "", nil
	}
	if fs.NArg() > 1 {
		return "", fmt.Errorf("update accepts at most one version")
	}
	return update.NormalizeTarget(fs.Arg(0))
}

func main() {
	topN := flag.Int("n", defaultTopN, "number of results to show")
	excludeSudo := flag.Bool("exclude-sudo", false, "count commands run with sudo as the underlying commands")
	resolveAliases := flag.Bool("resolve-aliases", false, "resolve aliases using the configured shell")
	var updating, showingVersion bool
	flag.BoolVar(&updating, "update", false, "update to latest or a specified release")
	flag.BoolVar(&updating, "u", false, "alias for --update")
	flag.BoolVar(&showingVersion, "version", false, "print the running version")
	flag.BoolVar(&showingVersion, "v", false, "alias for --version")
	flag.Usage = func() {
		fmt.Fprintf(flag.CommandLine.Output(), "Usage: cmdfreq [-n count] [--resolve-aliases] [--exclude-sudo] [<command>]\n       cmdfreq --update|-u [version]\n       cmdfreq --version|-v\n")
		flag.PrintDefaults()
	}
	flag.Parse()
	target, err := maintenanceMode(flag.CommandLine, updating, showingVersion)
	if err != nil {
		log.Fatal(err)
	}
	if showingVersion {
		fmt.Printf("cmdfreq %s\n", version)
		return
	}
	if updating {
		executable, err := os.Executable()
		if err != nil {
			log.Fatalf("find running executable: %v", err)
		}
		executable, err = filepath.EvalSymlinks(executable)
		if err != nil {
			log.Fatalf("resolve running executable: %v", err)
		}
		fmt.Printf("cmdfreq %s: checking %s (installation: %s)\n", version, target, executable)
		selected, changed, err := (update.Updater{}).Run(context.Background(), target, version, executable, runtime.GOOS, runtime.GOARCH)
		if err != nil {
			log.Fatal(err)
		}
		if changed {
			fmt.Printf("Updated cmdfreq %s -> %s at %s\n", version, selected, executable)
		} else {
			fmt.Printf("cmdfreq %s is already installed at %s\n", selected, executable)
		}
		return
	}

	if *topN < 1 {
		log.Fatalf("-n must be greater than 0")
	}

	cmdArgs := flag.Args()
	if len(cmdArgs) > 1 {
		log.Fatalf("too many arguments\nUsage: cmdfreq [-n count] [--resolve-aliases] [--exclude-sudo] [<command>]")
	}

	histFile := mustGetHistoryFile()
	defer histFile.Close()

	var aliases map[string]string
	if *resolveAliases {
		loadedAliases, err := loadAliases(os.Getenv("SHELL"))
		if err != nil {
			log.Fatal(err)
		}
		aliases = loadedAliases
	}

	entries, err := histparse.ParseHistoryWithOptions(histFile, histparse.Options{Aliases: aliases, ExcludeSudo: *excludeSudo})
	if err != nil {
		log.Fatal(err)
	}

	if len(cmdArgs) == 0 {
		freq := make(map[string]int)
		for _, entry := range entries {
			if len(entry.Command) > 0 {
				freq[entry.Command[0]]++
			}
		}

		var sortedEntries []CommandFreq
		for cmd, count := range freq {
			sortedEntries = append(sortedEntries, CommandFreq{cmd, count})
		}

		sort.Slice(sortedEntries, func(i, j int) bool {
			return sortedEntries[i].Count > sortedEntries[j].Count
		})
		printSummary(sortedEntries, *topN)
	} else {
		command := cmdArgs[0]
		ok := false
		for _, entry := range entries {
			if len(entry.Command) > 0 && entry.Command[0] == command {
				ok = true
				break
			}
		}
		if !ok {
			log.Fatalf("command not found: %s", command)
		}

		//! this wont work properly if command arguments are used in different orders
		freq := make(map[string]int)
		for _, e := range entries {
			cmd := e.Command
			if len(cmd) < 2 || cmd[0] != command {
				continue
			}
			freq[cmd[1]]++
		}

		if len(freq) == 0 {
			log.Fatalf("no arguments found for: %s", command)
		}

		var sortedEntries []CommandFreq
		for cmd, count := range freq {
			sortedEntries = append(sortedEntries, CommandFreq{cmd, count})
		}

		sort.Slice(sortedEntries, func(i, j int) bool {
			return sortedEntries[i].Count > sortedEntries[j].Count
		})
		printSummary(sortedEntries, *topN)

	}
}
