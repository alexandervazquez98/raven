package cli

import (
	"bytes"
	"os"
	"strings"
	"testing"

	"raven/internal/app"
	"raven/internal/domain"
	"raven/internal/storage"
)

func runCLI(t *testing.T, configDir string, args ...string) (string, string, error) {
	t.Helper()
	var stdout, stderr bytes.Buffer
	err := Run(args, configDir, &stdout, &stderr)
	return stdout.String(), stderr.String(), err
}

func mustCLI(t *testing.T, configDir string, args ...string) string {
	t.Helper()
	stdout, stderr, err := runCLI(t, configDir, args...)
	if err != nil {
		t.Fatalf("Run(%v) error = %v, want nil; stderr=%q", args, err, stderr)
	}
	return stdout
}

func addIP(ciID, source string, extra ...string) []string {
	return append([]string{"alias", "add", "--ci-id", ciID, "--source", source, "--type", "ip", "--value", "192.0.2.50"}, extra...)
}

func seedTwoCIs(t *testing.T) string {
	t.Helper()
	configDir := t.TempDir()
	mustCLI(t, configDir, "ci", "add", "--ci-id", "SW-01", "--category", "switch", "--model", "S1")
	mustCLI(t, configDir, "ci", "add", "--ci-id", "RTR-01", "--category", "router", "--model", "R1")
	return configDir
}

func TestRunAliasAddRejectsIPOfAnotherCI(t *testing.T) {
	configDir := seedTwoCIs(t)
	mustCLI(t, configDir, addIP("SW-01", "nora")...)
	before, _ := os.ReadFile(app.AliasesPath(configDir))

	stdout, stderr, err := runCLI(t, configDir, addIP("RTR-01", "next-gen")...)

	if err == nil || stdout != "" {
		t.Fatalf("Run() = %q, %v, want conflict", stdout, err)
	}
	for _, want := range []string{"192.0.2.50", "SW-01", "nora", "--network"} {
		if !strings.Contains(stderr, want) {
			t.Fatalf("stderr = %q, want %q", stderr, want)
		}
	}
	if after, _ := os.ReadFile(app.AliasesPath(configDir)); !bytes.Equal(before, after) {
		t.Fatalf("aliases changed: %s", after)
	}
}

func TestRunAliasNetworksSeparateTheSameIP(t *testing.T) {
	configDir := seedTwoCIs(t)
	if got := mustCLI(t, configDir, addIP("SW-01", "nora")...); got != "added alias nora ip 192.0.2.50 -> SW-01\n" {
		t.Fatalf("add stdout = %q, want previous format", got)
	}
	if got, want := mustCLI(t, configDir, "alias", "list"), "Source\tType\tValue\tCI ID\nnora\tip\t192.0.2.50\tSW-01\n"; got != want {
		t.Fatalf("list without networks = %q, want %q", got, want)
	}
	if got := mustCLI(t, configDir, addIP("SW-01", "nora", "--network", "north")...); !strings.Contains(got, "assigned network north") {
		t.Fatalf("assign stdout = %q", got)
	}
	mustCLI(t, configDir, addIP("RTR-01", "nora", "--network", "south")...)

	resolve := []string{"alias", "resolve", "--source", "nora", "--type", "ip", "--value", "192.0.2.50"}
	if got := mustCLI(t, configDir, append(resolve, "--network", "south")...); got != "RTR-01\n" {
		t.Fatalf("resolve south = %q, want RTR-01", got)
	}
	if _, stderr, err := runCLI(t, configDir, resolve...); err == nil || !strings.Contains(stderr, "north") || !strings.Contains(stderr, "south") {
		t.Fatalf("resolve without network = %v, %q, want both networks named", err, stderr)
	}
	if got := mustCLI(t, configDir, "alias", "list"); !strings.Contains(got, "CI ID\tNetwork\n") || !strings.Contains(got, "RTR-01\tsouth\n") {
		t.Fatalf("list = %q, want network column", got)
	}
	if got := mustCLI(t, configDir, "alias", "conflicts"); got != "No IP conflicts.\n" {
		t.Fatalf("conflicts = %q, want none", got)
	}
}

func TestRunAliasConflictsListsAndFixesExistingDuplicates(t *testing.T) {
	configDir := seedTwoCIs(t)
	if err := storage.SaveAliases(app.AliasesPath(configDir), []domain.Alias{
		{CIID: "SW-01", Source: "nora", Type: domain.AliasTypeIP, Value: "192.0.2.50"},
		{CIID: "RTR-01", Source: "next-gen", Type: domain.AliasTypeIP, Value: "192.0.2.50"},
	}); err != nil {
		t.Fatalf("SaveAliases() error = %v, want nil", err)
	}

	if got := mustCLI(t, configDir, "alias", "resolve", "--source", "nora", "--type", "ip", "--value", "192.0.2.50"); got != "SW-01\n" {
		t.Fatalf("resolve = %q, want SW-01", got)
	}
	if got := mustCLI(t, configDir, "alias", "conflicts"); !strings.Contains(got, "SW-01") || !strings.Contains(got, "RTR-01") {
		t.Fatalf("conflicts = %q, want both CIs", got)
	}
	mustCLI(t, configDir, addIP("SW-01", "nora", "--network", "north")...)
	mustCLI(t, configDir, addIP("RTR-01", "next-gen", "--network", "south")...)
	if got := mustCLI(t, configDir, "alias", "conflicts"); got != "No IP conflicts.\n" {
		t.Fatalf("conflicts = %q, want none after assigning networks", got)
	}
}

func TestRunAliasAddConflictAdvice(t *testing.T) {
	tests := []struct {
		name     string
		existing []string
		add      []string
		want     string
		unwanted string
	}{
		{"existing without network", nil, nil, "raven alias add --ci-id SW-01 --source nora --type ip --value 192.0.2.50 --network <network>", ""},
		{"same network", []string{"--network", "north"}, []string{"--network", "north"}, "a --network other than north", "raven alias add"},
		{"new alias without network", []string{"--network", "north"}, nil, "a --network other than north", "raven alias add"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			configDir := seedTwoCIs(t)
			mustCLI(t, configDir, addIP("SW-01", "nora", tt.existing...)...)
			_, stderr, err := runCLI(t, configDir, addIP("RTR-01", "next-gen", tt.add...)...)
			if err == nil || !strings.Contains(stderr, tt.want) {
				t.Fatalf("stderr = %q, want %q", stderr, tt.want)
			}
			if tt.unwanted != "" && strings.Contains(stderr, tt.unwanted) {
				t.Fatalf("stderr = %q, must not suggest %q", stderr, tt.unwanted)
			}
		})
	}
}

func TestRunAliasAddRejectsBlankNetwork(t *testing.T) {
	configDir := seedTwoCIs(t)
	if _, stderr, err := runCLI(t, configDir, addIP("SW-01", "nora", "--network", "  ")...); err == nil || !strings.Contains(stderr, "--network") {
		t.Fatalf("Run(blank network) = %v, %q, want error", err, stderr)
	}
	if _, err := os.Stat(app.AliasesPath(configDir)); !os.IsNotExist(err) {
		t.Fatalf("Stat(aliases) error = %v, want not exist", err)
	}
}

func TestRunAliasResolveRejectsBlankNetwork(t *testing.T) {
	configDir := seedTwoCIs(t)
	mustCLI(t, configDir, addIP("SW-01", "nora", "--network", "north")...)
	resolve := []string{"alias", "resolve", "--source", "nora", "--type", "ip", "--value", "192.0.2.50"}
	for _, blank := range []string{"", "  "} {
		stdout, stderr, err := runCLI(t, configDir, append(resolve, "--network", blank)...)
		if err == nil || stdout != "" || !strings.Contains(stderr, "--network cannot be blank") {
			t.Fatalf("Run(network %q) = %q, %q, %v, want blank network error", blank, stdout, stderr, err)
		}
	}
	if got := mustCLI(t, configDir, resolve...); got != "SW-01\n" {
		t.Fatalf("resolve without --network = %q, want SW-01", got)
	}
}
