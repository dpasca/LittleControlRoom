package control

import (
	"sort"
	"strings"
)

type CapabilitySummary struct {
	Name         CapabilityName     `json:"name"`
	Domain       CapabilityDomain   `json:"domain"`
	Scope        AuthorityScope     `json:"scope"`
	Description  string             `json:"description"`
	Risk         RiskLevel          `json:"risk"`
	Confirmation ConfirmationPolicy `json:"confirmation"`
	RequiresHost bool               `json:"requires_host"`
	Async        bool               `json:"async"`
}

type DomainSummary struct {
	Domain      CapabilityDomain `json:"domain"`
	Description string           `json:"description"`
}

func DomainSummaries() []DomainSummary {
	return []DomainSummary{
		{Domain: CapabilityDomainIntegrations, Description: "Agent skills, native plugins, MCP configuration, and connection checks."},
		{Domain: CapabilityDomainEngineer, Description: "Embedded engineer messages, handoffs, turn starts, and active-turn steering."},
		{Domain: CapabilityDomainTask, Description: "Temporary delegated agent tasks and their lifecycle."},
		{Domain: CapabilityDomainProject, Description: "Repository creation, registration, organization, and archive state."},
		{Domain: CapabilityDomainWorktree, Description: "Operator-confirmed linked worktree removal and LCR cleanup."},
		{Domain: CapabilityDomainTodo, Description: "Project TODO capture, completion, worktrees, and tracked engineer work."},
		{Domain: CapabilityDomainSettings, Description: "Little Control Room application settings."},
		{Domain: CapabilityDomainGit, Description: "Git review, operator-confirmed commit preparation, and reused submodule worktree alignment."},
		{Domain: CapabilityDomainResponsibility, Description: "Designate managers for ongoing responsibilities and approve or stop their recurring checks."},
	}
}

func CapabilitySummaries(domain CapabilityDomain, authority AuthorityScope) []CapabilitySummary {
	domain = NormalizeCapabilityDomain(string(domain))
	authority = NormalizeAuthorityScope(string(authority))
	out := make([]CapabilitySummary, 0, len(CapabilityNameValues()))
	for _, capability := range Capabilities() {
		if domain != "" && capability.Domain != domain {
			continue
		}
		if !AuthorityAllows(authority, capability.Scope) {
			continue
		}
		out = append(out, CapabilitySummary{
			Name:         capability.Name,
			Domain:       capability.Domain,
			Scope:        capability.Scope,
			Description:  strings.TrimSpace(capability.Description),
			Risk:         capability.Risk,
			Confirmation: capability.Confirmation,
			RequiresHost: capability.RequiresHost,
			Async:        capability.Async,
		})
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Domain != out[j].Domain {
			return out[i].Domain < out[j].Domain
		}
		return out[i].Name < out[j].Name
	})
	return out
}

func capabilityWithCatalogMetadata(capability Capability) Capability {
	switch capability.Name {
	case CapabilityEngineerSendPrompt:
		capability.Domain = CapabilityDomainEngineer
		capability.Scope = AuthorityScopeProject
		capability.Async = true
	case CapabilityEngineerCancelWakeup, CapabilityEngineerBoardWatchRegister, CapabilityEngineerBoardWatchUnregister:
		capability.Domain = CapabilityDomainEngineer
		capability.Scope = AuthorityScopeProject
	case CapabilityAgentTaskCreate, CapabilityAgentTaskContinue:
		capability.Domain = CapabilityDomainTask
		capability.Scope = AuthorityScopePortfolio
		capability.Async = true
	case CapabilityAgentTaskClose:
		capability.Domain = CapabilityDomainTask
		capability.Scope = AuthorityScopePortfolio
		capability.Async = true
	case CapabilityProjectCreateAndStartEngineer:
		capability.Domain = CapabilityDomainProject
		capability.Scope = AuthorityScopePortfolio
		capability.Async = true
	case CapabilityProjectSetCategory, CapabilityProjectArchive, CapabilityScratchTaskArchive:
		capability.Domain = CapabilityDomainProject
		capability.Scope = AuthorityScopePortfolio
	case CapabilityTodoCreateWorktreeAndStartEngineer:
		capability.Domain = CapabilityDomainTodo
		capability.Scope = AuthorityScopeProject
		capability.Async = true
	case CapabilityTodoAdd, CapabilityTodoComplete:
		capability.Domain = CapabilityDomainTodo
		capability.Scope = AuthorityScopeProject
	case CapabilitySettingsUpdate:
		capability.Domain = CapabilityDomainSettings
		capability.Scope = AuthorityScopeHost
	case CapabilityGitPrepareCommit:
		capability.Domain = CapabilityDomainGit
		capability.Scope = AuthorityScopeProject
	case CapabilityGitSubmoduleAlign:
		capability.Domain = CapabilityDomainGit
		capability.Scope = AuthorityScopeProject
		capability.Async = true
	case CapabilityResponsibilityDesignate, CapabilityResponsibilityRevoke, CapabilityManagerSchedule, CapabilityManagerScheduleStop, CapabilityManagerScheduleMove:
		capability.Domain = CapabilityDomainResponsibility
		capability.Scope = AuthorityScopePortfolio
	}
	return capability
}
