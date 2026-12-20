package agentquery

import (
	"fmt"
	"strings"
)

const (
	PrivacyContract   = "Private-category projects and tasks are hidden by default except for the originating project. Projects listed in private_readers can also query other private categories while privacy mode is off. Demo recording package paths require portfolio scope or a host-provided attachment/confirmation grant. A responsibility outside its audience, or whose manager project is hidden or not currently tracked, is indistinguishable from an absent one. Help Chat transcripts, raw event payloads, and arbitrary repository files are not available through this catalog."
	FreshnessContract = "Query results are bounded and include an as_of timestamp. Most use persisted snapshots; delegated task activity additionally samples the recorded provider log modification time, with source and host_observed_at identifying the evidence; knowledge queries return built-in documentation, and integrations queries read native configuration or fetch catalogs as their freshness metadata specifies. They do not claim to mirror transient in-memory TUI state or running-session tool availability."
)

func ListReport(domainRaw string, scope Scope, available bool) (map[string]any, error) {
	domain := NormalizeDomain(domainRaw)
	if strings.TrimSpace(domainRaw) != "" && domain == "" {
		return nil, fmt.Errorf("unsupported LCR query domain")
	}
	queries := []CapabilitySummary{}
	nextStep := "Call list_lcr_queries again with one exact domain to load its compact query summaries."
	if domain != "" {
		queries = CapabilitySummaries(domain, scope)
		nextStep = "Call describe_lcr_query with one exact query name before running it."
	}
	return map[string]any{
		"success":            true,
		"query_scope":        NormalizeScope(string(scope)),
		"queries_available":  available,
		"domains":            DomainSummaries(),
		"queries":            queries,
		"next_step":          nextStep,
		"privacy_contract":   PrivacyContract,
		"freshness_contract": FreshnessContract,
	}, nil
}

func DescribeReport(nameRaw string, scope Scope, executionTool string) (map[string]any, error) {
	capability, ok := CapabilityByName(Name(strings.TrimSpace(nameRaw)))
	if !ok {
		return nil, fmt.Errorf("unknown LCR query")
	}
	if !ScopeAllows(scope, capability.Scope) {
		return nil, fmt.Errorf("LCR query %q requires %s scope; this embedded session has %s scope", capability.Name, capability.Scope, NormalizeScope(string(scope)))
	}
	return map[string]any{
		"success": true,
		"query":   capability,
		"execution": map[string]any{
			"tool": strings.TrimSpace(executionTool),
			"arguments": map[string]any{
				"query":     capability.Name,
				"arguments": "Use an object matching query.input_schema.",
			},
		},
	}, nil
}
