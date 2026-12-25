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
	advice := ""
	for _, alias := range e.Candidates {
		network := alias.Network
		if network == "" {
			network = "no network"
			advice = "; aliases with no network need one assigned first"
		}
		candidates = append(candidates, fmt.Sprintf("%s (%s)", network, alias.CIID))
	}
	return "alias matches several networks, specify one: " + strings.Join(candidates, ", ") + advice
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

	var unassigned *Alias
	for _, existing := range r.List() {
		if existing.Type != AliasTypeIP || existing.CIID != alias.CIID || existing.Source != alias.Source ||
			!sameAliasValue(AliasTypeIP, existing.Value, alias.Value) {
			continue
		}
		if alias.Network == "" || existing.Network == alias.Network {
			return false, ErrDuplicateAliasKey
		}
		if existing.Network == "" {
			unassigned = &existing
		}
	}

	conflict := &IPConflictError{Requested: alias}
	for _, existing := range r.List() {
		if existing.Type != AliasTypeIP || existing.CIID == alias.CIID || !ipClash(existing, alias) {
			continue
		}
		// Assigning a network never makes an existing duplicate worse, so only
		// the same network blocks it. Otherwise duplicates could not be fixed.
		if unassigned == nil || existing.Network == alias.Network {
			conflict.Existing = append(conflict.Existing, existing)
		}
	}
	if len(conflict.Existing) > 0 {
		return false, conflict
	}
	if unassigned == nil {
		return false, r.Add(alias)
	}
	delete(r.aliases, unassigned.Key())
	unassigned.Network = alias.Network
	return true, r.Add(*unassigned)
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
	return sameAliasValue(AliasTypeIP, a.Value, b.Value) &&
		(a.Network == "" || b.Network == "" || a.Network == b.Network)
}

// sameAliasValue compares IPs by address, so notation does not matter, and
// every other type exactly.
func sameAliasValue(aliasType AliasType, a, b string) bool {
	if aliasType == AliasTypeIP {
		return comparableIP(a) == comparableIP(b)
	}
	return a == b
}

func comparableIP(value string) string {
	if addr, err := netip.ParseAddr(value); err == nil {
		return addr.Unmap().String()
	}
	return value
}
