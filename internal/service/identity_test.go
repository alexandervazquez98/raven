package service

import (
	"errors"
	"reflect"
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
			status:     IdentityVerified,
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
