package domain

import (
	"fmt"
	"net/netip"
	"sort"
	"strings"
)

// IPConflictError reports an IP already registered to other CIs in the same
// network, or where a missing network makes it impossible to tell.
type IPConflictError struct {
	Requested Alias
	Existing  []Alias
}

func (e *IPConflictError) Error() string {
	owners := make([]string, 0, len(e.Existing))
	for _, alias := range e.Existing {
		network := "no network"
		if alias.Network != "" {
			network = "network " + alias.Network
		}
		owners = append(owners, fmt.Sprintf("%s (source %s, %s)", alias.CIID, alias.Source, network))
	}
	return fmt.Sprintf("IP %s is already registered to %s", e.Requested.Value, strings.Join(owners, ", "))
}

func (e *IPConflictError) Unwrap() error { return ErrConflictingAliasMapping }

// AmbiguousAliasError reports a lookup without a network that matches
// different CIs.
type AmbiguousAliasError struct {
	Candidates []Alias
}

func (e *AmbiguousAliasError) Error() string {
	candidates := make([]string, 0, len(e.Candidates))
	for _, alias := range e.Candidates {
		network := alias.Network
		if network == "" {
			network = "no network"
		}
		candidates = append(candidates, fmt.Sprintf("%s (%s)", network, alias.CIID))
	}
	return "alias matches several networks, specify one: " + strings.Join(candidates, ", ")
}

// Register adds an alias chosen by an operator. Unlike Add, which also loads
// stored data, it rejects an IP that belongs to another CI. Registering an
// existing IP alias again with a network assigns that network to it.
func (r *AliasRegistry) Register(alias Alias) (assigned bool, err error) {
	alias = alias.Normalize()
	if alias.Type != AliasTypeIP {
		return false, r.Add(alias)
	}
	if err := alias.Validate(); err != nil {
		return false, err
	}

	unassigned := alias.Key()
	unassigned.Network = ""
	current, hasUnassigned := r.aliases[unassigned]
	assigned = alias.Network != "" && hasUnassigned && current.CIID == alias.CIID

	conflict := &IPConflictError{Requested: alias}
	for _, existing := range r.List() {
		if existing.Type != AliasTypeIP {
			continue
		}
		if existing.CIID == alias.CIID {
			sameEntry := existing.Source == alias.Source && existing.Value == alias.Value
			if sameEntry && (alias.Network == "" || existing.Network == alias.Network) {
				return false, ErrDuplicateAliasKey
			}
			continue
		}
		// Assigning a network never makes an existing duplicate worse, so only
		// the same network blocks it. Otherwise duplicates could not be fixed.
		if ipClash(existing, alias) && (!assigned || existing.Network == alias.Network) {
			conflict.Existing = append(conflict.Existing, existing)
		}
	}
	if len(conflict.Existing) > 0 {
		return false, conflict
	}
	if assigned {
		delete(r.aliases, unassigned)
	}
	return assigned, r.Add(alias)
}

// IPConflicts lists the IP aliases that clash with an alias of another CI,
// ordered by value.
func (r *AliasRegistry) IPConflicts() []Alias {
	aliases := r.List()
	var conflicts []Alias
	for _, alias := range aliases {
		for _, other := range aliases {
			if alias.Type == AliasTypeIP && other.Type == AliasTypeIP && alias.CIID != other.CIID && ipClash(alias, other) {
				conflicts = append(conflicts, alias)
				break
			}
		}
	}
	sort.SliceStable(conflicts, func(i, j int) bool {
		return comparableIP(conflicts[i].Value) < comparableIP(conflicts[j].Value)
	})
	return conflicts
}

// ipClash reports whether two IP aliases may be the same address. A missing
// network can be any network.
func ipClash(a, b Alias) bool {
	return comparableIP(a.Value) == comparableIP(b.Value) &&
		(a.Network == "" || b.Network == "" || a.Network == b.Network)
}

func comparableIP(value string) string {
	if addr, err := netip.ParseAddr(value); err == nil {
		return addr.String()
	}
	return strings.ToLower(value)
}
