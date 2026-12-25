package ravenmcp

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"sort"
	"strings"

	"github.com/mark3labs/mcp-go/mcp"
	mcpserver "github.com/mark3labs/mcp-go/server"

	"raven/internal/domain"
	"raven/internal/service"
	"raven/internal/version"
)

const (
	ToolResolveCIRef  = "resolve_ci_ref"
	ToolRecordEvent   = "record_event"
	ToolGetTimeline   = "get_timeline"
	ToolListCIs       = "list_cis"
	ToolGetCI         = "get_ci"
	ToolGetCIMetadata = "get_ci_metadata"
	ToolSetCIMetadata = "set_ci_metadata"
)

type ServerConfig struct {
	ConfigDir string
}

func ServeStdio(args []string, configDir string, stderr io.Writer) error {
	flags := flag.NewFlagSet("mcp", flag.ContinueOnError)
	flags.SetOutput(stderr)
	if err := flags.Parse(args); err != nil {
		return err
	}
	if flags.NArg() != 0 {
		err := fmt.Errorf("mcp does not accept arguments: %s", strings.Join(flags.Args(), " "))
		fmt.Fprintln(stderr, err)
		return err
	}

	return mcpserver.ServeStdio(NewServer(ServerConfig{ConfigDir: configDir}))
}

func NewServer(config ServerConfig) *mcpserver.MCPServer {
	srv := mcpserver.NewMCPServer(
		"raven",
		version.String(),
		mcpserver.WithToolCapabilities(false),
		mcpserver.WithRecovery(),
	)
	registerTools(srv, service.New(config.ConfigDir))
	return srv
}

func ToolNames(srv *mcpserver.MCPServer) []string {
	tools := srv.ListTools()
	names := make([]string, 0, len(tools))
	for name := range tools {
		names = append(names, name)
	}
	sort.Strings(names)
	return names
}

func registerTools(srv *mcpserver.MCPServer, svc service.Service) {
	srv.AddTool(mcp.NewTool(ToolResolveCIRef,
		mcp.WithDescription("Resolve an explicit upstream CI reference (source + type + value) to Raven's canonical ci_id."),
		mcp.WithReadOnlyHintAnnotation(true),
		mcp.WithDestructiveHintAnnotation(false),
		mcp.WithIdempotentHintAnnotation(true),
		mcp.WithOpenWorldHintAnnotation(false),
		mcp.WithSchemaAdditionalProperties(false),
		mcp.WithString("source", mcp.Required(), mcp.Description("Alias source namespace, for example next-gen.")),
		mcp.WithString("type", mcp.Required(), mcp.Description("Alias type."), mcp.Enum(string(domain.AliasTypeCIID), string(domain.AliasTypeIP), string(domain.AliasTypeHostname), string(domain.AliasTypeSerial), string(domain.AliasTypeMAC))),
		mcp.WithString("value", mcp.Required(), mcp.Description("Alias value to resolve.")),
		mcp.WithString("network", mcp.Description(networkDescription)),
	), handleResolveCIRef(svc))

	srv.AddTool(mcp.NewTool(ToolRecordEvent,
		mcp.WithDescription("Record a Raven event using either canonical ci_id or a ci_ref alias object. Upstream IDs must be passed as ci_ref aliases, not as canonical ci_id."),
		mcp.WithReadOnlyHintAnnotation(false),
		mcp.WithDestructiveHintAnnotation(false),
		mcp.WithIdempotentHintAnnotation(false),
		mcp.WithOpenWorldHintAnnotation(false),
		mcp.WithSchemaAdditionalProperties(false),
		mcp.WithString("ci_id", mcp.Description("Canonical Raven CI ID when already known.")),
		mcp.WithObject("ci_ref", mcp.Description("Alias lookup object used when canonical ci_id is unknown."), mcp.Properties(ciRefSchemaProperties()), objectRequired("source", "type", "value"), mcp.AdditionalProperties(false)),
		mcp.WithObject("observed_ci", mcp.Description("What the source reports about the device. Raven refuses to save the event if it does not match the registered CI. Send only values the source reports; never infer them from event text."), mcp.Properties(observedCISchemaProperties()), mcp.AdditionalProperties(false)),
		mcp.WithString("id", mcp.Description("Optional event ID. Raven generates one when omitted.")),
		mcp.WithString("type", mcp.Required(), mcp.Description("Event type, for example observation, diagnosis, network_alert, incident, resolution.")),
		mcp.WithString("severity", mcp.Required(), mcp.Description("Event severity, for example info, warning, critical.")),
		mcp.WithString("status", mcp.Description("Optional event status. Defaults to open.")),
		mcp.WithString("summary", mcp.Required(), mcp.Description("Short operator-readable summary.")),
		mcp.WithString("details", mcp.Description("Longer diagnostic text or explanation.")),
		mcp.WithString("source", mcp.Required(), mcp.Description("Producer name, for example gemini-cli, antigravity, ollama, next-gen, or human.")),
		mcp.WithString("external_id", mcp.Description("Stable source event ID. Required unless dedup_key is provided.")),
		mcp.WithString("dedup_key", mcp.Description("Stable replay-prevention key. Required unless external_id is provided.")),
		mcp.WithString("observed_at", mcp.Required(), mcp.Description("RFC3339 timestamp for when the event was observed.")),
		mcp.WithString("ingested_at", mcp.Description("Optional RFC3339 ingest timestamp. Raven fills it when omitted.")),
		mcp.WithString("raw", mcp.Description("Raw source evidence when useful.")),
	), handleRecordEvent(svc))

	srv.AddTool(mcp.NewTool(ToolGetTimeline,
		mcp.WithDescription("Read timeline events for a canonical Raven CI ID."),
		mcp.WithReadOnlyHintAnnotation(true),
		mcp.WithDestructiveHintAnnotation(false),
		mcp.WithIdempotentHintAnnotation(true),
		mcp.WithOpenWorldHintAnnotation(false),
		mcp.WithSchemaAdditionalProperties(false),
		mcp.WithString("ci_id", mcp.Required(), mcp.Description("Canonical Raven CI ID.")),
	), handleGetTimeline(svc))

	srv.AddTool(mcp.NewTool(ToolListCIs,
		mcp.WithDescription("List known Raven configuration items."),
		mcp.WithReadOnlyHintAnnotation(true),
		mcp.WithDestructiveHintAnnotation(false),
		mcp.WithIdempotentHintAnnotation(true),
		mcp.WithOpenWorldHintAnnotation(false),
		mcp.WithSchemaAdditionalProperties(false),
		mcp.WithString("category",
			mcp.Description("Optional exact-match filter on Component.Category (e.g. 'network', 'hardware'). Empty means no filter."),
		),
		mcp.WithString("prefix",
			mcp.Description("Optional case-sensitive prefix filter on ci_id (e.g. 'TWR-'). Empty means no filter."),
		),
		mcp.WithString("query",
			mcp.Description("Optional case-insensitive substring search across ci_id, model, and notes. Empty means no filter."),
		),
		mcp.WithNumber("limit",
			mcp.Description("Optional maximum number of CIs to return after filtering. 0 or negative means no cap."),
		),
	), handleListCIs(svc))

	srv.AddTool(mcp.NewTool(ToolGetCI,
		mcp.WithDescription("Get one known Raven configuration item by canonical CI ID."),
		mcp.WithReadOnlyHintAnnotation(true),
		mcp.WithDestructiveHintAnnotation(false),
		mcp.WithIdempotentHintAnnotation(true),
		mcp.WithOpenWorldHintAnnotation(false),
		mcp.WithSchemaAdditionalProperties(false),
		mcp.WithString("ci_id", mcp.Required(), mcp.Description("Canonical Raven CI ID.")),
	), handleGetCI(svc))

	srv.AddTool(mcp.NewTool(ToolGetCIMetadata,
		mcp.WithDescription("Get the metadata sidecar entry for one canonical Raven CI ID. Returns an empty entry (no error) when the CI has no metadata yet."),
		mcp.WithReadOnlyHintAnnotation(true),
		mcp.WithDestructiveHintAnnotation(false),
		mcp.WithIdempotentHintAnnotation(true),
		mcp.WithOpenWorldHintAnnotation(false),
		mcp.WithSchemaAdditionalProperties(false),
		mcp.WithString("ci_id", mcp.Required(), mcp.Description("Canonical Raven CI ID.")),
	), handleGetCIMetadata(svc))

	srv.AddTool(mcp.NewTool(ToolSetCIMetadata,
		mcp.WithDescription("Upsert a metadata sidecar entry for one canonical Raven CI ID. Each field uses REPLACE semantics: omit a field to preserve it, supply an empty object/array to clear it, supply a non-empty value to set it. The ci_id must be registered in Raven; relationship targets may be unregistered."),
		mcp.WithReadOnlyHintAnnotation(false),
		mcp.WithDestructiveHintAnnotation(true),
		mcp.WithIdempotentHintAnnotation(true),
		mcp.WithOpenWorldHintAnnotation(false),
		mcp.WithSchemaAdditionalProperties(false),
		mcp.WithString("ci_id", mcp.Required(), mcp.Description("Canonical Raven CI ID.")),
		mcp.WithObject("attributes",
			mcp.Description("Optional map of attribute name to TypedValue. Each TypedValue is one of: {\"string\": \"x\"}, {\"number\": 45}, {\"bool\": true}, {\"enum\": \"x\"}. Exactly one field per TypedValue."),
			mcp.AdditionalProperties(true),
		),
		mcp.WithArray("relationships",
			mcp.Description("Optional array of {target_ci_id, kind} pairs. Replaces all existing relationships for the CI when supplied."),
			mcp.Items(map[string]any{
				"type": "object",
				"properties": map[string]any{
					"target_ci_id": map[string]any{"type": "string", "description": "Target canonical CI ID."},
					"kind":         map[string]any{"type": "string", "description": "Relationship kind, e.g. located-at, hosts, mounted-on."},
				},
				"required":             []string{"target_ci_id", "kind"},
				"additionalProperties": false,
			}),
		),
	), handleSetCIMetadata(svc))
}

// setCIMetadataArgs is the input schema for set_ci_metadata. Each field
// is a pointer so the handler can distinguish "omit" (preserve existing) from
// "empty" (clear) in the underlying sidecar.
type setCIMetadataArgs struct {
	CIID          string                        `json:"ci_id"`
	Attributes    *map[string]domain.TypedValue `json:"attributes,omitempty"`
	Relationships *[]domain.CIRelationship      `json:"relationships,omitempty"`
}

const networkDescription = "Optional network of an IP alias, needed when the source has the same IP in several networks. Send it only when the source reports it."

func ciRefSchemaProperties() map[string]any {
	return map[string]any{
		"source": map[string]any{"type": "string", "description": "Alias source namespace, for example next-gen."},
		"type": map[string]any{
			"type":        "string",
			"description": "Alias type.",
			"enum":        []string{string(domain.AliasTypeCIID), string(domain.AliasTypeIP), string(domain.AliasTypeHostname), string(domain.AliasTypeSerial), string(domain.AliasTypeMAC)},
		},
		"value":   map[string]any{"type": "string", "description": "Alias value to resolve."},
		"network": map[string]any{"type": "string", "description": networkDescription},
	}
}

func observedCISchemaProperties() map[string]any {
	return map[string]any{
		"category":      map[string]any{"type": "string", "description": "Observed device category, for example switch or router."},
		"serial_number": map[string]any{"type": "string", "description": "Observed serial number."},
		"mac":           map[string]any{"type": "string", "description": "Observed MAC address, in any common notation."},
		"hostname":      map[string]any{"type": "string", "description": "Observed hostname."},
	}
}

func objectRequired(fields ...string) mcp.PropertyOption {
	return func(schema map[string]any) {
		schema["required"] = fields
	}
}

func handleResolveCIRef(svc service.Service) mcpserver.ToolHandlerFunc {
	return func(ctx context.Context, request mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		source, err := request.RequireString("source")
		if err != nil {
			return mcp.NewToolResultError(err.Error()), nil
		}
		aliasType, err := request.RequireString("type")
		if err != nil {
			return mcp.NewToolResultError(err.Error()), nil
		}
		value, err := request.RequireString("value")
		if err != nil {
			return mcp.NewToolResultError(err.Error()), nil
		}
		// Ignoring a network of another type could return a CI from a network
		// the caller did not ask for.
		network := ""
		if raw := request.GetArguments()["network"]; raw != nil {
			text, ok := raw.(string)
			if !ok {
				return mcp.NewToolResultError(`argument "network" is not a string`), nil
			}
			network = text
		}

		ciID, err := svc.ResolveCIRef(service.CIRef{Source: source, Type: domain.AliasType(aliasType), Value: value, Network: network})
		if err != nil {
			if result := ambiguousCIRefResult(err); result != nil {
				return result, nil
			}
			return mcp.NewToolResultError(err.Error()), nil
		}
		return mcp.NewToolResultStructured(map[string]any{"ci_id": ciID}, ciID), nil
	}
}

func handleRecordEvent(svc service.Service) mcpserver.ToolHandlerFunc {
	return func(ctx context.Context, request mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		var input service.RecordEventInput
		if err := request.BindArguments(&input); err != nil {
			return mcp.NewToolResultError(fmt.Sprintf("invalid record event arguments: %v", err)), nil
		}
		event, identity, err := svc.RecordEventWithIdentity(input)
		if err != nil {
			var conflict *service.IdentityConflictError
			if errors.As(err, &conflict) {
				return identityConflictResult(conflict), nil
			}
			if result := ambiguousCIRefResult(err); result != nil {
				return result, nil
			}
			return mcp.NewToolResultError(readableRecordEventError(err)), nil
		}
		return mcp.NewToolResultStructuredOnly(map[string]any{"event": event, "identity": identity}), nil
	}
}

func handleGetTimeline(svc service.Service) mcpserver.ToolHandlerFunc {
	return func(ctx context.Context, request mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		ciID, err := request.RequireString("ci_id")
		if err != nil {
			return mcp.NewToolResultError(err.Error()), nil
		}
		events, err := svc.Timeline(ciID)
		if err != nil {
			return mcp.NewToolResultError(err.Error()), nil
		}
		return mcp.NewToolResultStructuredOnly(map[string]any{"ci_id": strings.TrimSpace(ciID), "events": events}), nil
	}
}

func handleListCIs(svc service.Service) mcpserver.ToolHandlerFunc {
	return func(ctx context.Context, request mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		var filter service.ListFilter
		if err := request.BindArguments(&filter); err != nil {
			return mcp.NewToolResultError(fmt.Sprintf("invalid list_cis arguments: %v", err)), nil
		}
		components, err := svc.ListCIsWithFilter(filter)
		if err != nil {
			return mcp.NewToolResultError(err.Error()), nil
		}
		return mcp.NewToolResultStructuredOnly(map[string]any{"cis": components}), nil
	}
}

func handleGetCI(svc service.Service) mcpserver.ToolHandlerFunc {
	return func(ctx context.Context, request mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		ciID, err := request.RequireString("ci_id")
		if err != nil {
			return mcp.NewToolResultError(err.Error()), nil
		}
		component, err := svc.GetCI(ciID)
		if err != nil {
			return mcp.NewToolResultError(err.Error()), nil
		}
		return mcp.NewToolResultStructuredOnly(map[string]any{"ci": component}), nil
	}
}

func handleGetCIMetadata(svc service.Service) mcpserver.ToolHandlerFunc {
	return func(ctx context.Context, request mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		ciID, err := request.RequireString("ci_id")
		if err != nil {
			return mcp.NewToolResultError(err.Error()), nil
		}
		entry, err := svc.GetCIMetadata(ciID)
		if err != nil {
			return mcp.NewToolResultError(err.Error()), nil
		}
		return mcp.NewToolResultStructuredOnly(map[string]any{
			"ci_id":         entry.CIID,
			"attributes":    entry.Attributes,
			"relationships": entry.Relationships,
		}), nil
	}
}

func handleSetCIMetadata(svc service.Service) mcpserver.ToolHandlerFunc {
	return func(ctx context.Context, request mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		var args setCIMetadataArgs
		if err := request.BindArguments(&args); err != nil {
			return mcp.NewToolResultError(fmt.Sprintf("invalid set_ci_metadata arguments: %v", err)), nil
		}
		if err := svc.SetCIMetadata(args.CIID, args.Attributes, args.Relationships); err != nil {
			return mcp.NewToolResultError(err.Error()), nil
		}
		// Return the resulting entry so callers see the post-operation state.
		entry, err := svc.GetCIMetadata(args.CIID)
		if err != nil {
			return mcp.NewToolResultError(err.Error()), nil
		}
		return mcp.NewToolResultStructuredOnly(map[string]any{
			"ci_id":         entry.CIID,
			"attributes":    entry.Attributes,
			"relationships": entry.Relationships,
		}), nil
	}
}

// identityConflict is the structured content of a refused record_event.
type identityConflict struct {
	Code             string               `json:"code"`
	Registered       service.RegisteredCI `json:"registered"`
	Observed         service.ObservedCI   `json:"observed"`
	MismatchedFields []string             `json:"mismatched_fields"`
	BelongsTo        map[string][]string  `json:"observed_belongs_to,omitempty"`
	CIRef            *service.CIRef       `json:"ci_ref,omitempty"`
	Options          []string             `json:"options"`
}

func identityConflictResult(conflict *service.IdentityConflictError) *mcp.CallToolResult {
	options := []string{
		"Record the event against the correct CI: find it with list_cis, then call record_event with that ci_id.",
		"If the observed device is not registered, register it as its own CI with `raven ci add --ci-id <ci-id> --category <category> --model <model> --serial-number <serial>`, using a CI ID given by the operator, then record the event with that ci_id.",
		"If the source reported the device data wrong, confirm the correct values with the operator and call record_event again with the corrected observed_ci.",
	}
	text := fmt.Sprintf("%s. Ask the operator how to proceed:\n- %s", conflict.Error(), strings.Join(options, "\n- "))
	result := mcp.NewToolResultStructured(identityConflict{
		Code:             "identity_conflict",
		Registered:       conflict.Registered,
		Observed:         conflict.Observed,
		MismatchedFields: conflict.MismatchedFields,
		BelongsTo:        conflict.ObservedBelongsTo,
		CIRef:            conflict.CIRef,
		Options:          options,
	}, text)
	result.IsError = true
	return result
}

type ciRefCandidate struct {
	CIID    string `json:"ci_id"`
	Network string `json:"network"`
}

// ambiguousCIRefResult returns nil when err is not an ambiguous reference.
func ambiguousCIRefResult(err error) *mcp.CallToolResult {
	var ambiguous *domain.AmbiguousAliasError
	if !errors.As(err, &ambiguous) {
		return nil
	}
	candidates := make([]ciRefCandidate, 0, len(ambiguous.Candidates))
	for _, alias := range ambiguous.Candidates {
		candidates = append(candidates, ciRefCandidate{CIID: alias.CIID, Network: alias.Network})
	}
	text := err.Error() + ". Nothing was saved. Send network if the source reports it; otherwise ask the operator which CI it is."
	result := mcp.NewToolResultStructured(map[string]any{"code": "ambiguous_ci_ref", "candidates": candidates}, text)
	result.IsError = true
	return result
}

func readableRecordEventError(err error) string {
	switch {
	case errors.Is(err, service.ErrMissingEventIdentity):
		return ToolRecordEvent + " requires ci_id or ci_ref"
	case errors.Is(err, service.ErrMissingEventDedup):
		return ToolRecordEvent + " requires external_id or dedup_key"
	default:
		return err.Error()
	}
}
