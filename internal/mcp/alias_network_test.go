package ravenmcp

import (
	"reflect"
	"strings"
	"testing"

	"raven/internal/app"
	"raven/internal/domain"
	"raven/internal/storage"
)

func TestMCPIPInSeveralNetworks(t *testing.T) {
	configDir := t.TempDir()
	seedSwitchAndRouter(t, configDir)
	if err := storage.SaveAliases(app.AliasesPath(configDir), []domain.Alias{
		{CIID: "SW-01", Source: "nora", Type: domain.AliasTypeIP, Value: "192.0.2.50", Network: "north"},
		{CIID: "RTR-01", Source: "nora", Type: domain.AliasTypeIP, Value: "192.0.2.50", Network: "south"},
	}); err != nil {
		t.Fatalf("SaveAliases() error = %v, want nil", err)
	}
	tools := NewServer(ServerConfig{ConfigDir: configDir}).ListTools()
	before := readDataFiles(t, configDir)
	ref := map[string]any{"source": "nora", "type": "ip", "value": "192.0.2.50"}
	want := map[string]any{
		"code": "ambiguous_ci_ref",
		"candidates": []any{
			map[string]any{"ci_id": "SW-01", "network": "north"},
			map[string]any{"ci_id": "RTR-01", "network": "south"},
		},
	}

	for name, result := range map[string]map[string]any{
		ToolRecordEvent:  recordArgs("n-1", map[string]any{"ci_ref": ref}),
		ToolResolveCIRef: ref,
	} {
		got := callTool(t, tools[name].Handler, result)
		if !got.IsError {
			t.Fatalf("%s = %s, want ambiguity error", name, resultText(got))
		}
		if structured := structuredJSON(t, got); !reflect.DeepEqual(structured, want) {
			t.Fatalf("%s structured = %#v, want %#v", name, structured, want)
		}
	}
	if after := readDataFiles(t, configDir); !reflect.DeepEqual(after, before) {
		t.Fatalf("data files changed: %#v", after)
	}

	ref["network"] = "south"
	resolved := callTool(t, tools[ToolResolveCIRef].Handler, ref)
	if resolved.IsError || resultText(resolved) != "RTR-01" {
		t.Fatalf("resolve south = %s, want RTR-01", resultText(resolved))
	}
	recorded := callTool(t, tools[ToolRecordEvent].Handler, recordArgs("n-2", map[string]any{"ci_ref": ref}))
	if recorded.IsError {
		t.Fatalf("record south is error: %s", resultText(recorded))
	}
	if event, _ := structuredJSON(t, recorded)["event"].(map[string]any); event["ci_id"] != "RTR-01" {
		t.Fatalf("event = %#v, want RTR-01", event)
	}

	refSchema, _ := tools[ToolRecordEvent].Tool.InputSchema.Properties["ci_ref"].(map[string]any)
	props, _ := refSchema["properties"].(map[string]any)
	if props["network"] == nil || tools[ToolResolveCIRef].Tool.InputSchema.Properties["network"] == nil {
		t.Fatalf("network missing from ci_ref or resolve_ci_ref schema")
	}
}

func TestMCPRejectsNetworkThatIsNotAString(t *testing.T) {
	configDir := t.TempDir()
	seedSwitchAndRouter(t, configDir)
	if err := storage.SaveAliases(app.AliasesPath(configDir), []domain.Alias{
		{CIID: "SW-01", Source: "nora", Type: domain.AliasTypeIP, Value: "192.0.2.50", Network: "100"},
	}); err != nil {
		t.Fatalf("SaveAliases() error = %v, want nil", err)
	}
	tools := NewServer(ServerConfig{ConfigDir: configDir}).ListTools()
	before := readDataFiles(t, configDir)
	ref := func(network any) map[string]any {
		return map[string]any{"source": "nora", "type": "ip", "value": "192.0.2.50", "network": network}
	}

	for name, args := range map[string]map[string]any{
		ToolResolveCIRef: ref(float64(200)),
		ToolRecordEvent:  recordArgs("n-1", map[string]any{"ci_ref": ref(float64(200))}),
	} {
		result := callTool(t, tools[name].Handler, args)
		if !result.IsError || !strings.Contains(resultText(result), "network") {
			t.Fatalf("%s = %s, want network type error", name, resultText(result))
		}
	}
	if after := readDataFiles(t, configDir); !reflect.DeepEqual(after, before) {
		t.Fatalf("data files changed: %#v", after)
	}
	for _, network := range []any{"100", nil} {
		if result := callTool(t, tools[ToolResolveCIRef].Handler, ref(network)); result.IsError || resultText(result) != "SW-01" {
			t.Fatalf("resolve network %v = %s, want SW-01", network, resultText(result))
		}
	}
}
