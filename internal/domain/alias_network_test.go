package domain

import (
	"errors"
	"reflect"
	"testing"
)

func ipAlias(ciID, source, value, network string) Alias {
	return Alias{CIID: ciID, Source: source, Type: AliasTypeIP, Value: value, Network: network}
}

func registryWith(t *testing.T, aliases ...Alias) *AliasRegistry {
	t.Helper()
	registry := NewAliasRegistry()
	for _, alias := range aliases {
		if err := registry.Add(alias); err != nil {
			t.Fatalf("Add(%#v) error = %v, want nil", alias, err)
		}
	}
	return registry
}

func TestAliasNetworkIsOnlyForIPs(t *testing.T) {
	alias := Alias{CIID: "SW-01", Source: "nora", Type: AliasTypeHostname, Value: "core", Network: "north"}
	if err := alias.Validate(); !errors.Is(err, ErrAliasNetworkRequiresIP) {
		t.Fatalf("Validate() error = %v, want %v", err, ErrAliasNetworkRequiresIP)
	}
	if err := alias.Key().Validate(); !errors.Is(err, ErrAliasNetworkRequiresIP) {
		t.Fatalf("Key().Validate() error = %v, want %v", err, ErrAliasNetworkRequiresIP)
	}
}

func TestAliasRegistryRegister(t *testing.T) {
	const ip = "192.0.2.50"
	existing := ipAlias("SW-01", "nora", ip, "")
	tests := []struct {
		name     string
		existing []Alias
		add      Alias
		conflict []string
		err      error
		assigned bool
		want     int
	}{
		{name: "same CI from another source", existing: []Alias{existing}, add: ipAlias("SW-01", "next-gen", ip, ""), want: 2},
		{name: "other CI without networks", existing: []Alias{existing}, add: ipAlias("RTR-01", "next-gen", ip, ""), conflict: []string{"SW-01"}},
		{name: "other CI in the same network", existing: []Alias{ipAlias("SW-01", "nora", ip, "north")}, add: ipAlias("RTR-01", "next-gen", ip, " NORTH "), conflict: []string{"SW-01"}},
		{name: "other CI in another network", existing: []Alias{ipAlias("SW-01", "nora", ip, "north")}, add: ipAlias("RTR-01", "nora", ip, "south"), want: 2},
		{name: "only the new alias has a network", existing: []Alias{existing}, add: ipAlias("RTR-01", "next-gen", ip, "south"), conflict: []string{"SW-01"}},
		{name: "only the existing alias has a network", existing: []Alias{ipAlias("SW-01", "nora", ip, "north")}, add: ipAlias("RTR-01", "next-gen", ip, ""), conflict: []string{"SW-01"}},
		{name: "equivalent IPv6 notation", existing: []Alias{ipAlias("SW-01", "nora", "2001:db8::1", "")}, add: ipAlias("RTR-01", "next-gen", "2001:0DB8:0:0::1", ""), conflict: []string{"SW-01"}},
		{name: "assigns a network to the existing alias", existing: []Alias{existing}, add: ipAlias("SW-01", "nora", ip, "north"), assigned: true, want: 1},
		{name: "assigns a network despite an existing duplicate", existing: []Alias{existing, ipAlias("RTR-01", "next-gen", ip, "")}, add: ipAlias("SW-01", "nora", ip, "north"), assigned: true, want: 2},
		{name: "does not assign a network used by another CI", existing: []Alias{existing, ipAlias("RTR-01", "next-gen", ip, "north")}, add: ipAlias("SW-01", "nora", ip, "north"), conflict: []string{"RTR-01"}},
		{name: "already registered with a network", existing: []Alias{ipAlias("SW-01", "nora", ip, "north")}, add: ipAlias("SW-01", "nora", ip, ""), err: ErrDuplicateAliasKey},
		{name: "hostnames may repeat across sources", existing: []Alias{{CIID: "SW-01", Source: "nora", Type: AliasTypeHostname, Value: "core"}}, add: Alias{CIID: "RTR-01", Source: "next-gen", Type: AliasTypeHostname, Value: "core"}, want: 2},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			registry := registryWith(t, tt.existing...)
			before := registry.List()

			assigned, err := registry.Register(tt.add)

			if tt.conflict != nil || tt.err != nil {
				if tt.err != nil && !errors.Is(err, tt.err) {
					t.Fatalf("Register() error = %v, want %v", err, tt.err)
				}
				if tt.conflict != nil {
					var conflict *IPConflictError
					if !errors.As(err, &conflict) {
						t.Fatalf("Register() error = %v, want *IPConflictError", err)
					}
					var owners []string
					for _, alias := range conflict.Existing {
						owners = append(owners, alias.CIID)
					}
					if !reflect.DeepEqual(owners, tt.conflict) {
						t.Fatalf("conflict owners = %v, want %v", owners, tt.conflict)
					}
				}
				if after := registry.List(); !reflect.DeepEqual(after, before) {
					t.Fatalf("List() = %#v, want unchanged %#v", after, before)
				}
				return
			}
			if err != nil || assigned != tt.assigned {
				t.Fatalf("Register() = %v, %v, want %v, nil", assigned, err, tt.assigned)
			}
			if got := registry.List(); len(got) != tt.want {
				t.Fatalf("List() = %#v, want %d aliases", got, tt.want)
			}
		})
	}
}

func TestAliasRegistryResolveByNetwork(t *testing.T) {
	const ip = "192.0.2.50"
	registry := registryWith(t,
		ipAlias("SW-01", "nora", ip, "north"),
		ipAlias("RTR-01", "nora", ip, "south"),
		ipAlias("SW-02", "next-gen", ip, "west"),
	)
	key := func(source, network string) AliasKey {
		return AliasKey{Source: source, Type: AliasTypeIP, Value: ip, Network: network}
	}

	if got, err := registry.Resolve(key("nora", " South ")); err != nil || got != "RTR-01" {
		t.Fatalf("Resolve(south) = %q, %v, want RTR-01", got, err)
	}
	if got, err := registry.Resolve(key("next-gen", "")); err != nil || got != "SW-02" {
		t.Fatalf("Resolve(only network of the source) = %q, %v, want SW-02", got, err)
	}
	if _, err := registry.Resolve(key("nora", "east")); !errors.Is(err, ErrAliasNotFound) {
		t.Fatalf("Resolve(unknown network) error = %v, want %v", err, ErrAliasNotFound)
	}
	_, err := registry.Resolve(key("nora", ""))
	var ambiguous *AmbiguousAliasError
	if !errors.As(err, &ambiguous) {
		t.Fatalf("Resolve(no network) error = %v, want *AmbiguousAliasError", err)
	}
	if len(ambiguous.Candidates) != 2 || ambiguous.Candidates[0].Network != "north" || ambiguous.Candidates[1].CIID != "RTR-01" {
		t.Fatalf("Candidates = %#v, want north and south", ambiguous.Candidates)
	}
}

func TestAliasRegistryIPConflicts(t *testing.T) {
	registry := registryWith(t,
		ipAlias("SW-01", "nora", "192.0.2.50", ""),
		ipAlias("RTR-01", "next-gen", "192.0.2.50", ""),
		ipAlias("SW-01", "nora", "192.0.2.60", "north"),
		ipAlias("RTR-01", "nora", "192.0.2.60", "south"),
		ipAlias("SW-01", "nora", "192.0.2.70", ""),
		ipAlias("SW-01", "next-gen", "192.0.2.70", ""),
	)
	got := registry.IPConflicts()
	if len(got) != 2 || got[0].Value != "192.0.2.50" || got[1].Value != "192.0.2.50" {
		t.Fatalf("IPConflicts() = %#v, want the two 192.0.2.50 aliases", got)
	}
}

func TestAliasNetworkRejectsControlCharacters(t *testing.T) {
	if err := ipAlias("SW-01", "nora", "192.0.2.50", "north\tsouth").Validate(); !errors.Is(err, ErrInvalidAliasNetwork) {
		t.Fatalf("Validate() error = %v, want %v", err, ErrInvalidAliasNetwork)
	}
}

func TestAliasRegistryTreatsIPNotationsAsOneAddress(t *testing.T) {
	key := AliasKey{Source: "nora", Type: AliasTypeIP, Value: "2001:DB8:0::1"}
	registry := registryWith(t, ipAlias("SW-01", "nora", "2001:db8::1", "north"), ipAlias("RTR-01", "nora", "2001:DB8::1", "south"))
	var ambiguous *AmbiguousAliasError
	if _, err := registry.Resolve(AliasKey{Source: "nora", Type: AliasTypeIP, Value: "2001:db8::1"}); !errors.As(err, &ambiguous) {
		t.Fatalf("Resolve(no network) error = %v, want *AmbiguousAliasError", err)
	}
	key.Network = "south"
	if got, err := registry.Resolve(key); err != nil || got != "RTR-01" {
		t.Fatalf("Resolve(south) = %q, %v, want RTR-01", got, err)
	}

	registry = registryWith(t, ipAlias("SW-01", "nora", "2001:db8::1", ""))
	if assigned, err := registry.Register(ipAlias("SW-01", "nora", "2001:DB8::1", "north")); err != nil || !assigned {
		t.Fatalf("Register(other notation) = %v, %v, want assigned", assigned, err)
	}
	if got := registry.List(); len(got) != 1 || got[0].Value != "2001:db8::1" || got[0].Network != "north" {
		t.Fatalf("List() = %#v, want the stored alias with its network", got)
	}

	registry = registryWith(t, ipAlias("SW-01", "nora", "192.0.2.50", ""))
	if _, err := registry.Register(ipAlias("RTR-01", "ng", "::ffff:192.0.2.50", "")); !errors.Is(err, ErrConflictingAliasMapping) {
		t.Fatalf("Register(mapped IPv4) error = %v, want conflict", err)
	}
}

func TestAliasRegistryKeepsResolvingStoredDuplicatesByNotation(t *testing.T) {
	registry := registryWith(t, ipAlias("SW-01", "nora", "2001:db8::1", ""), ipAlias("RTR-01", "nora", "2001:DB8::1", ""))
	for value, want := range map[string]string{"2001:db8::1": "SW-01", "2001:DB8::1": "RTR-01"} {
		if got, err := registry.Resolve(AliasKey{Source: "nora", Type: AliasTypeIP, Value: value}); err != nil || got != want {
			t.Fatalf("Resolve(%s) = %q, %v, want %q", value, got, err, want)
		}
	}
}
