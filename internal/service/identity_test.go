package service

import (
	"errors"
	"reflect"
	"strings"
	"testing"

	"raven/internal/app"
	"raven/internal/domain"
	"raven/internal/storage"
)

func TestRecordEventWithIdentityComparesObservedCI(t *testing.T) {
	tests := []struct {
		name       string
		registered domain.Component
		observed   *ObservedCI
		status     IdentityStatus
		compared   []string
		mismatched []string
	}{
		{
			name:       "trimmed case-insensitive match",
			registered: domain.Component{Category: " Switch", SerialNumber: "ABC-1 "},
			observed:   &ObservedCI{Category: "SWITCH ", SerialNumber: " abc-1"},
			status:     IdentityVerified,
			compared:   []string{"category", "serial_number"},
		},
		{
			name:       "blank registered serial is skipped",
			registered: domain.Component{Category: "switch", SerialNumber: "  "},
			observed:   &ObservedCI{Category: "switch", SerialNumber: "ABC-1"},
			status:     IdentityPartial,
			compared:   []string{"category"},
		},
		{
			name:       "nothing comparable",
			registered: domain.Component{Category: "switch"},
			observed:   &ObservedCI{SerialNumber: "ABC-1"},
			status:     IdentityUnverified,
			compared:   []string{},
		},
		{
			name:       "blank observed fields are skipped",
			registered: domain.Component{Category: "switch", SerialNumber: "ABC-1"},
			observed:   &ObservedCI{Category: " ", SerialNumber: ""},
			status:     IdentityUnverified,
			compared:   []string{},
		},
		{
			name:       "no observed data",
			registered: domain.Component{Category: "switch"},
			status:     IdentityUnverified,
			compared:   []string{},
		},
		{
			name:       "one mismatch among matches",
			registered: domain.Component{Category: "switch", SerialNumber: "ABC-1"},
			observed:   &ObservedCI{Category: "switch", SerialNumber: "XYZ-9"},
			mismatched: []string{"serial_number"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			configDir := t.TempDir()
			component := tt.registered
			component.CIID, component.Model = "SW-01", "S1"
			if err := storage.SaveComponents(app.ComponentsPath(configDir), []domain.Component{component}); err != nil {
				t.Fatalf("SaveComponents() error = %v, want nil", err)
			}
			event := validEventWithoutIdentity()
			event.CIID = "SW-01"

			saved, identity, err := New(configDir).RecordEventWithIdentity(RecordEventInput{Event: event, ObservedCI: tt.observed})

			events, loadErr := storage.LoadEvents(app.EventsPath(configDir))
			if loadErr != nil {
				t.Fatalf("LoadEvents() error = %v, want nil", loadErr)
			}
			if tt.mismatched != nil {
				var conflict *IdentityConflictError
				if !errors.As(err, &conflict) {
					t.Fatalf("error = %v, want *IdentityConflictError", err)
				}
				if !reflect.DeepEqual(conflict.MismatchedFields, tt.mismatched) || conflict.Registered.CIID != "SW-01" || conflict.CIRef != nil {
					t.Fatalf("conflict = %#v, want mismatched %v on SW-01", conflict, tt.mismatched)
				}
				if len(events) != 0 {
					t.Fatalf("events = %#v, want none", events)
				}
				return
			}
			if err != nil {
				t.Fatalf("error = %v, want nil", err)
			}
			want := IdentityResult{Status: tt.status, ComparedFields: tt.compared}
			if !reflect.DeepEqual(identity, want) {
				t.Fatalf("identity = %#v, want %#v", identity, want)
			}
			if len(events) != 1 || events[0].ID != saved.ID {
				t.Fatalf("events = %#v, want saved event %q", events, saved.ID)
			}
		})
	}
}

func TestRecordEventRejectsObservedCIMismatch(t *testing.T) {
	configDir := t.TempDir()
	seedCIAndAlias(t, configDir)

	_, err := New(configDir).RecordEvent(RecordEventInput{
		Event:      validEventWithoutIdentity(),
		CIRef:      &CIRef{Source: "next-gen", Type: domain.AliasTypeCIID, Value: "42"},
		ObservedCI: &ObservedCI{Category: "router"},
	})

	var conflict *IdentityConflictError
	if !errors.As(err, &conflict) {
		t.Fatalf("RecordEvent() error = %v, want *IdentityConflictError", err)
	}
	if conflict.CIRef == nil || conflict.CIRef.Value != "42" {
		t.Fatalf("conflict.CIRef = %#v, want the ref used", conflict.CIRef)
	}
	events, err := storage.LoadEvents(app.EventsPath(configDir))
	if err != nil || len(events) != 0 {
		t.Fatalf("LoadEvents() = %#v, %v, want none", events, err)
	}
}

func TestRecordEventWithIdentityComparesObservedAliases(t *testing.T) {
	aliases := []domain.Alias{
		{CIID: "SW-01", Source: "nora", Type: domain.AliasTypeMAC, Value: "00:1A:2B:3C:4D:5E"},
		{CIID: "SW-01", Source: "nora", Type: domain.AliasTypeHostname, Value: "core-sw"},
		{CIID: "SW-02", Source: "next-gen", Type: domain.AliasTypeMAC, Value: "00:1a:2b:3c:4d:ff"},
		{CIID: "SW-02", Source: "next-gen", Type: domain.AliasTypeHostname, Value: "edge-sw"},
		{CIID: "SW-01", Source: "nora", Type: domain.AliasTypeMAC, Value: "02:00:00:00:00:01"},
		{CIID: "SW-02", Source: "next-gen", Type: domain.AliasTypeMAC, Value: "02:00:00:00:00:01"},
	}
	tests := []struct {
		name       string
		observed   ObservedCI
		status     IdentityStatus
		compared   []string
		mismatched []string
		owners     map[string][]string
	}{
		{name: "mac in another notation verifies", observed: ObservedCI{MAC: "001a.2b3c.4d5e"}, status: IdentityVerified, compared: []string{"mac"}},
		{name: "hostname alone is partial", observed: ObservedCI{Hostname: " CORE-SW "}, status: IdentityPartial, compared: []string{"hostname"}},
		{name: "category alone is partial", observed: ObservedCI{Category: "switch"}, status: IdentityPartial, compared: []string{"category"}},
		{name: "unknown mac and hostname are not compared", observed: ObservedCI{MAC: "00:00:00:00:00:09", Hostname: "new-sw"}, status: IdentityUnverified, compared: []string{}},
		{name: "mac shared with another CI is partial", observed: ObservedCI{MAC: "02-00-00-00-00-01"}, status: IdentityPartial, compared: []string{"mac"}},
		{name: "mac of another switch", observed: ObservedCI{Category: "switch", MAC: "00-1A-2B-3C-4D-FF"}, mismatched: []string{"mac"}, owners: map[string][]string{"mac": {"SW-02"}}},
		{name: "hostname of another switch beats matching mac", observed: ObservedCI{MAC: "00:1a:2b:3c:4d:5e", Hostname: "edge-sw"}, mismatched: []string{"hostname"}, owners: map[string][]string{"hostname": {"SW-02"}}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			configDir := t.TempDir()
			if err := storage.SaveComponents(app.ComponentsPath(configDir), []domain.Component{
				{CIID: "SW-01", Category: "switch", Model: "S1"},
				{CIID: "SW-02", Category: "switch", Model: "S1"},
			}); err != nil {
				t.Fatalf("SaveComponents() error = %v, want nil", err)
			}
			if err := storage.SaveAliases(app.AliasesPath(configDir), aliases); err != nil {
				t.Fatalf("SaveAliases() error = %v, want nil", err)
			}
			event := validEventWithoutIdentity()
			event.CIID = "SW-01"

			_, identity, err := New(configDir).RecordEventWithIdentity(RecordEventInput{Event: event, ObservedCI: &tt.observed})

			events, loadErr := storage.LoadEvents(app.EventsPath(configDir))
			if loadErr != nil {
				t.Fatalf("LoadEvents() error = %v, want nil", loadErr)
			}
			if tt.mismatched != nil {
				var conflict *IdentityConflictError
				if !errors.As(err, &conflict) {
					t.Fatalf("error = %v, want *IdentityConflictError", err)
				}
				if !reflect.DeepEqual(conflict.MismatchedFields, tt.mismatched) || !reflect.DeepEqual(conflict.ObservedBelongsTo, tt.owners) {
					t.Fatalf("conflict = %#v, want mismatched %v owned by %v", conflict, tt.mismatched, tt.owners)
				}
				if !strings.Contains(err.Error(), "SW-02") {
					t.Fatalf("error = %q, want the owning CI named", err)
				}
				if len(events) != 0 {
					t.Fatalf("events = %#v, want none", events)
				}
				return
			}
			if err != nil {
				t.Fatalf("error = %v, want nil", err)
			}
			if want := (IdentityResult{Status: tt.status, ComparedFields: tt.compared}); !reflect.DeepEqual(identity, want) {
				t.Fatalf("identity = %#v, want %#v", identity, want)
			}
			if len(events) != 1 {
				t.Fatalf("events = %#v, want one", events)
			}
		})
	}
}
