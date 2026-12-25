package service

import (
	"fmt"
	"slices"
	"strings"

	"raven/internal/domain"
)

// ObservedCI is what the event source reports about the device. It is only
// compared with the registered component and aliases and is never persisted.
type ObservedCI struct {
	Category     string `json:"category,omitempty"`
	SerialNumber string `json:"serial_number,omitempty"`
	MAC          string `json:"mac,omitempty"`
	Hostname     string `json:"hostname,omitempty"`
}

func (o ObservedCI) needsAliases() bool {
	return strings.TrimSpace(o.MAC) != "" || strings.TrimSpace(o.Hostname) != ""
}

type IdentityStatus string

const (
	// IdentityVerified means a serial number or MAC identified the device.
	IdentityVerified IdentityStatus = "verified"
	// IdentityPartial means only descriptive data matched, so another similar
	// device is still possible.
	IdentityPartial IdentityStatus = "partial"
	// IdentityUnverified means nothing could be compared.
	IdentityUnverified IdentityStatus = "unverified"
)

// IdentityResult says whether a saved event was checked against observed data.
type IdentityResult struct {
	Status         IdentityStatus `json:"status"`
	ComparedFields []string       `json:"compared_fields"`
}

// RegisteredCI is the registered side of an identity conflict.
type RegisteredCI struct {
	CIID         string `json:"ci_id"`
	Category     string `json:"category"`
	SerialNumber string `json:"serial_number"`
}

// IdentityConflictError reports observed data that contradicts the resolved CI.
// ObservedBelongsTo maps a mismatched mac or hostname to the CIs it is
// registered to. CIRef is set only when it was used to resolve that CI.
type IdentityConflictError struct {
	Registered        RegisteredCI
	Observed          ObservedCI
	MismatchedFields  []string
	ObservedBelongsTo map[string][]string
	CIRef             *CIRef
}

func (e *IdentityConflictError) Error() string {
	registered := map[string]string{"category": e.Registered.Category, "serial_number": e.Registered.SerialNumber}
	observed := map[string]string{"category": e.Observed.Category, "serial_number": e.Observed.SerialNumber, "mac": e.Observed.MAC, "hostname": e.Observed.Hostname}
	details := make([]string, 0, len(e.MismatchedFields))
	for _, field := range e.MismatchedFields {
		if owners := e.ObservedBelongsTo[field]; len(owners) > 0 {
			details = append(details, fmt.Sprintf("observed %s %q is registered to %s", field, observed[field], strings.Join(owners, ", ")))
			continue
		}
		details = append(details, fmt.Sprintf("%s registered %q, observed %q", field, registered[field], observed[field]))
	}
	return fmt.Sprintf("identity conflict with CI %s: %s; event not saved", e.Registered.CIID, strings.Join(details, "; "))
}

// checkIdentity compares each non-blank observed field with what is registered.
// Fields with nothing registered to compare are skipped. A mac or hostname
// conflicts only when it is registered to other CIs and not to this one: an
// unknown value may just be an alias nobody added.
func checkIdentity(component domain.Component, aliases []domain.Alias, observed *ObservedCI, usedRef *CIRef) (IdentityResult, error) {
	result := IdentityResult{Status: IdentityUnverified, ComparedFields: []string{}}
	if observed == nil {
		return result, nil
	}

	var mismatched []string
	owners := map[string][]string{}
	compare := func(name string, matches, identifies bool) {
		result.ComparedFields = append(result.ComparedFields, name)
		switch {
		case !matches:
			mismatched = append(mismatched, name)
		case identifies:
			result.Status = IdentityVerified
		case result.Status == IdentityUnverified:
			result.Status = IdentityPartial
		}
	}
	compareValue := func(name, registered, seen string, identifies bool) {
		registered, seen = strings.TrimSpace(registered), strings.TrimSpace(seen)
		if registered != "" && seen != "" {
			compare(name, strings.EqualFold(registered, seen), identifies)
		}
	}
	compareAlias := func(name string, aliasType domain.AliasType, seen string, identifies bool) {
		here, others := aliasOwners(aliases, aliasType, seen, component.CIID)
		if !here && len(others) == 0 {
			return
		}
		if !here {
			owners[name] = others
		}
		// A value shared with other CIs cannot identify this one.
		compare(name, here, identifies && len(others) == 0)
	}

	compareValue("category", string(component.Category), observed.Category, false)
	compareValue("serial_number", component.SerialNumber, observed.SerialNumber, true)
	compareAlias("mac", domain.AliasTypeMAC, observed.MAC, true)
	compareAlias("hostname", domain.AliasTypeHostname, observed.Hostname, false)

	if len(mismatched) > 0 {
		return IdentityResult{}, &IdentityConflictError{
			Registered: RegisteredCI{
				CIID:         component.CIID,
				Category:     string(component.Category),
				SerialNumber: component.SerialNumber,
			},
			Observed:          *observed,
			MismatchedFields:  mismatched,
			ObservedBelongsTo: owners,
			CIRef:             usedRef,
		}
	}
	return result, nil
}

// aliasOwners reports whether value is registered to ciID in any source, and
// which other CIs it is registered to.
func aliasOwners(aliases []domain.Alias, aliasType domain.AliasType, value, ciID string) (here bool, others []string) {
	value = comparableAlias(aliasType, value)
	if value == "" {
		return false, nil
	}
	ciID = strings.TrimSpace(ciID)
	for _, alias := range aliases {
		alias = alias.Normalize()
		if alias.Type != aliasType || comparableAlias(aliasType, alias.Value) != value {
			continue
		}
		if alias.CIID == ciID {
			here = true
		} else if !slices.Contains(others, alias.CIID) {
			others = append(others, alias.CIID)
		}
	}
	slices.Sort(others)
	return here, others
}

// comparableAlias ignores case and, for MACs, the separator notation.
func comparableAlias(aliasType domain.AliasType, value string) string {
	value = strings.ToLower(strings.TrimSpace(value))
	if aliasType == domain.AliasTypeMAC {
		value = strings.NewReplacer(":", "", "-", "", ".", "").Replace(value)
	}
	return value
}
