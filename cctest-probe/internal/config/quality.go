package config

import (
	"slices"
	"strings"
)

// QualityScope identifies one independently routed quality check. In group mode
// its ID is the group ID; legacy tier IDs keep their existing history separate.
type QualityScope struct {
	Tier
	ParentTierID   string
	ParentTierName string
	Group          *Group
	TargetURL      string
}

func (c *Config) QualityTargetURL() string {
	if c.QualityByGroup {
		return c.GroupQualityTargetURL
	}
	return c.TargetURL
}

func (c *Config) QualityScopes() []QualityScope {
	var scopes []QualityScope
	for _, tier := range c.Tiers {
		if !c.QualityByGroup {
			scopes = append(scopes, QualityScope{Tier: tier, TargetURL: c.TargetURL})
			continue
		}
		for _, group := range c.GroupsByTier(tier.ID) {
			if group.Disabled {
				continue
			}
			scopes = append(scopes, QualityScope{
				Tier:         Tier{ID: group.ID, Name: group.Name, SK: group.SK, Models: group.Models, Cron: tier.Cron},
				ParentTierID: tier.ID, ParentTierName: tier.Name, Group: &group,
				TargetURL: c.GroupQualityTargetURL,
			})
		}
	}
	return scopes
}

// SkipReason is also sent to the UI so an excluded model cannot look healthy.
func (s QualityScope) SkipReason(model string) string {
	if s.Group == nil {
		return ""
	}
	if !slices.Contains(s.Group.Models, model) {
		return "model_not_configured"
	}
	if reason := s.Group.ProbeSkipReason(model); reason != "" {
		return reason
	}
	// cctest cannot attach the client signals required by this route.
	if s.Group.ClientProfile != ClientProfileNone {
		return "client_profile_unsupported"
	}
	if strings.Contains(strings.ToLower(model), "image") {
		return "quality_unsupported"
	}
	if _, _, err := ResolveProvider(model); err != nil {
		return "quality_unsupported"
	}
	return ""
}

func (s QualityScope) CatalogModels(defaults []string) []string {
	if s.Group != nil {
		return s.Group.Models
	}
	return s.EffectiveModels(defaults)
}

func (s QualityScope) TestModels(defaults []string) []string {
	models := make([]string, 0)
	for _, model := range s.CatalogModels(defaults) {
		if s.SkipReason(model) == "" {
			models = append(models, model)
		}
	}
	return models
}

func (g Group) ProbeSkipReason(model string) string {
	if g.Disabled || g.TestingDisabled {
		return "testing_disabled"
	}
	if slices.Contains(g.ExcludedModels, model) {
		return "model_excluded"
	}
	return ""
}

func (g Group) ProbeModels() []string {
	models := make([]string, 0)
	for _, model := range g.Models {
		if g.ProbeSkipReason(model) == "" {
			models = append(models, model)
		}
	}
	return models
}
