package histparse

import (
	"errors"
	"io"
	"reflect"
	"strings"
	"testing"
)

func TestParseHistoryCommands(t *testing.T) {
	history := strings.Join([]string{
		"ls | grep file.txt",
		"cd repo && git status",
		"cat log | grep error | sort | uniq",
		"printf done |& tee output || echo failed; pwd",
	}, "\n")

	entries, err := ParseHistory(strings.NewReader(history))
	if err != nil {
		t.Fatalf("ParseHistory() error = %v", err)
	}

	want := [][]string{
		{"ls"},
		{"grep", "file.txt"},
		{"cd", "repo"},
		{"git", "status"},
		{"cat", "log"},
		{"grep", "error"},
		{"sort"},
		{"uniq"},
		{"printf", "done"},
		{"tee", "output"},
		{"echo", "failed"},
		{"pwd"},
	}
	assertCommands(t, entries, want)
}

func TestParseHistoryFiltersPathsAndAssignments(t *testing.T) {
	history := strings.Join([]string{
		"./script",
		"../tool",
		"/usr/bin/python app.py",
		`\~/bin/foo`,
		"FOO=bar npm test",
		"FOO=bar",
		"FOO=bar BAR=baz make test && ./script | grep x",
		"NOT-AN-ASSIGNMENT=value arg",
	}, "\n")

	entries, err := ParseHistory(strings.NewReader(history))
	if err != nil {
		t.Fatalf("ParseHistory() error = %v", err)
	}

	want := [][]string{
		{"npm", "test"},
		{"make", "test"},
		{"grep", "x"},
		{"NOT-AN-ASSIGNMENT=value", "arg"},
	}
	assertCommands(t, entries, want)
}

func TestParseHistoryWithCommandsInEnvAssignment(t *testing.T) {
	// Commands run inside command substitutions must be counted too.
	history := strings.Join([]string{
		// substitution used as an argument to another command
		`echo $(date)`,
		// substitution assignment followed by a real command
		`RESULT=$(git status) npm test`,
		// nested substitutions
		`echo $(basename $(pwd))`,
		// several substitutions on one line
		`a=$(foo) b=$(bar)`,
		// separators inside a substitution must not split the outer command
		`VERSION=$(git describe --tags; echo done)`,
		// backticks are equivalent to $(...)
		"STAMP=`date +%s`",
		// arithmetic expansion is not a command substitution
		`x=$((1+2))`,
		// single quotes suppress command substitution
		`echo '$(not-run)'`,
	}, "\n")

	entries, err := ParseHistory(strings.NewReader(history))
	if err != nil {
		t.Fatalf("ParseHistory() error = %v", err)
	}

	want := [][]string{
		{"date"},
		{"echo"},
		{"git", "status"},
		{"npm", "test"},
		{"pwd"},
		{"basename"},
		{"echo"},
		{"foo"},
		{"bar"},
		{"git", "describe", "--tags"},
		{"echo", "done"},
		{"date", "+%s"},
		{"echo", "$(not-run)"},
	}
	assertCommands(t, entries, want)
}

func TestParseHistorySkipsEmptyAndInvalidSegments(t *testing.T) {
	history := strings.Join([]string{
		"",
		"; ;",
		"ls || ; && grep x | | sort;",
		`echo "unterminated`,
		": malformed extended history",
	}, "\n")

	entries, err := ParseHistory(strings.NewReader(history))
	if err != nil {
		t.Fatalf("ParseHistory() error = %v", err)
	}

	assertCommands(t, entries, [][]string{{"ls"}, {"grep", "x"}, {"sort"}})
}

func TestParseHistoryPreservesQuotedAndEscapedSeparators(t *testing.T) {
	history := strings.Join([]string{
		`echo "a|b" 'c;d'`,
		`printf a\|b`,
	}, "\n")

	entries, err := ParseHistory(strings.NewReader(history))
	if err != nil {
		t.Fatalf("ParseHistory() error = %v", err)
	}

	assertCommands(t, entries, [][]string{
		{"echo", "a|b", "c;d"},
		{"printf", "a|b"},
	})
}

func TestParseExtendedAndMultilineHistory(t *testing.T) {
	history := ": 12345678:2;echo \\\n\"hello there\" && git status\n"

	entries, err := ParseHistory(strings.NewReader(history))
	if err != nil {
		t.Fatalf("ParseHistory() error = %v", err)
	}

	assertCommands(t, entries, [][]string{
		{"echo", "hello there"},
		{"git", "status"},
	})
}

func TestParseHistoryWithAliases(t *testing.T) {
	aliases := map[string]string{
		"g":       "git",
		"gco":     "g checkout",
		"ll":      "ls -la",
		"script":  "./script",
		"nothing": "FOO=bar",
	}
	history := "g status && gco main; ll /tmp | script; nothing"

	entries, err := ParseHistoryWithAliases(strings.NewReader(history), aliases)
	if err != nil {
		t.Fatalf("ParseHistoryWithAliases() error = %v", err)
	}

	assertCommands(t, entries, [][]string{
		{"git", "status"},
		{"git", "checkout", "main"},
		{"ls", "-la", "/tmp"},
	})
}

func TestAliasCyclesAndInvalidExpansionsAreSafe(t *testing.T) {
	aliases := map[string]string{
		"a":   "b",
		"b":   "a",
		"bad": "'",
	}

	entries, err := ParseHistoryWithAliases(strings.NewReader("a; bad"), aliases)
	if err != nil {
		t.Fatalf("ParseHistoryWithAliases() error = %v", err)
	}
	assertCommands(t, entries, [][]string{{"a"}, {"bad"}})
}

func TestParseAliases(t *testing.T) {
	output := strings.Join([]string{
		"alias g='git'",
		"ll='ls -la'",
		"alias quoted='echo \"hello world\"'",
		"not-an-alias",
		"alias broken='",
		"alias empty=",
	}, "\n")

	want := map[string]string{
		"g":      "git",
		"ll":     "ls -la",
		"quoted": `echo "hello world"`,
	}
	if got := ParseAliases(output); !reflect.DeepEqual(got, want) {
		t.Fatalf("ParseAliases() = %#v, want %#v", got, want)
	}
}

func TestParseHistoryReturnsReaderError(t *testing.T) {
	wantErr := errors.New("read failed")
	_, err := ParseHistory(errorReader{err: wantErr})
	if !errors.Is(err, wantErr) {
		t.Fatalf("ParseHistory() error = %v, want %v", err, wantErr)
	}
}

func TestParseHistoryHandlesFinalContinuation(t *testing.T) {
	entries, err := ParseHistory(strings.NewReader("echo trailing\\"))
	if err != nil {
		t.Fatalf("ParseHistory() error = %v", err)
	}
	assertCommands(t, entries, [][]string{{"echo", "trailing"}})
}

type errorReader struct {
	err error
}

func (r errorReader) Read([]byte) (int, error) {
	return 0, r.err
}

var _ io.Reader = errorReader{}

func assertCommands(t *testing.T, entries []CommandEntry, want [][]string) {
	t.Helper()
	got := make([][]string, len(entries))
	for i, entry := range entries {
		got[i] = entry.Command
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("commands = %#v, want %#v", got, want)
	}
}

func TestParseHistoryExcludeSudo(t *testing.T) {
	tests := []struct {
		history string
		want    [][]string
	}{
		{`git status; sudo git pull; ls`, [][]string{{"git", "status"}, {"git", "pull"}, {"ls"}}},
		{`sudo -u root -g wheel git pull`, [][]string{{"git", "pull"}}},
		{`sudo -nEu root git -u root`, [][]string{{"git", "-u", "root"}}},
		{`sudo -uroot --group=wheel git status`, [][]string{{"git", "status"}}},
		{`sudo --user root --preserve-env=PATH git status`, [][]string{{"git", "status"}}},
		{`FOO=1 sudo -H BAR=2 -- git status`, [][]string{{"git", "status"}}},
		{`sudo -p 'Password please: ' -- git log`, [][]string{{"git", "log"}}},
		{`sudo sudo -k git status`, [][]string{{"git", "status"}}},
		{`sudo sh -c 'git status; ls'`, [][]string{{"sh", "-c", "git status; ls"}}},
		{`sudo /usr/bin/git status; /usr/bin/sudo git status; sudoedit file`, [][]string{{"sudoedit", "file"}}},
		{`sudo; sudo -v; sudo -k; sudo -K; sudo -l git; sudo -e file; sudo --help; sudo -V; sudo -i; sudo -s`, [][]string{}},
		{`sudo -u; sudo --user=; sudo --unknown value git; sudo -Z git; sudo --stdin=yes git; sudo -`, [][]string{}},
		{`sudo --login git status; sudo -s git pull`, [][]string{{"git", "status"}, {"git", "pull"}}},
		{": 123:0;sudo git \\\nstatus | grep x && echo $(sudo date)", [][]string{{"date"}, {"git", "status"}, {"grep", "x"}, {"echo"}}},
	}
	for _, tt := range tests {
		t.Run(tt.history, func(t *testing.T) {
			entries, err := ParseHistoryWithOptions(strings.NewReader(tt.history), Options{ExcludeSudo: true})
			if err != nil {
				t.Fatal(err)
			}
			assertCommands(t, entries, tt.want)
		})
	}
}

func TestExcludeSudoWithAliases(t *testing.T) {
	aliases := map[string]string{"s": "sudo -n", "g": "git"}
	entries, err := ParseHistoryWithOptions(strings.NewReader("s git pull; g status; sudo g log"), Options{Aliases: aliases, ExcludeSudo: true})
	if err != nil {
		t.Fatal(err)
	}
	assertCommands(t, entries, [][]string{{"git", "pull"}, {"git", "status"}, {"g", "log"}})
	entries, err = ParseHistoryWithOptions(strings.NewReader("sudo git pull"), Options{})
	if err != nil {
		t.Fatal(err)
	}
	assertCommands(t, entries, [][]string{{"sudo", "git", "pull"}})
	entries, err = ParseHistoryWithAliases(strings.NewReader("sudo git pull"), aliases)
	if err != nil {
		t.Fatal(err)
	}
	assertCommands(t, entries, [][]string{{"sudo", "git", "pull"}})
}
