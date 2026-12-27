package main

import "slices"

type modelPin struct {
	slot, effort string
}

func (s *promptSession) selectRoute(d *routeDecision, sensitive modelBinding, pin modelPin, source string) string {
	if slot := slices.Index(ordinarySlots[:], pin.slot); slot >= 0 {
		binding := *s.bindings.inOrder()[slot]
		d.selectionSource, d.rule, d.choice = source, "selection", pin.slot
		d.bind(pin.slot, binding, pin.effort)
		if pin.effort != "" && !s.catalogModel(binding.ID).supportsEffort(pin.effort) {
			d.effort = "unknown"
			return "Codex did not advertise the pinned effort for this slot."
		}
		return ""
	}

	automatic := pin.slot == ""
	if automatic {
		if !d.prefersSensitive() {
			return ""
		}
		source = "topic"
	}

	binding, reason := s.resolveSensitive(sensitive, pin.effort)
	if reason != "" {
		reason = sensitiveHold + " " + reason
		if automatic {
			d.fallback = reason
			return ""
		}
		d.selectionSource, d.rule, d.choice = source, "selection", "sensitive"
		d.slot, d.provider, d.model, d.effort = "sensitive", "", "unknown", "unknown"
		d.effortIndex, d.effortCount = 0, 0
		return reason
	}

	d.selectionSource = source
	if automatic {
		d.rule, d.choice = d.topicResult.id, d.topicResult.choice
	} else {
		d.rule, d.choice = "selection", "sensitive"
	}
	d.bind("sensitive", binding, pin.effort)
	return ""
}

func (d routeDecision) prefersSensitive() bool {
	return d.topicResult.sensitivity != nil && d.topicThreshold != nil && *d.topicResult.sensitivity >= *d.topicThreshold
}

func (s *promptSession) resolveSensitive(binding modelBinding, explicitEffort string) (modelBinding, string) {
	if validateBinding(binding) != nil {
		return modelBinding{}, "Configure models.sensitive with a provider, model ID and supported effort names."
	}
	if err := s.ensureIdleThread(); err != nil {
		return modelBinding{}, err.Error() + "."
	}
	if s.singleRequest && binding.Provider != s.thread.Provider {
		return modelBinding{}, "Provider switching requires strict Codex settings readback."
	}
	catalog, err := s.catalogForProvider(binding.Provider)
	if err != nil {
		return modelBinding{}, err.Error() + "."
	}
	model := findCatalogModel(catalog, binding.ID)
	if model.ID == "" {
		return modelBinding{}, "Codex did not advertise the configured model."
	}
	for _, effort := range binding.ReasoningLevels {
		if !model.supportsEffort(effort) {
			return modelBinding{}, "Codex did not advertise the configured effort ladder."
		}
	}
	if binding.DefaultReasoning == "" && len(binding.ReasoningLevels) == 0 {
		binding.DefaultReasoning = model.DefaultEffort
	}
	if !model.supportsEffort(binding.DefaultReasoning) {
		return modelBinding{}, "Codex did not advertise the configured default effort."
	}
	if explicitEffort != "" && !model.supportsEffort(explicitEffort) {
		return modelBinding{}, "Codex did not advertise the pinned effort."
	}
	return binding, ""
}

func (s *promptSession) catalogModel(id string) catalogModel {
	return findCatalogModel(s.catalog, id)
}

func findCatalogModel(catalog []catalogModel, id string) catalogModel {
	for _, model := range catalog {
		if model.ID == id {
			return model
		}
	}
	return catalogModel{}
}

func (m catalogModel) supportsEffort(effort string) bool {
	if !validBindingValue(effort) {
		return false
	}
	for _, option := range m.SupportedEfforts {
		if option.Effort == effort {
			return true
		}
	}
	return false
}
