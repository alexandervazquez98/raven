package service

import (
	"errors"
	"fmt"
	"strings"
	"time"

	"raven/internal/app"
	"raven/internal/domain"
	"raven/internal/storage"
)

var (
	ErrMissingEventIdentity = errors.New("event requires ci_id or ci_ref")
	ErrMissingEventDedup    = errors.New("event requires external_id or dedup_key")
)

type Service struct {
	ConfigDir string
	Now       func() time.Time
}

type CIRef struct {
	Source string           `json:"source"`
	Type   domain.AliasType `json:"type"`
	Value  string           `json:"value"`
	// Network selects one of several equal IPs in the same source.
	Network string `json:"network,omitempty"`
}

type RecordEventInput struct {
	domain.Event
	CIRef          *CIRef      `json:"ci_ref,omitempty"`
	ObservedCI     *ObservedCI `json:"observed_ci,omitempty"`
	SourceOverride string      `json:"-"`
}

func New(configDir string) Service {
	return Service{ConfigDir: configDir}
}

func BuildDedupKey(source, externalID, eventID string) string {
	source = strings.TrimSpace(source)
	externalID = strings.TrimSpace(externalID)
	if externalID != "" {
		return source + ":" + externalID
	}
	return source + ":" + eventID
}

func (s Service) ListCIs() ([]domain.Component, error) {
	return storage.LoadComponents(app.ComponentsPath(s.ConfigDir))
}

// ListFilter narrows the results of ListCIs. Zero value means "no filter".
type ListFilter struct {
	Category string
	Prefix   string
	Query    string
	Limit    int
}

func (s Service) ListCIsWithFilter(filter ListFilter) ([]domain.Component, error) {
	components, err := storage.LoadComponents(app.ComponentsPath(s.ConfigDir))
	if err != nil {
		return nil, err
	}
	out := make([]domain.Component, 0, len(components))
	cat := strings.TrimSpace(filter.Category)
	prefix := filter.Prefix
	q := strings.ToLower(strings.TrimSpace(filter.Query))
	for _, c := range components {
		if cat != "" && string(c.Category) != cat {
			continue
		}
		if prefix != "" && !strings.HasPrefix(c.CIID, prefix) {
			continue
		}
		if q != "" {
			ciid := strings.ToLower(c.CIID)
			model := strings.ToLower(c.Model)
			notes := strings.ToLower(c.Notes)
			if !strings.Contains(ciid, q) && !strings.Contains(model, q) && !strings.Contains(notes, q) {
				continue
			}
		}
		out = append(out, c)
	}
	if filter.Limit > 0 && len(out) > filter.Limit {
		out = out[:filter.Limit]
	}
	return out, nil
}

func (s Service) GetCI(ciID string) (domain.Component, error) {
	_, inventory, err := s.loadInventory()
	if err != nil {
		return domain.Component{}, err
	}
	return inventory.Get(ciID)
}

func (s Service) ResolveCIRef(ref CIRef) (string, error) {
	_, registry, err := s.loadAliasRegistry()
	if err != nil {
		return "", err
	}
	ciID, err := registry.Resolve(ref.AliasKey())
	if err != nil {
		return "", fmt.Errorf("resolve ci_ref %s %s %s: %w", ref.Source, ref.Type, ref.Value, err)
	}
	return ciID, nil
}

func (s Service) RecordEvent(input RecordEventInput) (domain.Event, error) {
	event, _, err := s.RecordEventWithIdentity(input)
	return event, err
}

// RecordEventWithIdentity records an event like RecordEvent and also reports
// whether input.ObservedCI was verified against the resolved CI. A mismatch
// returns *IdentityConflictError and saves nothing.
func (s Service) RecordEventWithIdentity(input RecordEventInput) (domain.Event, IdentityResult, error) {
	event := input.Event.Normalize()
	if strings.TrimSpace(input.SourceOverride) != "" {
		event.Source = strings.TrimSpace(input.SourceOverride)
	}

	now := s.now()
	if event.ID == "" {
		event.ID = fmt.Sprintf("evt-%d", now.UnixNano())
	}
	if event.Status == "" {
		event.Status = "open"
	}
	if event.ExternalID == "" && event.DedupKey == "" {
		return domain.Event{}, IdentityResult{}, ErrMissingEventDedup
	}
	if event.ExternalID != "" {
		event.DedupKey = BuildDedupKey(event.Source, event.ExternalID, event.ID)
	}
	if event.IngestedAt.IsZero() {
		event.IngestedAt = now
	}
	var usedRef *CIRef
	if event.CIID == "" {
		if input.CIRef == nil {
			return domain.Event{}, IdentityResult{}, ErrMissingEventIdentity
		}
		ciID, err := s.ResolveCIRef(*input.CIRef)
		if err != nil {
			return domain.Event{}, IdentityResult{}, err
		}
		event.CIID = ciID
		usedRef = input.CIRef
	}

	_, inventory, err := s.loadInventory()
	if err != nil {
		return domain.Event{}, IdentityResult{}, err
	}
	component, err := inventory.Get(event.CIID)
	if err != nil {
		return domain.Event{}, IdentityResult{}, err
	}
	var aliases []domain.Alias
	if input.ObservedCI != nil && input.ObservedCI.needsAliases() {
		if aliases, _, err = s.loadAliasRegistry(); err != nil {
			return domain.Event{}, IdentityResult{}, err
		}
	}
	identity, err := checkIdentity(component, aliases, input.ObservedCI, usedRef)
	if err != nil {
		return domain.Event{}, IdentityResult{}, err
	}

	events, err := storage.LoadEvents(app.EventsPath(s.ConfigDir))
	if err != nil {
		return domain.Event{}, IdentityResult{}, err
	}
	events = append(events, event)
	if err := storage.SaveEvents(app.EventsPath(s.ConfigDir), events); err != nil {
		return domain.Event{}, IdentityResult{}, err
	}
	return event, identity, nil
}

func (s Service) Timeline(ciID string) ([]domain.Event, error) {
	ciID = strings.TrimSpace(ciID)
	_, inventory, err := s.loadInventory()
	if err != nil {
		return nil, err
	}
	if _, err := inventory.Get(ciID); err != nil {
		return nil, err
	}

	events, err := storage.LoadEvents(app.EventsPath(s.ConfigDir))
	if err != nil {
		return nil, err
	}
	matched := make([]domain.Event, 0)
	for _, event := range events {
		if event.CIID == ciID {
			matched = append(matched, event)
		}
	}
	return matched, nil
}

// GetCIMetadata returns the metadata sidecar entry for ciID. When the sidecar
// has no entry for ciID, the function returns an empty entry carrying the
// requested ci_id and nil/empty maps/slices (no error). Whitespace around the
// ci_id argument is trimmed before lookup.
func (s Service) GetCIMetadata(ciID string) (domain.CIMetadataEntry, error) {
	sidecar, err := storage.LoadMetadata(app.MetadataPath(s.ConfigDir))
	if err != nil {
		return domain.CIMetadataEntry{}, err
	}
	trimmed := strings.TrimSpace(ciID)
	for _, entry := range sidecar.Entries {
		if strings.TrimSpace(entry.CIID) == trimmed {
			return entry, nil
		}
	}
	return domain.CIMetadataEntry{CIID: ciID}, nil
}

// SetCIMetadata upserts the metadata sidecar entry for ciID. The attributes
// and relationships arguments use REPLACE semantics with a three-way pointer
// contract: nil means "do not touch the existing field"; a non-nil pointer to
// an empty map/slice means "clear the field"; a non-nil pointer to a populated
// map/slice means "replace the field". The whole sidecar is validated before
// save by storage.SaveMetadata, so duplicated ci_id, malformed TypedValue, and
// self-referential relationships all surface here as domain sentinels.
// A non-blank ciID that is not in the inventory returns
// domain.ErrComponentNotFound; relationship targets are not checked.
func (s Service) SetCIMetadata(ciID string, attributes *map[string]domain.TypedValue, relationships *[]domain.CIRelationship) error {
	trimmed := strings.TrimSpace(ciID)
	// A blank ciID falls through so sidecar validation reports it as missing.
	if trimmed != "" {
		if _, err := s.GetCI(trimmed); err != nil {
			return err
		}
	}
	sidecar, err := storage.LoadMetadata(app.MetadataPath(s.ConfigDir))
	if err != nil {
		return err
	}
	idx := -1
	for i, entry := range sidecar.Entries {
		if strings.TrimSpace(entry.CIID) == trimmed {
			idx = i
			break
		}
	}
	var entry domain.CIMetadataEntry
	if idx >= 0 {
		entry = sidecar.Entries[idx]
	} else {
		entry = domain.CIMetadataEntry{CIID: ciID}
	}
	if entry.Attributes == nil {
		entry.Attributes = map[string]domain.TypedValue{}
	}
	if attributes != nil {
		entry.Attributes = *attributes
	}
	if relationships != nil {
		entry.Relationships = *relationships
	}
	if idx >= 0 {
		sidecar.Entries[idx] = entry
	} else {
		sidecar.Entries = append(sidecar.Entries, entry)
	}
	return storage.SaveMetadata(app.MetadataPath(s.ConfigDir), sidecar)
}

func (r CIRef) AliasKey() domain.AliasKey {
	return domain.AliasKey{Source: r.Source, Type: r.Type, Value: r.Value, Network: r.Network}
}

func (s Service) now() time.Time {
	if s.Now != nil {
		return s.Now().UTC()
	}
	return time.Now().UTC()
}

func (s Service) loadInventory() ([]domain.Component, *domain.Inventory, error) {
	components, err := storage.LoadComponents(app.ComponentsPath(s.ConfigDir))
	if err != nil {
		return nil, nil, err
	}

	inventory := domain.NewInventory()
	for _, component := range components {
		if err := inventory.Add(component); err != nil {
			return nil, nil, err
		}
	}
	return components, inventory, nil
}

func (s Service) loadAliasRegistry() ([]domain.Alias, *domain.AliasRegistry, error) {
	aliases, err := storage.LoadAliases(app.AliasesPath(s.ConfigDir))
	if err != nil {
		return nil, nil, err
	}

	registry := domain.NewAliasRegistry()
	for _, alias := range aliases {
		if err := registry.Add(alias); err != nil {
			return nil, nil, err
		}
	}
	return aliases, registry, nil
}
