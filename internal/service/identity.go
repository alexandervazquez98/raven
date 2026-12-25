package service

import (
	"fmt"
	"strings"

	"raven/internal/domain"
)

// ObservedCI is what the event source reports about the device. It is only
// compared with the registered component and is never persisted.
type ObservedCI struct {
	Category     string `json:"category,omitempty"`
	SerialNumber string `json:"serial_number,omitempty"`
}

type IdentityStatus string

const (
	IdentityVerified   IdentityStatus = "verified"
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
// CIRef is set only when it was used to resolve that CI.
type IdentityConflictError struct {
	Registered       RegisteredCI
	Observed         ObservedCI
	MismatchedFields []string
	CIRef            *CIRef
}

func (e *IdentityConflictError) Error() string {
	registered := map[string]string{"category": e.Registered.Category, "serial_number": e.Registered.SerialNumber}
	observed := map[string]string{"category": e.Observed.Category, "serial_number": e.Observed.SerialNumber}
	details := make([]string, 0, len(e.MismatchedFields))
	for _, field := range e.MismatchedFields {
		details = append(details, fmt.Sprintf("%s registered %q, observed %q", field, registered[field], observed[field]))
	}
	return fmt.Sprintf("identity conflict with CI %s: %s; event not saved", e.Registered.CIID, strings.Join(details, "; "))
}

// checkIdentity compares each non-blank observed field with the registered
// component. A blank registered value leaves nothing to compare.
func checkIdentity(component domain.Component, observed *ObservedCI, usedRef *CIRef) (IdentityResult, error) {
	result := IdentityResult{Status: IdentityUnverified, ComparedFields: []string{}}
	if observed == nil {
		return result, nil
	}

	fields := []struct{ name, registered, observed string }{
		{"category", string(component.Category), observed.Category},
		{"serial_number", component.SerialNumber, observed.SerialNumber},
	}
	var mismatched []string
	for _, field := range fields {
		registered, seen := strings.TrimSpace(field.registered), strings.TrimSpace(field.observed)
		if registered == "" || seen == "" {
			continue
		}
		result.ComparedFields = append(result.ComparedFields, field.name)
		if !strings.EqualFold(registered, seen) {
			mismatched = append(mismatched, field.name)
		}
	}

	if len(mismatched) > 0 {
		return IdentityResult{}, &IdentityConflictError{
			Registered: RegisteredCI{
				CIID:         component.CIID,
				Category:     string(component.Category),
				SerialNumber: component.SerialNumber,
			},
			Observed:         *observed,
			MismatchedFields: mismatched,
			CIRef:            usedRef,
		}
	}
	if len(result.ComparedFields) > 0 {
		result.Status = IdentityVerified
	}
	return result, nil
}
